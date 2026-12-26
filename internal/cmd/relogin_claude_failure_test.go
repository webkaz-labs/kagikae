package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

// claudePassFixture runs the production pass of one managed login. A case changes what
// Claude Code and the Keychain answer.
type claudePassFixture struct {
	app     *App
	capture account.Account
	home    string
	now     time.Time
	probes  int
	// revision answers the numbered read of the item's revision, status claude auth status.
	revision func(probe int) (keychain.LoginItemRevision, error)
	status   error
	deadline any
}

func newClaudePassFixture(t *testing.T) *claudePassFixture {
	t.Helper()
	f := &claudePassFixture{}
	f.app, f.capture, f.home = selectedClaudeDeadlineFixture(t)
	f.now = f.app.Now()
	f.app.Now = func() time.Time { return f.now }
	f.deadline = f.now.Add(30 * 24 * time.Hour)
	settled := keychain.LoginItemRevision{Identity: [32]byte{1}, Modified: f.now.Add(-time.Minute)}
	f.revision = func(int) (keychain.LoginItemRevision, error) { return settled, nil }
	savedProbe, savedStatus := probeClaudeLoginRevision, runner.RunLeasedStdioToCompletion
	t.Cleanup(func() { probeClaudeLoginRevision, runner.RunLeasedStdioToCompletion = savedProbe, savedStatus })
	probeClaudeLoginRevision = func(*App, context.Context, string, string, string) (keychain.LoginItemRevision, error) {
		f.probes++
		return f.revision(f.probes)
	}
	runner.RunLeasedStdioToCompletion = claudeGuardedFake(t, func(_ context.Context, _, _ string, _, _ []string, exchange func(io.WriteCloser, io.Reader) error) error {
		if f.status != nil {
			return f.status
		}
		raw, err := json.Marshal(map[string]any{
			"loggedIn": true, "authMethod": "claude.ai", "apiProvider": "firstParty", "subscriptionType": "fixture",
			"configDirectory": f.home, "loginExpiresAt": f.deadline,
		})
		if err != nil {
			t.Fatal(err)
		}
		reader, writer := io.Pipe()
		defer reader.Close()
		defer writer.Close()
		return exchange(writer, strings.NewReader(string(raw)))
	})
	return f
}

func (f *claudePassFixture) save(t *testing.T) {
	t.Helper()
	if err := account.Save(f.app.Paths.AccountDir(f.capture.Tool, f.capture.Name), f.capture); err != nil {
		t.Fatal(err)
	}
}

// openConversation holds the leases a kae run conversation of the account holds.
func (f *claudePassFixture) openConversation(t *testing.T) {
	t.Helper()
	lifecycle, err := f.app.acquireIsolationLifecycleReaders([]string{constants.ToolClaude})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { releaseLocks(lifecycle) })
	runtime, err := f.app.acquireNamedSharedLock(claudeSharedRunLockName(f.capture.Name), claudeSharedRunBusy, f.capture.Name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { runtime.Release() })
	native, err := f.app.acquireClaudeNativeLease(t.Context(), f.capture.Name, true, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { native.Release() })
}

// readyProfile gives the account an initialized dedicated Chrome profile.
func (f *claudePassFixture) readyProfile(t *testing.T) {
	t.Helper()
	pinned, err := f.app.withCanonicalClaudeData(t.Context())
	if err != nil || !pinned.provisionDedicatedChromeSelection(t.Context(), f.capture.Tool, f.capture.Name) {
		t.Fatalf("could not prepare the dedicated profile: %v", err)
	}
	profile := pinned.reloginChromeProfile(f.capture.Tool, f.capture.Name)
	writeFile(t, filepath.Join(dedicatedChromeRoot(pinned.Paths, profile.dedicatedID), "Default", "Preferences"), "{}")
}

func (f *claudePassFixture) pass(t *testing.T) automaticAccountCheck {
	t.Helper()
	if err := scheduledClaudeBrowserPass(t.Context(), f.app, func() bool { return true }); err != nil {
		t.Fatal(err)
	}
	record := f.app.readAutomaticChecks(t.Context(), constants.ToolClaude)
	if len(record.Accounts) != 1 {
		t.Fatalf("record = %+v", record)
	}
	return record.Accounts[0]
}

