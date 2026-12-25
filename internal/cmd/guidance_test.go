package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/state"
	"github.com/webkaz-labs/kagikae/internal/testutil/l10ntest"
	"github.com/webkaz-labs/kagikae/internal/testutil/runnertest"
)

// A lone name is always read as a profile, so `kae use main` and `kae use claude`
// end on an undefined-profile error. The error also names the one-tool form that
// does what was meant, worded for the command that failed (with the mode flags the
// user typed), and keeps exit 7.
func TestUndefinedProfileNamesTheOneToolForm(t *testing.T) {
	app := overlayTestApp(t)
	delete(app.Config.Profiles, "main") // `main` is an account name only
	seedClaude(t, app, mainToken, "main-uuid")
	for _, name := range []string{"main", "zeta"} {
		if code, out := captureStdout(t, func() int {
			return runCapture(context.Background(), app, commonOpts{Format: formatText}, constants.ToolClaude, name)
		}); code != constants.ExitOK {
			t.Fatalf("capture %s: %s", name, out)
		}
	}
	use, run, pin := oneToolForm{verb: hintUse}, oneToolForm{verb: hintRun}, oneToolForm{verb: hintPin}
	for _, tc := range []struct {
		name string
		form oneToolForm
		want string
	}{
		{"claude", use, `"claude" is a tool, not a profile; to target one tool's account, run: kae use claude <account>`},
		{"cl", use, `"cl" is a tool, not a profile; to target one tool's account, run: kae use claude <account>`},
		{"claude", run, `"claude" is a tool, not a profile; to target one tool's account, run: kae run claude <account>`},
		{"claude", pin, `"claude" is a tool, not a profile; to target one tool's account, run: kae profile set <profile> claude <account>, then: kae pin <profile>`},
		{"main", use, `"main" is an account name, not a profile; to target it on one tool, run: kae use claude main`},
		{"zeta", run, `"zeta" is an account name, not a profile; to target it on one tool, run: kae run claude zeta`},
		{"zeta", pin, `"zeta" is an account name, not a profile; to target it on one tool, run: kae profile set <profile> claude zeta, then: kae pin <profile>`},
		// The mode flags the user typed stay on the command the hint spells.
		{"main", oneToolForm{verb: hintUse, flags: "-i"}, `run: kae use -i claude main`},
		{"claude", oneToolForm{verb: hintRun, flags: "--env"}, `run: kae run --env claude <account>`},
		{"claude", oneToolForm{verb: hintPin, flags: "-i"}, `then: kae pin -i <profile>`},
		// Inside a bound directory a pin re-binds one tool; a new profile would
		// replace the whole binding.
		{"claude", oneToolForm{verb: hintPin, bound: true}, `run: kae pin claude <account>`},
		{"zeta", oneToolForm{verb: hintPin, bound: true}, `run: kae pin claude zeta`},
	} {
		t.Run(fmt.Sprintf("%+v %s", tc.form, tc.name), func(t *testing.T) {
			_, _, err := app.resolveTargets(tc.form, "all", tc.name)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want a message containing %q, got %v", tc.want, err)
			}
			if exitOf(err) != constants.ExitNotFound {
				t.Fatalf("the hint must keep exit %d, got %d", constants.ExitNotFound, exitOf(err))
			}
		})
	}
	// A name that is neither adds nothing, and `c` matches several tools, so it is
	// not one.
	for _, name := range []string{"zzzzz", "c"} {
		_, _, err := app.resolveTargets(use, "all", name)
		if err == nil || strings.Contains(err.Error(), "not a profile") {
			t.Fatalf("%q must not hint: %v", name, err)
		}
	}
}

// The profile-then-pin remedy is a message value, so the Japanese output carries
// no English "then:" joiner (docs/CLI.md § Localization, one language per line).
func TestPinHintRendersInJapanese(t *testing.T) {
	l10ntest.UseJapanese(t)
	app := overlayTestApp(t)
	_, _, err := app.resolveTargets(oneToolForm{verb: hintPin}, "all", "claude")
	if err == nil {
		t.Fatal("want an undefined-profile error")
	}
	got := l10n.Render(err)
	if !strings.Contains(got, "kae profile set <profile> claude <account>、続けて kae pin <profile>") || strings.Contains(got, "then") {
		t.Fatalf("not rendered in Japanese: %q", got)
	}
}

