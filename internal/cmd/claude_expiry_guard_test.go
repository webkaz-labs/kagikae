package cmd

import (
	"context"
	"errors"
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
	"github.com/webkaz-labs/kagikae/internal/state"
)

const fixtureOldClaudeNativeStoreName = "store-fedcba9876543210fedcba9876543210"

// A signed-out status records a rejection, and so starts the browser
// re-login, only with a named configuration directory, an unchanged revision
// and a revision newer than kae last recorded (docs/CLI.md § Automatic login
// maintenance).
func TestScheduledClaudeSignOutRecordsARejectionOnlyWithEvidence(t *testing.T) {
	revision := keychain.LoginItemRevision{Identity: [32]byte{1}, Modified: time.Date(2026, 6, 11, 0, 0, 0, 0, time.UTC)}
	for _, tc := range []struct {
		name     string
		err      error
		recorded *time.Time // the latest recorded revision time, nil for none
		rejected bool
	}{
		{name: "older recorded revision", err: claude.ErrSignedOut, recorded: new(revision.Modified.Add(-time.Hour)), rejected: true},
		{name: "no recorded revision", err: claude.ErrSignedOut},
		{name: "same recorded revision", err: claude.ErrSignedOut, recorded: new(revision.Modified)},
		{name: "configuration directory not named", err: claude.ErrSignedOutUnconfirmed, recorded: new(revision.Modified.Add(-time.Hour))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, capture, home, stage, attempts := scheduledClaudeBrowserFixture(t, revision)
			if tc.recorded != nil {
				app.noteClaudeManagedRevision(capture.Name, home, constants.ClaudeRevisionObserverWatch,
					keychain.LoginItemRevision{Identity: revision.Identity, Modified: *tc.recorded})
			}
			schedule := &claudeBrowserSchedule{
				configuredData: app.Paths.DataDir, capture: capture,
				allowed: func(context.Context) bool { return true },
				observe: func(ctx context.Context, _ string, _ adapter.Env, _ string, check func(context.Context) error) (claude.LoginDeadline, error) {
					if err := check(ctx); err != nil {
						t.Fatal(err)
					}
					return claude.LoginDeadline{}, tc.err
				},
			}
			status := claudeScheduledBrowserStatus(app.reloginManagedClaudeWithSchedule(t.Context(), capture.Name, stage, false, schedule))
			owner := app.claudeDeadlineOwner(t.Context(), capture, home)
			recorded := app.claudeLoginRejected(capture.Name, owner, revision)
			observed := claudePassObservation{rejected: schedule.observed.rejected, signedOutUnverified: schedule.observed.signedOutUnverified}
			check := claudeAutomaticCheck(capture.Name, status, observed, app.Now())
			if tc.rejected {
				if status != constants.ReloginWatchReloginNeeded || !recorded || *attempts != 1 || check.Reason != constants.ReloginAutomaticLoginRejected {
					t.Fatalf("status %s, recorded %v, attempts %d, check %+v", status, recorded, *attempts, check)
				}
				return
			}
			if status != constants.ReloginWatchUnavailable || recorded || *attempts != 0 || check.Reason != constants.ReloginAutomaticSignedOutUnverified {
				t.Fatalf("status %s, recorded %v, attempts %d, check %+v", status, recorded, *attempts, check)
			}
			_, text := captureStdout(t, func() int { printAutomaticChecks(constants.ToolClaude, []automaticAccountCheck{check}); return 0 })
			if !strings.Contains(text, "Claude Code reported the login of claude/main signed out, which kae could not confirm; to sign in again, run: kae relogin claude main") {
				t.Fatalf("status text: %q", text)
			}
		})
	}
}

