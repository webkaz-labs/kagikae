package cmd

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

// A login the job could not renew is explained by the text status and by doctor,
// each with the next step, and only while the check is current.
func TestCodexRenewalBlockedIsExplained(t *testing.T) {
	for _, tc := range []struct {
		reason constants.ReloginAutomaticCheckReason
		step   string
	}{
		{constants.ReloginAutomaticOwnershipUnverified, "run kae relogin codex side --device-code"},
		{constants.ReloginAutomaticStoreInUse, "quit Codex for that account"},
		{constants.ReloginAutomaticStoreUnverified, "run: kae relogin codex side"},
		{constants.ReloginAutomaticRetryRecordUnusable, reloginWatchRetryFile},
		{"", ""},
	} {
		t.Run(string(tc.reason), func(t *testing.T) {
			app, _ := codexAppFixture(t)
			on := true
			app.Config.AutomaticLoginMaintenance = &on
			shareCodexLogin(t, app, "own", app.Now().Add(-time.Hour))
			// The ordinary login has no mark and no sign-in time.
			writeFile(t, codexAuthFile(app), string(codexAppFixtureLogin(officialQuotaFixtureUser, app.Now(), "ordinary-canary")))
			row := runningCodexWatchRow("side", constants.ReloginWatchUnavailable)
			row.blocked = tc.reason
			app.recordCodexAutomaticChecks(t.Context(), reloginWatchReport{CheckedAt: app.Now(), Accounts: []reloginWatchRow{row}})

			report := automaticReloginReport{Status: constants.ReloginAutomaticEnabled, Running: true}
			report.setAutomaticChecks(app.readAutomaticChecks(t.Context(), constants.ToolCodex), app.Now())
			_, text := captureStdout(t, func() int { app.printCodexRenewalBlocked(t.Context(), report); return 0 })
			claudeStopped := adapter.Check{Tool: constants.ToolClaude, Code: constants.CheckLoginMaintenanceStopped}
			checks := app.codexRenewalBlockedChecks(t.Context(), "", []adapter.Check{claudeStopped})
			if tc.step == "" {
				if text != "" || len(checks) != 0 {
					t.Fatalf("a login that needs nothing is reported: %q %+v", text, checks)
				}
				return
			}
			if !strings.Contains(text, "codex/side") || !strings.Contains(text, tc.step) || strings.Contains(text, "canary") {
				t.Errorf("status = %q, want the step %q", text, tc.step)
			}
			if len(checks) != 1 || checks[0].Code != constants.CheckLoginNotRenewed || checks[0].Status != constants.StatusWarn ||
				!strings.Contains(text, checks[0].Message.Error()) {
				t.Errorf("doctor = %+v, status = %q", checks, text)
			}
			if got := app.codexRenewalBlockedChecks(t.Context(), constants.ToolClaude, nil); len(got) != 0 {
				t.Errorf("the tool filter let %+v through", got)
			}
			report.Running = false
			if _, got := captureStdout(t, func() int { app.printCodexRenewalBlocked(t.Context(), report); return 0 }); got != "" {
				t.Errorf("a job that does not run explains its last check: %q", got)
			}
			codexStopped := adapter.Check{Tool: constants.ToolCodex, Code: constants.CheckLoginMaintenanceStopped}
			if got := app.codexRenewalBlockedChecks(t.Context(), "", []adapter.Check{codexStopped}); len(got) != 0 {
				t.Errorf("a stopped job explains its last check: %+v", got)
			}
			later := app.Now().Add(automaticCheckCurrent + time.Second)
			app.Now = func() time.Time { return later }
			if got := app.codexRenewalBlockedChecks(t.Context(), "", nil); len(got) != 0 {
				t.Errorf("an old check is reported: %+v", got)
			}
		})
	}
}

// A client that uses a login which is not due keeps nothing from being renewed.
func TestReloginWatchReportsALoginInUseByItsDeadline(t *testing.T) {
	for _, tc := range []struct {
		name    string
		expires time.Duration
		status  string
		blocked constants.ReloginAutomaticCheckReason
	}{
		{"not due", 48 * time.Hour, constants.ReloginWatchNotDue, ""},
		{"expired", -time.Hour, constants.ReloginWatchUnavailable, constants.ReloginAutomaticStoreInUse},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, _ := codexAppFixture(t)
			shareCodexLogin(t, app, "own", app.Now().Add(tc.expires))
			held, err := lock.Acquire(app.Paths.LocksDir(), codexSharedRunLockName("side"))
			if err != nil {
				t.Fatal(err)
			}
			defer held.Release()
			next := 0
			report, err := app.foregroundReloginWatchPass(t.Context(), &next)
			if err != nil || len(report.Accounts) != 1 || report.Accounts[0].Status != tc.status || report.Accounts[0].blocked != tc.blocked {
				t.Fatalf("report = %+v, error = %v", report, err)
			}
		})
	}
}