// Inside a bound directory `kae pin claude` and `kae pin main` (a tool name and an
// account name typed where a profile goes) point at `kae pin <tool> <account>`, not
// at a new profile whose pin would replace the whole binding, and change nothing.
func TestPinHintInABoundDirectoryRebindsOneTool(t *testing.T) {
	app := overlayTestApp(t)
	chdirTemp(t)
	if code := runPin(context.Background(), app, commonOpts{Format: formatText}, "main", modeShared, false); code != constants.ExitOK {
		t.Fatalf("bind: exit %d", code)
	}
	before := readFile(t, fragmentRelPath)
	delete(app.Config.Profiles, "main") // so `main` is only an account name
	seedClaude(t, app, mainToken, "main-uuid")
	if code, out := captureStdout(t, func() int {
		return runCapture(context.Background(), app, commonOpts{Format: formatText}, constants.ToolClaude, "main")
	}); code != constants.ExitOK {
		t.Fatalf("capture: %s", out)
	}
	for _, tc := range []struct{ name, want string }{
		{"claude", "kae pin claude <account>"},
		{"main", "kae pin claude main"},
	} {
		code, stderr := captureStderr(t, func() int {
			return runPin(context.Background(), app, commonOpts{Format: formatText}, tc.name, modeShared, false)
		})
		if code != constants.ExitNotFound || !strings.Contains(stderr, tc.want) || strings.Contains(stderr, "profile set") {
			t.Errorf("pin %s: exit %d, want %d naming %q without a new profile:\n%s", tc.name, code, constants.ExitNotFound, tc.want, stderr)
		}
		if after := readFile(t, fragmentRelPath); after != before {
			t.Errorf("pin %s changed the binding:\n%s", tc.name, after)
		}
	}
}

// `kae pin <tool> <account>` re-binds, so outside a bound directory it has
// nothing to re-bind: exit 7 like unpin, and the remedy builds a profile and pins
// it rather than re-running the same form.
func TestRebindOutsideABoundDirectoryNamesProfileThenPin(t *testing.T) {
	app := overlayTestApp(t)
	chdirTemp(t)
	code, stderr := captureStderr(t, func() int {
		return runRebind(context.Background(), app, commonOpts{Format: formatText}, constants.ToolClaude, "side", false)
	})
	if code != constants.ExitNotFound {
		t.Fatalf("exit %d, want %d: %s", code, constants.ExitNotFound, stderr)
	}
	for _, want := range []string{"kae profile set <profile> claude side", "then: kae pin <profile>"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, stderr)
		}
	}
}

// The account group has no add or list and the profile group no add, and users
// expect them: the usage error (exit 64) names the command that exists.
func TestNounGroupsNameTheRealCommand(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func() int
		want string
	}{
		{"account add", func() int { return cmdAccount(context.Background(), []string{"add"}, testNewApp) }, "kae add <tool> <account>"},
		{"account list", func() int { return cmdAccount(context.Background(), []string{"list"}, testNewApp) }, "kae accounts"},
		{"account ls", func() int { return cmdAccount(context.Background(), []string{"ls"}, testNewApp) }, "has no ls subcommand"},
		{"profile add", func() int { return cmdProfile(context.Background(), []string{"add"}, testNewApp) }, "kae profile set <name> <tool> <account>"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, stderr := captureStderr(t, tc.run)
			if code != constants.ExitUsage || !strings.Contains(stderr, tc.want) {
				t.Fatalf("exit %d, want %d naming %q:\n%s", code, constants.ExitUsage, tc.want, stderr)
			}
		})
	}
}

// The capture remedy never recommends capturing the live login outright: it asks
// to confirm the account and the store first, even when the login has no name yet.
func TestVerifiedCaptureRemedyAsksBeforeCapturing(t *testing.T) {
	for _, tc := range []struct{ name, account, want string }{
		{"unnamed", "", "first verify the live claude login is the account you mean to add"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := verifiedCaptureRemedy(constants.ToolClaude, tc.account).Error()
			if !strings.Contains(got, tc.want) || !strings.Contains(got, "only then") {
				t.Fatalf("remedy %q lacks %q", got, tc.want)
			}
		})
	}
}

