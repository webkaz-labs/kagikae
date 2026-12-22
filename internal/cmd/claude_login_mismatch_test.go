package cmd

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/state"
	"github.com/webkaz-labs/kagikae/internal/testutil/l10ntest"
)

// loginMismatchFixture registers claude/main (kae's current account) and
// claude/side, and returns the oauthAccount objects a /login as each writes
// and one of an account kae has not registered.
func loginMismatchFixture(t *testing.T) (app *App, main, side, other string) {
	t.Helper()
	app = testApp(t, nil)
	main = claudeOAuthAccount("main-user", "you@example.com")
	side = claudeOAuthAccount("side-user", "you@example.com")
	other = claudeOAuthAccount("alt-user", "you@example.com")
	for name, identity := range map[string]string{"main": main, "side": side} {
		if err := account.Save(app.Paths.AccountDir(constants.ToolClaude, name), account.Account{
			Tool: constants.ToolClaude, Name: name, CapturedAt: app.Now(),
			ClaudeIdentityDigest: claudeadapter.OAuthIdentityDigest([]byte(identity)),
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := app.mutateState(func(s *state.State) { s.Active[constants.ToolClaude] = "main" }); err != nil {
		t.Fatal(err)
	}
	return app, main, side, other
}

func signInRealHome(t *testing.T, app *App, identity string) {
	t.Helper()
	writeFile(t, filepath.Join(app.Env.Home, claudeRunConfigName), `{"oauthAccount":`+identity+`}`)
}

// A /login as another account is reported against kae's current account with
// the one re-login, naming only registered accounts and never an email.
func TestClaudeCurrentLoginMismatch(t *testing.T) {
	for _, tc := range []struct {
		name       string
		login      func(main, side, other string) string
		synced     bool
		legacy     bool
		found      bool
		signedInAs string
	}{
		{name: "current account", login: func(main, _, _ string) string { return main }},
		{name: "registered other account", login: func(_, side, _ string) string { return side }, found: true, signedInAs: "side"},
		{name: "unregistered account", login: func(_, _, other string) string { return other }, found: true},
		{name: "no login recorded"},
		{name: "global isolated selection", login: func(_, side, _ string) string { return side }, synced: true},
		// A capture that recorded no organization cannot tell the
		// organizations of its account apart.
		{name: "capture without organization", login: func(main, _, _ string) string { return main }, legacy: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, main, side, other := loginMismatchFixture(t)
			if tc.legacy {
				if err := account.Save(app.Paths.AccountDir(constants.ToolClaude, "main"), account.Account{
					Tool: constants.ToolClaude, Name: "main", CapturedAt: app.Now(),
					ClaudeIdentityDigest: claudeadapter.OAuthIdentityDigest([]byte(`{"accountUuid":"main-user","emailAddress":"you@example.com"}`)),
				}); err != nil {
					t.Fatal(err)
				}
			}
			if tc.login != nil {
				signInRealHome(t, app, tc.login(main, side, other))
			}
			if tc.synced {
				if _, err := app.mutateState(func(s *state.State) { s.Synced = map[string]string{constants.ToolClaude: "main"} }); err != nil {
					t.Fatal(err)
				}
			}
			st, err := state.Load(app.Paths.StateFile())
			if err != nil {
				t.Fatal(err)
			}
			got, found := claudeCurrentLoginMismatch(app.Paths, app.Env.Home, st)
			if found != tc.found || got.SignedInAs != tc.signedInAs {
				t.Fatalf("mismatch = %+v, %v; want found %v as %q", got, found, tc.found, tc.signedInAs)
			}
			if !found {
				if app.claudeLoginMismatchReport() != nil {
					t.Fatal("the report carries a mismatch the comparison did not find")
				}
				return
			}
			if got.Account != "main" || !slices.Equal(got.ReloginCommand, []string{"kae", "relogin", "claude", "main"}) {
				t.Fatalf("mismatch = %+v", got)
			}
			check := got.check()
			if check.Code != constants.CheckCurrentLoginOtherAccount || check.Status != constants.StatusWarn ||
				!slices.Equal(check.ReloginCommand, got.ReloginCommand) {
				t.Fatalf("check = %+v", check)
			}
			texts := []string{l10n.Render(got.message()), got.statusline()}
			l10ntest.UseJapanese(t)
			texts = append(texts, l10n.Render(got.message()), got.statusline())
			for _, text := range texts {
				if !strings.Contains(text, "kae relogin claude main") || strings.Contains(text, "@") ||
					strings.Contains(text, "-user") || (tc.signedInAs != "") != strings.Contains(text, "side") {
					t.Fatalf("text %q", text)
				}
			}
		})
	}
}

// Doctor reports the finding as a warning, and the JSON listings and status
// carry it, all valid against the schema; none changes the exit code.
func TestClaudeLoginMismatchInReports(t *testing.T) {
	app, _, side, _ := loginMismatchFixture(t)
	signInRealHome(t, app, side)
	var found bool
	for _, check := range buildDoctor(context.Background(), app, constants.ToolClaude, doctorOptIns{}).Checks {
		found = found || check.Code == constants.CheckCurrentLoginOtherAccount
	}
	if !found {
		t.Fatal("doctor does not report the other account's login")
	}
	code, out := captureStdout(t, func() int { return runStatus(context.Background(), app, commonOpts{Format: formatJSON}) })
	mustExit(t, constants.ExitOK, code, out)
	validateReport(t, out, "status_report")
	if !strings.Contains(out, `"signed_in_as": "side"`) || strings.Contains(out, "@") {
		t.Fatalf("status report: %s", out)
	}
	code, stderr := captureStderr(t, func() int { return runStatus(context.Background(), app, commonOpts{Format: formatText}) })
	mustExit(t, constants.ExitOK, code, stderr)
	if !strings.Contains(stderr, "kae relogin claude main") {
		t.Fatalf("status text does not warn: %s", stderr)
	}
}

// The record in ~/.claude.json can keep naming the current account after a /login as
// another one wrote its managed login. Doctor then finds it in the credential itself,
// and one it cannot attribute is no finding.
func TestDoctorReportsACurrentLoginHeldByAnotherAccount(t *testing.T) {
	for _, tc := range []struct {
		name, user string
		disabled   bool // Claude is disabled in the configuration
		found      bool
	}{
		{name: "its own", user: "main-uuid"},
		{name: "another account's", user: "side-uuid", found: true},
		{name: "without account ids"},
		{name: "another account's with Claude disabled", user: "side-uuid", disabled: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, ctx := claudeReferenceApp(t, true), context.Background()
			code, out := captureStdout(t, func() int { return runSwitch(ctx, app, commonOpts{Format: formatText}, constants.ToolClaude, "main") })
			mustExit(t, constants.ExitOK, code, out)
			writeFile(t, filepath.Join(claudeSettingsRef(t, app).Value, ".credentials.json"), attributedClaudeCredential(refreshedToken, tc.user, app.Now().Add(time.Hour)))
			if tc.disabled {
				disabled := false
				tool := app.Config.Tools[constants.ToolClaude]
				tool.Enabled = &disabled
				app.Config.Tools[constants.ToolClaude] = tool
			}
			var checks []string
			for _, check := range buildDoctor(ctx, app, constants.ToolClaude, doctorOptIns{}).Checks {
				if check.Code == constants.CheckCurrentLoginOtherAccount {
					checks = append(checks, strings.Join(check.ReloginCommand, " "))
				}
			}
			want := []string(nil)
			if tc.found {
				want = []string{claudeReloginCommand("main")}
			}
			if !slices.Equal(checks, want) {
				t.Fatalf("findings = %q, want %q", checks, want)
			}
		})
	}
}

// On macOS while the real user settings hold the empty value a restore
// writes, ordinary terminals read the global login the /login wrote and the
// re-login leaves them there, so the notice and the statusline add kae use
// claude after the one re-login, which stays the command a report carries. No
// entry (the re-login then points them itself), a value kae did not write,
// and another platform add nothing (docs/CLI.md § Claude login of another
// account).
func TestClaudeLoginMismatchAddsTheSwitchWithoutTheReference(t *testing.T) {
	for _, tc := range []struct {
		name     string
		goos     string
		settings string
		move     bool
	}{
		{name: "no settings", goos: "darwin"},
		{name: "empty value", goos: "darwin", settings: `{"env":{"` + claudeadapter.EnvSecureStorageDir + `":""}}`, move: true},
		{name: "own value", goos: "darwin", settings: `{"env":{"` + claudeadapter.EnvSecureStorageDir + `":"/elsewhere"}}`},
		{name: "linux", goos: "linux"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, _, side, _ := loginMismatchFixture(t)
			isolateProcessEnv(t, app)
			t.Setenv(constants.EnvKaeClaudeDriver, "")
			signInRealHome(t, app, side)
			if tc.settings != "" {
				writeFile(t, app.claudeUserSettingsPath(), tc.settings)
			}
			app.Env.GOOS, app.Env.LookPath = tc.goos, managedClaudeFixtureLookPath
			env := app.Env
			env.Getenv = func(string) string { return "" }
			_, warning, err := claudeStatuslineParts(context.Background(), app.Paths, env, []byte(`{"session_id":"s1"}`), time.Now(), sameProc(app))
			if err != nil || !strings.Contains(warning, "run kae relogin claude main") ||
				strings.Contains(warning, "then kae use claude main") != tc.move {
				t.Fatalf("statusline warning %q, err %v", warning, err)
			}
			report := app.claudeLoginMismatchReport()
			if report == nil || !slices.Equal(report.ReloginCommand, claudeReloginArgv("main")) {
				t.Fatalf("report %+v", report)
			}
			want := func(t *testing.T, text string) {
				t.Helper()
				if !strings.Contains(text, claudeReloginCommand("main")) || strings.Contains(text, claudeManagedUseCommand("main")) != tc.move {
					t.Errorf("text %q", text)
				}
			}
			want(t, l10n.Render(report.message()))
			want(t, report.statusline())
			t.Run("ja", func(t *testing.T) {
				l10ntest.UseJapanese(t)
				for _, text := range []string{l10n.Render(report.message()), report.statusline()} {
					want(t, text)
					if !strings.Contains(text, "再ログイン: ") {
						t.Errorf("not localized: %q", text)
					}
				}
			})
		})
	}
}

