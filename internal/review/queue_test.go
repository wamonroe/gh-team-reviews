package review

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wamonroe/gh-team-reviews/internal/config"
	"github.com/wamonroe/gh-team-reviews/internal/dismissed"
	"github.com/wamonroe/gh-team-reviews/internal/github"
)

const base = "is:pr is:open archived:false draft:false "

func TestQueriesForViewerOnly(t *testing.T) {
	mine := Queries("me", true, nil, nil)
	if want := []string{base + "review-requested:@me", base + "-author:@me reviewed-by:@me"}; !slices.Equal(mine, want) {
		t.Errorf("Queries(mine) = %q, want %q", mine, want)
	}
	direct := Queries("me", false, nil, nil)
	if want := []string{base + "user-review-requested:@me", base + "-author:@me reviewed-by:@me"}; !slices.Equal(direct, want) {
		t.Errorf("Queries(direct) = %q, want %q", direct, want)
	}
}

func TestQueriesForRequestedAndCountedTeams(t *testing.T) {
	members := []string{"a", "b", "me", "c", "d", "e", "f"}
	got := Queries("me", true, []string{"other/web"}, map[string][]string{
		"acme/payments": members,
		"acme/api":      {"g"},
	})
	want := []string{
		base + "review-requested:@me",
		base + "-author:@me reviewed-by:@me",
		base + "org:other team-review-requested:other/web",
		base + "org:acme -author:@me -reviewed-by:@me (reviewed-by:g)",
		base + "org:acme -author:@me -reviewed-by:@me " +
			"(reviewed-by:a OR reviewed-by:b OR reviewed-by:c OR reviewed-by:d OR reviewed-by:e)",
		base + "org:acme -author:@me -reviewed-by:@me (reviewed-by:f)",
	}
	if !slices.Equal(got, want) {
		t.Errorf("Queries() =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if !slices.Equal(members, []string{"a", "b", "me", "c", "d", "e", "f"}) {
		t.Errorf("Queries() mutated members: %v", members)
	}
}

type fakeSource struct {
	mu          sync.Mutex
	viewerTeams []string
	// byMarker answers a search containing the marker with its PRs.
	byMarker    map[string][]github.PullRequest
	queries     []string
	memberCalls []string
	teamCalls   int
}

func (f *fakeSource) Viewer(context.Context) (string, error) { return "me", nil }

func (f *fakeSource) ViewerTeams(context.Context) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.teamCalls++
	return f.viewerTeams, nil
}

func (f *fakeSource) TeamMembers(_ context.Context, team string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.memberCalls = append(f.memberCalls, team)
	if team == "acme/other" {
		return []string{"me", "zed"}, nil
	}
	return []string{"me", "alice", "bob"}, nil
}

func (f *fakeSource) SearchPullRequests(_ context.Context, query, _ string) ([]github.PullRequest, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries = append(f.queries, query)
	for marker, prs := range f.byMarker {
		if strings.Contains(query, marker) {
			return prs, nil
		}
	}
	return nil, nil
}

func (f *fakeSource) sortedQueries() []string {
	q := slices.Clone(f.queries)
	slices.Sort(q)
	return q
}

func num(n int) *int { return &n }

func counting(team string, required int) config.Config {
	return config.Config{Teams: map[string]config.TeamConfig{team: {Required: num(required)}}}
}

func urls(entries []Entry) []string {
	var got []string
	for _, e := range entries {
		got = append(got, e.PR.URL)
	}
	return got
}