// A name kae never registered gets the command that lists the registered ones and
// no capture command under that name, from every command that takes an account; an
// account kae has a record of keeps the re-capture steps.
func TestUnregisteredAccountNamesTheListInsteadOfACapture(t *testing.T) {
	app := testApp(t, nil)
	assumeClaudeManagedLogins(app)
	writeFile(t, app.ConfigPath, "version = 1\n")
	typed := func(argv ...string) string {
		t.Helper()
		code, stderr := captureStderr(t, func() int { return root(argv, func(string) *App { return app }) })
		if code != constants.ExitNotFound {
			t.Fatalf("kae %v = %d: %s", argv, code, stderr)
		}
		return stderr
	}
	for _, argv := range [][]string{
		{"use", "codex", "mian"},
		{"use", "-i", "codex", "mian"},
		{"run", "claude", "mian"},
		{"relogin", "claude", "mian", "--scope", "global"},
		{"relogin", "claude", "mian"},
		{"relogin", "claude", "mian", "--dry-run"},
		{"account", "rm", "codex", "mian"},
		{"account", "rename", "codex", "mian", "side"},
		{"profile", "set", "work", "codex", "mian"},
	} {
		got := typed(argv...)
		if !strings.Contains(got, "/mian is not registered") || !strings.Contains(got, "run: kae accounts") ||
			strings.Contains(got, "--no-login") || strings.Contains(got, "kae add codex mian") {
			t.Errorf("kae %v: %s", argv, got)
		}
	}
	if _, err := app.mutateState(func(st *state.State) { st.Active[constants.ToolCodex] = "main" }); err != nil {
		t.Fatal(err)
	}
	if got := typed("use", "codex", "main"); !strings.Contains(got, "kae add --no-login codex main") {
		t.Errorf("an account state.json names must keep the re-capture steps: %s", got)
	}
	// A name that differs in case is another name, also where the file system finds
	// the directory under it.
	captureClaudeAt(t, app, "side", sideToken, app.Now().Add(time.Hour))
	if err := os.MkdirAll(app.Paths.AccountDir(constants.ToolCodex, "side"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, argv := range [][]string{{"use", "codex", "SIDE"}, {"relogin", "claude", "SIDE"}} {
		if got := typed(argv...); !strings.Contains(got, "/SIDE is not registered") || strings.Contains(got, "--no-login") {
			t.Errorf("kae %v: %s", argv, got)
		}
	}
}

// Where a claude switch needs a managed login, every surface a user reads before
// switching names the re-login of the accounts that lack one, and of no other
// account; JSON listings keep their shape.
func TestAccountsWithoutAManagedLoginAreNamedBeforeTheSwitch(t *testing.T) {
	const need = "kae relogin claude side"
	ctx, text, asJSON := t.Context(), commonOpts{Format: formatText}, commonOpts{Format: formatJSON}
	newApp := func(managed bool) *App {
		app := testApp(t, nil)
		captureClaudeManaged(t, app, "main", mainToken, app.Now().AddDate(0, 0, 30))
		// The re-login refuses a capture without an identity, so none names it.
		seedClaudeOAuth(t, app, claudeOAuthPayload(sideToken, app.Now().AddDate(0, 0, 30)))
		if err := os.Remove(filepath.Join(app.Env.Home, ".claude.json")); err != nil {
			t.Fatal(err)
		}
		if code, out := captureStdout(t, func() int { return runCapture(ctx, app, text, constants.ToolClaude, "alt") }); code != constants.ExitOK {
			t.Fatalf("capture without an identity: %s", out)
		}
		captureClaudeAt(t, app, "side", sideToken, app.Now().AddDate(0, 0, 30))
		writeFile(t, app.ConfigPath, "version = 1\n")
		app.assumeManagedLogins = managed
		return app
	}
	surfaces := map[string]func(app *App, opts commonOpts) int{
		"add":    func(app *App, opts commonOpts) int { return runCapture(ctx, app, opts, constants.ToolClaude, "side") },
		"status": func(app *App, opts commonOpts) int { return runStatus(ctx, app, opts) },
		"ls":     func(app *App, opts commonOpts) int { return runLsAccount(ctx, app, opts) },
		"doctor": func(app *App, opts commonOpts) int { return runDoctor(ctx, app, opts, "") },
		"init":   func(app *App, opts commonOpts) int { return runInit(ctx, app, opts) },
	}
	for name, run := range surfaces {
		_, out := captureStdout(t, func() int { return run(newApp(true), text) })
		if !strings.Contains(out, need) || strings.Contains(out, "kae relogin claude main") || strings.Contains(out, "kae relogin claude alt") {
			t.Errorf("%s must name the re-login of claude/side alone:\n%s", name, out)
		}
		_, out = captureStdout(t, func() int { return run(newApp(false), text) })
		if strings.Contains(out, "a managed login") || strings.Contains(out, "sign in once more") {
			t.Errorf("%s names a managed login where kae enrolls none:\n%s", name, out)
		}
		_, out = captureStdout(t, func() int { return run(newApp(true), asJSON) })
		if found := strings.Contains(out, "managed_login_missing"); found != (name == "doctor") || name != "doctor" && strings.Contains(out, "a managed login") {
			t.Errorf("%s --json: %s", name, out)
		}
	}
}

// The managed re-login refuses an account whose capture records no identity, so a stop
// for want of a managed login names the capture first and its report carries that
// command alone. The two commands it names, in order, make the switch work.
func TestManagedLoginRequiredWithoutAnIdentityNamesTheCaptureFirst(t *testing.T) {
	for _, tc := range []struct {
		name              string
		active, reference bool
		recapture         []string
	}{
		{"inactive", false, false, []string{"kae", "add", "--restore", "claude", "side"}},
		{"active", true, false, []string{"kae", "relogin", "claude"}},
		{"inactive under the reference", false, true, []string{"kae", "add", "claude", "side"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			app := testApp(t, nil)
			writeFile(t, app.ConfigPath, "version = 1\n")
			t.Chdir(t.TempDir())
			app.Env.LookPath = managedClaudeFixtureLookPath
			later := app.Now().AddDate(0, 0, 30)
			credential := filepath.Join(app.Env.Home, ".claude", ".credentials.json")
			writeFile(t, credential, claudeOAuthPayload(sideToken, app.Now().Add(time.Hour)))
			if err := os.Remove(filepath.Join(app.Env.Home, ".claude.json")); err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
			mustExit(t, constants.ExitOK, runCaptureQuiet(t, app, "side"), "capture without an identity")
			if !tc.active {
				captureClaudeManaged(t, app, "main", mainToken, later)
			}
			prepareClaudeReferenceHome(t, app)
			run := func(argv ...string) (int, string) {
				t.Helper()
				code, out, stderr := captureBoth(t, func() int { return root(argv, func(string) *App { return app }) })
				return code, out + stderr
			}
			if tc.reference {
				if code, out := run("use", "claude", "main"); code != constants.ExitOK {
					t.Fatalf("switch to main: %s", out)
				}
			}
			be, err := app.secretBackend()
			if err != nil {
				t.Fatal(err)
			}
			gets := 0
			app.backendForTest = countingGetBackend{Backend: be, gets: &gets}
			for _, argv := range [][]string{{"use", "claude", "side", "--json"}, {"use", "--dry-run", "claude", "side", "--json"}, {"run", "-i", "--managed-login", "claude", "side", "--json"}} {
				wantExit, wantReason := constants.ExitUnsafeRefused, constants.ReloginReasonManagedLoginRequired
				if argv[0] == "run" {
					wantExit, wantReason = constants.ExitAuthMissing, ""
				}
				code, out := run(argv...)
				report := decodeReport[errorReport](t, out, "error_report")
				if code != wantExit || report.Reason != wantReason || report.Recapture == nil ||
					!slices.Equal(report.Recapture.Command, tc.recapture) || len(report.ReloginCommand) != 0 {
					t.Errorf("kae %v: exit %d, %s", argv, code, out)
				}
				first, then, _ := strings.Cut(report.Message, "; after that, run: ")
				if !strings.Contains(first, "run: "+strings.Join(tc.recapture, " ")) || then != "kae relogin claude side" {
					t.Errorf("kae %v: %q", argv, report.Message)
				}
			}
			if gets != 0 {
				t.Errorf("the refusals read the secret backend %d times", gets)
			}

			relogin := func() error {
				goos := app.Env.GOOS
				defer func() { app.Env.GOOS = goos }()
				app.Env.GOOS = "darwin"
				record := fixtureClaudeOAuth("side")
				var err error
				withRunWithEnv(t, func(context.Context, []string, string, ...string) (string, string, int) {
					return "", keychain.NotFoundMarker, 44
				}, func() {
					_, err = app.reloginManagedClaude(ctx, "side", func(_ context.Context, _ string, _ adapter.Env, home string, _ func(context.Context, string) error) (claude.BrowserLoginIdentity, func(context.Context) error, error) {
						writeFile(t, filepath.Join(home, claudeRunConfigName), claudeIdentityFile("side-uuid"))
						writeFile(t, filepath.Join(home, ".credentials.json"), attributedClaudeCredential(refreshedToken, "side-uuid", later))
						return claude.BrowserLoginIdentity{Email: "side-uuid@example.com", WorkspaceDigest: claude.OAuthIdentityDigest([]byte(record))}, func(context.Context) error { return nil }, nil
					}, true)
				})
				return err
			}
			var refused *cmdError
			if err := relogin(); !errors.As(err, &refused) || exitOf(err) != constants.ExitUnsafeRefused ||
				refused.reason != constants.ReloginReasonOwnershipUnverified || len(refused.relogin) != 0 ||
				refused.recapture == nil || !slices.Equal(refused.recapture.Command, tc.recapture) ||
				!strings.Contains(err.Error(), "run: "+strings.Join(tc.recapture, " ")) || strings.Contains(err.Error(), "--setup-browser") {
				t.Errorf("the managed re-login of a capture without an identity must name the capture: %v", err)
			}
			if gets != 0 {
				t.Errorf("the re-login's refusal read the secret backend %d times", gets)
			}
			app.backendForTest = nil
			withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
				seedClaude(t, app, refreshedToken, "side-uuid")
				writeFile(t, credential, claudeOAuthPayload(refreshedToken, later))
				return 0, nil
			})
			if code, out := run(tc.recapture[1:]...); code != constants.ExitOK {
				t.Fatalf("%v: %s", tc.recapture, out)
			}
			code, out := run("use", "claude", "side", "--json")
			if report := decodeReport[errorReport](t, out, "error_report"); code != constants.ExitUnsafeRefused || report.Recapture != nil ||
				!slices.Equal(report.ReloginCommand, claudeReloginArgv("side")) {
				t.Errorf("after the capture: exit %d, %s", code, out)
			}
			if err := relogin(); err != nil {
				t.Fatalf("the re-login after the capture: %v", err)
			}
			if code, out := run("use", "claude", "side"); code != constants.ExitOK {
				t.Fatalf("the switch after both commands: %s", out)
			}
			if got := activeClaude(t, app); got != "side" {
				t.Errorf("active account %q", got)
			}
		})
	}
}

