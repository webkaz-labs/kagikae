package cmd

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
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

func TestQuotaDeadlineWithdrawalsSurviveClockRecovery(t *testing.T) {
	checked := time.Unix(1800000000, 0).UTC()
	rollback := checked.Add(-time.Hour)
	report := quotaSnapshot{ObservedAt: rollback, Accounts: []quotaAccount{{
		Tool: constants.ToolClaude, SharedConfigLoginAt: checked.Add(-24 * time.Hour),
		SharedLoginObservation: &claudeLoginObservation{
			State: constants.ClaudeLoginDated, ObservedAt: rollback,
			CheckStartedAt: checked, CheckedAt: checked, LatestExpiresAt: checked.Add(24 * time.Hour),
		},
	}}}
	new(quotaCollector).discardQuotaClockEvidence(&report, nil)
	got := report.Accounts[0].SharedLoginObservation.forReport(checked.Add(time.Minute), true)
	if got == nil || got.State != constants.ClaudeLoginUnverified || got.Reason != "clock_reversed" || !got.CheckedAt.IsZero() || !got.LatestExpiresAt.IsZero() {
		t.Fatalf("clock recovery restored old deadline evidence: %+v", got)
	}
}

func TestQuotaWatchClaudeDeadlineReasonOptIn(t *testing.T) {
	for _, tc := range []struct {
		name, observationMode, reasonMode, wantReason string
	}{
		{name: "legacy client", observationMode: "2"},
		{name: "new client", observationMode: "2", reasonMode: "1", wantReason: "observation_unusable"},
		{name: "nonaffirmative capability", observationMode: "2", reasonMode: "true"},
		{name: "capability without observations", reasonMode: "1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, _, home := selectedClaudeDeadlineFixture(t)
			writeFile(t, filepath.Join(filepath.Dir(home), claudeDeadlineFile), "invalid receipt")
			app.Env.Getenv = func(key string) string {
				switch key {
				case constants.ClaudeLoginObservationEnv:
					return tc.observationMode
				case constants.ClaudeLoginReasonEnv:
					return tc.reasonMode
				default:
					return ""
				}
			}
			ticks := make(chan time.Time)
			close(ticks)
			code, stdout := captureStdout(t, func() int {
				return runQuotaWatchWithUsage(t.Context(), app, commonOpts{Format: formatJSON}, ticks, quotaFlags{includeLocalUsage: true}, nil)
			})
			mustExit(t, constants.ExitOK, code, stdout)
			complete := false
			for line := range strings.SplitSeq(strings.TrimSpace(stdout), "\n") {
				var snapshot struct {
					Phase    string `json:"phase"`
					Accounts []struct {
						Observation map[string]string `json:"shared_config_login_observation"`
					} `json:"accounts"`
				}
				if err := json.Unmarshal([]byte(line), &snapshot); err != nil || len(snapshot.Accounts) != 1 {
					t.Fatalf("invalid account snapshot: %s %v", line, err)
				}
				obs := snapshot.Accounts[0].Observation
				if snapshot.Phase != "complete" {
					if obs != nil {
						t.Fatalf("baseline reported an observation: %v", obs)
					}
					continue
				}
				complete = true
				if tc.observationMode == "" {
					if obs != nil {
						t.Fatalf("reason flag alone enabled observations: %v", obs)
					}
					continue
				}
				at := app.Now().UTC().Format(time.RFC3339)
				reason, hasReason := obs["reason"]
				if obs["state"] != "unverified" || obs["check_started_at"] != at || obs["checked_at"] != at ||
					reason != tc.wantReason || hasReason != (tc.wantReason != "") {
					t.Fatalf("observation = %v, want timed unverified with reason %q", obs, tc.wantReason)
				}
			}
			if !complete {
				t.Fatal("watch did not emit a complete snapshot")
			}
		})
	}
}

