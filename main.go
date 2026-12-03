// gh team-reviews lists open PRs that still need your review: direct requests
// and requests for every team you're on. Unlike GitHub's
// `review-requested:@me`, a team can be set to stay on the list until enough
// of its members have approved.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/cli/go-gh/v2/pkg/term"

	"github.com/wamonroe/gh-team-reviews/internal/config"
	"github.com/wamonroe/gh-team-reviews/internal/dismissed"
	"github.com/wamonroe/gh-team-reviews/internal/github"
	"github.com/wamonroe/gh-team-reviews/internal/output"
	"github.com/wamonroe/gh-team-reviews/internal/review"
)

// version can be set with -ldflags "-X main.version=..."; otherwise it comes
// from the git tag Go stamps into the build.
var version = ""

func init() {
	if version != "" {
		return
	}
	version = "dev"
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		version = info.Main.Version
	}
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
		fmt.Fprintf(os.Stderr, "gh team-reviews: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	configPath := config.DefaultPath()

	if len(args) > 0 {
		switch args[0] {
		case "dismiss":
			return runDismiss(configPath, args[1:])
		case "undismiss":
			return runUndismiss(configPath, args[1:])
		}
	}

	flags := flag.NewFlagSet("gh team-reviews", flag.ContinueOnError)
	team := flags.String("team", "", `list only this team's requests (ORG/TEAM) and yours; --team="" for only yours`)
	required := flags.Int("required", 0, "make every team count approvals, needing this many (repos: overrides still apply)")
	all := flags.Bool("all", false, "include PRs you've dismissed, marked in a DISMISSED column")
	asJSON := flags.Bool("json", false, "output JSON")
	showVersion := flags.Bool("version", false, "print the version")
	flags.Usage = func() {
		fmt.Fprintf(flags.Output(), `Usage: gh team-reviews [flags]
       gh team-reviews dismiss <pr>...
       gh team-reviews undismiss <pr>...

Lists open PRs that still need your review: PRs where you're directly
requested, plus PRs requested of any team you're on. A team's PRs follow
GitHub's rule and drop off once any member reviews, unless the config sets
the team to count approvals. Either way, a PR stays listed until you approve
it or request changes. Commenting doesn't remove it, except from a team
following GitHub's rule, where any member's review counts.

Dismiss a PR to hide it until you or one of your teams are requested to
review it again. A PR is a URL or OWNER/REPO#NUMBER.

Config file: %s
  teams:                      # optional, keyed by org/team-slug
    org/team:
      required: 2             # count approvals: stay listed until 2 approve
    org/big-team:
      ignore: true            # leave this team's requests off the list
  repos:                      # optional, keyed by owner/name
    org/repo:
      required: 1             # fewer approvals here, for teams that count them

Flags:
`, configPath)
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		flags.Usage()
		return fmt.Errorf("unexpected arguments: %v", flags.Args())
	}
	if *showVersion {
		fmt.Println(version)
		return nil
	}

	cfg, err := config.Load(configPath)
	if err != nil {
		return err
	}
	opts := review.Options{Config: cfg, IncludeDismissed: *all}
	var flagErr error
	flags.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "team":
			if *team != "" {
				if err := config.ValidateTeam(*team); err != nil {
					flagErr = fmt.Errorf("--team: %w", err)
				}
			}
			opts.OnlyTeam = team
		case "required":
			if *required < 1 {
				flagErr = fmt.Errorf("--required must be at least 1, got %d", *required)
			}
			opts.Required = *required
		}
	})
	if flagErr != nil {
		return flagErr
	}

	opts.Dismissed, err = dismissed.Load(dismissed.Path(configPath))
	if err != nil {
		return err
	}

	client, err := github.NewClient()
	if err != nil {
		return err
	}
	result, err := review.Build(context.Background(), client, opts)
	if err != nil {
		return err
	}

	if *asJSON {
		return output.JSON(os.Stdout, result.Entries)
	}
	return output.Table(term.FromEnv(), result.Entries, result.Teams, *all, time.Now())
}

// runDismiss adds PRs to the dismissed list. Every PR already on the list is
// looked up too, so closed and merged ones can be pruned.
func runDismiss(configPath string, args []string) error {
	refs, err := parseRefs("dismiss", "Hides PRs from your list until you or one of your teams are requested to review again.", args)
	if err != nil {
		return err
	}

	path := dismissed.Path(configPath)
	list, err := dismissed.Load(path)
	if err != nil {
		return err
	}
	client, err := github.NewClient()
	if err != nil {
		return err
	}
	existing := list.Refs()
	states, err := client.PullRequestStates(context.Background(), append(slices.Clone(refs), existing...))
	if err != nil {
		return err
	}

	for i, ref := range refs {
		if states[i] == "" {
			return fmt.Errorf("%s not found (or you can't see it)", ref)
		}
	}
	for i, ref := range existing {
		if states[len(refs)+i] != "OPEN" {
			list.Remove(ref)
		}
	}
	now := time.Now()
	for i, ref := range refs {
		if states[i] != "OPEN" {
			fmt.Fprintf(os.Stderr, "Skipped %s: already %s\n", ref, strings.ToLower(states[i]))
			continue
		}
		list.Add(ref, now)
		fmt.Printf("Dismissed %s\n", ref)
	}
	return list.Save(path)
}

func runUndismiss(configPath string, args []string) error {
	refs, err := parseRefs("undismiss", "Puts dismissed PRs back on your list.", args)
	if err != nil {
		return err
	}

	path := dismissed.Path(configPath)
	list, err := dismissed.Load(path)
	if err != nil {
		return err
	}
	for _, ref := range refs {
		if list.Remove(ref) {
			fmt.Printf("Undismissed %s\n", ref)
		} else {
			fmt.Fprintf(os.Stderr, "%s wasn't dismissed\n", ref)
		}
	}
	return list.Save(path)
}

// parseRefs parses a subcommand's arguments as one or more PRs.
func parseRefs(name, summary string, args []string) ([]github.Ref, error) {
	flags := flag.NewFlagSet("gh team-reviews "+name, flag.ContinueOnError)
	flags.Usage = func() {
		fmt.Fprintf(flags.Output(), `Usage: gh team-reviews %s <pr>...

%s
A PR is a URL or OWNER/REPO#NUMBER.
`, name, summary)
	}
	if err := flags.Parse(args); err != nil {
		return nil, err
	}
	if flags.NArg() == 0 {
		flags.Usage()
		return nil, errors.New("no pull requests given")
	}

	refs := make([]github.Ref, flags.NArg())
	for i, arg := range flags.Args() {
		ref, err := github.ParseRef(arg)
		if err != nil {
			return nil, err
		}
		refs[i] = ref
	}
	return refs, nil
}
