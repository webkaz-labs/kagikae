package cmd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/extern/proc"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

// errKeychainExit36 is a refusal of the login Keychain: stubLoginKeychain answers it with exit 36.
var errKeychainExit36 = keychain.ErrInteractionNotAllowed

// stubLoginKeychain makes every test App's Keychain check answer as answer says
// and counts its calls: nil is a usable Keychain, errKeychainExit36 a refusal
// (exit 36), and any other error a failed check (exit 51) whose stderr is the
// error's text.
func stubLoginKeychain(t *testing.T, answer error) *int {
	t.Helper()
	calls := 0
	saved := loginKeychainAnswer
	t.Cleanup(func() { loginKeychainAnswer = saved })
	loginKeychainAnswer = func(ctx context.Context) proc.Result {
		calls++
		if _, ok := ctx.Deadline(); !ok {
			t.Error("the Keychain check runs without a deadline")
		}
		switch {
		case answer == nil:
			return proc.Result{}
		case errors.Is(answer, keychain.ErrInteractionNotAllowed):
			return proc.Result{Code: 36, Stderr: "User interaction is not allowed."}
		}
		detail := strings.TrimPrefix(answer.Error(), "security show-keychain-info failed (exit 51)")
		return proc.Result{Code: 51, Stderr: strings.TrimPrefix(detail, ": ")}
	}
	return &calls
}

// stubClaudeChild records whether a child process would have started.
func stubClaudeChild(t *testing.T) *int {
	t.Helper()
	started := 0
	saved := runner.RunInteractive
	runner.RunInteractive = func(context.Context, runner.Request) (int, error) {
		started++
		return 0, nil
	}
	t.Cleanup(func() { runner.RunInteractive = saved })
	return &started
}

func TestRequireClaudeKeychainAccess(t *testing.T) {
	for _, tc := range []struct {
		name, goos, driver string
		answer             error
		wantCalls          int
		wantExit           int
		wantState          claudeKeychainAnswer
		cachedUnknown      bool
		tool               string
	}{
		{name: "usable", goos: "darwin", wantCalls: 1, wantState: claudeKeychainUsable},
		{name: "exit 36 refuses", goos: "darwin", answer: errKeychainExit36, wantCalls: 1, wantExit: constants.ExitUnsafeRefused, wantState: claudeKeychainUnusable},
		{name: "a failed check proceeds", goos: "darwin", answer: errors.New("security show-keychain-info failed (exit 51)"), wantCalls: 1, wantState: claudeKeychainUnknown},
		{name: "linux keeps no Keychain", goos: "linux"},
		{name: "file driver", goos: "darwin", driver: constants.DriverValueFile},
		{name: "a recent failed check is not repeated", goos: "darwin", cachedUnknown: true, answer: errKeychainExit36},
		{name: "another tool", goos: "darwin", tool: constants.ToolCodex},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, map[string]string{constants.EnvKaeClaudeDriver: tc.driver, "SECURITYSESSIONID": "1a2b"})
			app.Env.GOOS = tc.goos
			calls := stubLoginKeychain(t, tc.answer)
			if tc.cachedUnknown {
				storeClaudeKeychainAccess(app.Paths, app.Env, claudeKeychainUnknown, app.Now().Add(-30*time.Second))
			}
			tool := tc.tool
			if tool == "" {
				tool = constants.ToolClaude
			}
			err := app.requireClaudeKeychainAccess(context.Background(), tool)
			if *calls != tc.wantCalls {
				t.Fatalf("checked %d times, want %d", *calls, tc.wantCalls)
			}
			var ce *cmdError
			switch {
			case tc.wantExit == 0 && err != nil:
				t.Fatalf("unexpected refusal: %v", err)
			case tc.wantExit != 0 && (!errors.As(err, &ce) || ce.exit != tc.wantExit || ce.reason != constants.RunReasonKeychainUnavailable ||
				!strings.Contains(err.Error(), "macOS login session")):
				t.Fatalf("want exit %d with reason keychain_unavailable, got %#v", tc.wantExit, err)
			}
			if tc.wantState != "" {
				if got := claudeKeychainState(context.Background(), app.Paths, app.Env, app.Now()); got != tc.wantState || *calls != tc.wantCalls {
					t.Fatalf("cached state %q after %d checks, want %q from the launch's own check", got, *calls, tc.wantState)
				}
			}
		})
	}
}