// The listings run many times a day, so naming the re-login of an account captured
// before the record kept its identity digest costs no read of the secret backend.
func TestManagedReloginGuidanceReadsNoSecret(t *testing.T) {
	app := testApp(t, nil)
	assumeClaudeManagedLogins(app)
	writeFile(t, app.ConfigPath, "version = 1\n")
	captureClaudeAt(t, app, "side", sideToken, app.Now().AddDate(0, 0, 30))
	be, err := app.secretBackend()
	if err != nil {
		t.Fatal(err)
	}
	gets := 0
	app.backendForTest = countingGetBackend{Backend: be, gets: &gets}
	reads := func(argv ...string) int {
		t.Helper()
		gets = 0
		_, out := captureStdout(t, func() int { return root(argv, func(string) *App { return app }) })
		if !strings.Contains(out, "kae relogin claude side") {
			t.Errorf("kae %v must name the re-login:\n%s", argv, out)
		}
		return gets
	}
	commands := [][]string{{}, {"status"}, {"ls"}}
	want := make([]int, len(commands))
	for i, argv := range commands {
		want[i] = reads(argv...)
	}
	dir := app.Paths.AccountDir(constants.ToolClaude, "side")
	record, _, err := account.Load(dir)
	if err != nil || record.ClaudeIdentityDigest == "" {
		t.Fatalf("the capture must record a digest: %+v, %v", record, err)
	}
	record.ClaudeIdentityDigest = ""
	if err := account.Save(dir, record); err != nil {
		t.Fatal(err)
	}
	for i, argv := range commands {
		if got := reads(argv...); got != want[i] {
			t.Errorf("kae %v read the secret backend %d times without a digest, %d with one", argv, got, want[i])
		}
	}
}

