package cmd

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/testutil/runnertest"
)

func TestAutomaticCheckRecordKeepsOneRowPerRegisteredAccount(t *testing.T) {
	app := testApp(t, nil)
	now := time.Date(2026, 12, 15, 0, 22, 0, 0, time.UTC)
	app.Now = func() time.Time { return now }
	expires := time.Date(2027, 1, 4, 5, 8, 0, 0, time.UTC)
	for _, name := range []string{"main", "main2"} {
		mkdirs(t, app.Paths.AccountDir(constants.ToolClaude, name))
	}
	ctx := t.Context()
	app.recordAutomaticChecks(ctx, constants.ToolClaude, []string{"main", "main2", "side"}, []automaticAccountCheck{
		{Account: "side", CheckedAt: now, Result: constants.ReloginWatchRetryLater},
		claudeAutomaticCheck("main2", constants.ReloginWatchNotDue, claudePassObservation{expires: expires}, now),
	})
	app.recordAutomaticStop(ctx, constants.ToolClaude, constants.ReloginAutomaticStopBindingStale)
	now = now.Add(time.Minute)
	// side is no longer registered; main2's row is replaced and the stop cleared.
	app.recordAutomaticChecks(ctx, constants.ToolClaude, []string{"main", "main2"}, []automaticAccountCheck{
		claudeAutomaticCheck("main2", constants.ReloginWatchNotDue, claudePassObservation{expires: expires}, now),
	})
	raw := readFile(t, filepath.Join(app.Paths.StateDir, automaticCheckFile(constants.ToolClaude)))
	if strings.Count(raw, `"account"`) != 1 || strings.Contains(raw, "side") || strings.Contains(raw, "job_stopped") ||
		strings.Contains(raw, app.Env.Home) || strings.Contains(raw, "@") {
		t.Fatalf("record kept stale rows or private data: %s", raw)
	}
	if info, err := os.Lstat(filepath.Join(app.Paths.StateDir, automaticCheckFile(constants.ToolClaude))); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("record is not private: %v %v", info, err)
	}
	report := claudeAutomaticReport{automaticReloginReport: automaticReloginReport{
		SchemaVersion: constants.SchemaVersion, Status: constants.ReloginAutomaticActive,
	}}
	report.setAutomaticChecks(app.readAutomaticChecks(ctx, constants.ToolClaude), app.Now())
	out, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	validateReport(t, string(out), "relogin_automatic_claude_report")
	if !strings.Contains(string(out), `"last_checks":[{"account":"main2","checked_at":"2026-12-15T00:23:00Z","result":"not_due","login_expires_at":"2027-01-04T05:08:00Z"}]`) {
		t.Fatalf("status lacks main2's last check: %s", out)
	}
	_, text := captureStdout(t, func() int { report.print(); return 0 })
	if !strings.Contains(text, "Last check of claude/main2 at ") || !strings.Contains(text, "Not due, login ends ") ||
		!strings.Contains(text, "from 7 days before its login ends. When approval is needed, it waits for you.") {
		t.Fatalf("text status lacks the scope or the last check: %q", text)
	}
	// An account removed since the last pass leaves the status read.
	if err := os.Remove(app.Paths.AccountDir(constants.ToolClaude, "main2")); err != nil {
		t.Fatal(err)
	}
	if got := app.readAutomaticChecks(ctx, constants.ToolClaude); len(got.Accounts) != 0 {
		t.Fatalf("status listed an unregistered account: %+v", got)
	}
}

