package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

// A pass says why it read no login, with the next step, instead of a bare unavailable or
// a not_due that means "not checked".
func TestScheduledClaudePassNamesWhyItReadNoLogin(t *testing.T) {
	const relogin = "run: kae relogin claude main"
	for _, tc := range []struct {
		name   string
		result constants.ReloginAutomaticCheckResult
		reason constants.ReloginAutomaticCheckReason
		step   string
		probes int
	}{
		{"no managed login", constants.ReloginWatchNotCovered, constants.ReloginAutomaticManagedLoginMissing, relogin, 0},
		{"no email", constants.ReloginWatchUnavailable, constants.ReloginAutomaticIdentityMissing, "capture the account again", 0},
		{"no identity digest", constants.ReloginWatchUnavailable, constants.ReloginAutomaticIdentityMissing, "capture the account again", 0},
		{"no Claude Code", constants.ReloginWatchUnavailable, constants.ReloginAutomaticClientMissing, "run: claude --version", 0},
		{"authentication override", constants.ReloginWatchUnavailable, constants.ReloginAutomaticStoreUnverified, relogin, 0},
		{"Keychain item unread", constants.ReloginWatchUnavailable, constants.ReloginAutomaticKeychainItemUnverified, "unlock the login Keychain", 2},
		{"status failed", constants.ReloginWatchUnavailable, constants.ReloginAutomaticStatusFailed, "run: claude auth status", 1},
		{"Keychain item changed", constants.ReloginWatchUnavailable, constants.ReloginAutomaticKeychainItemUnverified, "unlock the login Keychain", 2},
		// One slow read is tried again in the same pass.
		{"Keychain item read at the second try", constants.ReloginWatchNotDue, "", "", 4},
		{"Keychain item read again at the second try", constants.ReloginWatchNotDue, "", "", 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, capture, home := selectedClaudeDeadlineFixture(t)
			now := app.Now()
			save := func() {
				if err := account.Save(app.Paths.AccountDir(capture.Tool, capture.Name), capture); err != nil {
					t.Fatal(err)
				}
			}
			switch tc.name {
			case "no managed login":
				if err := os.Remove(filepath.Join(filepath.Dir(home), claudeNativeSelectorName)); err != nil {
					t.Fatal(err)
				}
			case "no email":
				capture.Identity = ""
				save()
			case "no identity digest":
				capture.ClaudeIdentityDigest = ""
				save()
			case "no Claude Code":
				app.Env.LookPath = func(key string) (string, error) {
					if key == "claude" {
						return "", os.ErrNotExist
					}
					return managedClaudeFixtureLookPath(key)
				}
			case "authentication override":
				writeFile(t, filepath.Join(home, "settings.json"), `{"env":{"ANTHROPIC_API_KEY":"fixture"}}`)
			}
			savedProbe, savedStatus := probeClaudeLoginRevision, runner.RunLeasedStdioToCompletion
			t.Cleanup(func() { probeClaudeLoginRevision, runner.RunLeasedStdioToCompletion = savedProbe, savedStatus })
			probes := 0
			probeClaudeLoginRevision = func(*App, context.Context, string, string, string) (keychain.LoginItemRevision, error) {
				probes++
				revision := keychain.LoginItemRevision{Identity: [32]byte{1}, Modified: now.Add(-time.Minute)}
				switch {
				case tc.name == "Keychain item unread",
					tc.name == "Keychain item read at the second try" && probes == 1,
					tc.name == "Keychain item read again at the second try" && probes == 2:
					return keychain.LoginItemRevision{}, os.ErrInvalid
				case tc.name == "Keychain item changed" && probes == 2:
					revision.Identity[0]++
				}
				return revision, nil
			}
			runner.RunLeasedStdioToCompletion = claudeGuardedFake(t, func(_ context.Context, _, _ string, _, _ []string, exchange func(io.WriteCloser, io.Reader) error) error {
				if tc.name == "status failed" {
					return errors.New("exit status 1")
				}
				raw, err := json.Marshal(map[string]any{
					"loggedIn": true, "authMethod": "claude.ai", "apiProvider": "firstParty", "subscriptionType": "fixture",
					"configDirectory": home, "loginExpiresAt": now.Add(30 * 24 * time.Hour),
				})
				if err != nil {
					t.Fatal(err)
				}
				reader, writer := io.Pipe()
				defer reader.Close()
				defer writer.Close()
				return exchange(writer, strings.NewReader(string(raw)))
			})
			if err := scheduledClaudeBrowserPass(t.Context(), app, func() bool { return true }); err != nil {
				t.Fatal(err)
			}
			record := app.readAutomaticChecks(t.Context(), constants.ToolClaude)
			if len(record.Accounts) != 1 || record.Accounts[0].Result != tc.result || record.Accounts[0].Reason != tc.reason || probes != tc.probes {
				t.Fatalf("record = %+v after %d probes", record, probes)
			}
			if failed := tc.result == constants.ReloginWatchUnavailable; record.Accounts[0].FailingSince.IsZero() == failed {
				t.Fatalf("the failure is dated %v", record.Accounts[0].FailingSince)
			}
			report := automaticReloginReport{SchemaVersion: constants.SchemaVersion, Status: constants.ReloginAutomaticActive}
			report.setAutomaticChecks(record)
			out, err := json.Marshal(claudeAutomaticReport{automaticReloginReport: report})
			if err != nil {
				t.Fatal(err)
			}
			validateReport(t, string(out), "relogin_automatic_claude_report")
			if strings.Contains(string(out), "failing_since") {
				t.Fatalf("one failed check is reported as lasting: %s", out)
			}
			_, text := captureStdout(t, func() int { app.printClaudeCheckFailures(t.Context(), report); return 0 })
			if tc.step == "" && text != "" || !strings.Contains(text, tc.step) || tc.step != "" && !strings.Contains(text, "claude/main") ||
				strings.Contains(text, "you@example.com") {
				t.Fatalf("status = %q, want the step %q", text, tc.step)
			}
			report.Status = constants.ReloginAutomaticUnsupported
			if _, got := captureStdout(t, func() int { app.printClaudeCheckFailures(t.Context(), report); return 0 }); got != "" {
				t.Fatalf("a job that waits explains its last check: %q", got)
			}
		})
	}
}