func TestScheduledClaudePassObservesSelectedDeadlineWithoutBrowser(t *testing.T) {
	for _, tc := range []struct {
		name        string
		wantCalls   int
		wantReceipt bool
	}{
		{name: "no profile", wantCalls: 1, wantReceipt: true},
		{name: "private appearance preference", wantCalls: 1, wantReceipt: true},
		{name: "busy browser", wantCalls: 1, wantReceipt: true},
		{name: "configured data alias", wantCalls: 1, wantReceipt: true},
		{name: "profile appears during observation", wantCalls: 1, wantReceipt: true},
		{name: "no consent"},
		{name: "busy account"},
		{name: "shared account", wantCalls: 1, wantReceipt: true},
		{name: "shared account from another runtime", wantCalls: 1, wantReceipt: true},
		{name: "shared account revision changed", wantCalls: 1},
		{name: "busy legacy runtime"},
		{name: "no selected store"},
		{name: "private credential file"},
		{name: "authentication override"},
		{name: "revision changed", wantCalls: 1},
		{name: "selector republished", wantCalls: 1},
		{name: "consent withdrawn", wantCalls: 1},
		{name: "clock moved backward", wantCalls: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, capture, home := selectedClaudeDeadlineFixture(t)
			root := filepath.Dir(home)
			selector := filepath.Join(root, claudeNativeSelectorName)
			now := app.Now()
			app.Now = func() time.Time { return now }
			deadline := now.Add(time.Hour)
			revision := keychain.LoginItemRevision{Identity: [32]byte{1}, Modified: now.Add(-time.Minute)}
			consented := tc.name != "no consent"
			if tc.name == "shared account" || tc.name == "shared account from another runtime" {
				pinned, err := app.withCanonicalClaudeData(t.Context())
				if err != nil || !pinned.provisionDedicatedChromeSelection(t.Context(), capture.Tool, capture.Name) {
					t.Fatal("could not prepare the dedicated profile")
				}
				profile := pinned.reloginChromeProfile(capture.Tool, capture.Name)
				writeFile(t, filepath.Join(dedicatedChromeRoot(pinned.Paths, profile.dedicatedID), "Default", "Preferences"), "{}")
				if !pinned.scheduledClaudeProfileCurrent(pinned.reloginChromeProfile(capture.Tool, capture.Name)) {
					t.Fatal("the initialized profile is not eligible")
				}
			}
			switch tc.name {
			case "configured data alias":
				alias := filepath.Join(t.TempDir(), "data")
				if err := os.Symlink(app.Paths.DataDir, alias); err != nil {
					t.Fatal(err)
				}
				app.Paths.DataDir = alias
			case "profile appears during observation":
				data, err := filepath.EvalSymlinks(app.Paths.DataDir)
				if err != nil {
					t.Fatal(err)
				}
				app.Paths.DataDir = data
			case "busy account", "shared account", "shared account from another runtime", "shared account revision changed", "busy legacy runtime":
				active := *app
				if tc.name == "shared account from another runtime" {
					active.Paths.RuntimeDir = t.TempDir()
					app.Paths.RuntimeDir = t.TempDir()
					worker, err := app.acquireNamedLock(automaticClaudeWatchLock, reloginWatchBusy)
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(worker.Release)
				}
				lifecycle, err := active.acquireIsolationLifecycleReaders([]string{constants.ToolClaude})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { releaseLocks(lifecycle) })
				lease, err := active.acquireNamedSharedLock(claudeSharedRunLockName(capture.Name), claudeSharedRunBusy, capture.Name)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { lease.Release() })
				if tc.name != "busy legacy runtime" {
					native, err := active.acquireClaudeNativeLease(t.Context(), capture.Name, tc.name != "busy account", false)
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { native.Release() })
				}
			case "busy browser":
				lease, err := app.acquireNamedLock(claudeBrowserLoginLock, claudeBrowserLoginBusy)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { lease.Release() })
			case "no selected store":
				if err := os.Remove(selector); err != nil {
					t.Fatal(err)
				}
			case "private credential file":
				writeFile(t, filepath.Join(home, ".credentials.json"), "private login")
			case "private appearance preference":
				settings := filepath.Join(home, claudeRunConfigName)
				original := strings.TrimSuffix(readFile(t, settings), "}")
				writeFile(t, settings, original+`,"theme":"light"}`)
			case "authentication override":
				writeFile(t, filepath.Join(home, "settings.json"), `{"env":{"ANTHROPIC_API_KEY":"fixture"}}`)
			}
			originalProbe, originalStatus := probeClaudeLoginRevision, runner.RunLeasedStdioToCompletion
			t.Cleanup(func() { probeClaudeLoginRevision, runner.RunLeasedStdioToCompletion = originalProbe, originalStatus })
			probeClaudeLoginRevision = func(pinned *App, ctx context.Context, configured, name, owner string) (keychain.LoginItemRevision, error) {
				if tc.wantCalls == 0 || configured != app.Paths.DataDir || name != capture.Name || owner == "" ||
					owner != pinned.claudeDeadlineOwner(ctx, capture, home) {
					t.Fatal("unexpected revision lookup")
				}
				return revision, nil
			}
			calls := 0
			runner.RunLeasedStdioToCompletion = claudeGuardedFake(t, func(ctx context.Context, binary, dir string, env, args []string, exchange func(io.WriteCloser, io.Reader) error) error {
				calls++
				if binary != "/fixture/claude" || dir != home || !slices.Equal(args, []string{"auth", "status", "--json"}) ||
					!slices.Contains(env, "CLAUDE_CONFIG_DIR="+home) {
					t.Fatalf("unexpected provider call: %s %q", binary, args)
				}
				if _, bounded := ctx.Deadline(); !bounded {
					t.Fatal("auth status had no deadline")
				}
				switch tc.name {
				case "profile appears during observation":
					if !app.provisionDedicatedChromeSelection(t.Context(), capture.Tool, capture.Name) {
						t.Fatal("could not prepare the dedicated profile")
					}
					profile := app.reloginChromeProfile(capture.Tool, capture.Name)
					writeFile(t, filepath.Join(dedicatedChromeRoot(app.Paths, profile.dedicatedID), "Default", "Preferences"), "{}")
				case "revision changed", "shared account revision changed":
					revision.Identity[0]++
				case "selector republished":
					writeFile(t, selector+".next", fixtureClaudeNativeStoreName+"\n")
					if err := os.Rename(selector+".next", selector); err != nil {
						t.Fatal(err)
					}
				case "consent withdrawn":
					consented = false
				case "clock moved backward":
					now = now.Add(-time.Second)
				}
				raw, err := json.Marshal(map[string]any{
					"loggedIn": true, "authMethod": "claude.ai", "apiProvider": "firstParty", "subscriptionType": "fixture",
					"configDirectory": home, "loginExpiresAt": deadline,
				})
				if err != nil {
					t.Fatal(err)
				}
				reader, writer := io.Pipe()
				defer reader.Close()
				defer writer.Close()
				return exchange(writer, bytes.NewReader(raw))
			})
			code, stdout, stderr := captureBoth(t, func() int {
				return exitOf(scheduledClaudeBrowserPass(t.Context(), app, func() bool { return consented }))
			})
			mustExit(t, constants.ExitOK, code, stdout+stderr)
			if calls != tc.wantCalls || stdout != "" || stderr != "" {
				t.Fatalf("got %d auth status calls, stdout %q, stderr %q", calls, stdout, stderr)
			}
			receipt := filepath.Join(root, claudeDeadlineFile)
			if tc.wantReceipt {
				obs := app.readClaudeLoginObservation(t.Context(), capture, now)
				if obs == nil || obs.State != constants.ClaudeLoginDated || !obs.LatestExpiresAt.Equal(deadline) {
					t.Fatalf("deadline observation = %+v", obs)
				}
			} else if _, err := os.Lstat(receipt); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("an unverified observation changed the receipt: %v", err)
			}
			if tc.name != "no selected store" && readFile(t, selector) != fixtureClaudeNativeStoreName+"\n" {
				t.Fatal("the selected login was changed")
			}
			if retries, err := app.readWatchRetries(t.Context(), reloginWatchBrowserFile); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("a deadline observation touched browser reservations: %+v, %v", retries, err)
			}
			if tc.name == "shared account" {
				// A login in use keeps its deadline in the check record.
				record := app.readAutomaticChecks(t.Context(), constants.ToolClaude)
				if len(record.Accounts) != 1 || !record.Accounts[0].LoginExpiresAt.Equal(deadline) {
					t.Fatalf("check record of a login in use = %+v", record)
				}
			}
			if tc.name == "no profile" {
				// A second pass overwrites the account's row instead of adding one.
				checkClaudePassRecord(t, app, capture.Name, now, deadline)
				now = now.Add(time.Minute)
				if err := scheduledClaudeBrowserPass(t.Context(), app, func() bool { return true }); err != nil {
					t.Fatal(err)
				}
				checkClaudePassRecord(t, app, capture.Name, now, deadline)
			}
		})
	}
}