// Every kae launch mode that starts Claude asks first and starts nothing when
// the session cannot use the Keychain; --env does not ask.
func TestClaudeLaunchesStopWithoutKeychainAccess(t *testing.T) {
	for _, tc := range []struct {
		name, mode string
		wantCalls  int
	}{
		{"shared-config", runModeSharedConfig, 1},
		{"-s", runModeShared, 1},
		{"-i", runModeIsolated, 1},
		{"--env", runModeEnv, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := plaintextFallbackApp(t, nil)
			calls := stubLoginKeychain(t, errKeychainExit36)
			started := stubClaudeChild(t)
			before, err := app.loadState()
			if err != nil {
				t.Fatal(err)
			}
			code, out := captureStdout(t, func() int {
				return runRun(context.Background(), app, commonOpts{Format: formatJSON}, tc.mode, constants.ToolClaude, "side", []string{"claude"})
			})
			after, err := app.loadState()
			if err != nil || backupCount(t, app) != 0 || after.Active[constants.ToolClaude] != before.Active[constants.ToolClaude] {
				t.Fatalf("a refused launch changed something: %v, backups %d, active %q -> %q",
					err, backupCount(t, app), before.Active[constants.ToolClaude], after.Active[constants.ToolClaude])
			}
			if *calls != tc.wantCalls {
				t.Fatalf("checked %d times, want %d (exit %d: %s)", *calls, tc.wantCalls, code, out)
			}
			if tc.wantCalls == 0 {
				return
			}
			if code != constants.ExitUnsafeRefused || *started != 0 || !strings.Contains(out, constants.RunReasonKeychainUnavailable) {
				t.Fatalf("exit %d, started %d, output %s", code, *started, out)
			}
			// The way out: a login-session terminal, and the alias that checks first.
			for _, hint := range []string{"terminal in the macOS login session", "terminal server started from the desktop", "kae mise shared-login alias"} {
				if !strings.Contains(out, hint) {
					t.Fatalf("the refusal lacks %q: %s", hint, out)
				}
			}
		})
	}
}

// kae run --current, which the shared-login aliases call for an ordinary
// claude, asks before starting Claude too. Through the root on macOS only,
// where the production environment selects the Keychain driver.
func TestRunCurrentClaudeStopsWithoutKeychainAccess(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the production environment selects the Keychain driver on macOS only")
	}
	chdirTemp(t)
	app := testApp(t, nil)
	isolateProcessEnv(t, app)
	t.Setenv(constants.EnvKaeClaudeDriver, "")
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(app.Env.Home, "pinned"))
	calls := stubLoginKeychain(t, errKeychainExit36)
	started := stubClaudeChild(t)
	code, out := captureStdout(t, func() int { return root([]string{"run", "--current", "--json", "claude"}, testNewApp) })
	if *calls != 1 || *started != 0 || code != constants.ExitUnsafeRefused || !strings.Contains(out, constants.RunReasonKeychainUnavailable) {
		t.Fatalf("checks %d, started %d, exit %d, output %s", *calls, *started, code, out)
	}
}

// The statusline asks at most once per session and cache lifetime, warns for a
// plaintext fallback or an unusable Keychain, and stays silent otherwise.
func TestClaudeStatuslineWarning(t *testing.T) {
	const (
		fallbackWarning = "plaintext Claude login found; run kae doctor"
		keychainWarning = "no Keychain access in this session; run kae doctor"
	)
	start := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name      string
		goos      string
		answer    error
		plaintext bool
		config    string
		calls     []time.Duration // offsets of successive callbacks
		session   []string
		want      string
		wantCalls int
	}{
		{name: "usable", goos: "darwin", calls: []time.Duration{0, 30 * time.Second}, wantCalls: 1},
		{name: "unusable, cached", goos: "darwin", answer: errKeychainExit36, calls: []time.Duration{0, 59 * time.Second}, want: keychainWarning, wantCalls: 1},
		{name: "unusable, expired", goos: "darwin", answer: errKeychainExit36, calls: []time.Duration{0, time.Minute}, want: keychainWarning, wantCalls: 2},
		{name: "another session", goos: "darwin", answer: errKeychainExit36, calls: []time.Duration{0, time.Second}, session: []string{"a", "b"}, want: keychainWarning, wantCalls: 2},
		{name: "parallel sessions keep their answers", goos: "darwin", answer: errKeychainExit36, calls: []time.Duration{0, time.Second, 2 * time.Second, 3 * time.Second}, session: []string{"a", "b", "a", "b"}, want: keychainWarning, wantCalls: 2},
		{name: "configured file driver", goos: "darwin", answer: errKeychainExit36, plaintext: true, config: "[tools.claude]\ndriver = \"file\"\n", calls: []time.Duration{0}},
		{name: "clock went back", goos: "darwin", answer: errKeychainExit36, calls: []time.Duration{0, -time.Second}, want: keychainWarning, wantCalls: 2},
		{name: "failed check", goos: "darwin", answer: errors.New("timeout"), calls: []time.Duration{0, time.Second}, wantCalls: 1},
		{name: "plaintext fallback", goos: "darwin", plaintext: true, calls: []time.Duration{0}, want: fallbackWarning},
		{name: "linux", goos: "linux", answer: errKeychainExit36, plaintext: true, calls: []time.Duration{0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			if tc.plaintext {
				writeFile(t, filepath.Join(app.Env.Home, ".claude", ".credentials.json"), "{}")
			}
			if tc.config != "" {
				writeFile(t, app.Paths.ConfigFile(), tc.config)
			}
			checks := stubLoginKeychain(t, tc.answer)
			var got string
			for i, offset := range tc.calls {
				session := "a"
				if i < len(tc.session) {
					session = tc.session[i]
				}
				env := app.Env
				env.GOOS = tc.goos
				env.Getenv = envWith(app.Env.Getenv, "SECURITYSESSIONID", session)
				got = claudeStatuslineWarning(context.Background(), app.Paths, env, start.Add(offset))
			}
			if got != tc.want || *checks != tc.wantCalls {
				t.Fatalf("warning %q after %d checks, want %q after %d", got, *checks, tc.want, tc.wantCalls)
			}
		})
	}
}