// A record kae read but cannot decode, such as one with a token an older kae
// does not know, counts as absent: the next pass writes it again instead of
// leaving last_checks and the stop unshown for good (docs/DATA-MODEL.md). A
// record kae cannot read safely stays as it is.
func TestAutomaticCheckRecordStartsAgainAfterAnInvalidOne(t *testing.T) {
	now := time.Date(2026, 12, 15, 0, 22, 0, 0, time.UTC)
	invalid := `{"schema_version":1,"accounts":[{"account":"main","checked_at":"2026-12-15T00:00:00Z","result":"from_a_newer_kae"}]}`
	for _, tc := range []struct {
		name    string
		mode    os.FileMode
		rewrite bool
	}{
		{"invalid content", 0o600, true},
		{"not private", 0o644, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			app.Now = func() time.Time { return now }
			mkdirs(t, app.Paths.AccountDir(constants.ToolClaude, "main"))
			path := filepath.Join(app.Paths.StateDir, automaticCheckFile(constants.ToolClaude))
			mkdirs(t, app.Paths.StateDir)
			if err := os.WriteFile(path, []byte(invalid), tc.mode); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(path, tc.mode); err != nil {
				t.Fatal(err)
			}
			ctx := t.Context()
			app.recordAutomaticChecks(ctx, constants.ToolClaude, []string{"main"}, []automaticAccountCheck{
				{Account: "main", CheckedAt: now, Result: constants.ReloginWatchRetryLater},
			})
			got := app.readAutomaticChecks(ctx, constants.ToolClaude)
			if raw := readFile(t, path); (raw == invalid) == tc.rewrite {
				t.Fatalf("rewrite=%v, record: %s", tc.rewrite, raw)
			}
			if tc.rewrite && (len(got.Accounts) != 1 || got.Accounts[0].Result != constants.ReloginWatchRetryLater) {
				t.Fatalf("the pass did not start the record again: %+v", got)
			}
		})
	}
}

func TestCodexAutomaticPassRecordsEachAccount(t *testing.T) {
	app := testApp(t, nil)
	now := time.Date(2026, 12, 15, 0, 22, 0, 0, time.UTC)
	for _, name := range []string{"main", "side"} {
		mkdirs(t, app.Paths.AccountDir(constants.ToolCodex, name))
	}
	for range 2 {
		app.recordCodexAutomaticChecks(t.Context(), reloginWatchReport{CheckedAt: now, Accounts: []reloginWatchRow{
			runningCodexWatchRow("main", constants.ReloginWatchNotDue),
			runningCodexWatchRow("side", constants.ReloginWatchReloginNeeded),
		}})
	}
	got := app.readAutomaticChecks(t.Context(), constants.ToolCodex).Accounts
	if len(got) != 2 || got[0].Account != "main" || got[0].Result != constants.ReloginWatchNotDue ||
		got[1].Account != "side" || got[1].Result != constants.ReloginWatchReloginNeeded || !got[1].LoginExpiresAt.IsZero() {
		t.Fatalf("Codex checks = %+v", got)
	}
}

func TestClaudeAutomaticCheckNamesMissingBrowserProfile(t *testing.T) {
	now := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	soon, later := now.Add(24*time.Hour), now.Add(30*24*time.Hour)
	for _, tc := range []struct {
		status   string
		observed claudePassObservation
		reason   constants.ReloginAutomaticCheckReason
		dated    bool
	}{
		{constants.ReloginWatchNotDue, claudePassObservation{expires: later, profileNotReady: true}, "", true},
		{constants.ReloginWatchNotDue, claudePassObservation{expires: soon, profileNotReady: true}, constants.ReloginAutomaticBrowserProfileNotReady, true},
		// The profile is ready but background relogin is off: no profile
		// to set up.
		{constants.ReloginWatchNotDue, claudePassObservation{expires: soon}, "", true},
		{constants.ReloginWatchReloginNeeded, claudePassObservation{expires: soon}, "", true},
		{constants.ReloginWatchUnavailable, claudePassObservation{expires: soon}, "", false},
		{"", claudePassObservation{}, "", false},
		// A rejected login is reported until a pass renews it.
		{constants.ReloginWatchReloginNeeded, claudePassObservation{rejected: true}, constants.ReloginAutomaticLoginRejected, false},
		{constants.ReloginWatchRefreshed, claudePassObservation{rejected: true}, "", false},
		{constants.ReloginWatchRefreshUnconfirmed, claudePassObservation{rejected: true}, "", false},
		// An unconfirmed sign-out explains an unavailable row; it comes
		// before a stale reference, which in turn hides the deadline.
		{constants.ReloginWatchUnavailable, claudePassObservation{signedOutUnverified: true, referenceStale: true}, constants.ReloginAutomaticSignedOutUnverified, false},
		{constants.ReloginWatchRetryLater, claudePassObservation{signedOutUnverified: true, referenceStale: true}, constants.ReloginAutomaticSignedOutUnverified, false},
		{constants.ReloginWatchUnavailable, claudePassObservation{referenceStale: true}, constants.ReloginAutomaticReferenceStale, false},
		{constants.ReloginWatchReloginNeeded, claudePassObservation{rejected: true, referenceStale: true}, constants.ReloginAutomaticLoginRejected, false},
		{constants.ReloginWatchNotDue, claudePassObservation{expires: soon, profileNotReady: true, referenceStale: true}, constants.ReloginAutomaticReferenceStale, false},
		{constants.ReloginWatchRefreshed, claudePassObservation{expires: later, referenceStale: true}, constants.ReloginAutomaticReferenceStale, false},
	} {
		check := claudeAutomaticCheck("main", tc.status, tc.observed, now)
		if check.Reason != tc.reason || check.LoginExpiresAt.IsZero() == tc.dated || !validToken(check.Result) {
			t.Errorf("%s %+v: %+v", tc.status, tc.observed, check)
		}
	}
}