// Before any account, kae init names the managed re-login only where it can run.
func TestInitNamesTheManagedReloginWhereItCanRun(t *testing.T) {
	for _, tc := range []struct {
		name    string
		env     map[string]string
		enabled bool
		want    bool
	}{
		{"managed logins", nil, true, true},
		{"claude disabled", nil, false, false},
		{"an override in the environment", map[string]string{"ANTHROPIC_API_KEY": "sk-test"}, true, false},
	} {
		app := testApp(t, tc.env)
		assumeClaudeManagedLogins(app)
		app.Config.Tools = map[string]config.Tool{constants.ToolClaude: {Enabled: &tc.enabled}}
		_, out := captureStdout(t, func() int { return runInit(t.Context(), app, commonOpts{Format: formatText}) })
		if strings.Contains(out, "kae relogin claude <account>") != tc.want {
			t.Errorf("%s: want the re-login %v:\n%s", tc.name, tc.want, out)
		}
	}
}

// The login form of kae add names it too, after its result line.
func TestAddLoginNamesTheManagedReloginItStillNeeds(t *testing.T) {
	app := testApp(t, nil)
	assumeClaudeManagedLogins(app)
	seedClaude(t, app, mainToken, "main-uuid")
	withInteractive(t, func(context.Context, []string, string, ...string) (int, error) {
		seedClaude(t, app, sideToken, "side-uuid")
		return 0, nil
	})
	code, out := captureStdout(t, func() int {
		return runLogin(t.Context(), app, commonOpts{Format: formatText}, constants.ToolClaude, "side", false)
	})
	mustExit(t, constants.ExitOK, code, out)
	if !strings.Contains(out, "Captured claude/side (now active)\nkae use cannot switch to a Claude account without a managed login; to sign in, run:\n  kae relogin claude side\n") {
		t.Fatalf("result: %s", out)
	}
}

