package cmd

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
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

// With the empty value a rollback writes in the real user settings, ordinary
// terminals read the global login and the re-login leaves them there, so the
// active account's remedy adds the switch that moves them to the managed login
// the one re-login renews. With no entry, as right after an upgrade, the
// re-login of the active account points them itself and the remedy adds
// nothing. The command a report carries stays that re-login, and an inactive
// account, or the active one under the reference, gets no extra step
// (docs/CLI.md § Recovery guidance).
func TestClaudeReloginGuideMovesOrdinaryTerminalsWithoutTheReference(t *testing.T) {
	app := expiredActiveMain(t)
	seedClaude(t, app, sideToken, "side-uuid")
	mustExit(t, constants.ExitOK, runCaptureQuiet(t, app, "side"), "capture side")
	goos, lookPath := app.Env.GOOS, app.Env.LookPath
	app.Env.GOOS, app.Env.LookPath = "darwin", managedClaudeFixtureLookPath
	if !app.claudeManagedReloginAvailable() || app.ordinaryClaudeReadsManagedLogin() {
		t.Fatal("the fixture should start with the managed route and no reference")
	}
	move := claudeManagedUseCommand("")
	check := func(t *testing.T, account string, active, wantMove bool) {
		t.Helper()
		route := app.loginRoute(constants.ToolClaude, active)
		messages := []message{accountLoginRemedy(constants.ToolClaude, account, route), globalLoginRemedy(constants.ToolClaude, account, route)}
		// English first: UseJapanese lasts until the subtest that called it ends.
		checkTexts := func(t *testing.T, lang string) {
			t.Helper()
			for _, m := range messages {
				text := l10n.Render(m)
				if !strings.Contains(text, claudeReloginCommand(account)) || strings.Contains(text, move) != wantMove ||
					wantMove && !strings.Contains(text, claudeManagedUseCommand(account)) ||
					lang == "ja" && !strings.Contains(text, "再ログイン: ") {
					t.Errorf("%s %s active=%v: %q", lang, account, active, text)
				}
			}
		}
		checkTexts(t, "en")
		t.Run("ja", func(t *testing.T) {
			l10ntest.UseJapanese(t)
			checkTexts(t, "ja")
		})
		if got := accountReloginCommand(constants.ToolClaude, account, route); !slices.Equal(got, claudeReloginArgv(account)) {
			t.Errorf("%s: relogin_command %q", account, got)
		}
	}
	t.Run("no reference", func(t *testing.T) {
		check(t, "main", true, false)
		check(t, "side", false, false)
	})
	t.Run("empty value", func(t *testing.T) {
		writeFile(t, app.claudeUserSettingsPath(), `{"env":{"`+claudeadapter.EnvSecureStorageDir+`":""}}`)
		t.Cleanup(func() { _ = os.Remove(app.claudeUserSettingsPath()) })
		check(t, "main", true, true)
		check(t, "side", false, false)
	})
	app.Env.GOOS, app.Env.LookPath = goos, lookPath
	seedManagedLoginsOf(t, app, "main", "side")
	mustExit(t, constants.ExitOK, runSwitchQuiet(t, app, "main"), "switch main")
	t.Run("reference", func(t *testing.T) {
		if !app.ordinaryClaudeReadsManagedLogin() {
			t.Fatal("the switch should leave a reference")
		}
		check(t, "main", true, false)
	})
}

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
			// The text and the JSON relogin_command name the same global login.
			for _, row := range []struct {
				active bool
				want   string
				argv   []string
			}{
				{true, "run: kae relogin claude (captures", []string{"kae", "relogin", "claude"}},
				{false, "run: kae add --restore claude main", []string{"kae", "add", "--restore", "claude", "main"}},
			} {
				route := app.loginRoute(constants.ToolClaude, row.active)
				for _, m := range []message{accountLoginRemedy(constants.ToolClaude, "main", route), globalLoginRemedy(constants.ToolClaude, "main", route)} {
					if got := m.Error(); !strings.Contains(got, row.want) || strings.Contains(got, "kae relogin claude main") {
						t.Errorf("active=%v: %q", row.active, got)
					}
				}
				if got := accountReloginCommand(constants.ToolClaude, "main", route); !slices.Equal(got, row.argv) {
					t.Errorf("active=%v: relogin_command %q, want %q", row.active, got, row.argv)
				}
			}
		})
	}
}

// kae ls account --json names the same global login per row where the
// managed re-login cannot run, so a reader that runs relogin_command does not
// hit the exit a named form would (docs/CLI.md § kae ls Semantics).
func TestLsReloginCommandOnLinux(t *testing.T) {
	app := expiredActiveMain(t)
	seedClaude(t, app, sideToken, "side-uuid")
	mustExit(t, constants.ExitOK, runCaptureQuiet(t, app, "side"), "capture side")
	app.Env.GOOS = "linux"
	code, out := captureStdout(t, func() int { return runLsAccount(t.Context(), app, commonOpts{Format: formatJSON}) })
	mustExit(t, constants.ExitOK, code, out)
	var report struct {
		Accounts []struct {
			Account        string   `json:"account"`
			Active         bool     `json:"active"`
			ReloginCommand []string `json:"relogin_command"`
		} `json:"accounts"`
	}
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatal(err)
	}
	active := 0
	for _, row := range report.Accounts {
		want := []string{"kae", "add", "--restore", "claude", row.Account}
		if row.Active {
			active++
			want = []string{"kae", "relogin", "claude"}
		}
		if !slices.Equal(row.ReloginCommand, want) {
			t.Errorf("%s (active %v): relogin_command %q, want %q", row.Account, row.Active, row.ReloginCommand, want)
		}
	}
	if len(report.Accounts) != 2 || active != 1 {
		t.Fatalf("want one active and one other row: %s", out)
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

// An account row's relogin_command is the re-login its messages name
// (accountLoginRemedy), and only Claude rows carry one.
func TestAccountReloginCommandFollowsTheRoute(t *testing.T) {
	for _, tc := range []struct {
		tool  string
		route loginRoute
		want  []string
	}{
		{constants.ToolClaude, loginRoute{managedClaude: true}, []string{"kae", "relogin", "claude", "main"}},
		{constants.ToolClaude, loginRoute{active: true, managedClaude: true}, []string{"kae", "relogin", "claude", "main"}},
		{constants.ToolCodex, loginRoute{active: true, managedClaude: true}, nil},
	} {
		if got := accountReloginCommand(tc.tool, "main", tc.route); !slices.Equal(got, tc.want) {
			t.Errorf("%s %+v: %q, want %q", tc.tool, tc.route, got, tc.want)
		}
	}
}