func TestCodexAutomaticStatusReportsAMissingCodex(t *testing.T) {
	app, binding := automaticClaudeFixture(t)
	writeFile(t, app.ConfigPath, "version = 1\nautomatic_login_maintenance = true\n")
	app.Config.AutomaticLoginMaintenance = new(true)
	binding.toolPath = filepath.Join(app.Env.Home, "codex-0.173.0", "codex")
	agent := newAutomaticReloginAgent(app.Env.Home)
	writeAgentPlist(t, agent, binding)
	fake := &runnertest.Fake{}
	runner.With(fake, func() {
		_, stderr := captureStderr(t, func() int { app.noteAutomaticToolMissing(t.Context(), constants.ToolCodex); return 0 })
		if !strings.Contains(stderr, "automatic login maintenance waits: the codex executable") || !strings.Contains(stderr, "kae relogin --automatic status") {
			t.Fatalf("a missing Codex: stderr %q", stderr)
		}
		report, err := app.codexAutomaticStatus(t.Context())
		if err != nil || report.Status != constants.ReloginAutomaticEnabled || report.Running ||
			report.Reason != constants.ReloginAutomaticJobBindingStale ||
			report.JobStoppedReason != constants.ReloginAutomaticStopBindingStale || report.JobStoppedAt.IsZero() {
			t.Fatalf("status hid the stale binding: %+v, %v", report, err)
		}
		out, err := json.Marshal(report)
		if err != nil {
			t.Fatal(err)
		}
		validateReport(t, string(out), "relogin_automatic_report")
		_, text := captureStdout(t, func() int { report.printCodex(); return 0 })
		if !strings.Contains(text, "waits for Codex") || strings.Contains(text, "run: ") || strings.Contains(text, app.Env.Home) {
			t.Fatalf("text status asks for a command while the worker waits: %q", text)
		}
		problem, found := app.codexJobProblem(t.Context())
		if !found || !strings.Contains(problem.Error(), "goes on by itself") || strings.Contains(problem.Error(), "run: ") {
			t.Fatalf("doctor on a waiting worker = %q, %t", problem.Error(), found)
		}
	})
	if fake.Name != "" {
		t.Fatalf("stale binding contacted launchctl: %s %q", fake.Name, fake.Args)
	}
	// Codex is back and no worker runs, as after one that an earlier kae ended:
	// the status still reports the stop, and that kae starts the job again.
	writeAutomaticExecutable(t, filepath.Join(app.Env.Home, ".local", "bin", "codex"))
	runner.With(&runnertest.Fake{Code: 113, Stderr: "Could not find service"}, func() {
		report, err := app.codexAutomaticStatus(t.Context())
		if err != nil || report.Running || report.Reason != constants.ReloginAutomaticJobBindingStale {
			t.Fatalf("status after Codex came back: %+v, %v", report, err)
		}
		_, text := captureStdout(t, func() int { report.printCodex(); return 0 })
		if !strings.Contains(text, "starts it again by itself") || strings.Contains(text, "run: ") {
			t.Fatalf("text status does not say that kae resumes the job: %q", text)
		}
		// The job's next pass clears the stop even with no Codex account to
		// record (docs/CLI.md § Automatic login maintenance).
		app.recordCodexAutomaticChecks(t.Context(), reloginWatchReport{CheckedAt: app.Now()})
		report, err = app.codexAutomaticStatus(t.Context())
		if err != nil || report.Reason != "" || report.JobStoppedReason != "" {
			t.Fatalf("status after a pass without Codex accounts: %+v, %v", report, err)
		}
	})
}