// A pass says why it read no login or renewed none, with the next step, instead of a bare
// unavailable or a not_due that means "not checked".
func TestScheduledClaudePassNamesWhyItFailed(t *testing.T) {
	const relogin = "run: kae relogin claude main"
	const unavailable, waits = constants.ReloginWatchUnavailable, constants.ReloginWatchRetryLater
	// unread fails the numbered reads of the revision, or every one.
	unread := func(probes ...int) func(*testing.T, *claudePassFixture) {
		return func(_ *testing.T, f *claudePassFixture) {
			settled := f.revision
			f.revision = func(probe int) (keychain.LoginItemRevision, error) {
				if len(probes) == 0 || slices.Contains(probes, probe) {
					return keychain.LoginItemRevision{}, os.ErrInvalid
				}
				return settled(probe)
			}
		}
	}
	statusFails := func(_ *testing.T, f *claudePassFixture) { f.status = errors.New("exit status 1") }
	beside := func(arrange func(*testing.T, *claudePassFixture)) func(*testing.T, *claudePassFixture) {
		return func(t *testing.T, f *claudePassFixture) {
			f.openConversation(t)
			arrange(t, f)
		}
	}
	for _, tc := range []struct {
		name    string
		arrange func(*testing.T, *claudePassFixture)
		result  constants.ReloginAutomaticCheckResult
		reason  constants.ReloginAutomaticCheckReason
		step    string
		probes  int
	}{
		{"no managed login", func(t *testing.T, f *claudePassFixture) {
			if err := os.Remove(filepath.Join(filepath.Dir(f.home), claudeNativeSelectorName)); err != nil {
				t.Fatal(err)
			}
		}, constants.ReloginWatchNotCovered, constants.ReloginAutomaticManagedLoginMissing, relogin, 0},
		{"no email", func(t *testing.T, f *claudePassFixture) {
			f.capture.Identity = ""
			f.save(t)
		}, unavailable, constants.ReloginAutomaticIdentityMissing, "capture the account again", 0},
		{"no identity digest", func(t *testing.T, f *claudePassFixture) {
			f.capture.ClaudeIdentityDigest = ""
			f.save(t)
		}, unavailable, constants.ReloginAutomaticIdentityMissing, "capture the account again", 0},
		{"no Claude Code", func(_ *testing.T, f *claudePassFixture) {
			f.app.Env.LookPath = func(key string) (string, error) {
				if key == "claude" {
					return "", os.ErrNotExist
				}
				return managedClaudeFixtureLookPath(key)
			}
		}, unavailable, constants.ReloginAutomaticClientMissing, "run: claude --version", 0},
		{"authentication override", func(t *testing.T, f *claudePassFixture) {
			writeFile(t, filepath.Join(f.home, "settings.json"), `{"env":{"ANTHROPIC_API_KEY":"fixture"}}`)
		}, unavailable, constants.ReloginAutomaticStoreUnverified, relogin, 0},
		{"Keychain item unread", unread(), unavailable, constants.ReloginAutomaticKeychainItemUnverified, "unlock the login Keychain", 2},
		{"Keychain item changed", func(_ *testing.T, f *claudePassFixture) {
			settled := f.revision
			f.revision = func(probe int) (keychain.LoginItemRevision, error) {
				revision, err := settled(probe)
				revision.Identity[0] += byte(probe)
				return revision, err
			}
		}, unavailable, constants.ReloginAutomaticKeychainItemUnverified, "unlock the login Keychain", 2},
		{"status failed", statusFails, unavailable, constants.ReloginAutomaticStatusFailed, "run: claude auth status", 1},
		{"status failed beside a conversation", beside(statusFails), waits, constants.ReloginAutomaticStatusFailed, "run: claude auth status", 1},
		{"Keychain item unread beside a conversation", beside(unread()), waits, constants.ReloginAutomaticKeychainItemUnverified, "unlock the login Keychain", 2},
		// The browser login stops before Chrome: this home has no login Keychain.
		{"renewal failed", func(t *testing.T, f *claudePassFixture) {
			f.readyProfile(t)
			f.deadline = f.now.Add(time.Hour)
		}, unavailable, constants.ReloginAutomaticRenewalFailed, "could not renew it; to sign in again, " + relogin, -1},
		// One slow read is tried again in the same pass.
		{"Keychain item read at the second try", unread(1), constants.ReloginWatchNotDue, "", "", 4},
		{"Keychain item read again at the second try", unread(2), constants.ReloginWatchNotDue, "", "", 4},
		{"Keychain item unread twice", unread(1, 3), unavailable, constants.ReloginAutomaticKeychainItemUnverified, "unlock the login Keychain", 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newClaudePassFixture(t)
			tc.arrange(t, f)
			check := f.pass(t)
			if check.Result != tc.result || check.Reason != tc.reason || tc.probes >= 0 && f.probes != tc.probes {
				t.Fatalf("check = %+v after %d probes", check, f.probes)
			}
			if failed := tc.reason != "" && tc.result != constants.ReloginWatchNotCovered; check.FailingSince.IsZero() == failed {
				t.Fatalf("the failure is dated %v", check.FailingSince)
			}
			report := automaticReloginReport{SchemaVersion: constants.SchemaVersion, Status: constants.ReloginAutomaticActive}
			report.setAutomaticChecks(f.app.readAutomaticChecks(t.Context(), constants.ToolClaude), f.now)
			out, err := json.Marshal(claudeAutomaticReport{automaticReloginReport: report})
			if err != nil {
				t.Fatal(err)
			}
			validateReport(t, string(out), "relogin_automatic_claude_report")
			if strings.Contains(string(out), "failing_since") {
				t.Fatalf("one failed check is reported as lasting: %s", out)
			}
			_, text := captureStdout(t, func() int { f.app.printClaudeCheckFailures(t.Context(), report); return 0 })
			if tc.step == "" && text != "" || !strings.Contains(text, tc.step) || tc.step != "" && !strings.Contains(text, "claude/main") ||
				strings.Contains(text, "you@example.com") {
				t.Fatalf("status = %q, want the step %q", text, tc.step)
			}
			report.Status = constants.ReloginAutomaticUnsupported
			if _, got := captureStdout(t, func() int { f.app.printClaudeCheckFailures(t.Context(), report); return 0 }); got != "" {
				t.Fatalf("a job that waits explains its last check: %q", got)
			}
		})
	}
}