// The everyday reports leave out the tools with no account and no login, say so in
// one line, and lose nothing: --full, a named tool and JSON still carry them.
func TestReportsLeaveOutToolsNotInUse(t *testing.T) {
	ctx, text := t.Context(), commonOpts{Format: formatText}
	app := testApp(t, nil)
	writeFile(t, app.ConfigPath, "version = 1\n")
	captureClaudeAt(t, app, "main", mainToken, app.Now().AddDate(0, 0, 30))
	writeFile(t, filepath.Join(app.Env.Home, ".codex", "auth.json"), `{"tokens":{"access_token":"a","account_id":"acct-main"}}`)
	run := func(f func() int) string {
		t.Helper()
		_, out := captureStdout(t, f)
		return out
	}
	const stopped = "opencode credential switching is stopped for now"
	const unused = "Tools not in use: agy, opencode, copilot; "

	status := run(func() int { return runStatus(ctx, app, text) })
	// cursor is refused on this platform, which is an error to show in doctor and a
	// tool without a login in status.
	if want := strings.Replace(unused, "copilot", "cursor, copilot", 1) + "to show them, run: kae status --full\n"; !strings.Contains(status, want) || strings.Contains(status, stopped) {
		t.Errorf("status lacks %q or keeps an unused tool:\n%s", want, status)
	}
	for _, tool := range []string{"claude ", "codex "} { // an account, and a login alone
		if !strings.Contains(status, "\n"+tool) {
			t.Errorf("status lacks the row of %s:\n%s", tool, status)
		}
	}
	full := run(func() int { return runStatus(ctx, app, commonOpts{Format: formatText, Full: true}) })
	if !strings.Contains(full, stopped) || strings.Contains(full, "Tools not in use") {
		t.Errorf("status --full must show every tool:\n%s", full)
	}
	doctor := run(func() int { return runDoctor(ctx, app, text, "") })
	if want := unused + "to check one, run: kae doctor <tool>\n"; !strings.Contains(doctor, want) ||
		strings.Contains(doctor, stopped) || strings.Contains(doctor, "] copilot: ") || !strings.Contains(doctor, "[error] cursor: ") {
		t.Errorf("doctor lacks %q, keeps an unused tool or drops an error:\n%s", want, doctor)
	}
	if named := run(func() int { return runDoctor(ctx, app, text, constants.ToolOpencode) }); !strings.Contains(named, stopped) {
		t.Errorf("a named tool keeps its checks:\n%s", named)
	}
	for name, out := range map[string]string{
		"status": run(func() int { return runStatus(ctx, app, commonOpts{Format: formatJSON}) }),
		"doctor": run(func() int { return runDoctor(ctx, app, commonOpts{Format: formatJSON}, "") }),
	} {
		if !strings.Contains(out, stopped) || !strings.Contains(out, `"tool": "copilot"`) {
			t.Errorf("%s --json must carry every tool:\n%s", name, out)
		}
	}
}

// A finding that does not depend on the tool being used, and a login that could not
// be read, show for a tool without an account.
func TestReportsKeepWhatAnUnusedToolStillHasToSay(t *testing.T) {
	ctx, text := t.Context(), commonOpts{Format: formatText}
	app := testApp(t, map[string]string{"ANTHROPIC_API_KEY": "sk-test"})
	writeFile(t, app.ConfigPath, "version = 1\n")
	credentials := filepath.Join(app.Env.Home, ".claude", ".credentials.json")
	writeFile(t, credentials, "{}")
	if err := os.Chmod(credentials, 0o644); err != nil {
		t.Fatal(err)
	}
	_, out := captureStdout(t, func() int { return runDoctor(ctx, app, text, "") })
	if !strings.Contains(out, "Tools not in use: claude, codex, ") || strings.Contains(out, "claude not found") ||
		!strings.Contains(out, "] claude: ANTHROPIC_API_KEY") || !strings.Contains(out, "] claude: "+credentials) {
		t.Errorf("doctor must keep claude's environment and file mode findings alone:\n%s", out)
	}

	writeFile(t, filepath.Join(app.Env.Home, ".codex", "config.toml"), "cli_auth_credentials_store = \"keyring\"\n")
	app.Env.GOOS = "darwin"
	app.Env.Proc = &runnertest.SecurityFake{Stderr: "unreadable", Code: 1}
	for name, run := range map[string]func() int{
		"status": func() int { return runStatus(ctx, app, text) },
		"doctor": func() int { return runDoctor(ctx, app, text, "") },
	} {
		_, out := captureStdout(t, run)
		if _, unused, _ := strings.Cut(out, "Tools not in use: "); strings.Contains(unused, "codex") || !strings.Contains(out, "codex: ") || strings.Contains(out, "no Codex Auth keychain item") {
			t.Errorf("%s must show a codex login it could not read, and not as absent:\n%s", name, out)
		}
	}
}

