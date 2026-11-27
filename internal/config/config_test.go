package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/companion"
)

// TestKnobNameValidationMatchesCompanion guards the deliberate duplication of
// the knob-name pattern between config (which avoids importing companion) and
// companion.ValidKnobName: the two must agree, or a config accepted by one layer
// is rejected by the other. A red test here is cheaper than silent drift.
func TestKnobNameValidationMatchesCompanion(t *testing.T) {
	for _, s := range []string{"email", "GH_TOKEN", "_x", "ok_123", "1bad", "has space", "a-b", "a/b", ""} {
		if validKnobName(s) != companion.ValidKnobName(s) {
			t.Errorf("knob-name validators disagree on %q: config=%v companion=%v",
				s, validKnobName(s), companion.ValidKnobName(s))
		}
	}
}

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadMissingFileYieldsDefaults(t *testing.T) {
	cfg, warnings, err := Load(filepath.Join(t.TempDir(), "missing.toml"))
	if err != nil || len(warnings) != 0 {
		t.Fatalf("unexpected: %v %v", warnings, err)
	}
	if cfg.Security.SecretBackend != "auto" || cfg.Security.BackupKeep != DefaultBackupKeep || cfg.Security.PreservationMaxBytes != DefaultPreservationMaxBytes {
		t.Fatalf("unexpected defaults: %+v", cfg.Security)
	}
	if !cfg.ToolEnabled("claude") {
		t.Fatal("defaults should enable tools")
	}
}

func TestLoadFullConfig(t *testing.T) {
	path := writeConfig(t, `
version = 1
default_profile = "side"

[security]
secret_backend = "file"
backup_keep = 5

[tools.claude]
enabled = false

[profiles.main]
label = "Main"
[profiles.main.accounts]
claude = "main"
codex = "main"

[profiles.side]
[profiles.side.accounts]
claude = "side"

[browser.profiles.work]
directory = "Profile 2"

[browser.profiles.personal]
directory = "Default"

[browser.accounts.claude]
main = "work"

[browser.accounts.codex]
side = "personal"
`)
	cfg, warnings, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", warnings)
	}
	if cfg.ToolEnabled("claude") {
		t.Fatal("claude should be disabled")
	}
	if cfg.ToolEnabled("codex") == false {
		t.Fatal("codex should default to enabled")
	}
	if cfg.Profiles["main"].Accounts["codex"] != "main" {
		t.Fatalf("profile mapping lost: %+v", cfg.Profiles)
	}
	if got := cfg.ProfileNames(); len(got) != 2 || got[0] != "main" || got[1] != "side" {
		t.Fatalf("unexpected profile names: %v", got)
	}
	if cfg.Browser.Accounts["claude"]["main"] != "work" || cfg.Browser.Profiles["work"].Directory != "Profile 2" ||
		cfg.Browser.Accounts["codex"]["side"] != "personal" || cfg.Browser.Profiles["personal"].Directory != "Default" {
		t.Fatalf("Chrome profile mappings lost: %+v", cfg.Browser)
	}
}

func TestLoadUnknownKeyWarns(t *testing.T) {
	path := writeConfig(t, "version = 1\nbogus_key = true\n")
	_, warnings, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0].Error(), "bogus_key") {
		t.Fatalf("expected unknown-key warning, got %v", warnings)
	}
}

func TestLoadErrors(t *testing.T) {
	cases := map[string]string{
		"newer version":                            "version = 2\n",
		"bad backup_keep":                          "[security]\nbackup_keep = 0\n",
		"unknown tool":                             "[tools.vscode]\nenabled = true\n",
		"bad profile name":                         "[profiles.\"a b\"]\nlabel = \"x\"\n",
		"unknown tool map":                         "[profiles.p.accounts]\nvscode = \"x\"\n",
		"bad account name":                         "[profiles.p.accounts]\nclaude = \"a b\"\n",
		"bad default":                              "default_profile = \"nope\"\n",
		"invalid toml":                             "version = [\n",
		"driver wrong value":                       "[tools.claude]\ndriver = \"keychain\"\n",
		"browser absolute path":                    "[browser.profiles.work]\ndirectory = \"/private/chrome-canary\"\n",
		"browser parent selector":                  "[browser.profiles.work]\ndirectory = \"../Profile 2\"\n",
		"browser noncanonical number":              "[browser.profiles.work]\ndirectory = \"Profile 02\"\n",
		"browser unknown key":                      "[browser.profiles.work]\ndirectory = \"Default\"\nlabel = \"Work\"\n",
		"browser misspelled table":                 "[browser.account.codex]\nmain = \"work\"\n",
		"browser empty unknown table":              "[browser.account.codex]\n",
		"browser duplicate directory spelling":     "[browser.profiles.work]\ndirectory = \"Default\"\nDirectory = \"Profile 2\"\n",
		"browser duplicate profile table spelling": "[browser.profiles.work]\ndirectory = \"Default\"\n[browser.Profiles.work]\ndirectory = \"Profile 2\"\n",
		"browser duplicate account table spelling": "[browser.accounts.codex]\nmain = \"work\"\n[browser.Accounts.codex]\nmain = \"personal\"\n[browser.profiles.work]\ndirectory = \"Default\"\n[browser.profiles.personal]\ndirectory = \"Profile 2\"\n",
		"browser duplicate root table spelling":    "[browser.profiles.work]\ndirectory = \"Default\"\n[Browser.profiles.work]\ndirectory = \"Profile 2\"\n",
		"browser unsupported tool":                 "[browser.accounts.agy]\nmain = \"work\"\n",
		"browser invalid alias":                    "[browser.profiles.\"..\"]\ndirectory = \"Default\"\n",
		"browser invalid account name":             "[browser.accounts.codex]\n\"../main\" = \"work\"\n",
		"browser undefined alias":                  "[browser.accounts.codex]\nmain = \"work\"\n",
		"driver wrong tool":                        "[tools.codex]\ndriver = \"file\"\n",
	}
	for name, content := range cases {
		if _, _, err := Load(writeConfig(t, content)); err == nil {
			t.Fatalf("%s: expected error", name)
		}
	}
}

