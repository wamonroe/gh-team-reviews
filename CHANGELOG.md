# Changelog

All notable changes to this project are documented here. The format is based
on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project
follows [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- PRs requested of every team you're on are listed, not just the configured
  one. A team follows GitHub's rule unless configured otherwise: its PRs are
  listed while its review request is pending, until any member reviews.
- `teams:` in the config file to set a team's `required` approvals (counting
  approvals instead of following GitHub's rule), `ignore` a team, or track a
  team you're not on.
- `repos:` in the config file to override `required` for individual repos,
  for teams that count approvals.
- `team` in `--json` output, the team the PR is waiting on.

### Changed

- The FOR column shows the team a PR is waiting on instead of `team`.
- `--team` lists only that team's requests and yours, following the team's
  configured rule. `--team=""` still lists only direct requests.
- `--required` makes every tracked team count approvals.
- The 1.x `team` and `required` settings are read as a `teams:` entry.
  `required` without `team` is now an error.
- Finding your teams needs the `read:org` scope, which `gh auth login` grants
  by default.

## [1.0.0] - 2026-10-27

### Added

- List open, non-draft PRs that still need your review: PRs where you're
  directly requested, plus PRs requested of your team (now, or at any point)
  that have fewer than the required number of team approvals.
- Keep a PR listed until you approve it or request changes. Comment-only
  reviews don't remove it, and a re-request after you've approved brings it
  back.
- `dismiss` and `undismiss` commands to hide PRs you don't need to review until
  you or your team are requested again. Dismissals are stored locally, and
  `--all` shows dismissed PRs with a DISMISSED column.
- Config file at `~/.config/gh-team-reviews/config.yml` (honoring
  `XDG_CONFIG_HOME`) for `team` and `required`, overridable with `--team` and
  `--required`.
- `--json` output, and tab-separated output when piped.
- Precompiled binaries for macOS, Linux, FreeBSD, and Windows.

[Unreleased]: https://github.com/wamonroe/gh-team-reviews/compare/v1.0.0...HEAD
[1.0.0]: https://github.com/wamonroe/gh-team-reviews/releases/tag/v1.0.0