// checkClaudePassRecord requires the check record to hold one row: the
// account's not-due login, due within the browser lead time without a profile.
func checkClaudePassRecord(t *testing.T, app *App, name string, checked, expires time.Time) {
	t.Helper()
	record := app.readAutomaticChecks(t.Context(), constants.ToolClaude)
	want := []automaticAccountCheck{{
		Account: name, CheckedAt: checked.UTC(), Result: constants.ReloginWatchNotDue,
		Reason: constants.ReloginAutomaticBrowserProfileNotReady, LoginExpiresAt: expires.UTC(),
	}}
	if !slices.EqualFunc(record.Accounts, want, func(a, b automaticAccountCheck) bool {
		return a.Account == b.Account && a.CheckedAt.Equal(b.CheckedAt) && a.Result == b.Result &&
			a.Reason == b.Reason && a.LoginExpiresAt.Equal(b.LoginExpiresAt)
	}) || record.JobStoppedReason != "" {
		t.Fatalf("check record = %+v, want %+v", record, want)
	}
}

func TestScheduledClaudeBrowserUsesOfficialDeadlineAndKeepsPending(t *testing.T) {
	stubClaudeDeadlineRevisionFromSelected(t)
	stubChromeForeground(t, func(context.Context, string, string, func(context.Context) bool) bool {
		t.Fatal("scheduled renewal requested Chrome foreground")
		return false
	})
	t.Chdir(t.TempDir())
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app := testAppAtHome(home, nil)
	app.Env.GOOS = "darwin"
	app.Env.LookPath = managedClaudeFixtureLookPath
	const name = "main"
	const email = "you@example.com"
	record := claudeOAuthAccount("fixture-user", email)
	capture := account.Account{
		Tool: constants.ToolClaude, Name: name, Identity: email,
		CapturedAt: app.Now(), ClaudeIdentityDigest: claude.OAuthIdentityDigest([]byte(record)),
	}
	if err := account.Save(app.Paths.AccountDir(capture.Tool, name), capture); err != nil {
		t.Fatal(err)
	}
	if !app.provisionDedicatedChromeSelection(t.Context(), capture.Tool, name) {
		t.Fatal("could not prepare the dedicated profile")
	}
	profile := app.reloginChromeProfile(capture.Tool, name)
	writeFile(t, filepath.Join(dedicatedChromeRoot(app.Paths, profile.dedicatedID), "Default", "Preferences"), "{}")
	root := claudeNativeStoreRoot(app.Paths.ClaudeSharedRunDir(name))
	selected := filepath.Join(root, fixtureClaudeNativeStoreName)
	writeFile(t, filepath.Join(root, claudeNativeSelectorName), fixtureClaudeNativeStoreName+"\n")
	writeFile(t, filepath.Join(selected, ".claude.json"), `{"oauthAccount":`+record+`}`)

	originalRevision := keychain.LoginItemRevision{Identity: [32]byte{1}, Modified: app.Now().Add(-time.Hour).Truncate(time.Second)}
	revision := originalRevision
	allowRevision := true
	savedReader := selectedClaudeBrowserRevision
	t.Cleanup(func() { selectedClaudeBrowserRevision = savedReader })
	selectedClaudeBrowserRevision = func(_ context.Context, _ *App, candidate string) (keychain.LoginItemRevision, error) {
		if !allowRevision {
			t.Fatal("unrequested Keychain revision lookup")
		}
		if candidate != selected {
			t.Fatal("observed revision for the wrong store")
		}
		return revision, nil
	}
	const approval = "https://claude.ai/oauth/authorize?state=first&redirect_uri=http%3A%2F%2F127.0.0.1%3A1455%2Fcallback"
	starts := stubHeadlessReloginTimeout(t, approval, os.ErrDeadlineExceeded, true)
	var authStatusCalls, loginAttempts int
	var failStage bool
	var candidates []string
	stage := func(ctx context.Context, _ string, _ adapter.Env, candidate string, open func(context.Context, string) error) (claude.BrowserLoginIdentity, func(context.Context) error, error) {
		loginAttempts++
		if failStage {
			return claude.BrowserLoginIdentity{}, nil, os.ErrInvalid
		}
		candidates = append(candidates, candidate)
		if err := adapter.CheckBrowserLoginAuthorization(ctx); err != nil {
			t.Fatalf("authorization rejected the selected store: %v", err)
		}
		if err := open(ctx, approval); !errors.Is(err, errScheduledBrowserApproval) {
			t.Fatalf("expected headless user handoff: %v", err)
		}
		return claude.BrowserLoginIdentity{}, nil, os.ErrInvalid
	}
	for _, tc := range []struct {
		label     string
		allowed   bool
		deadline  time.Time
		want      string
		offset    time.Duration
		failStage bool
	}{
		{"no consent", false, app.Now(), constants.ReloginWatchNotDue, 0, false},
		{"deadline absent", true, time.Time{}, constants.ReloginWatchNotDue, -time.Second, false},
		{"fresh login", true, app.Now().Add(30 * 24 * time.Hour), constants.ReloginWatchNotDue, 0, false},
		{"temporary client start failure", true, app.Now().Add(time.Hour), constants.ReloginWatchUnavailable, 0, true},
		{"cooldown still active", true, app.Now().Add(time.Hour), constants.ReloginWatchRetryLater, time.Minute, false},
		{"retry after cooldown", true, app.Now().Add(time.Hour), constants.ReloginWatchReloginNeeded, time.Hour, false},
		{"restart", true, app.Now().Add(time.Hour), constants.ReloginWatchReloginNeeded, 2 * time.Hour, false},
	} {
		t.Run(tc.label, func(t *testing.T) {
			statusCallsBefore := authStatusCalls
			worker := testAppAtHome(home, nil)
			worker.Now = func() time.Time { return app.Now().Add(tc.offset) }
			failStage = tc.failStage
			worker.Env.GOOS = "darwin"
			worker.Env.LookPath = managedClaudeFixtureLookPath
			schedule := &claudeBrowserSchedule{
				configuredData: worker.Paths.DataDir,
				capture:        capture,
				allowed:        func(context.Context) bool { return tc.allowed },
				observe: func(ctx context.Context, binary string, _ adapter.Env, configDir string, check func(context.Context) error) (claude.LoginDeadline, error) {
					authStatusCalls++
					if binary != "/fixture/claude" || configDir != selected {
						t.Fatal("observed status for the wrong store")
					}
					return claude.LoginDeadline{Reported: true, Latest: tc.deadline}, check(ctx)
				},
			}
			ctx, stages := recordOperationStages(t.Context())
			err := worker.reloginManagedClaudeWithSchedule(ctx, name, stage, false, schedule)
			if len(*stages) != 0 {
				t.Fatalf("the scheduled login reported foreground approval stages: %v", *stages)
			}
			wantCalls := 0
			if tc.allowed {
				wantCalls = 1
			}
			if calls := authStatusCalls - statusCallsBefore; calls != wantCalls {
				t.Fatalf("auth status calls = %d, want %d", calls, wantCalls)
			}
			if got := claudeScheduledBrowserStatus(err); got != tc.want {
				t.Fatalf("status = %q, want %q: %v", got, tc.want, err)
			}
			observation := worker.readClaudeLoginObservation(t.Context(), capture, worker.Now())
			switch tc.label {
			case "no consent":
				if observation == nil || observation.State != constants.ClaudeLoginNotObserved || observation.Reason != "" {
					t.Fatalf("observed a deadline without a status read: %+v", observation)
				}
			case "deadline absent", "fresh login":
				want := constants.ClaudeLoginDated
				if tc.deadline.IsZero() {
					want = constants.ClaudeLoginDateNotReported
				}
				if observation == nil || observation.State != want || observation.Reason != "" ||
					!observation.ObservedAt.Equal(worker.Now()) || !observation.LatestExpiresAt.Equal(tc.deadline) {
					t.Fatalf("scheduled observation = %+v", observation)
				}
				raw, err := json.Marshal(observation)
				if err != nil || strings.Contains(string(raw), "binding") || strings.Contains(string(raw), "fixture") || strings.Contains(string(raw), home) {
					t.Fatal("public observation contained private data", err)
				}
				if tc.label == "fresh login" {
					checkClaudeDeadlineReadModes(t, home, tc.deadline, &allowRevision)
					allowRevision = true
					reader := selectedClaudeBrowserRevision
					clock := worker.Now
					selectedClaudeBrowserRevision = func(ctx context.Context, app *App, home string) (keychain.LoginItemRevision, error) {
						worker.Now = func() time.Time { return clock().Add(-time.Hour) }
						return reader(ctx, app, home)
					}
					rollback := worker.readClaudeLoginObservation(t.Context(), capture, clock())
					worker.Now = clock
					selectedClaudeBrowserRevision = reader
					if rollback == nil || rollback.State != constants.ClaudeLoginUnverified || !rollback.ObservedAt.IsZero() ||
						!rollback.CheckStartedAt.IsZero() || !rollback.CheckedAt.IsZero() {
						t.Fatal("cached metadata lookup kept an observation after clock rollback", rollback)
					}
					atPublication := observation.forReport(clock().Add(-time.Hour), true)
					for _, undone := range []*claudeLoginObservation{rollback, atPublication} {
						raw, err := json.Marshal(undone.forReport(clock(), true))
						if err != nil || string(raw) != `{"state":"unverified","reason":"clock_reversed"}` {
							t.Fatalf("recovered publication ordered a rolled-back check: %s, %v", raw, err)
						}
						validateReport(t, string(raw), "login_observation")
					}
					allowRevision = true
					revision.Identity[0]++
					if changed := worker.readClaudeLoginObservation(t.Context(), capture, worker.Now()); changed == nil || changed.State != constants.ClaudeLoginUnverified {
						t.Fatal("a different item kept the confirmed date", changed)
					}
					revision = originalRevision
					revision.Modified = revision.Modified.Add(time.Second)
					if changed := worker.readClaudeLoginObservation(t.Context(), capture, worker.Now()); changed == nil || changed.State != constants.ClaudeLoginUnverified {
						t.Fatal("a modified item kept the confirmed date", changed)
					}
					revision = originalRevision
				}
			}
		})
	}
	if *starts != 1 || loginAttempts != 2 {
		t.Fatalf("unexpected calls: Chrome=%d login=%d", *starts, loginAttempts)
	}
	if _, err := os.Lstat(candidates[0]); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the unapproved candidate survived: %v", err)
	}
	if rows := app.pendingBrowserAccounts(t.Context(), constants.ToolClaude, ""); len(rows) != 1 || rows[0] != name {
		t.Fatalf("automatic status lost the Claude browser handoff: %v", rows)
	}
	next := 0
	report, err := app.checkReloginWatchMode(t.Context(), &next, nil, "")
	if err != nil || len(report.Accounts) != 1 || report.Accounts[0].Status != constants.ReloginWatchReloginNeeded {
		t.Fatalf("Claude browser handoff was not reported: %+v: %v", report, err)
	}
	other := capture
	other.Name = "side"
	if err := account.Save(app.Paths.AccountDir(other.Tool, other.Name), other); err != nil {
		t.Fatal(err)
	}
	if !app.provisionDedicatedChromeSelection(t.Context(), other.Tool, other.Name) {
		t.Fatal("could not prepare the other dedicated profile")
	}
	otherProfile := app.reloginChromeProfile(other.Tool, other.Name)
	writeFile(t, filepath.Join(dedicatedChromeRoot(app.Paths, otherProfile.dedicatedID), "Default", "Preferences"), "{}")
	otherRoot := claudeNativeStoreRoot(app.Paths.ClaudeSharedRunDir(other.Name))
	writeFile(t, filepath.Join(otherRoot, claudeNativeSelectorName), fixtureClaudeNativeStoreName+"\n")
	writeFile(t, filepath.Join(otherRoot, fixtureClaudeNativeStoreName, ".claude.json"), `{"oauthAccount":`+record+`}`)
	if status := app.reserveWatchBrowser(t.Context(), other.Tool, other.Name, claudeWatchBrowserTarget(otherProfile, filepath.Join(otherRoot, fixtureClaudeNativeStoreName), originalRevision)); status != "" {
		t.Fatal("could not reserve the other browser handoff", status)
	}
	// The revision reader above fails if a named preview accesses the other login.
	preview := app.reloginPreview(t.Context(), capture.Tool, name, reloginTarget{scope: constants.ReloginScopeSharedRun})
	if preview.ChromeProfile == nil || !preview.ChromeProfile.ApprovalPending {
		t.Fatal("the named preview lost its pending browser approval")
	}
	revision = originalRevision
	revision.Modified = revision.Modified.Add(time.Second)
	selectedReader := selectedClaudeBrowserRevision
	selectedClaudeBrowserRevision = func(ctx context.Context, app *App, candidate string) (keychain.LoginItemRevision, error) {
		if candidate == filepath.Join(otherRoot, fixtureClaudeNativeStoreName) {
			return keychain.LoginItemRevision{}, os.ErrNotExist
		}
		return selectedReader(ctx, app, candidate)
	}
	if rows := app.pendingBrowserAccounts(t.Context(), constants.ToolClaude, ""); len(rows) != 0 {
		t.Fatal("a replacement Keychain revision inherited the old browser handoff")
	}
	legacy := reloginReviewDigest(profile.dedicatedID, selected)
	if status := app.reserveWatchBrowser(t.Context(), constants.ToolClaude, name, legacy); status != "" {
		t.Fatal("could not set up a pre-upgrade browser reservation", status)
	}
	if rows := app.pendingBrowserAccounts(t.Context(), constants.ToolClaude, ""); len(rows) != 1 || rows[0] != name {
		t.Fatalf("the pre-upgrade browser handoff was lost: %v", rows)
	}
	selectedClaudeBrowserRevision = func(context.Context, *App, string) (keychain.LoginItemRevision, error) { return originalRevision, nil }
	latest := app.Now().Add(3 * time.Hour)
	receipt := filepath.Join(root, claudeDeadlineFile)
	writeFile(t, filepath.Join(otherRoot, claudeDeadlineFile), readFile(t, receipt))
	if copied := app.readClaudeLoginObservation(t.Context(), other, latest); copied == nil || copied.State != constants.ClaudeLoginUnverified {
		t.Fatal("another registered selection inherited the receipt", copied)
	}
	selector := filepath.Join(root, claudeNativeSelectorName)
	replacement := selector + ".next"
	writeFile(t, replacement, fixtureClaudeNativeStoreName+"\n")
	if err := os.Rename(replacement, selector); err != nil {
		t.Fatal(err)
	}
	if changed := app.readClaudeLoginObservation(t.Context(), capture, latest); changed == nil || changed.State != constants.ClaudeLoginUnverified {
		t.Fatal("a new selector publication reused the old observation", changed)
	}
	selectedClaudeBrowserRevision = func(context.Context, *App, string) (keychain.LoginItemRevision, error) {
		t.Fatal("unsafe receipt reached the Keychain")
		return keychain.LoginItemRevision{}, os.ErrInvalid
	}
	if err := os.Link(receipt, receipt+".other"); err != nil {
		t.Fatal(err)
	}
	if changed := app.readClaudeLoginObservation(t.Context(), capture, latest); changed == nil || changed.State != constants.ClaudeLoginUnverified {
		t.Fatal("hard-linked receipt was accepted", changed)
	}
}