func TestMatchProfile(t *testing.T) {
	cfg := Default()
	cfg.Profiles["main"] = Profile{Accounts: map[string]string{"claude": "main", "codex": "main"}}
	cfg.Profiles["side"] = Profile{Accounts: map[string]string{"claude": "side"}}
	if got := cfg.MatchProfile(map[string]string{"claude": "main", "codex": "main"}); got != "main" {
		t.Fatalf("expected main, got %q", got)
	}
	if got := cfg.MatchProfile(map[string]string{"claude": "side", "codex": "main"}); got != "side" {
		t.Fatalf("expected side (subset match), got %q", got)
	}
	if got := cfg.MatchProfile(map[string]string{"claude": "other"}); got != "" {
		t.Fatalf("expected no match, got %q", got)
	}
}

func TestValidName(t *testing.T) {
	for _, ok := range []string{"main", "side-2", "a.b_c"} {
		if !ValidName(ok) {
			t.Fatalf("expected valid: %q", ok)
		}
	}
	for _, bad := range []string{"", "a b", "a/b", strings.Repeat("x", 65), "日本語"} {
		if ValidName(bad) {
			t.Fatalf("expected invalid: %q", bad)
		}
	}
}

func TestInitialContentParses(t *testing.T) {
	path := writeConfig(t, InitialContent(""))
	cfg, warnings, err := Load(path)
	if err != nil || len(warnings) != 0 {
		t.Fatalf("initial content invalid: %v %v", warnings, err)
	}
	if cfg.Security.SecretBackend != "auto" {
		t.Fatalf("unexpected: %+v", cfg.Security)
	}
}

func TestClaudeDriverConfigOption(t *testing.T) {
	path := writeConfig(t, "[tools.claude]\ndriver = \"file\"\n")
	cfg, _, err := Load(path)
	if err != nil {
		t.Fatalf("valid driver option: %v", err)
	}
	if cfg.Tools["claude"].Driver != "file" {
		t.Fatalf("driver option not loaded: %+v", cfg.Tools["claude"])
	}
}

func TestSharedDenylistExtraValidation(t *testing.T) {
	// Valid extra items are accepted.
	path := writeConfig(t, "[tools.claude]\nshared_denylist_extra = [\"custom-session.json\"]\n")
	cfg, _, err := Load(path)
	if err != nil {
		t.Fatalf("valid shared_denylist_extra: %v", err)
	}
	if got := cfg.SharedDenylistExtra("claude"); len(got) != 1 || got[0] != "custom-session.json" {
		t.Fatalf("unexpected SharedDenylistExtra: %v", got)
	}

	// Hard-coded auth artifacts must be rejected.
	for _, bad := range []string{".credentials.json", "auth.json"} {
		content := "[tools.claude]\nshared_denylist_extra = [\"" + bad + "\"]\n"
		if _, _, err := Load(writeConfig(t, content)); err == nil {
			t.Fatalf("expected error for hard-coded artifact %q", bad)
		}
	}

	// Invalid file names must be rejected.
	badContent := "[tools.claude]\nshared_denylist_extra = [\"a/b\"]\n"
	if _, _, err := Load(writeConfig(t, badContent)); err == nil {
		t.Fatal("expected error for non-bare file name")
	}
}

