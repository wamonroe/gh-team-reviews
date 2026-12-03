package review

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"golang.org/x/sync/errgroup"

	"github.com/wamonroe/gh-team-reviews/internal/config"
	"github.com/wamonroe/gh-team-reviews/internal/dismissed"
	"github.com/wamonroe/gh-team-reviews/internal/github"
)

const baseQuery = "is:pr is:open archived:false draft:false"

// GitHub search allows at most five AND/OR/NOT operators per query, so
// teammates are split across several `reviewed-by:` searches.
const membersPerQuery = 5

// Source is the slice of the GitHub API the queue needs.
type Source interface {
	Viewer(ctx context.Context) (string, error)
	ViewerTeams(ctx context.Context) ([]string, error)
	TeamMembers(ctx context.Context, team string) ([]string, error)
	SearchPullRequests(ctx context.Context, query, viewer string) ([]github.PullRequest, error)
}

type Options struct {
	// Config supplies the per-team and per-repo settings.
	Config config.Config
	// OnlyTeam, when set, tracks just this team instead of every team you're
	// on, or no team at all when it's empty.
	OnlyTeam *string
	// Required, when positive, makes every tracked team count approvals and
	// need this many. Repo overrides still apply.
	Required  int
	Dismissed dismissed.List
	// IncludeDismissed keeps dismissed PRs in the results; see
	// Entry.Dismissed.
	IncludeDismissed bool
}

// Result is what Build found.
type Result struct {
	// Entries are the PRs that need the viewer's review, most recently
	// updated first.
	Entries []Entry
	// Teams are the teams that were tracked, sorted.
	Teams []string
}

// Build returns the PRs that still need the viewer's review, leaving out
// dismissed PRs unless asked. Lookups that don't depend on each other run
// concurrently.
func Build(ctx context.Context, src Source, opts Options) (Result, error) {
	cfg := opts.Config
	required := func(team string) int {
		if opts.Required > 0 {
			return opts.Required
		}
		return cfg.Required(team)
	}

	// Without --team, the viewer's own teams are found by asking GitHub, and
	// every PR requested of them by searching review-requested:@me.
	mine := opts.OnlyTeam == nil
	var viewer string
	var viewerTeams []string
	members := map[string][]string{}
	var mu sync.Mutex
	var known []string // teams known before asking GitHub for the viewer's
	if mine {
		known = cfg.ListedTeams()
	} else if *opts.OnlyTeam != "" {
		known = []string{strings.ToLower(*opts.OnlyTeam)}
	}

	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() (err error) {
		viewer, err = src.Viewer(gctx)
		return err
	})
	if mine {
		g.Go(func() (err error) {
			viewerTeams, err = src.ViewerTeams(gctx)
			return err
		})
	}
	fetchMembers(g, gctx, src, &mu, members, slices.DeleteFunc(slices.Clone(known), func(t string) bool { return required(t) == 0 }))
	if err := g.Wait(); err != nil {
		return Result{}, err
	}

	tracked := known
	if mine {
		tracked = trackedTeams(cfg, viewerTeams)
	}
	var missing []string // counted teams whose members aren't fetched yet
	for _, team := range tracked {
		if _, ok := members[team]; !ok && required(team) > 0 {
			missing = append(missing, team)
		}
	}
	if len(missing) > 0 {
		g, gctx = errgroup.WithContext(ctx)
		fetchMembers(g, gctx, src, &mu, members, missing)
		if err := g.Wait(); err != nil {
			return Result{}, err
		}
	}

	// review-requested:@me already finds pending requests for the viewer's
	// own teams, so only the others need a search of their own.
	var requested []string
	for _, team := range tracked {
		if !mine || !slices.Contains(viewerTeams, team) {
			requested = append(requested, team)
		}
	}
	counted := map[string][]string{}
	for _, team := range tracked {
		if required(team) > 0 {
			counted[team] = members[team]
		}
	}
	queries := Queries(viewer, mine, requested, counted)
	results := make([][]github.PullRequest, len(queries))

	g, gctx = errgroup.WithContext(ctx)
	for i, query := range queries {
		g.Go(func() (err error) {
			results[i], err = src.SearchPullRequests(gctx, query, viewer)
			return err
		})
	}
	if err := g.Wait(); err != nil {
		return Result{}, err
	}

	ordered := sortCounted(tracked, required)
	seen := map[string]bool{}
	entries := []Entry{}
	for _, prs := range results {
		for _, pr := range prs {
			if seen[pr.URL] {
				continue
			}
			seen[pr.URL] = true

			// Judge the PR as a direct request first, then against each
			// tracked team: those counting approvals before those following
			// GitHub's rule. The first one it's waiting on wins, preferring
			// one the viewer hasn't dismissed.
			candidates := []Entry{{PR: pr, Viewer: viewer}}
			for _, team := range ordered {
				n := required(team)
				if n > 0 {
					if r := cfg.RepoRequired(pr.Repo()); r > 0 {
						n = r
					}
				}
				candidates = append(candidates, Entry{PR: pr, Viewer: viewer, Team: team, Members: members[team], Required: n})
			}

			var chosen *Entry
			for i := range candidates {
				e := &candidates[i]
				e.DismissedAt = opts.Dismissed.At(pr.Ref())
				if !e.NeedsReview() {
					continue
				}
				if chosen == nil || (chosen.Dismissed() && !e.Dismissed()) {
					chosen = e
				}
			}
			if chosen != nil && (opts.IncludeDismissed || !chosen.Dismissed()) {
				entries = append(entries, *chosen)
			}
		}
	}

	slices.SortStableFunc(entries, func(a, b Entry) int {
		return b.PR.UpdatedAt.Compare(a.PR.UpdatedAt)
	})
	return Result{Entries: entries, Teams: tracked}, nil
}