// The choice is on, the executables are fine and nothing recorded a stop, but
// launchd does not run the job. Status and doctor say that kae starts it again,
// and name a command only for what kae cannot do by itself.
func TestDoctorAndStatusExplainAStoppedAutomaticJob(t *testing.T) {
	const enable = "kae relogin --automatic enable"
	t.Run("codex", func(t *testing.T) {
		app, binding := automaticClaudeFixture(t)
		app.Config.AutomaticLoginMaintenance = new(true)
		agent := newAutomaticReloginAgent(app.Env.Home)
		writeAgentPlist(t, agent, binding)
		loaded := func(state string) string { return automaticRegistration(agent, binding, state, "0 seconds") }
		// installed puts another Codex on the caller's PATH, gone removes the
		// registered one, and missed is a worker's record that it found none.
		installed := func(t *testing.T) {
			path := filepath.Join(app.Env.Home, "installs", "codex")
			writeAutomaticExecutable(t, path)
			lookPath := app.Env.LookPath
			app.Env.LookPath = func(string) (string, error) { return path, nil }
			t.Cleanup(func() { app.Env.LookPath = lookPath })
		}
		rename := func(t *testing.T, path string) {
			if err := os.Rename(path, path+".old"); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := os.Rename(path+".old", path); err != nil {
					t.Error(err)
				}
			})
		}
		gone := func(t *testing.T) { rename(t, binding.toolPath) }
		missed := func(t *testing.T) {
			app.recordAutomaticStop(t.Context(), constants.ToolCodex, constants.ReloginAutomaticStopBindingStale)
			t.Cleanup(func() { app.noteAutomaticToolFound(context.Background(), constants.ToolCodex) })
		}
		const (
			waits     = "is on and waits for Codex: its executable is missing"
			elsewhere = "did not find the Codex that this terminal finds. kae registers that one the next time it runs in a terminal without arguments.\nTo do it now, run: " + enable + "\n"
		)
		for _, tc := range []struct {
			name           string
			launchctl      runnertest.Fake
			tries          int
			change         []func(*testing.T)
			waits          bool // job_binding_stale and not running
			status, doctor string
		}{
			{name: "running", launchctl: runnertest.Fake{Stdout: loaded("running")}, status: "started the stopped background job again at "},
			{
				name: "running, Codex gone", launchctl: runnertest.Fake{Stdout: loaded("running")}, change: []func(*testing.T){gone},
				waits: true, status: waits, doctor: "is on but waits: the codex executable is missing",
			},
			{
				name: "running, Codex only on this PATH", launchctl: runnertest.Fake{Stdout: loaded("running")},
				change: []func(*testing.T){gone, installed}, waits: true, status: elsewhere, doctor: "to do it now, run: " + enable,
			},
			{
				name: "running, the worker found none", launchctl: runnertest.Fake{Stdout: loaded("running")},
				change: []func(*testing.T){missed}, waits: true, status: waits, doctor: "is on but waits: the codex executable is missing",
			},
			{
				name: "running, the worker found none and this PATH has another", launchctl: runnertest.Fake{Stdout: loaded("running")},
				change: []func(*testing.T){missed, installed}, waits: true, status: elsewhere, doctor: "to do it now, run: " + enable,
			},
			{
				name: "kae gone", launchctl: runnertest.Fake{Stdout: loaded("running")},
				change: []func(*testing.T){func(t *testing.T) { rename(t, binding.kae) }}, waits: true,
				status: "is on but stopped: the kae it was enabled with is missing or no longer trusted, for example because it moved.\nTo resume, run: " + enable + "\n",
				doctor: "to resume, run: " + enable,
			},
			{
				name: "loaded without its plist", launchctl: runnertest.Fake{Stdout: loaded("not running")},
				change: []func(*testing.T){func(t *testing.T) { rename(t, agent.path) }},
				status: "could not be verified in the macOS user session.\n",
				doctor: "background job could not be verified; ",
			},
			{
				name: "exited", launchctl: runnertest.Fake{Stdout: loaded("not running")},
				status: "background job is not running.\nkae starts it again by itself, ",
				doctor: "so no login is renewed; kae starts it again by itself, ",
			},
			{
				name: "not registered", launchctl: runnertest.Fake{Code: 113, Stderr: "Could not find service"},
				status: "background job is not running.\nkae starts it again by itself, ",
				doctor: "so no login is renewed; kae starts it again by itself, ",
			},
			{
				name: "start failed", launchctl: runnertest.Fake{Code: 113, Stderr: "Could not find service"}, tries: 1,
				status: "and will try again. To start it now, run: " + enable + "\n",
				doctor: "background job is not running, so no login is renewed; to resume, run: " + enable,
			},
			{
				name: "unread", launchctl: runnertest.Fake{Code: 1},
				status: "could not be verified in the macOS user session.\nTo check it and start it if it is stopped, run: " + enable + "\n",
				doctor: "background job could not be verified; to check it and start it if it is stopped, run: " + enable,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				app.changeAutomaticChecks(t.Context(), constants.ToolCodex, func(record *automaticCheckRecord) bool {
					record.JobResumedAt, record.JobResumeTries = app.Now(), tc.tries
					return true
				})
				for _, change := range tc.change {
					change(t)
				}
				runner.With(&tc.launchctl, func() {
					report, err := app.codexAutomaticStatus(t.Context())
					if err != nil {
						t.Fatal(err)
					}
					if (report.Reason == constants.ReloginAutomaticJobBindingStale) != tc.waits || tc.waits && report.Running {
						t.Errorf("report = %+v", report)
					}
					if _, text := captureStdout(t, func() int { report.printCodex(); return 0 }); !strings.Contains(text, tc.status) {
						t.Errorf("status = %q, want %q", text, tc.status)
					}
					problem, found := app.codexJobProblem(t.Context())
					if found != (tc.doctor != "") || found && !strings.Contains(problem.Error(), tc.doctor) {
						t.Errorf("doctor = %q, %t, want %q", problem.Error(), found, tc.doctor)
					}
				})
			})
		}
	})
	t.Run("claude", func(t *testing.T) {
		app, binding := automaticClaudeFixture(t)
		agent := newAutomaticClaudeAgent(app.Env.Home)
		writeAgentPlist(t, agent, binding)
		launcher := &claudeLaunchctlFixture{t: t, app: app, agent: agent, binding: binding, interval: "60 seconds"}
		runner.With(launcher, func() {
			if problem, found := app.claudeJobProblem(t.Context()); found {
				t.Fatalf("a job that was never turned on was reported: %s", problem.Error())
			}
			writeFile(t, app.ConfigPath, "version = 1\nclaude_automatic_login_maintenance = true\n")
			problem, found := app.claudeJobProblem(t.Context())
			if !found || !strings.Contains(problem.Error(), "kae starts it again by itself") {
				t.Fatalf("a missing job = %q, %t", problem.Error(), found)
			}
			report, _ := app.claudeAutomaticAction(t.Context(), "status", "", scheduledClaudeAutomaticPass)
			if _, text := captureStdout(t, func() int { report.print(); return 0 }); !strings.Contains(text, "kae starts it again by itself") || strings.Contains(text, "run: ") {
				t.Fatalf("status does not say that kae resumes the job: %q", text)
			}
			// Between two passes the job is loaded and not running.
			launcher.loaded = true
			if problem, found := app.claudeJobProblem(t.Context()); found {
				t.Fatalf("a scheduled job was reported: %s", problem.Error())
			}
			// The last pass found no Claude, and this PATH has another one.
			app.recordAutomaticStop(t.Context(), constants.ToolClaude, constants.ReloginAutomaticStopBindingStale)
			if problem, found := app.claudeJobProblem(t.Context()); !found || !strings.Contains(problem.Error(), "the claude executable is missing") {
				t.Fatalf("a job that misses Claude = %q, %t", problem.Error(), found)
			}
			path := filepath.Join(app.Env.Home, "installs", "claude")
			writeAutomaticExecutable(t, path)
			app.Env.LookPath = func(string) (string, error) { return path, nil }
			if problem, found := app.claudeJobProblem(t.Context()); !found || !strings.HasSuffix(problem.Error(), "to do it now, run: kae relogin --automatic enable claude") {
				t.Fatalf("a job that misses this PATH's Claude = %q, %t", problem.Error(), found)
			}
			report, _ = app.claudeAutomaticAction(t.Context(), "status", "", scheduledClaudeAutomaticPass)
			if _, text := captureStdout(t, func() int { report.print(); return 0 }); report.Running ||
				!strings.HasSuffix(text, "To do it now, run: kae relogin --automatic enable claude\n") {
				t.Fatalf("status of a job that misses this PATH's Claude: %+v %q", report, text)
			}
		})
	})
}