// A slow Claude Code and a pass out of time are told apart from a failed status.
func TestScheduledClaudeObservationTellsATimeout(t *testing.T) {
	for _, tc := range []struct {
		name   string
		cancel bool
		err    error
		want   constants.ReloginAutomaticCheckReason
	}{
		{"Claude Code did not answer", false, claude.ErrNativeConfigLoginTimeout, constants.ReloginAutomaticCheckTimedOut},
		{"the pass ran out of time", true, os.ErrInvalid, constants.ReloginAutomaticCheckTimedOut},
		{"another failure", false, os.ErrInvalid, constants.ReloginAutomaticStatusFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			revision := keychain.LoginItemRevision{Identity: [32]byte{1}, Modified: time.Date(2026, 6, 11, 0, 0, 0, 0, time.UTC)}
			app, capture, home, _, _ := scheduledClaudeBrowserFixture(t, &revision)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			schedule := &claudeBrowserSchedule{
				configuredData: app.Paths.DataDir, capture: capture, allowed: func(context.Context) bool { return true },
				observe: func(context.Context, string, adapter.Env, string, func(context.Context) error) (claude.LoginDeadline, error) {
					if tc.cancel {
						cancel()
					}
					return claude.LoginDeadline{}, tc.err
				},
			}
			pinned, err := app.withCanonicalClaudeData(ctx)
			if err != nil {
				t.Fatal(err)
			}
			_, err = pinned.observeScheduledClaudeDeadline(ctx, capture.Name, home, schedule)
			if claudeScheduledBrowserStatus(err) != constants.ReloginWatchUnavailable || schedule.failure != tc.want {
				t.Fatalf("failure = %q, %v", schedule.failure, err)
			}
		})
	}
}

