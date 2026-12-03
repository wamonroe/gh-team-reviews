package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func write(t *testing.T, contents string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yml")
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func load(t *testing.T, contents string) Config {
	t.Helper()
	cfg, err := Load(write(t, contents))
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestLoadMissingOrEmptyFile(t *testing.T) {
	missing, err := Load(filepath.Join(t.TempDir(), "nope.yml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, cfg := range []Config{missing, load(t, "")} {
		if len(cfg.Teams) != 0 || len(cfg.Repos) != 0 || cfg.ListedTeams() != nil {
			t.Errorf("Load() = %+v, want empty", cfg)
		}
	}
}

func TestLoadReadsTeams(t *testing.T) {
	cfg := load(t, `teams:
  Acme/Payments:
    required: 3
  acme/everyone:
    ignore: true
  other/web: {}
`)
	tests := []struct {
		team     string
		required int
		ignored  bool
	}{
		{"acme/payments", 3, false},
		{"ACME/PAYMENTS", 3, false}, // matched case-insensitively
		{"acme/everyone", 0, true},
		{"other/web", 0, false}, // listed, but follows GitHub's rule
		{"acme/unlisted", 0, false},
	}
	for _, tt := range tests {
		if got := cfg.Required(tt.team); got != tt.required {
			t.Errorf("Required(%q) = %d, want %d", tt.team, got, tt.required)
		}
		if got := cfg.Ignored(tt.team); got != tt.ignored {
			t.Errorf("Ignored(%q) = %v, want %v", tt.team, got, tt.ignored)
		}
	}
	if got, want := cfg.ListedTeams(), []string{"acme/payments", "other/web"}; !slices.Equal(got, want) {
		t.Errorf("ListedTeams() = %v, want %v", got, want)
	}
}

func TestLoadReadsRepoOverrides(t *testing.T) {
	cfg := load(t, "repos:\n  Acme/Giving:\n    required: 1\n  acme/other: {}\n")
	tests := map[string]int{"acme/giving": 1, "ACME/GIVING": 1, "acme/other": 0, "acme/unlisted": 0}
	for repo, want := range tests {
		if got := cfg.RepoRequired(repo); got != want {
			t.Errorf("RepoRequired(%q) = %d, want %d", repo, got, want)
		}
	}
}

func TestLoadMovesLegacyTeamIntoTeams(t *testing.T) {
	tests := map[string]int{
		"team: Acme/Payments\nrequired: 3\n": 3,
		"team: acme/payments\n":              DefaultRequired,
	}
	for contents, want := range tests {
		cfg := load(t, contents)
		if got := cfg.Required("acme/payments"); got != want {
			t.Errorf("%q: Required() = %d, want %d", contents, got, want)
		}
		if cfg.LegacyTeam != "" || cfg.LegacyRequired != nil {
			t.Errorf("%q: legacy fields not cleared: %+v", contents, cfg)
		}
		if got := cfg.ListedTeams(); !slices.Equal(got, []string{"acme/payments"}) {
			t.Errorf("%q: ListedTeams() = %v", contents, got)
		}
	}
}

func TestLoadRejects(t *testing.T) {
	tests := map[string]string{
		"teem: acme/payments\n":                                  "teem",
		"repos:\n  acme/api:\n    requird: 1\n":                  "requird",
		"repos:\n  acme/api:\n    team: acme/web\n":              "team", // 1.x-era per-repo team is gone
		"teams:\n  acme/a:\n    requird: 1\n":                    "requird",
		"required: 2\n":                                          "teams:",
		"team: payments\n":                                       "ORG/TEAM",
		"team: acme/payments\nteams:\n  ACME/payments: {}\n":     "also listed",
		"teams:\n  acme/a: {}\n  ACME/a: {}\n":                   "more than once",
		"repos:\n  acme/api: {}\n  ACME/api: {}\n":               "more than once",
		"teams:\n  payments: {}\n":                               "ORG/TEAM",
		"teams:\n  acme/a:\n    required: 0\n":                   "at least 1",
		"teams:\n  acme/a:\n    required: 2\n    ignore: true\n": "both",
		"team: acme/a\nrequired: 0\n":                            "at least 1",
		"repos:\n  acme: {}\n":                                   "OWNER/NAME",
		"repos:\n  acme/a/b: {}\n":                               "OWNER/NAME",
		"repos:\n  acme/api:\n    required: 0\n":                 "at least 1",
	}
	for contents, want := range tests {
		if _, err := Load(write(t, contents)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Load(%q) error = %v, want one mentioning %q", contents, err, want)
		}
	}
}

func TestValidateTeam(t *testing.T) {
	for _, team := range []string{"acme/payments", "Acme/Payments"} {
		if err := ValidateTeam(team); err != nil {
			t.Errorf("ValidateTeam(%q) = %v", team, err)
		}
	}
	for _, team := range []string{"payments", "acme/", "/payments", "acme/pay/ments", ""} {
		if err := ValidateTeam(team); err == nil {
			t.Errorf("ValidateTeam(%q) = nil, want error", team)
		}
	}
}

func TestDefaultPathHonorsXDG(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "/tmp/xdg")
	if got := DefaultPath(); got != "/tmp/xdg/gh-team-reviews/config.yml" {
		t.Errorf("DefaultPath() = %q", got)
	}
}