func build(t *testing.T, src *fakeSource, opts Options) Result {
	t.Helper()
	result, err := Build(context.Background(), src, opts)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestBuildDedupesFiltersAndSorts(t *testing.T) {
	older := pr(t, `{"url":"u/1","updatedAt":"2026-01-01T00:00:00Z","author":{"login":"dave"},
		"reviewRequests":{"nodes":[{"requestedReviewer":{"login":"me"}}]}}`)
	newer := pr(t, `{"url":"u/2","updatedAt":"2026-01-02T00:00:00Z","author":{"login":"dave"},
		"timelineItems":{"nodes":[{"requestedReviewer":{"combinedSlug":"acme/payments"}}]},
		"latestOpinionatedReviews":{"nodes":[{"state":"APPROVED","author":{"login":"alice"}}]}}`)
	done := pr(t, `{"url":"u/3","updatedAt":"2026-01-03T00:00:00Z","author":{"login":"dave"},
		"timelineItems":{"nodes":[{"requestedReviewer":{"combinedSlug":"acme/payments"}}]},
		"latestOpinionatedReviews":{"nodes":[
			{"state":"APPROVED","author":{"login":"alice"}},
			{"state":"APPROVED","author":{"login":"bob"}}]}}`)

	src := &fakeSource{viewerTeams: []string{"acme/payments"}, byMarker: map[string][]github.PullRequest{
		" review-requested:@me": {older},
		"reviewed-by:alice":     {newer, done, older},
	}}
	result := build(t, src, Options{Config: counting("acme/payments", 2)})

	if got := urls(result.Entries); !slices.Equal(got, []string{"u/2", "u/1"}) {
		t.Errorf("urls = %v, want [u/2 u/1]", got)
	}
	if !result.Entries[0].PR.UpdatedAt.Equal(time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("unexpected first entry: %v", result.Entries[0].PR.UpdatedAt)
	}
	// The viewer is on the team, so review-requested:@me covers its pending
	// requests and it needs no search of its own.
	want := []string{
		base + "-author:@me reviewed-by:@me",
		base + "org:acme -author:@me -reviewed-by:@me (reviewed-by:alice OR reviewed-by:bob)",
		base + "review-requested:@me",
	}
	if got := src.sortedQueries(); !slices.Equal(got, want) {
		t.Errorf("searches =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if !slices.Equal(result.Teams, []string{"acme/payments"}) {
		t.Errorf("Teams = %v", result.Teams)
	}
}

func TestBuildFollowsGitHubsRuleForUnlistedTeams(t *testing.T) {
	pending := pr(t, `{"url":"u/pending","author":{"login":"dave"},
		"reviewRequests":{"nodes":[{"requestedReviewer":{"combinedSlug":"Acme/Web"}}]}}`)
	// A member reviewed, so GitHub cleared the request: done under GitHub's
	// rule, even with no approvals.
	cleared := pr(t, `{"url":"u/cleared","author":{"login":"dave"},
		"timelineItems":{"nodes":[{"requestedReviewer":{"combinedSlug":"acme/web"}}]}}`)
	ignored := pr(t, `{"url":"u/ignored","author":{"login":"dave"},
		"reviewRequests":{"nodes":[{"requestedReviewer":{"combinedSlug":"acme/everyone"}}]}}`)

	src := &fakeSource{
		viewerTeams: []string{"acme/web", "acme/everyone"},
		byMarker:    map[string][]github.PullRequest{" review-requested:@me": {pending, cleared, ignored}},
	}
	cfg := config.Config{Teams: map[string]config.TeamConfig{"acme/everyone": {Ignore: true}}}
	result := build(t, src, Options{Config: cfg})

	if got := urls(result.Entries); !slices.Equal(got, []string{"u/pending"}) {
		t.Fatalf("urls = %v, want [u/pending]", got)
	}
	e := result.Entries[0]
	if e.Team != "acme/web" || e.Required != 0 || e.RequiredApprovals() != 1 || len(e.Approvals()) != 0 {
		t.Errorf("entry team=%q required=%d approvals=%v/%d", e.Team, e.Required, e.Approvals(), e.RequiredApprovals())
	}
	if len(src.memberCalls) != 0 {
		t.Errorf("looked up members of %v; GitHub's rule needs none", src.memberCalls)
	}
	if want := []string{base + "-author:@me reviewed-by:@me", base + "review-requested:@me"}; !slices.Equal(src.sortedQueries(), want) {
		t.Errorf("searches = %q, want %q", src.sortedQueries(), want)
	}
	if !slices.Equal(result.Teams, []string{"acme/web"}) {
		t.Errorf("Teams = %v, want [acme/web]", result.Teams)
	}
}

func TestBuildSearchesListedTeamsYouAreNotOn(t *testing.T) {
	src := &fakeSource{viewerTeams: []string{"acme/web"}}
	cfg := config.Config{Teams: map[string]config.TeamConfig{"other/ops": {}}}
	result := build(t, src, Options{Config: cfg})

	if !slices.Contains(src.queries, base+"org:other team-review-requested:other/ops") {
		t.Errorf("searches = %q, want one for other/ops", src.queries)
	}
	if !slices.Equal(result.Teams, []string{"acme/web", "other/ops"}) {
		t.Errorf("Teams = %v", result.Teams)
	}
}

func TestBuildPrefersACountingTeam(t *testing.T) {
	// Pending for a team following GitHub's rule, and one approval short for
	// a counting team: judged by the counting team.
	p := pr(t, `{"url":"u/1","author":{"login":"dave"},
		"reviewRequests":{"nodes":[{"requestedReviewer":{"combinedSlug":"acme/aaa"}}]},
		"timelineItems":{"nodes":[{"requestedReviewer":{"combinedSlug":"acme/payments"}}]},
		"latestOpinionatedReviews":{"nodes":[{"state":"APPROVED","author":{"login":"alice"}}]}}`)
	src := &fakeSource{
		viewerTeams: []string{"acme/aaa", "acme/payments"},
		byMarker:    map[string][]github.PullRequest{" review-requested:@me": {p}},
	}
	result := build(t, src, Options{Config: counting("acme/payments", 2)})
	if len(result.Entries) != 1 || result.Entries[0].Team != "acme/payments" {
		t.Fatalf("entries = %+v, want one judged by acme/payments", result.Entries)
	}
}

func TestBuildAppliesRepoOverridesToCountingTeamsOnly(t *testing.T) {
	// Both PRs have the payments team requested and one payments approval.
	// api uses the team's 2, so it stays; giving overrides it to 1, so it
	// drops off.
	const body = `,"author":{"login":"dave"},
		"timelineItems":{"nodes":[{"requestedReviewer":{"combinedSlug":"acme/payments"}}]},
		"latestOpinionatedReviews":{"nodes":[{"state":"APPROVED","author":{"login":"alice"}}]}}`
	api := pr(t, `{"url":"u/api","repository":{"nameWithOwner":"acme/api"}`+body)
	giving := pr(t, `{"url":"u/giving","repository":{"nameWithOwner":"acme/giving"}`+body)
	// The override doesn't turn a team following GitHub's rule into one
	// counting approvals.
	web := pr(t, `{"url":"u/web","repository":{"nameWithOwner":"acme/giving"},"author":{"login":"dave"},
		"reviewRequests":{"nodes":[{"requestedReviewer":{"combinedSlug":"acme/web"}}]}}`)

	src := &fakeSource{
		viewerTeams: []string{"acme/payments", "acme/web"},
		byMarker:    map[string][]github.PullRequest{"reviewed-by:alice": {api, giving, web}},
	}
	cfg := counting("acme/payments", 2)
	cfg.Repos = map[string]config.RepoConfig{"acme/giving": {Required: num(1)}}
	result := build(t, src, Options{Config: cfg})

	got := urls(result.Entries)
	slices.Sort(got)
	if !slices.Equal(got, []string{"u/api", "u/web"}) {
		t.Fatalf("urls = %v, want [u/api u/web]", got)
	}
	for _, e := range result.Entries {
		if e.PR.URL == "u/web" && e.Required != 0 {
			t.Errorf("u/web required = %d, want 0 (GitHub's rule)", e.Required)
		}
	}
}

func TestBuildWithRequiredFlagCountsEveryTeam(t *testing.T) {
	src := &fakeSource{viewerTeams: []string{"acme/other", "acme/web"}}
	build(t, src, Options{Required: 3})

	calls := slices.Clone(src.memberCalls)
	slices.Sort(calls)
	if !slices.Equal(calls, []string{"acme/other", "acme/web"}) {
		t.Errorf("member lookups = %v, want both teams", calls)
	}
	if !slices.Contains(src.queries, base+"org:acme -author:@me -reviewed-by:@me (reviewed-by:zed)") {
		t.Errorf("searches = %q, want acme/other's reviewed-by search", src.queries)
	}
}

func TestBuildWithOnlyTeam(t *testing.T) {
	// --team="" lists only direct requests, without asking for your teams.
	none := ""
	src := &fakeSource{viewerTeams: []string{"acme/web"}}
	result := build(t, src, Options{OnlyTeam: &none})
	want := []string{base + "-author:@me reviewed-by:@me", base + "user-review-requested:@me"}
	if got := src.sortedQueries(); !slices.Equal(got, want) || src.teamCalls != 0 || result.Teams != nil {
		t.Errorf("searches = %q, team lookups = %d, Teams = %v", got, src.teamCalls, result.Teams)
	}

	// --team X tracks only X, by its configured rule, and searches it
	// directly since review-requested:@me isn't used.
	only := "Acme/Payments"
	src = &fakeSource{viewerTeams: []string{"acme/web"}}
	result = build(t, src, Options{OnlyTeam: &only, Config: counting("acme/payments", 2)})
	want = []string{
		base + "-author:@me reviewed-by:@me",
		base + "org:acme -author:@me -reviewed-by:@me (reviewed-by:alice OR reviewed-by:bob)",
		base + "org:acme team-review-requested:acme/payments",
		base + "user-review-requested:@me",
	}
	if got := src.sortedQueries(); !slices.Equal(got, want) {
		t.Errorf("searches =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if src.teamCalls != 0 || !slices.Equal(result.Teams, []string{"acme/payments"}) {
		t.Errorf("team lookups = %d, Teams = %v", src.teamCalls, result.Teams)
	}
}

func TestBuildHidesDismissedUnlessIncluded(t *testing.T) {
	kept := pr(t, `{"url":"u/1","number":1,"repository":{"nameWithOwner":"acme/api"},"author":{"login":"dave"},
		"reviewRequests":{"nodes":[{"requestedReviewer":{"login":"me"}}]}}`)
	hidden := pr(t, `{"url":"u/2","number":2,"repository":{"nameWithOwner":"acme/api"},"author":{"login":"dave"},
		"timelineItems":{"nodes":[
			{"__typename":"ReviewRequestedEvent","createdAt":"2026-01-01T00:00:00Z","requestedReviewer":{"login":"me"}}]}}`)
	src := &fakeSource{byMarker: map[string][]github.PullRequest{" review-requested:@me": {kept, hidden}}}

	list := dismissed.List{}
	list.Add(github.Ref{Repo: "Acme/API", Number: 2}, time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC))

	for _, include := range []bool{false, true} {
		result := build(t, src, Options{Dismissed: list, IncludeDismissed: include})
		got := urls(result.Entries)
		slices.Sort(got)
		want := []string{"u/1"}
		if include {
			want = []string{"u/1", "u/2"}
		}
		if !slices.Equal(got, want) {
			t.Errorf("IncludeDismissed=%v: urls = %v, want %v", include, got, want)
		}
	}
}

func TestBuildUndismissesWhenAnotherTeamIsRequested(t *testing.T) {
	// Dismissed after acme/web was asked, but acme/api was asked since.
	p := pr(t, `{"url":"u/1","number":1,"repository":{"nameWithOwner":"acme/x"},"author":{"login":"dave"},
		"reviewRequests":{"nodes":[
			{"requestedReviewer":{"combinedSlug":"acme/web"}},
			{"requestedReviewer":{"combinedSlug":"acme/api"}}]},
		"timelineItems":{"nodes":[
			{"__typename":"ReviewRequestedEvent","createdAt":"2026-01-01T00:00:00Z","requestedReviewer":{"combinedSlug":"acme/web"}},
			{"__typename":"ReviewRequestedEvent","createdAt":"2026-01-03T00:00:00Z","requestedReviewer":{"combinedSlug":"acme/api"}}]}}`)
	src := &fakeSource{
		viewerTeams: []string{"acme/api", "acme/web"},
		byMarker:    map[string][]github.PullRequest{" review-requested:@me": {p}},
	}
	list := dismissed.List{}
	list.Add(github.Ref{Repo: "acme/x", Number: 1}, time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC))

	result := build(t, src, Options{Dismissed: list})
	if len(result.Entries) != 1 || result.Entries[0].Team != "acme/api" {
		t.Fatalf("entries = %+v, want u/1 judged by acme/api", result.Entries)
	}
}