// The warning stays apart from a summary that contains its own separator.
func TestClaudeStatuslinePartsKeepTheWarningApart(t *testing.T) {
	app := testApp(t, nil)
	stubLoginKeychain(t, errKeychainExit36)
	env := app.Env
	env.GOOS = "darwin"
	input := []byte(`{"rate_limits":{"five_hour":{"used_percentage":12,"resets_at":1893456000},"seven_day":{"used_percentage":30,"resets_at":1893556000}}}`)
	summary, warning, err := claudeStatuslineParts(context.Background(), app.Paths, env, input, time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC), testNewApp)
	if err != nil || warning != "no Keychain access in this session; run kae doctor" ||
		!strings.Contains(summary, usagelimit.Separator) || strings.Contains(summary, "Keychain") {
		t.Fatalf("summary %q, warning %q, err %v", summary, warning, err)
	}
}

func TestWithStatuslineWarning(t *testing.T) {
	for _, tc := range []struct{ summary, warning, want string }{
		{"5h 12%", "", "5h 12%"},
		{"", "warn", "warn"},
		{"", "", ""},
		{"5h 12%", "warn", "5h 12%" + usagelimit.Separator + "warn"},
	} {
		if got := withStatuslineWarning(tc.summary, tc.warning); got != tc.want {
			t.Errorf("withStatuslineWarning(%q, %q) = %q, want %q", tc.summary, tc.warning, got, tc.want)
		}
	}
}

// Input without usage still shows the warning alone.
func TestClaudeStatuslineWarnsWithoutUsage(t *testing.T) {
	app := testApp(t, nil)
	stubLoginKeychain(t, errKeychainExit36)
	env := app.Env
	env.GOOS = "darwin"
	summary, err := claudeStatusline(context.Background(), app.Paths, env, []byte(`{}`), time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC), testNewApp)
	if err != nil || summary != "no Keychain access in this session; run kae doctor" {
		t.Fatalf("summary %q, err %v", summary, err)
	}
}

// The warning follows the usage on the statusline and keeps its exit code.
func TestClaudeStatuslineAppendsTheWarning(t *testing.T) {
	app := testApp(t, nil)
	stubLoginKeychain(t, errKeychainExit36)
	env := app.Env
	env.GOOS = "darwin"
	input := []byte(`{"rate_limits":{"five_hour":{"used_percentage":12,"resets_at":1893456000}}}`)
	summary, err := claudeStatusline(context.Background(), app.Paths, env, input, time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC), testNewApp)
	if err != nil || !strings.HasSuffix(summary, "no Keychain access in this session; run kae doctor") ||
		!strings.Contains(summary, "12%") {
		t.Fatalf("summary %q, err %v", summary, err)
	}
}

// A launch through --current for the selected account asks once, in runRun.
func TestRunCurrentNamedClaudeAsksOnce(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the production environment selects the Keychain driver on macOS only")
	}
	chdirTemp(t)
	app := plaintextFallbackApp(t, nil)
	isolateProcessEnv(t, app)
	t.Setenv(constants.EnvKaeClaudeDriver, "")
	// A usable answer lets the first check pass, so a second one would count.
	calls := stubLoginKeychain(t, nil)
	stubClaudeChild(t)
	code, out := captureStdout(t, func() int { return root([]string{"run", "--current", "--json", "claude"}, testNewApp) })
	if *calls != 1 {
		t.Fatalf("checked %d times, want 1 (exit %d, output %s)", *calls, code, out)
	}
}