// With no account registered, kae names the command that starts using it.
func TestStatusNamesTheFirstStep(t *testing.T) {
	app := testApp(t, nil)
	show := func() string {
		t.Helper()
		_, out := captureStdout(t, func() int { return runStatus(t.Context(), app, commonOpts{Format: formatText}) })
		return out
	}
	if out := show(); !strings.HasSuffix(out, "No account is registered yet; to start, run: kae init, then: kae add <tool>\n") || strings.Contains(out, "kae edit") {
		t.Errorf("without a config:\n%s", out)
	}
	writeFile(t, app.ConfigPath, "version = 1\n")
	if out := show(); !strings.HasSuffix(out, "No enabled tool has an account yet; to register one, run: kae add <tool>\n") {
		t.Errorf("with a config:\n%s", out)
	}
	captureClaudeAt(t, app, "main", mainToken, app.Now().AddDate(0, 0, 30))
	if out := show(); strings.Contains(out, "to register one") {
		t.Errorf("with an account:\n%s", out)
	}
}

// A launch refused over the managed login names the account and its re-login; a
// status read that ran out of time names only another try.
func TestClaudeLaunchRefusalNamesTheNextStep(t *testing.T) {
	app := testApp(t, nil)
	assumeClaudeManagedLogins(app)
	const relogin = "kae relogin claude main"
	for _, tc := range []struct {
		err     error
		reason  string
		message string
		relogin bool
	}{
		{claude.ErrNativeConfigLoginExpired, constants.RunAuthExpired, "the saved login of claude/main has expired", true},
		{errors.New("unreadable"), constants.RunAuthUnverified, "kae cannot verify the saved login of claude/main", true},
		{claude.ErrNativeConfigLoginTimeout, constants.RunAuthUnverified, "Claude did not report the sign-in status of claude/main in time", false},
	} {
		got := app.claudeRunStatusError(tc.err, "main")
		if exitOf(got) != constants.ExitAuthMissing || got.reason != tc.reason || !strings.HasPrefix(got.Error(), tc.message) ||
			strings.Contains(got.Error(), relogin) != tc.relogin || (strings.Join(got.relogin, " ") == relogin) != tc.relogin {
			t.Errorf("%v: %q (%s, %q)", tc.err, got.Error(), got.reason, got.relogin)
		}
		if tc.reason == constants.RunAuthUnverified && !strings.Contains(got.Error(), "run it again") {
			t.Errorf("%v must name another try: %q", tc.err, got.Error())
		}
	}
}