// Beside an open conversation a login without a deadline waits with retry_later and no
// login_expires_at. It was read, so one earlier failure ends there.
func TestScheduledClaudePassThatReadsAnUndatedLoginEndsAFailure(t *testing.T) {
	f := newClaudePassFixture(t)
	f.openConversation(t)
	f.status = errors.New("exit status 1")
	if check := f.pass(t); check.Reason != constants.ReloginAutomaticStatusFailed || check.FailingSince.IsZero() {
		t.Fatalf("first check = %+v", check)
	}
	f.status, f.deadline = nil, nil
	for range 12 {
		f.now = f.now.Add(3 * time.Minute)
		if check := f.pass(t); check.Result != constants.ReloginWatchRetryLater || check.Reason != "" || !check.FailingSince.IsZero() {
			t.Fatalf("the login was read, and the check reports a failure: %+v", check)
		}
	}
}

// kae doctor and kae relogin --automatic status name a lasting failure when run as commands do.
func TestDoctorAndStatusExplainFailingClaudeChecks(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("the automatic job refuses root")
	}
	app, binding := automaticClaudeFixture(t)
	savedUser := automaticReloginUser
	t.Cleanup(func() { automaticReloginUser = savedUser })
	automaticReloginUser = func() (*user.User, error) { return &user.User{HomeDir: app.Env.Home}, nil }
	app.Env.GOOS = "darwin"
	app.Paths = paths.Resolve(func(string) string { return "" }, app.Env.Home)
	app.ConfigPath = app.Paths.ConfigFile()
	writeFile(t, app.ConfigPath, "version = 1\nclaude_automatic_login_maintenance = true\n")
	agent := newAutomaticClaudeAgent(app.Env.Home)
	writeAgentPlist(t, agent, binding)
	mkdirs(t, app.Paths.AccountDir(constants.ToolClaude, "main"))
	now := app.Now()
	app.recordAutomaticChecks(t.Context(), constants.ToolClaude, []string{"main"}, []automaticAccountCheck{{
		Account: "main", CheckedAt: now, Result: constants.ReloginWatchUnavailable,
		Reason: constants.ReloginAutomaticStatusFailed, FailingSince: now.Add(-claudeFailureLasting),
	}})
	const want = "Claude Code did not report its sign-in status"
	launcher := &claudeLaunchctlFixture{t: t, app: app, agent: agent, binding: binding, interval: "60 seconds", loaded: true}
	runner.With(launcher, func() {
		code, text := captureStdout(t, func() int { return runClaudeAutomaticRelogin(t.Context(), app, commonOpts{}, "status") })
		if code != constants.ExitOK || strings.Count(text, want) != 1 {
			t.Errorf("status = %d %q", code, text)
		}
		code, text = captureStdout(t, func() int {
			return runClaudeAutomaticRelogin(t.Context(), app, commonOpts{Format: formatJSON}, "status")
		})
		if code != constants.ExitOK || !strings.Contains(text, `"failing_since"`) {
			t.Errorf("JSON status = %d %s", code, text)
		}
		validateReport(t, text, "relogin_automatic_claude_report")
		// Doctor also reads the ordinary login: from a file here, not a Keychain.
		app.Env.GOOS = "linux"
		found := 0
		for _, check := range buildDoctor(t.Context(), app, constants.ToolClaude, doctorOptIns{}).Checks {
			if check.Code == constants.CheckLoginNotRenewed && strings.Contains(check.Message.Error(), want) {
				found++
			}
		}
		if found != 1 {
			t.Errorf("doctor has %d findings of the failure", found)
		}
	})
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
// login, or a gap that is too long for the number of accounts, ends it.
func TestClaudeCheckFailureIsReportedOnceItLasts(t *testing.T) {
	const unavailable, waits = constants.ReloginWatchUnavailable, constants.ReloginWatchRetryLater
	timedOut := automaticAccountCheck{Result: unavailable, Reason: constants.ReloginAutomaticCheckTimedOut}
	unread := automaticAccountCheck{Result: unavailable, Reason: constants.ReloginAutomaticKeychainItemUnverified}
	renewal := automaticAccountCheck{Result: unavailable, Reason: constants.ReloginAutomaticRenewalFailed}
	fine := automaticAccountCheck{Result: constants.ReloginWatchNotDue, loginRead: true}
	unreadWait := automaticAccountCheck{Result: waits}
	readWait := automaticAccountCheck{Result: waits, loginRead: true}
	start := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	// every repeats check every interval until total has passed.
	type step struct {
		after time.Duration
		check automaticAccountCheck
	}
	every := func(interval, total time.Duration, check automaticAccountCheck) []step {
		var steps []step
		for at := time.Duration(0); at < total; at += interval {
			steps = append(steps, step{interval, check})
		}
		return steps
	}
	const cadence = 3 * time.Minute
	three, twenty := []string{"main", "side", "alt"}, make([]string, 20)
	for i := range twenty {
		twenty[i] = "main" + strconv.Itoa(i)
	}
	twenty[0] = "main"
	for _, tc := range []struct {
		name     string
		accounts []string
		steps    []step
		want     constants.ReloginAutomaticCheckReason
	}{
		{"a few minutes", three, every(cadence, 12*time.Minute, timedOut), ""},
		{"lasting", three, append(every(cadence, 30*time.Minute, unread), step{cadence, timedOut}), constants.ReloginAutomaticCheckTimedOut},
		{"recovered", three, slices.Concat(every(cadence, 21*time.Minute, timedOut), []step{{cadence, fine}}, every(cadence, 21*time.Minute, timedOut)), ""},
		{"two failures around a sleep", three, []step{{cadence, timedOut}, {30 * time.Minute, timedOut}}, ""},
		{"failures on both sides of a sleep", three, slices.Concat(every(cadence, 9*time.Minute, timedOut), []step{{25 * time.Minute, timedOut}}), ""},
		{"many accounts", twenty, every(25*time.Minute, 100*time.Minute, timedOut), constants.ReloginAutomaticCheckTimedOut},
		{"two failures of many accounts", twenty, every(40*time.Minute, 80*time.Minute, timedOut), ""},
		{"unread while waiting", three, append([]step{{cadence, unread}}, every(cadence, 30*time.Minute, unreadWait)...), constants.ReloginAutomaticKeychainItemUnverified},
		{"read while waiting", three, append([]step{{cadence, unread}}, every(cadence, 30*time.Minute, readWait)...), ""},
		{"waiting after a failed renewal", three, slices.Concat([]step{{cadence, renewal}}, every(cadence, 15*time.Minute, readWait), []step{{cadence, renewal}}, every(cadence, 15*time.Minute, readWait)), constants.ReloginAutomaticRenewalFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			writeFile(t, app.ConfigPath, "version = 1\nclaude_automatic_login_maintenance = true\n")
			// The other accounts' rows are in the record, as the job's turns leave them.
			others := make([]automaticAccountCheck, 0, len(tc.accounts))
			for _, name := range tc.accounts {
				mkdirs(t, app.Paths.AccountDir(constants.ToolClaude, name))
				if name != "main" {
					others = append(others, automaticAccountCheck{Account: name, CheckedAt: start, Result: constants.ReloginWatchNotDue})
				}
			}
			app.recordAutomaticChecks(t.Context(), constants.ToolClaude, tc.accounts, others)
			now := start.Add(-tc.steps[0].after)
			app.Now = func() time.Time { return now }
			row := func(report automaticReloginReport) automaticAccountCheck {
				i := slices.IndexFunc(report.LastChecks, func(check automaticAccountCheck) bool { return check.Account == "main" })
				return report.LastChecks[i]
			}
			for _, step := range tc.steps {
				now = now.Add(step.after)
				check := step.check
				check.Account, check.CheckedAt = "main", now
				app.recordAutomaticChecks(t.Context(), constants.ToolClaude, tc.accounts, []automaticAccountCheck{check})
			}
			var report automaticReloginReport
			report.setAutomaticChecks(app.readAutomaticChecks(t.Context(), constants.ToolClaude), now)
			checks := app.claudeCheckFailedChecks(t.Context(), nil)
			if tc.want == "" {
				if len(checks) != 0 || !row(report).FailingSince.IsZero() {
					t.Fatalf("doctor = %+v, status = %+v", checks, report.LastChecks)
				}
				return
			}
			failure, _ := claudeCheckFailureOf(tc.want)
			message := failure.explain(app, "main")
			if len(checks) != 1 || checks[0].Tool != constants.ToolClaude || checks[0].Code != constants.CheckLoginNotRenewed ||
				checks[0].Status != constants.StatusWarn || checks[0].Message.Error() != message.Error() ||
				!row(report).FailingSince.Equal(start) {
				t.Fatalf("doctor = %+v, status = %+v", checks, report.LastChecks)
			}
			stopped := adapter.Check{Tool: constants.ToolClaude, Code: constants.CheckLoginMaintenanceStopped}
			if got := app.claudeCheckFailedChecks(t.Context(), []adapter.Check{stopped}); len(got) != 0 {
				t.Errorf("a stopped job explains its last check: %+v", got)
			}
			current := claudeCheckCurrent(len(tc.accounts))
			now = now.Add(current + time.Second)
			// The app reads the JSON status and sends the user to doctor, so both agree.
			report.setAutomaticChecks(app.readAutomaticChecks(t.Context(), constants.ToolClaude), now)
			if !row(report).FailingSince.IsZero() {
				t.Errorf("an old check is in the status as failing: %+v", row(report))
			}
			if got := app.claudeCheckFailedChecks(t.Context(), nil); len(got) != 0 {
				t.Errorf("an old check is reported: %+v", got)
			}
			writeFile(t, app.ConfigPath, "version = 1\nclaude_automatic_login_maintenance = false\n")
			now = now.Add(-current)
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