// Clearing a stop that is not recorded writes nothing.
func TestClearAutomaticStopWithoutAStopWritesNothing(t *testing.T) {
	app := testApp(t, nil)
	app.clearAutomaticStop(t.Context(), constants.ToolCodex)
	if _, err := os.Lstat(filepath.Join(app.Paths.StateDir, automaticCheckFile(constants.ToolCodex))); !os.IsNotExist(err) {
		t.Fatalf("clearing no stop wrote a record: %v", err)
	}
}

func TestClaudeAutomaticStatusAndPassReportStaleBinding(t *testing.T) {
	app, binding := automaticClaudeFixture(t)
	writeFile(t, app.ConfigPath, "version = 1\nclaude_automatic_login_maintenance = true\n")
	var err error
	if app.Config, _, err = config.Load(app.ConfigPath); err != nil {
		t.Fatal(err)
	}
	agent := newAutomaticClaudeAgent(app.Env.Home)
	writeAgentPlist(t, agent, binding)
	image, err := os.Stat(binding.kae)
	if err != nil {
		t.Fatal(err)
	}
	// The Claude version the job was enabled with has been removed.
	if err := os.Remove(binding.toolPath); err != nil {
		t.Fatal(err)
	}
	pass := func(context.Context, *App, func() bool) error {
		t.Fatal("a stale binding ran a pass")
		return nil
	}
	fake := &runnertest.Fake{}
	runner.With(fake, func() {
		code, stderr := captureStderr(t, func() int { return app.runClaudeAutomaticPass(t.Context(), binding, image, pass) })
		if code == constants.ExitOK || !strings.Contains(stderr, "kae relogin --automatic status claude") {
			t.Fatalf("pass with a stale binding ended quietly: exit %d, stderr %q", code, stderr)
		}
		report, code := app.claudeAutomaticAction(t.Context(), "status", "", pass)
		if code != constants.ExitOK || report.Running || report.Reason != constants.ReloginAutomaticJobBindingStale {
			t.Fatalf("status hid the stale binding: %+v (exit %d)", report, code)
		}
		report.setAutomaticChecks(app.readAutomaticChecks(t.Context(), constants.ToolClaude), app.Now())
		if report.JobStoppedReason != constants.ReloginAutomaticStopBindingStale {
			t.Fatalf("the stop was not recorded: %+v", report)
		}
		out, err := json.Marshal(report)
		if err != nil {
			t.Fatal(err)
		}
		validateReport(t, string(out), "relogin_automatic_claude_report")
		_, text := captureStdout(t, func() int { report.print(); return 0 })
		if !strings.Contains(text, "waits for Claude") || strings.Contains(text, "run: ") || strings.Contains(text, "waits for you") {
			t.Fatalf("text status asks for a command while the job waits: %q", text)
		}
		// A missing kae needs a person: no job can start from its path.
		if err := os.Remove(binding.kae); err != nil {
			t.Fatal(err)
		}
		report, _ = app.claudeAutomaticAction(t.Context(), "status", "", pass)
		_, text = captureStdout(t, func() int { report.print(); return 0 })
		if !strings.Contains(text, "on but stopped") ||
			!strings.Contains(text, "kae relogin --automatic disable claude\n") ||
			!strings.Contains(text, "kae relogin --automatic enable claude\n") {
			t.Fatalf("text status lacks the stop and the resume commands: %q", text)
		}
	})
	if fake.Name != "" {
		t.Fatalf("stale binding contacted launchctl: %s %q", fake.Name, fake.Args)
	}
}