func TestCodexTerminalSettings(t *testing.T) {
	for _, mode := range []string{"auto", "always", "never"} {
		path := writeConfig(t, "[tools.codex]\nterminal_local = \""+mode+"\"\nterminal_local_env = [\"APP_TAB_ID\", \"TASK_CONTEXT\"]\n")
		cfg, warnings, err := Load(path)
		if err != nil || len(warnings) > 0 {
			t.Fatalf("load Codex terminal settings: %v, %v", err, warnings)
		}
		settings := cfg.Tools["codex"]
		if settings.TerminalLocal != mode || !slices.Equal(settings.TerminalLocalEnv, []string{"APP_TAB_ID", "TASK_CONTEXT"}) {
			t.Fatalf("unexpected terminal settings: %+v", settings)
		}
	}
	for _, input := range []string{
		"[tools.claude]\nterminal_local = \"always\"\n",
		"[tools.codex]\nterminal_local = \"invalid\"\n",
		"[tools.codex]\nterminal_local_env = [\"PATH\"]\n",
		"[tools.codex]\nterminal_local_env = [\"OPENAI_API_KEY\"]\n",
		"[tools.codex]\nterminal_local_env = [\"TASK_CONTEXT=fixture-secret\"]\n",
	} {
		_, _, err := Load(writeConfig(t, input))
		if err == nil || strings.Contains(err.Error(), "fixture-secret") {
			t.Fatalf("invalid terminal settings: %v", err)
		}
	}
}

func TestCompanionValidation(t *testing.T) {
	// A well-formed companions table loads: a git data knob, a token marker
	// (empty value), and a config-dir path all coexist under one profile.
	good := "[profiles.main.companions]\n" +
		"git.email = \"you@example.com\"\n" +
		"gh.GH_TOKEN = \"\"\n" +
		"kubectl.KUBECONFIG = \"/home/me/.kube/config\"\n"
	cfg, _, err := Load(writeConfig(t, good))
	if err != nil {
		t.Fatalf("valid companions: %v", err)
	}
	if got := cfg.Profiles["main"].Companions["git"]["email"]; got != "you@example.com" {
		t.Fatalf("git.email = %q", got)
	}

	bad := map[string]string{
		"unknown companion": "[profiles.main.companions]\nnope.X = \"y\"\n",
		"bad knob name":     "[profiles.main.companions]\ngit.\"bad knob\" = \"y\"\n",
		"newline value":     "[profiles.main.companions]\ngit.name = \"a\\nb\"\n",
		"nul value":         "[profiles.main.companions]\ngit.name = \"a\\u0000b\"\n",
	}
	for name, content := range bad {
		if _, _, err := Load(writeConfig(t, content)); err == nil {
			t.Errorf("%s: expected validation error", name)
		}
	}
}

// TestRenamedConfigKeysFailAtLoad asserts the v0.8.0 hard break: the renamed
// per-tool keys error at load naming their replacement, and the removed
// overlay/home keys error too (docs/DATA-MODEL.md § Config Schema). Pre-1.0,
// no silent acceptance.
func TestRenamedConfigKeysFailAtLoad(t *testing.T) {
	cases := map[string]string{
		"shared_denylist_extra": "[tools.claude]\nbond_denylist_extra = [\"x\"]\n",
		"isolated_shared_items": "[tools.claude]\npin_shared_items = [\"x\"]\n",
	}
	for newKey, content := range cases {
		_, _, err := Load(writeConfig(t, content))
		if err == nil || !strings.Contains(err.Error(), newKey) {
			t.Fatalf("renamed key must fail at load naming %q, got %v", newKey, err)
		}
	}
	for _, removed := range []string{
		"[tools.claude]\noverlay_extra_shared = [\"x\"]\n",
		"[tools.claude]\noverlay_mode_enabled = false\n",
		"[tools.claude]\nhome_mode_enabled = false\n",
	} {
		if _, _, err := Load(writeConfig(t, removed)); err == nil {
			t.Fatalf("removed key must fail at load: %s", removed)
		}
	}
}

func TestPreservationBudgetConfig(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  int64
		valid bool
	}{
		{"1", 1, true}, {"2048", 2048, true}, {"0", 0, false}, {"-1", 0, false}, {"9223372036854775808", 0, false},
	} {
		t.Run(tc.value, func(t *testing.T) {
			cfg, warnings, err := Load(writeConfig(t, "[security]\npreservation_max_bytes = "+tc.value+"\n"))
			if (err == nil) != tc.valid {
				t.Fatalf("value %s: %v", tc.value, err)
			}
			if err == nil && (cfg.Security.PreservationMaxBytes != tc.want || len(warnings) != 0) {
				t.Fatalf("budget=%d warnings=%v", cfg.Security.PreservationMaxBytes, warnings)
			}
		})
	}
	cfg, warnings, err := Load(writeConfig(t, InitialContent("")))
	if err != nil || len(warnings) != 0 || cfg.Security.PreservationMaxBytes != DefaultPreservationMaxBytes {
		t.Fatalf("initial config: %#v %v %v", cfg, warnings, err)
	}
}