// The ordinary terminal's statusline names kae's current account and shows
// the finding after its summary.
func TestClaudeStatuslineReportsAnotherAccountsLogin(t *testing.T) {
	app, _, side, _ := loginMismatchFixture(t)
	isolateProcessEnv(t, app)
	t.Setenv(constants.EnvKaeClaudeDriver, "")
	signInRealHome(t, app, side)
	env := app.Env
	env.Getenv = func(string) string { return "" }
	summary, warning, err := claudeStatuslineParts(context.Background(), app.Paths, env, []byte(`{"session_id":"s1"}`), time.Now(), sameProc(app))
	if err != nil || !strings.Contains(warning, "signed in as side, not main") {
		t.Fatalf("warning %q, err %v", warning, err)
	}
	// The statusline always names kae's current account first, so a /login
	// is made as that account.
	if !strings.HasPrefix(summary, "kae:main") {
		t.Fatalf("summary %q does not name the current account", summary)
	}
	// With Claude disabled the finding is not reported, as in kae ls.
	writeFile(t, app.Paths.ConfigFile(), "version = 1\n[tools.claude]\nenabled = false\n")
	if _, warning, _ := claudeStatuslineParts(context.Background(), app.Paths, env, []byte(`{"session_id":"s1"}`), time.Now(), sameProc(app)); warning != "" {
		t.Fatalf("a disabled Claude still warned: %q", warning)
	}
}
