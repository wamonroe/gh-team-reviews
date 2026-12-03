# gh team-reviews

A [`gh`](https://cli.github.com) extension that lists open pull requests still
waiting on your review — without losing track of team review requests.

GitHub's review requests page (`review-requested:@me`) drops a team-requested PR
as soon as _any one_ member of the team reviews it. That's a problem when a
team wants two or more of its members to review. `gh team-reviews` lists the PRs
requested of you and of every team you're on, and lets you keep a team's PRs
on your list until enough of the team has approved them.

![gh team-reviews listing six PRs with REVIEWS, FOR, UPDATED, AUTHOR, and TITLE columns: payments PRs show team approvals against what's required (1/2, 0/2, 0/1), a web-team PR shows 0/1 under GitHub's rule, and a direct request shows 0/1 for you](docs/screenshot.svg)

## Install

```sh
gh extension install wamonroe/gh-team-reviews
```

Or, from a clone of this repository:

```sh
devbox run install

# Or, if you have Go 1.27 or later installed locally
go build -o gh-team-reviews .
gh extension install .
```

A local install is a symlink to the clone, so rebuilding updates it in place.

`gh team-reviews` finds your teams with the `read:org` scope, which
`gh auth login` grants by default.

## Configure

Without a config file, every team you're on follows GitHub's rule: a PR
requested of the team is listed until any member reviews it. To change that,
create `~/.config/gh-team-reviews/config.yml`. If you've set
[`XDG_CONFIG_HOME`](https://specifications.freedesktop.org/basedir-spec/latest/)
to move your config directory, use `$XDG_CONFIG_HOME/gh-team-reviews/config.yml`
instead.

```yaml
# Optional per-team settings, keyed by org/team-slug (case-insensitive).
teams:
  acme/payments:
    required: 2               # list PRs until two members have approved
  acme/everyone:
    ignore: true              # leave this team's requests off the list
  acme/security: {}           # track a team you're not on, by GitHub's rule

# Optional per-repo overrides, keyed by owner/name (case-insensitive).
repos:
  acme/giving:
    required: 1               # this repo only needs one approval
```

A team with `required` counts approvals: its PRs stay listed until that many
members have approved. A repo's `required` replaces the team's in that repo; it
only applies to teams that count approvals.

The 1.x settings still work: `team: acme/payments` with `required: 2` is read as
`acme/payments` counting two approvals, and `required` defaults to 2 when you
leave it out.

Flags change what's tracked for one run:

```sh
gh team-reviews --team acme/payments    # only this team's requests and yours
gh team-reviews --team=""               # only requests made of you
gh team-reviews --required 3            # every team counts three approvals
gh team-reviews --json                  # machine-readable output
gh team-reviews --all                   # include PRs you've dismissed
gh team-reviews --version               # print the version
```

`repos:` overrides still apply with `--required`. Counting approvals takes a
search for every five members of a team, so with many teams, pair `--required`
with `--team`.

## What's listed

A PR is listed when it's open, not a draft, not yours, and either:

- **you** are directly requested as a reviewer, or
- one of your **teams** is requested and still waiting:
  - under GitHub's rule, while the team's request is pending. GitHub clears it
    once any member reviews, even with just a comment.
  - for a team that counts approvals, when the team was requested (now, or at
    any point) and fewer than `required` members have approved.

Either way, the PR stays listed until you approve it or request changes. If the
author re-requests your review after you've approved, it comes back.

Leaving only comments (to ask a question before you review, say) doesn't take a
direct request off your list, even though GitHub clears your review request
when you do. The same goes for a team that counts approvals. Under GitHub's
rule, your comment counts as the team's review, as it does on GitHub.

When a PR is requested of several of your teams, it's listed once, under a
team that counts approvals if one is still waiting.

## Dismissing PRs

When a PR is still on your list but you don't need to review it (say, your
team's files were dropped from it), dismiss it:

```sh
gh team-reviews dismiss https://github.com/acme/storefront/pull/412
gh team-reviews dismiss acme/storefront#412 acme/billing-api#88
gh team-reviews undismiss acme/storefront#412
```

A dismissed PR stays hidden until you or one of your teams are requested to
review it again. New commits or comments don't bring it back. `--all` lists
dismissed PRs too, with a DISMISSED column showing how long ago you dismissed
each one.

Dismissals are only stored on your machine, in `dismissed.yml` next to the
config file, so nobody else sees them. Dismissing also clears out entries for
PRs that have since closed or merged.

## Reading the list

FOR shows who the PR is waiting on: `you`, or the team. The REVIEWS column
shows approvals against what that is:

- **Teams that count approvals** show members whose latest review is an
  approval, against `required` (e.g. `1/2`). Approvals from outside the team
  don't count.
- **Teams under GitHub's rule** are always `0/1`: they're listed only until
  someone on the team reviews.
- **you** rows are always `0/1`: a direct request waits on your review alone,
  whatever anyone else has done.

REVIEWS and FOR only appear when at least one team is tracked. When every
tracked team is in the same org, repo and team names drop the org
(`storefront#412`, `payments`); otherwise they're shown in full
(`acme/storefront#412`, `acme/payments`). In a terminal, each PR is a clickable
link.

When output is piped, the table becomes tab-separated with no header.

### JSON output

`--json` prints an array of objects, one per PR, most recently updated first:

```json
[
  {
    "url": "https://github.com/acme/storefront/pull/412",
    "repo": "acme/storefront",
    "number": 412,
    "title": "feat: add saved cards to checkout",
    "author": "octo-alice",
    "updated_at": "2026-12-02T15:04:05Z",
    "reason": "team",
    "approvals": ["octo-erin"],
    "required": 2,
    "team": "acme/payments"
  }
]
```

`reason` is `you` or `team`. `approvals` and `required` match the REVIEWS
column. `team` is the team the PR is waiting on, and empty for a direct
request. `dismissed_at` is added for dismissed PRs when `--all` is given.

## Development

This project uses [devbox](https://www.jetify.com/devbox) and
[direnv](https://direnv.net) for its toolchain.

```sh
direnv allow
devbox run build     # build ./gh-team-reviews
devbox run test      # go vet + go test
devbox run install   # build and install as a local gh extension
```

Releases are built by the `release` workflow when a `v*` tag is pushed. Record
changes in [CHANGELOG.md](CHANGELOG.md) before tagging.

## License

[MIT](LICENSE)
