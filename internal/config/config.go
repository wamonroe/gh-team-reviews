package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// DefaultRequired is the approvals a team needs when it's set with 1.x's
// top-level `team` and no `required`.
const DefaultRequired = 2

// Config is read from ~/.config/gh-team-reviews/config.yml. Every field is
// optional.
type Config struct {
	// Teams changes how individual teams are tracked, keyed by "org/slug".
	// Load lowercases the keys, so look teams up with Required and Ignored.
	Teams map[string]TeamConfig `yaml:"teams"`
	// Repos changes the settings for individual repos, keyed by
	// "owner/name". Load lowercases the keys.
	Repos map[string]RepoConfig `yaml:"repos"`

	// LegacyTeam and LegacyRequired are 1.x's single tracked team, `team` and
	// `required`. Load moves them into Teams, so they're empty afterwards.
	LegacyTeam     string `yaml:"team"`
	LegacyRequired *int   `yaml:"required"`
}

// TeamConfig changes how one team is tracked. Without one, a team you're on
// follows GitHub's rule: its PRs are listed while its review request is
// pending, which ends when any member reviews.
type TeamConfig struct {
	// Required, when set, counts the team's approvals instead: its PRs stay
	// listed until this many members have approved.
	Required *int `yaml:"required"`
	// Ignore leaves the team's review requests off the list.
	Ignore bool `yaml:"ignore"`
}

// RepoConfig changes the settings for one repo.
type RepoConfig struct {
	// Required replaces the approvals needed in this repo, for teams that
	// count approvals.
	Required *int `yaml:"required"`
}

// DefaultPath honors $XDG_CONFIG_HOME and otherwise uses ~/.config on every
// platform, matching gh itself.
func DefaultPath() string {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "gh-team-reviews", "config.yml")
}

// Load reads and validates the config at path. A missing file is not an
// error.
func Load(path string) (Config, error) {
	var cfg Config

	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}

	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil && !errors.Is(err, io.EOF) {
		return cfg, fmt.Errorf("reading %s: %w", path, err)
	}
	if err := cfg.normalize(); err != nil {
		return cfg, fmt.Errorf("reading %s: %w", path, err)
	}
	if err := cfg.Validate(); err != nil {
		return cfg, fmt.Errorf("reading %s: %w", path, err)
	}
	return cfg, nil
}

// normalize lowercases team and repo names, since GitHub matches them
// case-insensitively, and moves 1.x's top-level team into Teams.
func (c *Config) normalize() error {
	teams, err := lowerKeys("teams", c.Teams)
	if err != nil {
		return err
	}
	repos, err := lowerKeys("repos", c.Repos)
	if err != nil {
		return err
	}
	c.Teams, c.Repos = teams, repos

	if c.LegacyTeam == "" {
		if c.LegacyRequired != nil {
			return errors.New("required: set it per team under teams: instead")
		}
		return nil
	}
	if err := ValidateTeam(c.LegacyTeam); err != nil {
		return fmt.Errorf("team: %w", err)
	}
	team := strings.ToLower(c.LegacyTeam)
	if _, dup := c.Teams[team]; dup {
		return fmt.Errorf("team: %s is also listed under teams:", c.LegacyTeam)
	}
	required := DefaultRequired
	if c.LegacyRequired != nil {
		required = *c.LegacyRequired
	}
	c.Teams[team] = TeamConfig{Required: &required}
	c.LegacyTeam, c.LegacyRequired = "", nil
	return nil
}

func lowerKeys[V any](field string, m map[string]V) (map[string]V, error) {
	out := make(map[string]V, len(m))
	for name, v := range m {
		key := strings.ToLower(name)
		if _, dup := out[key]; dup {
			return nil, fmt.Errorf("%s: %q is listed more than once", field, name)
		}
		out[key] = v
	}
	return out, nil
}

func (c Config) Validate() error {
	for _, name := range slices.Sorted(maps.Keys(c.Teams)) {
		if err := ValidateTeam(name); err != nil {
			return fmt.Errorf("teams: %w", err)
		}
		t := c.Teams[name]
		if t.Ignore && t.Required != nil {
			return fmt.Errorf("teams.%s: can't set both ignore and required", name)
		}
		if t.Required != nil && *t.Required < 1 {
			return fmt.Errorf("teams.%s: required must be at least 1, got %d", name, *t.Required)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(c.Repos)) {
		owner, repo, ok := strings.Cut(name, "/")
		if !ok || owner == "" || repo == "" || strings.Contains(repo, "/") {
			return fmt.Errorf("repos: key must look like OWNER/NAME, got %q", name)
		}
		if r := c.Repos[name].Required; r != nil && *r < 1 {
			return fmt.Errorf("repos.%s: required must be at least 1, got %d", name, *r)
		}
	}
	return nil
}

// ValidateTeam checks that team looks like "org/slug".
func ValidateTeam(team string) error {
	org, slug, ok := strings.Cut(team, "/")
	if !ok || org == "" || slug == "" || strings.Contains(slug, "/") {
		return fmt.Errorf("team must look like ORG/TEAM, got %q", team)
	}
	return nil
}

// Required returns how many approvals team needs before its PRs drop off,
// or 0 if it follows GitHub's rule. team is "org/slug" in any case.
func (c Config) Required(team string) int {
	if t, ok := c.Teams[strings.ToLower(team)]; ok && t.Required != nil {
		return *t.Required
	}
	return 0
}

// Ignored reports whether team's review requests are left off the list.
func (c Config) Ignored(team string) bool {
	return c.Teams[strings.ToLower(team)].Ignore
}

// RepoRequired returns the approvals a repo overrides for teams that count
// approvals, or 0 if it doesn't. repo is "owner/name" in any case.
func (c Config) RepoRequired(repo string) int {
	if r, ok := c.Repos[strings.ToLower(repo)]; ok && r.Required != nil {
		return *r.Required
	}
	return 0
}

// ListedTeams returns the teams named under teams: that aren't ignored,
// sorted. They're tracked whether or not you're on them.
func (c Config) ListedTeams() []string {
	var teams []string
	for _, name := range slices.Sorted(maps.Keys(c.Teams)) {
		if !c.Teams[name].Ignore {
			teams = append(teams, name)
		}
	}
	return teams
}