// trackedTeams is every team the viewer is on plus the teams listed in the
// config, less the ignored ones, sorted.
func trackedTeams(cfg config.Config, viewerTeams []string) []string {
	set := map[string]bool{}
	for _, team := range viewerTeams {
		set[strings.ToLower(team)] = true
	}
	for _, team := range cfg.ListedTeams() {
		set[team] = true
	}
	for team := range set {
		if cfg.Ignored(team) {
			delete(set, team)
		}
	}
	return slices.Sorted(maps.Keys(set))
}

// sortCounted orders teams that count approvals before those that follow
// GitHub's rule, keeping each group's order.
func sortCounted(teams []string, required func(string) int) []string {
	sorted := slices.Clone(teams)
	slices.SortStableFunc(sorted, func(a, b string) int {
		return boolOrder(required(a) == 0) - boolOrder(required(b) == 0)
	})
	return sorted
}

func boolOrder(b bool) int {
	if b {
		return 1
	}
	return 0
}

// fetchMembers looks up each team's members on g, storing them in into once
// they arrive. into is safe to read after g.Wait.
func fetchMembers(g *errgroup.Group, ctx context.Context, src Source, mu *sync.Mutex, into map[string][]string, teams []string) {
	for _, team := range teams {
		g.Go(func() error {
			logins, err := src.TeamMembers(ctx, team)
			if err != nil {
				return err
			}
			mu.Lock()
			defer mu.Unlock()
			into[team] = logins
			return nil
		})
	}
}

// Queries returns the searches that together find every candidate PR. With
// mine, the viewer's search is review-requested:@me, which also finds pending
// requests for every team the viewer is on; otherwise it finds only direct
// requests. requested lists the teams that need a pending-request search of
// their own, and counted maps each team that counts approvals to its
// members, whose reviews find PRs where GitHub has cleared the team's
// request. Candidates are filtered afterwards by Entry.NeedsReview.
func Queries(viewer string, mine bool, requested []string, counted map[string][]string) []string {
	direct := "user-review-requested:@me"
	if mine {
		direct = "review-requested:@me"
	}
	queries := []string{
		baseQuery + " " + direct,
		// GitHub clears the viewer's request once they review, even with just
		// a comment, so this catches PRs that have fallen out of the search
		// above.
		baseQuery + " -author:@me reviewed-by:@me",
	}
	for _, team := range requested {
		org, _, _ := strings.Cut(team, "/")
		queries = append(queries, fmt.Sprintf("%s org:%s team-review-requested:%s", baseQuery, org, team))
	}
	for _, team := range slices.Sorted(maps.Keys(counted)) {
		queries = append(queries, reviewedByQueries(team, viewer, counted[team])...)
	}
	return queries
}

// reviewedByQueries find PRs a team's members have reviewed. Once a member
// reviews, GitHub drops the team's request, so these catch PRs that have
// fallen out of team-review-requested.
func reviewedByQueries(team, viewer string, members []string) []string {
	org, _, _ := strings.Cut(team, "/")
	teammates := slices.DeleteFunc(slices.Clone(members), func(m string) bool { return m == viewer })
	var queries []string
	for chunk := range slices.Chunk(teammates, membersPerQuery) {
		reviewedBy := make([]string, len(chunk))
		for i, login := range chunk {
			reviewedBy[i] = "reviewed-by:" + login
		}
		queries = append(queries, fmt.Sprintf("%s org:%s -author:@me -reviewed-by:@me (%s)",
			baseQuery, org, strings.Join(reviewedBy, " OR ")))
	}
	return queries
}