// scheduledClaudeBrowserFixture prepares a selected managed login of main with
// a ready dedicated profile, Keychain revision lookups that answer revision,
// and a stage that counts browser attempts, each ending at the user handoff.
func scheduledClaudeBrowserFixture(t *testing.T, revision keychain.LoginItemRevision) (*App, account.Account, string, func(context.Context, string, adapter.Env, string, func(context.Context, string) error) (claude.BrowserLoginIdentity, func(context.Context) error, error), *int) {
	t.Helper()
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
	record := claudeOAuthAccount("fixture-user", "you@example.com")
	capture := account.Account{
		Tool: constants.ToolClaude, Name: "main", Identity: "you@example.com",
		CapturedAt: app.Now(), ClaudeIdentityDigest: claude.OAuthIdentityDigest([]byte(record)),
	}
	if err := account.Save(app.Paths.AccountDir(capture.Tool, capture.Name), capture); err != nil {
		t.Fatal(err)
	}
	if !app.provisionDedicatedChromeSelection(t.Context(), capture.Tool, capture.Name) {
		t.Fatal("could not prepare the dedicated profile")
	}
	profile := app.reloginChromeProfile(capture.Tool, capture.Name)
	writeFile(t, filepath.Join(dedicatedChromeRoot(app.Paths, profile.dedicatedID), "Default", "Preferences"), "{}")
	root := claudeNativeStoreRoot(app.Paths.ClaudeSharedRunDir(capture.Name))
	selected := filepath.Join(root, fixtureClaudeNativeStoreName)
	writeFile(t, filepath.Join(root, claudeNativeSelectorName), fixtureClaudeNativeStoreName+"\n")
	writeFile(t, filepath.Join(selected, ".claude.json"), `{"oauthAccount":`+record+`}`)
	savedReader := selectedClaudeBrowserRevision
	t.Cleanup(func() { selectedClaudeBrowserRevision = savedReader })
	selectedClaudeBrowserRevision = func(context.Context, *App, string) (keychain.LoginItemRevision, error) { return revision, nil }
	const approval = "https://claude.ai/oauth/authorize?state=first&redirect_uri=http%3A%2F%2F127.0.0.1%3A1455%2Fcallback"
	stubHeadlessReloginTimeout(t, approval, os.ErrDeadlineExceeded, true)
	attempts := new(int)
	stage := func(ctx context.Context, _ string, _ adapter.Env, _ string, open func(context.Context, string) error) (claude.BrowserLoginIdentity, func(context.Context) error, error) {
		*attempts++
		if err := open(ctx, approval); !errors.Is(err, errScheduledBrowserApproval) {
			t.Fatalf("expected headless user handoff: %v", err)
		}
		return claude.BrowserLoginIdentity{}, nil, os.ErrInvalid
	}
	return app, capture, selected, stage, attempts
}

// The pass compares the generation the user settings and the real-home
// record name with the selected one, and changes neither.
func TestClaudeReferenceStaleComparesTheSettingsWithTheSelection(t *testing.T) {
	app, capture, home := selectedClaudeDeadlineFixture(t)
	old := filepath.Join(filepath.Dir(home), fixtureOldClaudeNativeStoreName)
	settings := app.claudeUserSettingsPath()
	setRecord := func(loginDir string) {
		t.Helper()
		if _, err := app.mutateState(func(st *state.State) {
			st.ClaudeManagedBindings = map[string]state.ClaudeManagedBinding{
				constants.ClaudeManagedBindingRealHome: {Account: capture.Name, LoginDir: loginDir},
			}
		}); err != nil {
			t.Fatal(err)
		}
	}
	setSettings := func(dir string) {
		t.Helper()
		writeFile(t, settings, `{"env":{"`+claude.EnvSecureStorageDir+`":"`+dir+`"}}`)
	}
	if app.claudeReferenceStale(capture.Name) {
		t.Fatal("no reference reported stale")
	}
	setRecord(home)
	setSettings(home)
	if app.claudeReferenceStale(capture.Name) {
		t.Fatal("a reference to the selected generation reported stale")
	}
	if app.claudeReferenceStale("side") {
		t.Fatal("another account reported stale")
	}
	setSettings(old)
	before := readFile(t, settings)
	if !app.claudeReferenceStale(capture.Name) {
		t.Fatal("settings naming the earlier generation were not reported")
	}
	if readFile(t, settings) != before {
		t.Fatal("the check changed the settings")
	}
	setSettings(home)
	setRecord(old)
	if !app.claudeReferenceStale(capture.Name) {
		t.Fatal("a record naming the earlier generation was not reported")
	}
	// A stale reference hides the selected generation's deadline.
	check := claudeAutomaticCheck(capture.Name, constants.ReloginWatchNotDue,
		claudePassObservation{expires: app.Now().Add(24 * time.Hour), profileNotReady: true, referenceStale: true}, app.Now())
	if check.Reason != constants.ReloginAutomaticReferenceStale || !check.LoginExpiresAt.IsZero() {
		t.Fatalf("check = %+v", check)
	}
	_, text := captureStdout(t, func() int { printAutomaticChecks(constants.ToolClaude, []automaticAccountCheck{check}); return 0 })
	if !strings.Contains(text, "The Claude user settings still name an earlier login of claude/main than the selected one; to point them at the selected login, run: kae use claude main") {
		t.Fatalf("status text: %q", text)
	}
}

