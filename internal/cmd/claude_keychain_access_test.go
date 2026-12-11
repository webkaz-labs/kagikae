package cmd

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

// errKeychainExit36 is what keychain.CheckInteraction returns for exit 36.
var errKeychainExit36 = fmt.Errorf("security show-keychain-info failed (exit 36): %w", keychain.ErrInteractionNotAllowed)

// stubLoginKeychain replaces the check and counts its calls.
func stubLoginKeychain(t *testing.T, answer error) *int {
	t.Helper()
	calls := 0
	saved := checkLoginKeychain
	checkLoginKeychain = func(ctx context.Context) error {
		calls++
		if _, ok := ctx.Deadline(); !ok {
			t.Error("the Keychain check runs without a deadline")
		}
		return answer
	}
	t.Cleanup(func() { checkLoginKeychain = saved })
	return &calls
}

// stubClaudeChild records whether a child process would have started.
func stubClaudeChild(t *testing.T) *int {
	t.Helper()
	started := 0
	saved := runner.RunInteractive
	runner.RunInteractive = func(context.Context, []string, string, ...string) (int, error) {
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
	}{
		{name: "usable", goos: "darwin", wantCalls: 1, wantState: claudeKeychainUsable},
		{name: "exit 36 refuses", goos: "darwin", answer: errKeychainExit36, wantCalls: 1, wantExit: constants.ExitUnsafeRefused, wantState: claudeKeychainUnusable},
		{name: "a failed check proceeds", goos: "darwin", answer: errors.New("security show-keychain-info failed (exit 51)"), wantCalls: 1, wantState: claudeKeychainUnknown},
		{name: "linux keeps no Keychain", goos: "linux"},
		{name: "file driver", goos: "darwin", driver: constants.DriverValueFile},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, map[string]string{constants.EnvKaeClaudeDriver: tc.driver, "SECURITYSESSIONID": "1a2b"})
			app.Env.GOOS = tc.goos
			calls := stubLoginKeychain(t, tc.answer)
			err := app.requireClaudeKeychainAccess(context.Background())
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
			code, out := captureStdout(t, func() int {
				return runRun(context.Background(), app, commonOpts{Format: formatJSON}, tc.mode, constants.ToolClaude, "main", []string{"claude"})
			})
			if *calls != tc.wantCalls {
				t.Fatalf("checked %d times, want %d (exit %d: %s)", *calls, tc.wantCalls, code, out)
			}
			if tc.wantCalls == 0 {
				return
			}
			if code != constants.ExitUnsafeRefused || *started != 0 || !strings.Contains(out, constants.RunReasonKeychainUnavailable) {
				t.Fatalf("exit %d, started %d, output %s", code, *started, out)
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
	code, out := captureStdout(t, func() int { return Root([]string{"run", "--current", "--json", "claude"}) })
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
		calls     []time.Duration // offsets of successive callbacks
		session   []string
		want      string
		wantCalls int
	}{
		{name: "usable", goos: "darwin", calls: []time.Duration{0, 30 * time.Second}, wantCalls: 1},
		{name: "unusable, cached", goos: "darwin", answer: errKeychainExit36, calls: []time.Duration{0, 59 * time.Second}, want: keychainWarning, wantCalls: 1},
		{name: "unusable, expired", goos: "darwin", answer: errKeychainExit36, calls: []time.Duration{0, time.Minute}, want: keychainWarning, wantCalls: 2},
		{name: "another session", goos: "darwin", answer: errKeychainExit36, calls: []time.Duration{0, time.Second}, session: []string{"a", "b"}, want: keychainWarning, wantCalls: 2},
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

// The warning follows the usage on the statusline and keeps its exit code.
func TestClaudeStatuslineAppendsTheWarning(t *testing.T) {
	app := testApp(t, nil)
	stubLoginKeychain(t, errKeychainExit36)
	env := app.Env
	env.GOOS = "darwin"
	input := []byte(`{"rate_limits":{"five_hour":{"used_percentage":12,"resets_at":1893456000}}}`)
	summary, err := claudeStatusline(context.Background(), app.Paths, env, input, time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC))
	if err != nil || !strings.HasSuffix(summary, "no Keychain access in this session; run kae doctor") ||
		!strings.Contains(summary, "12%") {
		t.Fatalf("summary %q, err %v", summary, err)
	}
}