func checkClaudeDeadlineReadModes(t *testing.T, home string, deadline time.Time, allowRevision *bool) {
	t.Helper()
	// This account has a managed selection but is not globally active.
	ordinary := testAppAtHome(home, nil)
	ordinary.Env.GOOS = "darwin"
	*allowRevision = true
	for _, listing := range []func(context.Context, *App, commonOpts) int{runLs, runLsAccount} {
		code, stdout, stderr := captureBoth(t, func() int {
			return listing(t.Context(), ordinary, commonOpts{Format: formatJSON})
		})
		var listed lsReport
		if code != 0 || json.Unmarshal([]byte(stdout), &listed) != nil || len(listed.Accounts) != 1 {
			t.Fatalf("ordinary listing: %s %s", stdout, stderr)
		}
		row := listed.Accounts[0]
		if row.Active || row.SharedLoginObservation == nil || !row.SharedLoginObservation.LatestExpiresAt.Equal(deadline) ||
			!row.SharedLoginObservation.CheckedAt.IsZero() {
			t.Fatalf("ordinary listing lost the inactive account's shared deadline: %s", stdout)
		}
	}
	tool, code := parseLsRequest(lsFlags{}, []string{constants.ToolClaude})
	mustExit(t, constants.ExitOK, code, "")
	listTool := func(ctx context.Context, app *App, opts commonOpts) int {
		return runLsRequest(ctx, app, opts, tool)
	}
	for _, list := range []func(context.Context, *App, commonOpts) int{runLsAccount, listTool} {
		code, stdout, stderr := captureBoth(t, func() int {
			return list(t.Context(), ordinary, commonOpts{Format: formatText, NoColor: true})
		})
		if code != 0 || !strings.Contains(stdout, "(managed launch)") || !strings.Contains(stdout, deadline.Local().Format("2006-01-02 15:04")) {
			t.Fatalf("text inventory omitted the shared deadline: %s %s", stdout, stderr)
		}
	}
	*allowRevision = false
	code, stdout, stderr := captureBoth(t, func() int {
		return listTool(t.Context(), ordinary, commonOpts{Format: formatJSON})
	})
	if code != 0 || strings.Contains(stdout, "shared_config_login_observation") {
		t.Fatalf("tool JSON unexpectedly observed the managed deadline: %s %s", stdout, stderr)
	}
	for _, version := range []string{"", "1", "2"} {
		optIn := version != ""
		env := map[string]string{}
		if optIn {
			env[constants.ClaudeLoginObservationEnv] = version
		}
		viewer := testAppAtHome(home, env)
		viewer.Env.GOOS = "darwin"
		*allowRevision = optIn
		code, stdout, stderr := captureBoth(t, func() int {
			return runLsAccountWithUsage(t.Context(), viewer, commonOpts{Format: formatJSON}, true)
		})
		var listed lsReport
		if code != 0 || json.Unmarshal([]byte(stdout), &listed) != nil || len(listed.Accounts) != 1 || listed.Accounts[0].Active ||
			(listed.Accounts[0].SharedLoginObservation != nil) != optIn {
			t.Fatalf("cached JSON inventory opt-in %t: %s %s", optIn, stdout, stderr)
		}
		list := listed.Accounts
		if optIn && list[0].SharedLoginObservation.CheckedAt.IsZero() == (version == "2") {
			t.Fatal("cached listing returned the wrong timing contract for version", version)
		}
		*allowRevision = false
		code, stdout, stderr = captureBoth(t, func() int {
			return runLsAccountWithUsage(t.Context(), viewer, commonOpts{}, true)
		})
		mustExit(t, constants.ExitOK, code, stdout+stderr)
		local, err := viewer.localQuotaSnapshot(t.Context(), nil)
		if err != nil || len(local.Accounts) != 1 || local.Accounts[0].SharedLoginObservation != nil {
			t.Fatal("local-only watch reported a current Keychain observation", err)
		}
		if optIn && !list[0].SharedLoginObservation.LatestExpiresAt.Equal(deadline) {
			t.Fatal("cached inventory lost the inactive account's official deadline")
		}
		if optIn {
			for _, trial := range []quotaFlags{
				{includeLocalUsage: true, codexLiveFile: true},
				{includeLocalUsage: true, codexSharedFile: "side", fullInventory: true},
			} {
				ticks := make(chan time.Time)
				close(ticks)
				code, stdout := captureStdout(t, func() int {
					return runQuotaWatchWithUsage(t.Context(), viewer, commonOpts{Format: formatJSON}, ticks, trial, nil)
				})
				if code != 0 || strings.Contains(stdout, "shared_config_login_observation") {
					t.Fatal("Codex file trial collected a Claude deadline", code)
				}
			}
			collector := newQuotaCollector(viewer)
			collector.reportClaudeDeadline = true
			complete, _, err := collector.tickWithUsage(t.Context(), true, func(baseline quotaSnapshot) error {
				if len(baseline.Accounts) != 1 || baseline.Accounts[0].SharedLoginObservation != nil {
					t.Fatal("baseline acquired a deadline observation")
				}
				*allowRevision = true
				return nil
			})
			if err != nil || len(complete.Accounts) != 1 || complete.Accounts[0].SharedLoginObservation == nil ||
				!complete.Accounts[0].SharedLoginObservation.LatestExpiresAt.Equal(deadline) {
				t.Fatal("scheduled watch lost the official deadline", err)
			}
			*allowRevision = false
			projection, _, err := collector.collectUsage(t.Context(), true, true, nil)
			if err != nil || len(projection.Accounts) != 1 || projection.Accounts[0].SharedLoginObservation != nil {
				t.Fatal("stdin gap refresh acquired a deadline observation", err)
			}
		}
	}
}
