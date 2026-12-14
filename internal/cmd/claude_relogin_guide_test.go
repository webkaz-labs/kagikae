package cmd

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/state"
	"github.com/webkaz-labs/kagikae/internal/testutil/l10ntest"
)

// Every Claude re-login message names the one named relogin, whether or not
// the account is active, and none of the routes that leave ordinary terminals
// on another login (docs/CLI.md § Recovery guidance).
func TestClaudeReloginGuidanceNamesTheOneCommand(t *testing.T) {
	for _, tc := range []struct {
		name    string
		account string
		message func() error
	}{
		{"stale snapshot, inactive account", "side", func() error { return accountLoginRemedy(constants.ToolClaude, "side", managedRoute(false)) }},
		{"stale snapshot, active account", "main", func() error { return accountLoginRemedy(constants.ToolClaude, "main", managedRoute(true)) }},
		{"global remedy, inactive account", "side", func() error { return globalLoginRemedy(constants.ToolClaude, "side", managedRoute(false)) }},
		{"global remedy, active account", "main", func() error { return globalLoginRemedy(constants.ToolClaude, "main", managedRoute(true)) }},
		{"no managed login on switch", "side", func() error { return claudeManagedLoginRequired("side") }},
		{"no managed login on launch", "side", func() error { return sharedLoginRequired(constants.ToolClaude, "side") }},
		{"enrollment command", "side", func() error { return msgf("run: %s", claudeReloginCommand("side")) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			check := func(lang, text string) {
				t.Helper()
				if !strings.Contains(text, "kae relogin claude "+tc.account) {
					t.Fatalf("%s: does not name kae relogin claude %s: %q", lang, tc.account, text)
				}
				for _, old := range []string{"--scope global", "--scope shared-config", "add --restore", "claude auth login", "@"} {
					if strings.Contains(text, old) {
						t.Fatalf("%s: names %q: %q", lang, old, text)
					}
				}
			}
			check("en", l10n.Render(tc.message()))
			l10ntest.UseJapanese(t)
			check("ja", l10n.Render(tc.message()))
		})
	}
}

func managedRoute(active bool) loginRoute { return loginRoute{active: active, managedClaude: true} }

// Where the managed relogin cannot run (Linux, or a Claude authentication
// override), the named form keeps inferring the global login of the active
// account, and the remedies name the global login, not a relogin that would
// exit 5 (docs/CLI.md § Named Claude relogin).
func TestClaudeReloginWithoutTheManagedRoute(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  func(*App)
	}{
		{"linux", func(app *App) { app.Env.GOOS = "linux" }},
		{"authentication override", func(app *App) {
			getenv := app.Env.Getenv
			app.Env.Getenv = func(key string) string {
				if key == "ANTHROPIC_API_KEY" {
					return "fixture-override"
				}
				return getenv(key)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			app.Env.GOOS, app.Env.LookPath = "darwin", managedClaudeFixtureLookPath
			t.Chdir(t.TempDir())
			saveReloginPreviewFixture(t, app, constants.ToolClaude, &state.State{SchemaVersion: constants.SchemaVersion})
			if !app.claudeManagedReloginAvailable() {
				t.Fatal("the fixture should start with the managed route available")
			}
			tc.env(app)
			if app.claudeManagedReloginAvailable() {
				t.Fatal("the managed route stayed available")
			}
			if scope, err := app.namedClaudeReloginScope(t.Context(), "main", ""); scope != "" || err != nil {
				t.Fatalf("scope = %q, %v; want the earlier inference", scope, err)
			}
			for _, row := range []struct {
				active bool
				want   string
			}{
				{true, "run: kae relogin claude (captures"},
				{false, "run: kae add --restore claude main"},
			} {
				route := app.loginRoute(row.active)
				for _, m := range []message{accountLoginRemedy(constants.ToolClaude, "main", route), globalLoginRemedy(constants.ToolClaude, "main", route)} {
					if got := m.Error(); !strings.Contains(got, row.want) || strings.Contains(got, "kae relogin claude main") {
						t.Errorf("active=%v: %q", row.active, got)
					}
				}
			}
		})
	}
}

// A refusal that a Claude re-login clears carries the command as an argument
// vector, so readers such as the desktop app run it instead of composing one.
func TestClaudeReloginCommandInErrorReports(t *testing.T) {
	for _, err := range []error{claudeManagedLoginRequired("side"), sharedLoginRequired(constants.ToolClaude, "side")} {
		code, out := captureStdout(t, func() int { return finish(commonOpts{Format: formatJSON}, err) })
		var report struct {
			ReloginCommand []string `json:"relogin_command"`
		}
		if code == constants.ExitOK || json.Unmarshal([]byte(out), &report) != nil ||
			!slices.Equal(report.ReloginCommand, []string{"kae", "relogin", "claude", "side"}) {
			t.Fatalf("exit %d, report %s", code, out)
		}
	}
	code, out := captureStdout(t, func() int {
		return finish(commonOpts{Format: formatJSON}, sharedLoginRequired(constants.ToolCodex, "side"))
	})
	if code == constants.ExitOK || strings.Contains(out, "relogin_command") {
		t.Fatalf("a Codex refusal names a Claude relogin: %s", out)
	}
}

func TestAccountReloginCommandIsClaudeOnly(t *testing.T) {
	if got := accountReloginCommand(constants.ToolClaude, "main"); !slices.Equal(got, []string{"kae", "relogin", "claude", "main"}) {
		t.Fatalf("claude row command = %q", got)
	}
	if got := accountReloginCommand(constants.ToolCodex, "main"); got != nil {
		t.Fatalf("codex row command = %q", got)
	}
}