// Doctor and the JSON status report a failure once it has lasted; a check that read the
// login, or a gap without checks, ends it.
func TestClaudeCheckFailureIsReportedOnceItLasts(t *testing.T) {
	const unavailable, waits = constants.ReloginWatchUnavailable, constants.ReloginWatchRetryLater
	timedOut := automaticAccountCheck{Result: unavailable, Reason: constants.ReloginAutomaticCheckTimedOut}
	unread := automaticAccountCheck{Result: unavailable, Reason: constants.ReloginAutomaticKeychainItemUnverified}
	browser := automaticAccountCheck{Result: unavailable, Reason: constants.ReloginAutomaticBrowserLoginFailed}
	fine := automaticAccountCheck{Result: constants.ReloginWatchNotDue}
	wait := automaticAccountCheck{Result: waits}
	start := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	dueWait := automaticAccountCheck{Result: waits, LoginExpiresAt: start.Add(24 * time.Hour)}
	type step struct {
		after time.Duration
		check automaticAccountCheck
	}
	for _, tc := range []struct {
		name  string
		steps []step
		want  constants.ReloginAutomaticCheckReason
	}{
		{"a few minutes", []step{{0, timedOut}, {10 * time.Minute, timedOut}}, ""},
		{"lasting", []step{{0, timedOut}, {15 * time.Minute, unread}, {15 * time.Minute, timedOut}}, constants.ReloginAutomaticCheckTimedOut},
		{"recovered", []step{{0, timedOut}, {20 * time.Minute, fine}, {20 * time.Minute, timedOut}}, ""},
		{"slept", []step{{0, timedOut}, {8 * time.Hour, timedOut}}, ""},
		{"beside an open conversation", []step{{0, unread}, {20 * time.Minute, wait}, {20 * time.Minute, wait}}, constants.ReloginAutomaticKeychainItemUnverified},
		{"read while waiting", []step{{0, unread}, {20 * time.Minute, dueWait}, {20 * time.Minute, dueWait}}, ""},
		{"browser cooldown", []step{{0, browser}, {15 * time.Minute, dueWait}, {15 * time.Minute, browser}}, constants.ReloginAutomaticBrowserLoginFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			writeFile(t, app.ConfigPath, "version = 1\nclaude_automatic_login_maintenance = true\n")
			mkdirs(t, app.Paths.AccountDir(constants.ToolClaude, "main"))
			now := start
			app.Now = func() time.Time { return now }
			for _, step := range tc.steps {
				now = now.Add(step.after)
				check := step.check
				check.Account, check.CheckedAt = "main", now
				app.recordAutomaticChecks(t.Context(), constants.ToolClaude, []string{"main"}, []automaticAccountCheck{check})
			}
			var report automaticReloginReport
			report.setAutomaticChecks(app.readAutomaticChecks(t.Context(), constants.ToolClaude))
			checks := app.claudeCheckFailedChecks(t.Context(), nil)
			if tc.want == "" {
				if len(checks) != 0 || !report.LastChecks[0].FailingSince.IsZero() {
					t.Fatalf("doctor = %+v, status = %+v", checks, report.LastChecks)
				}
				return
			}
			message, _ := app.claudeCheckFailedMessage("main", tc.want)
			if len(checks) != 1 || checks[0].Tool != constants.ToolClaude || checks[0].Code != constants.CheckLoginNotRenewed ||
				checks[0].Status != constants.StatusWarn || checks[0].Message.Error() != message.Error() ||
				!report.LastChecks[0].FailingSince.Equal(start) {
				t.Fatalf("doctor = %+v, status = %+v", checks, report.LastChecks)
			}
			stopped := adapter.Check{Tool: constants.ToolClaude, Code: constants.CheckLoginMaintenanceStopped}
			if got := app.claudeCheckFailedChecks(t.Context(), []adapter.Check{stopped}); len(got) != 0 {
				t.Errorf("a stopped job explains its last check: %+v", got)
			}
			now = now.Add(automaticCheckCurrent + 2*time.Minute)
			if got := app.claudeCheckFailedChecks(t.Context(), nil); len(got) != 0 {
				t.Errorf("an old check is reported: %+v", got)
			}
			writeFile(t, app.ConfigPath, "version = 1\nclaude_automatic_login_maintenance = false\n")
			now = now.Add(-automaticCheckCurrent)
			if got := app.claudeCheckFailedChecks(t.Context(), nil); len(got) != 0 {
				t.Errorf("a job that is off is reported: %+v", got)
			}
		})
	}
}

// A record from before failing_since still reads, and a failure in it starts to count
// with the next check.
func TestAutomaticCheckRecordWithoutFailingSinceStillReads(t *testing.T) {
	app := testApp(t, nil)
	mkdirs(t, app.Paths.AccountDir(constants.ToolClaude, "main"))
	writeFile(t, filepath.Join(app.Paths.StateDir, automaticCheckFile(constants.ToolClaude)),
		`{"schema_version":1,"accounts":[{"account":"main","checked_at":"2026-12-15T00:00:00Z","result":"unavailable"}]}`)
	if got := app.readAutomaticChecks(t.Context(), constants.ToolClaude); len(got.Accounts) != 1 || got.Accounts[0].Result != constants.ReloginWatchUnavailable {
		t.Fatalf("record = %+v", got)
	}
	next := time.Date(2026, 12, 15, 0, 1, 0, 0, time.UTC)
	app.recordAutomaticChecks(t.Context(), constants.ToolClaude, []string{"main"}, []automaticAccountCheck{
		{Account: "main", CheckedAt: next, Result: constants.ReloginWatchUnavailable, Reason: constants.ReloginAutomaticStatusFailed},
	})
	if got := app.readAutomaticChecks(t.Context(), constants.ToolClaude); len(got.Accounts) != 1 || !got.Accounts[0].FailingSince.Equal(next) {
		t.Fatalf("record = %+v", got)
	}
}