func TestClaudeStatuslineLoginNote(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	fresh := now.Add(-2 * time.Minute)
	stale := now.Add(-time.Hour)
	soon := now.Add(3 * 24 * time.Hour)
	later := now.Add(20 * 24 * time.Hour)
	const relogin = "run kae relogin claude main"
	for _, tc := range []struct {
		name   string
		plist  bool
		checks []automaticAccountCheck
		stop   bool
		awake  time.Duration // how long the machine has been awake; 0 unknown
		want   string
	}{
		{name: "fine", plist: true, checks: []automaticAccountCheck{{Account: "main", CheckedAt: fresh, Result: constants.ReloginWatchNotDue, LoginExpiresAt: later}}, awake: 24 * time.Hour},
		{name: "job disabled", checks: []automaticAccountCheck{{Account: "main", CheckedAt: fresh, Result: constants.ReloginWatchReloginNeeded}}},
		{
			name: "approval waits", plist: true, checks: []automaticAccountCheck{{Account: "main", CheckedAt: fresh, Result: constants.ReloginWatchReloginNeeded, Reason: constants.ReloginAutomaticLoginRejected}},
			want: "main re-login awaits your approval; " + relogin,
		},
		{
			name: "rejected", plist: true, checks: []automaticAccountCheck{{Account: "main", CheckedAt: fresh, Result: constants.ReloginWatchRetryLater, Reason: constants.ReloginAutomaticLoginRejected}},
			want: "main login is no longer valid; " + relogin,
		},
		{
			name: "maybe signed out", plist: true, checks: []automaticAccountCheck{{Account: "main", CheckedAt: fresh, Result: constants.ReloginWatchUnavailable, Reason: constants.ReloginAutomaticSignedOutUnverified}},
			want: "main login may be signed out; " + relogin,
		},
		{
			name: "settings stale", plist: true, checks: []automaticAccountCheck{{Account: "main", CheckedAt: fresh, Result: constants.ReloginWatchNotDue, Reason: constants.ReloginAutomaticReferenceStale}},
			want: "Claude settings name the previous login of main; run kae use claude main",
		},
		{
			name: "ends soon", plist: true, checks: []automaticAccountCheck{{Account: "main", CheckedAt: fresh, Result: constants.ReloginWatchNotDue, LoginExpiresAt: soon}},
			want: "main login ends " + soon.Local().Format(time.DateOnly) + "; " + relogin,
		},
		{name: "another account's row", plist: true, checks: []automaticAccountCheck{{Account: "side", CheckedAt: fresh, Result: constants.ReloginWatchReloginNeeded}}, awake: 24 * time.Hour},
		{
			name: "recorded stop", plist: true, checks: []automaticAccountCheck{{Account: "main", CheckedAt: fresh, Result: constants.ReloginWatchNotDue}}, stop: true,
			want: "automatic re-login has stopped; " + relogin,
		},
		{
			name: "no pass while awake", plist: true, checks: []automaticAccountCheck{{Account: "main", CheckedAt: stale, Result: constants.ReloginWatchNotDue, LoginExpiresAt: later}}, awake: 24 * time.Hour,
			want: "automatic re-login has stopped; " + relogin,
		},
		{name: "another account passed recently", plist: true, checks: []automaticAccountCheck{
			{Account: "main", CheckedAt: stale, Result: constants.ReloginWatchNotDue}, {Account: "side", CheckedAt: fresh, Result: constants.ReloginWatchNotDue},
		}, awake: 24 * time.Hour},
		{name: "woke recently", plist: true, checks: []automaticAccountCheck{{Account: "main", CheckedAt: stale, Result: constants.ReloginWatchNotDue}}, awake: 5 * time.Minute},
		{name: "wake time unknown", plist: true, checks: []automaticAccountCheck{{Account: "main", CheckedAt: stale, Result: constants.ReloginWatchNotDue}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			saved := machineAwakeSince
			t.Cleanup(func() { machineAwakeSince = saved })
			machineAwakeSince = func() time.Time {
				if tc.awake == 0 {
					return time.Time{}
				}
				return now.Add(-tc.awake)
			}
			for _, name := range []string{"main", "side"} {
				mkdirs(t, app.Paths.AccountDir(constants.ToolClaude, name))
			}
			app.recordAutomaticChecks(t.Context(), constants.ToolClaude, []string{"main", "side"}, tc.checks)
			if tc.stop {
				app.Now = func() time.Time { return now }
				app.recordAutomaticStop(t.Context(), constants.ToolClaude, constants.ReloginAutomaticStopBindingStale)
			}
			if tc.plist {
				plist := newAutomaticClaudeAgent(app.Env.Home).path
				writeFile(t, plist, "<plist/>")
				if err := os.Chtimes(plist, stale, stale); err != nil {
					t.Fatal(err)
				}
			}
			if got := claudeStatuslineLoginNote(t.Context(), app.Paths, app.Env.Home, "main", now); got != tc.want {
				t.Fatalf("note = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestClaudeStatuslineUsesManagedLogin(t *testing.T) {
	app := testApp(t, nil)
	env := adapter.Env{Home: app.Env.Home, Getenv: func(string) string { return "" }}
	settings := filepath.Join(env.Home, ".claude", claudeUserSettingsName)
	managed := filepath.Join(claudeNativeStoreRoot(app.Paths.ClaudeSharedRunDir("main")), fixtureClaudeNativeStoreName)
	mkdirs(t, managed)
	for _, tc := range []struct {
		scope    string
		settings string
		want     bool
	}{
		{scope: constants.ClaudeLaunchScopeTemporaryShared, want: true},
		{scope: constants.ClaudeLaunchScopeManagedLogin, want: true},
		{scope: constants.ClaudeLaunchScopeAccountStore},
		{scope: constants.ClaudeLaunchScopeUnmanaged},
		{scope: constants.ClaudeLaunchScopeDirectShared},
		{scope: constants.ClaudeLaunchScopeDirectShared, settings: `{"env":{"` + claude.EnvSecureStorageDir + `":"` + managed + `"}}`, want: true},
		{scope: constants.ClaudeLaunchScopeDirectShared, settings: `{"env":{"` + claude.EnvSecureStorageDir + `":"/elsewhere/store"}}`},
	} {
		if tc.settings != "" {
			writeFile(t, settings, tc.settings)
		} else {
			_ = os.Remove(settings)
		}
		if got := claudeStatuslineUsesManagedLogin(app.Paths, env, tc.scope); got != tc.want {
			t.Errorf("scope %s, settings %q: %v", tc.scope, tc.settings, got)
		}
	}
}