// What the message for store_in_use says to do lets the next check renew the login.
func TestCodexStoreInUseStepsLetTheNextCheckRenew(t *testing.T) {
	const quit, restart, remove = "quit Codex for that account", "restart the Mac", "delete that socket"
	// runtimeOf leaves the runtime directory of a server whose recorded process
	// ID a process has now: this test.
	runtimeOf := func(t *testing.T, home string) (pidFile string) {
		pointOfficialQuotaFixtureAtSocket(t, home, filepath.Join(t.TempDir(), "gone"), os.Getpid(), constants.RunConnectionTerminalLocal)
		socket, err := readCodexTUIDir(home)
		if err != nil {
			t.Fatal(err)
		}
		return filepath.Join(filepath.Dir(socket), runner.CodexTUIProcessFile)
	}
	for _, tc := range []struct {
		name, step string
		darwin     bool
		// block makes the store busy; the function it returns is the step.
		block func(t *testing.T, app *App, home string) func()
	}{
		{"a client holds the store", quit, false, func(t *testing.T, app *App, _ string) func() {
			held, err := lock.Acquire(app.Paths.LocksDir(), codexSharedRunLockName("main"))
			if err != nil {
				t.Fatal(err)
			}
			return held.Release
		}},
		{"a server not confirmed stopped", restart, false, func(t *testing.T, app *App, home string) func() {
			seedMissingCodexRuntime(t, home)
			restarted := false
			app.codexSocketUnusedForTest = func(context.Context, string, string) bool { return restarted }
			return func() { restarted = true }
		}},
		{"a runtime directory that outlives the restart", restart, true, func(t *testing.T, app *App, home string) func() {
			pidFile := runtimeOf(t, home)
			app.codexSocketUnusedForTest = func(context.Context, string, string) bool { return true }
			return func() {
				// Another process has the recorded process ID after the restart.
				before := time.Now().Add(-24 * time.Hour)
				if err := os.Chtimes(pidFile, before, before); err != nil {
					t.Fatal(err)
				}
			}
		}},
		{"the socket of a daemon", remove, false, func(t *testing.T, _ *App, home string) func() {
			socket := filepath.Join(home, "app-server-control", "app-server-control.sock")
			writeFile(t, socket, "")
			return func() {
				if err := os.Remove(socket); err != nil {
					t.Fatal(err)
				}
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.darwin && runtime.GOOS != "darwin" {
				t.Skip("a process start time is not a wall-clock time here")
			}
			app := testApp(t, map[string]string{"CODEX_HOME": t.TempDir()})
			configureBrowserVerificationFixture(t, app)
			captureOfficialQuotaFixture(t, app, "main", officialQuotaFixtureUser)
			now := app.Now()
			if err := testBackend(t, app).Set(t.Context(), account.SecretRef(constants.ToolCodex, "main", "auth"),
				runningCodexLoginFixture(now.Add(-2*time.Hour), now, "saved", "fixture-saved")); err != nil {
				t.Fatal(err)
			}
			home := app.codexSharedRunHome("main")
			writeFile(t, filepath.Join(home, codexSharedSeededFile), "")
			writeFile(t, filepath.Join(home, codexSharedAuthFile), string(runningCodexLoginFixture(now.Add(-time.Hour), now, "managed", "fixture-managed")))
			binary := filepath.Join(t.TempDir(), "codex")
			app.Env.LookPath = func(string) (string, error) { return binary, nil }
			if err := os.WriteFile(binary, []byte(idleCodexTestScript("due")), 0o700); err != nil {
				t.Fatal(err)
			}
			writeFile(t, binary+".next", string(runningCodexLoginFixture(now, now.Add(time.Hour), "managed", "fixture-renewed")))

			saved := runner.RunLeasedStdioRenewal
			runner.RunLeasedStdioRenewal = osRunLeasedStdioRenewal
			t.Cleanup(func() { runner.RunLeasedStdioRenewal = saved })

			step := tc.block(t, app, home)
			next := 0
			check := func() reloginWatchRow {
				report, err := app.foregroundReloginWatchPass(t.Context(), &next)
				if err != nil || len(report.Accounts) != 1 {
					t.Fatalf("report = %+v, error = %v", report, err)
				}
				return report.Accounts[0]
			}
			row := check()
			m, _ := app.codexRenewalBlockedMessage(t.Context(), "main", row.blocked)
			if row.blocked != constants.ReloginAutomaticStoreInUse || !strings.Contains(m.Error(), tc.step) {
				t.Fatalf("row = %+v, message = %q, want the step %q", row, m.Error(), tc.step)
			}
			step()
			if row := check(); row.Status != constants.ReloginWatchRefreshed {
				t.Fatalf("after the step: %+v", row)
			}
		})
	}
}

// A check that ran out of time says nothing about the retry record or the store.
func TestReloginWatchOutOfTimeBlamesNothing(t *testing.T) {
	for _, reached := range []string{"store", "retry record"} {
		t.Run(reached, func(t *testing.T) {
			app := testApp(t, nil)
			live := runningCodexLoginFixture(app.Now().Add(-time.Hour), app.Now(), "managed", "fixture-refresh")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			row := app.watchCodex(ctx, "main", func(ctx context.Context, _ string, eligible func([]byte) bool, begin func(context.Context) bool) (managedCodexReloginReport, error) {
				if reached == "store" {
					cancel()
				} else if !eligible(live) {
					t.Fatal("a due login did not reach the retry record")
				} else {
					cancel()
					begin(ctx)
				}
				return managedCodexReloginReport{}, ctx.Err()
			})
			if row.Status != constants.ReloginWatchRetryLater || row.blocked != "" {
				t.Fatalf("row = %+v", row)
			}
		})
	}
}