// kae add's login flow and kae relogin ask before any lock, backup or state
// change, and refuse without starting the login.
func TestClaudeLoginFlowsStopWithoutKeychainAccess(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the production environment selects the Keychain driver on macOS only")
	}
	for _, args := range [][]string{
		{"add", "--json", "claude", "beta2"},
		{"add", "--restore", "--json", "claude", "side"},
		{"relogin", "--json", "claude"},
		{"pin", "relogin", "--json", "claude"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			chdirTemp(t)
			app := plaintextFallbackApp(t, nil)
			if args[0] == "pin" {
				// Bind the directory as on linux, then relogin there.
				args = args[1:]
				app.Env.GOOS = "linux"
				app.Config.Profiles = map[string]config.Profile{"main": {Accounts: map[string]string{constants.ToolClaude: "main"}}}
				pinHere(t, app, modeShared)
				app.Env.GOOS = "darwin"
			}
			isolateProcessEnv(t, app)
			t.Setenv(constants.EnvKaeClaudeDriver, "")
			before, err := app.loadState()
			if err != nil {
				t.Fatal(err)
			}
			calls := stubLoginKeychain(t, errKeychainExit36)
			started := stubClaudeChild(t)
			code, out := captureStdout(t, func() int { return root(args, testNewApp) })
			after, err := app.loadState()
			if *calls != 1 || *started != 0 || code != constants.ExitUnsafeRefused || !strings.Contains(out, constants.RunReasonKeychainUnavailable) ||
				err != nil || backupCount(t, app) != 0 || after.Active[constants.ToolClaude] != before.Active[constants.ToolClaude] {
				t.Fatalf("checks %d, started %d, exit %d, backups %d, output %s", *calls, *started, code, backupCount(t, app), out)
			}
		})
	}
}

// A saved answer this version does not write is rechecked, and storing an
// answer removes other sessions' expired or unreadable files.
func TestClaudeKeychainCacheIgnoresUnknownAnswersAndPrunes(t *testing.T) {
	app := testApp(t, nil)
	env := app.Env
	env.GOOS = "darwin"
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	session := func(id string) adapter.Env {
		e := env
		e.Getenv = envWith(env.Getenv, "SECURITYSESSIONID", id)
		return e
	}
	writeFile(t, claudeKeychainCachePath(app.Paths, "a"), `{"session":"a","checked_at":"2026-12-11T10:00:00Z","state":"maybe"}`)
	calls := stubLoginKeychain(t, errKeychainExit36)
	if got := claudeKeychainState(context.Background(), app.Paths, session("a"), now); got != claudeKeychainUnusable || *calls != 1 {
		t.Fatalf("unknown cached answer: got %q after %d checks", got, *calls)
	}
	expired := claudeKeychainCachePath(app.Paths, "old")
	writeFile(t, expired, `{"session":"old","checked_at":"2026-12-11T09:58:00Z","state":"usable"}`)
	broken := claudeKeychainCachePath(app.Paths, "broken")
	writeFile(t, broken, "{")
	fresh := claudeKeychainCachePath(app.Paths, "b")
	storeClaudeKeychainAccess(app.Paths, session("b"), claudeKeychainUsable, now.Add(-30*time.Second))
	storeClaudeKeychainAccess(app.Paths, session("c"), claudeKeychainUsable, now)
	for path, want := range map[string]bool{expired: false, broken: false, fresh: true, claudeKeychainCachePath(app.Paths, "c"): true} {
		if _, err := os.Stat(path); (err == nil) != want {
			t.Errorf("%s present = %v, want %v", filepath.Base(path), err == nil, want)
		}
	}
}

// A failed check's warning shows paths under the home as ~.
func TestClaudeKeychainWarningAbbreviatesTheHome(t *testing.T) {
	app := testApp(t, nil)
	app.Env.GOOS = "darwin"
	stubLoginKeychain(t, errors.New("security show-keychain-info failed (exit 51): "+filepath.Join(app.Env.Home, "Library", "Keychains")))
	_, stderr := captureStderr(t, func() int {
		if err := app.requireClaudeKeychainAccess(context.Background(), constants.ToolClaude); err != nil {
			t.Fatal(err)
		}
		return 0
	})
	if strings.Contains(stderr, app.Env.Home) || !strings.Contains(stderr, "~/Library/Keychains") {
		t.Fatalf("warning %q", stderr)
	}
}