// A stop over a file kae cannot use names the file and the step that clears it, and
// the step named for a damaged binding does clear it.
func TestFileRefusalsNameThePlaceAndTheNextStep(t *testing.T) {
	ctx, text := t.Context(), commonOpts{Format: formatText}
	app := overlayTestApp(t)
	captureClaudeAt(t, app, "main", mainToken, app.Now().Add(time.Hour))
	dir, _, _ := boundStoreForClaudeMain(t, app)
	stopped := func(argv ...string) string {
		t.Helper()
		_, _, stderr := captureBoth(t, func() int { return root(argv, func(string) *App { return app }) })
		return stderr
	}
	relogin := func() string {
		t.Helper()
		return stopped("relogin", "claude", "main", "--scope", constants.ReloginScopeDirectory)
	}
	wants := func(what, got string, words ...string) {
		t.Helper()
		for _, word := range words {
			if !strings.Contains(got, word) {
				t.Errorf("%s lacks %q:\n%s", what, word, got)
			}
		}
	}

	fragment := filepath.Join(dir, fragmentRelPath)
	writeFile(t, fragment, readFile(t, fragment)+"EXTRA=1\n")
	for _, got := range []string{relogin(), stopped("relogin", "--dry-run"), stopped("relogin", "claude", "--dry-run")} {
		wants("a damaged binding", got, "cannot confirm the original bound credential mapping of "+app.displayPath(dir), fragmentRelPath, "kae pin <profile>")
	}
	if code, out := captureStdout(t, func() int { return runPin(ctx, app, text, "main", modeShared, false) }); code != constants.ExitOK {
		t.Fatalf("pin: %s", out)
	}
	if _, bound, err := readReloginBinding(ctx, dir); !bound || err != nil {
		t.Errorf("the named command must repair the binding: bound %v, %v", bound, err)
	}

	record := app.Paths.AccountDir(constants.ToolClaude, "main")
	writeFile(t, filepath.Join(record, "account.toml"), "x\n")
	for _, tc := range []struct {
		argv    []string
		managed bool
	}{
		{[]string{"relogin", "claude", "main", "--scope", constants.ReloginScopeDirectory}, false},
		{[]string{"relogin", "claude", "main"}, true},
	} {
		app.assumeManagedLogins = tc.managed
		wants(strings.Join(tc.argv, " ")+" with a damaged record", stopped(tc.argv...), "claude/main: ", app.displayPath(filepath.Join(record, "account.toml"))+": the document has a syntax error at line 1; correct that file")
	}

	writeFile(t, filepath.Join(record, "account.toml"), "tool = \"codex\"\naccount = \"main\"\n")
	if got := relogin(); !strings.Contains(got, "does not match its directory") || strings.Count(got, "account.toml") != 1 {
		t.Errorf("a record of another tool must name its file once:\n%s", got)
	}

	settings := filepath.Join(app.Env.Home, ".claude", "settings.json")
	target := filepath.Join(app.Env.Home, "dotfiles", "settings.json")
	writeFile(t, target, "{}")
	if err := os.Remove(settings); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, settings); err != nil {
		t.Fatal(err)
	}
	_, err := readOwnedClaudeUserSettings(settings)
	if exitOf(err) != constants.ExitUnsafeRefused {
		t.Fatalf("a linked settings file: %v", err)
	}
	wants("a linked settings file", err.Error(), settings, target, "replace the link with a copy")
}

// A tool whose switching is stopped has no command that logs it in or captures
// it, so no remedy names one: the stale-credential, mixed-login and capture
// remedies say switching is stopped, in both languages, and doctor's
// secret_missing finding for an account captured earlier says the same.
func TestRemediesForAStoppedToolNameNoCommand(t *testing.T) {
	for _, tool := range []string{constants.ToolOpencode, constants.ToolAgy} {
		t.Run(tool, func(t *testing.T) {
			login := globalLoginRemedy(tool, "main", loginRoute{active: true})
			capture := verifiedCaptureRemedy(tool, "main")
			for _, got := range []string{login.Error(), capture.Error()} {
				if !strings.Contains(got, tool+" switching is stopped") {
					t.Fatalf("the remedy must say %s switching is stopped: %s", tool, got)
				}
				for _, forbidden := range []string{"kae add", "kae relogin", "--restore"} {
					if strings.Contains(got, forbidden) {
						t.Fatalf("the remedy names %q for a stopped tool: %s", forbidden, got)
					}
				}
			}
			l10ntest.UseJapanese(t)
			for _, m := range []message{login, capture} {
				if got := l10n.Render(m); !strings.Contains(got, tool+" の切替は停止中") {
					t.Fatalf("the Japanese remedy is not translated: %s", got)
				}
			}
		})
	}
	// cursor's refusal is a platform one, so its remedies keep naming the commands.
	if got := globalLoginRemedy(constants.ToolCursor, "main", loginRoute{active: true}).Error(); !strings.Contains(got, "kae relogin cursor") {
		t.Fatalf("cursor keeps its login remedy: %s", got)
	}
}

func TestDoctorSecretMissingForAStoppedToolNamesNoCommand(t *testing.T) {
	for _, tool := range []string{constants.ToolOpencode, constants.ToolAgy} {
		t.Run(tool, func(t *testing.T) {
			app := testApp(t, nil)
			acc := account.Account{
				Version: 1, Tool: tool, Name: "main",
				Artifacts: map[string]account.Artifact{"credential": {
					Kind: constants.KindFile, Target: "/unused", SecretRef: account.SecretRef(tool, "main", "credential"), Present: true,
				}},
			}
			if err := account.Save(app.Paths.AccountDir(tool, "main"), acc); err != nil {
				t.Fatal(err)
			}
			report := buildDoctor(context.Background(), app, "", doctorOptIns{})
			var msg string
			for _, c := range report.Checks {
				if c.Tool == tool && c.Code == constants.CheckSecretMissing {
					msg = c.Message.Error()
				}
			}
			if !strings.Contains(msg, tool+" switching is stopped") || strings.Contains(msg, "kae add") {
				t.Fatalf("secret_missing for %s must say switching is stopped and name no command: %q", tool, msg)
			}
		})
	}
}
