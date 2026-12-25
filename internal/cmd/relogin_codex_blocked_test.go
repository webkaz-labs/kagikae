package cmd

import (
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
)

// A login the job could not renew is explained by the text status and by doctor,
// each with the next step, and only while the check is current.
func TestCodexRenewalBlockedIsExplained(t *testing.T) {
	for _, tc := range []struct {
		reason constants.ReloginAutomaticCheckReason
		result constants.ReloginAutomaticCheckResult
		step   string
	}{
		{constants.ReloginAutomaticOwnershipUnverified, constants.ReloginWatchUnavailable, "run kae relogin codex side --device-code"},
		{constants.ReloginAutomaticStoreInUse, constants.ReloginWatchUnavailable, "run kae run codex side and quit it"},
		{constants.ReloginAutomaticStoreUnverified, constants.ReloginWatchUnavailable, "run: kae relogin codex side"},
		{constants.ReloginAutomaticRetryRecordUnusable, constants.ReloginWatchUnavailable, reloginWatchRetryFile},
		{"", constants.ReloginWatchNotDue, ""},
	} {
		t.Run(string(tc.reason), func(t *testing.T) {
			app, _ := codexAppFixture(t)
			on := true
			app.Config.AutomaticLoginMaintenance = &on
			shareCodexLogin(t, app, "own", app.Now().Add(-time.Hour))
			// The ordinary login has no mark and no sign-in time.
			writeFile(t, codexAuthFile(app), string(codexAppFixtureLogin(officialQuotaFixtureUser, app.Now(), "ordinary-canary")))
			row := runningCodexWatchRow("side", string(tc.result))
			row.blocked = tc.reason
			app.recordCodexAutomaticChecks(t.Context(), reloginWatchReport{CheckedAt: app.Now(), Accounts: []reloginWatchRow{row}})

			report := automaticReloginReport{Status: constants.ReloginAutomaticEnabled}
			report.setAutomaticChecks(app.readAutomaticChecks(t.Context(), constants.ToolCodex))
			_, text := captureStdout(t, func() int { app.printCodexRenewalBlocked(t.Context(), report); return 0 })
			checks := app.codexRenewalBlockedChecks(t.Context(), "")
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
			if got := app.codexRenewalBlockedChecks(t.Context(), constants.ToolClaude); len(got) != 0 {
				t.Errorf("the tool filter let %+v through", got)
			}
			later := app.Now().Add(automaticCheckCurrent + time.Second)
			app.Now = func() time.Time { return later }
			if got := app.codexRenewalBlockedChecks(t.Context(), ""); len(got) != 0 {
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
