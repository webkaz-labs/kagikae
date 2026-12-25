package cmd

import (
	"context"
	"errors"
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
	"github.com/webkaz-labs/kagikae/internal/state"
	"github.com/webkaz-labs/kagikae/internal/testutil/runnertest"
)

// recordClaudeLoginRejection stores a rejection of name bound to owner and revision.
func recordClaudeLoginRejection(t *testing.T, app *App, name, owner string, revision keychain.LoginItemRevision) {
	t.Helper()
	if _, err := app.mutateState(func(st *state.State) {
		st.ClaudeRenewalRejections = map[string]state.ClaudeRenewalRejection{name: {
			At: app.Now().UTC(), IdentityDigest: "fixture", Binding: claudeLoginRejectedBinding(owner, revision),
		}}
	}); err != nil {
		t.Fatal(err)
	}
}

func TestClaudeLoginObservationShowsARejectionUntilTheLoginChanges(t *testing.T) {
	app, capture, home := selectedClaudeDeadlineFixture(t)
	revision := keychain.LoginItemRevision{Identity: [32]byte{1}, Modified: app.Now().Add(-time.Minute).Truncate(time.Second)}
	previous := probeClaudeLoginRevision
	t.Cleanup(func() { probeClaudeLoginRevision = previous })
	probeClaudeLoginRevision = func(*App, context.Context, string, string, string) (keychain.LoginItemRevision, error) {
		return revision, nil
	}
	pinned, err := app.withCanonicalClaudeData(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	owner := pinned.claudeDeadlineOwner(t.Context(), capture, home)
	if owner == "" {
		t.Fatal("fixture has no selected login owner")
	}
	recordClaudeLoginRejection(t, app, capture.Name, owner, revision)
	if got := app.readClaudeLoginObservation(t.Context(), capture, app.Now()); got == nil || got.State != constants.ClaudeLoginRejected {
		t.Fatalf("a rejected login was not shown: %+v", got)
	}
	items := []accountItem{{Tool: constants.ToolClaude, Account: capture.Name, SharedLoginObservation: &claudeLoginObservation{State: constants.ClaudeLoginRejected}}}
	if cell := managedLoginEstimateCell(items[0].SharedLoginObservation, app.Now()); cell != "No longer valid" {
		t.Fatalf("Login ends by cell = %q", cell)
	}
	if got := claudeLoginRejectedMessage(capture.Name).Error(); got != "The login of claude/main is no longer valid; to sign in again, run: kae relogin claude main" {
		t.Fatalf("message = %q", got)
	}
	// kae doctor and kae status name it with the same re-login, although no
	// directory is bound to the login. It is a warning, so the exit code stays.
	const line = "The login of claude/main is no longer valid; to sign in again, run: kae relogin claude main"
	useProc(app, &runnertest.SecurityFake{Stderr: "The specified item could not be found in the keychain.", Code: 44})
	app.Env.LookPath = func(string) (string, error) { return "", os.ErrNotExist }
	doctor := func(tool string) []adapter.Check {
		checks := []adapter.Check(buildDoctor(t.Context(), app, tool, doctorOptIns{}).Checks)
		return slices.DeleteFunc(checks, func(check adapter.Check) bool { return check.Code != constants.CheckManagedLoginRejected })
	}
	if found := doctor(""); len(found) != 1 || found[0].Status != constants.StatusWarn || found[0].Message.Error() != line ||
		!slices.Equal(found[0].ReloginCommand, []string{"kae", "relogin", "claude", "main"}) {
		t.Fatalf("doctor on a rejected login: %+v", found)
	}
	if found := doctor(constants.ToolCodex); len(found) != 0 {
		t.Fatalf("doctor codex named a Claude login: %+v", found)
	}
	status := func() string {
		_, out := captureStdout(t, func() int { return runStatus(t.Context(), app, commonOpts{Format: formatText}) })
		return out
	}
	if out := status(); strings.Count(out, line+"\n") != 1 {
		t.Fatalf("status on a rejected login: %q", out)
	}
	// A new sign-in rewrites the item; the rejection no longer applies.
	revision.Modified = revision.Modified.Add(time.Second)
	if found := doctor(""); len(found) != 0 || strings.Contains(status(), "no longer valid") {
		t.Fatalf("a rewritten login was still reported: %+v", found)
	}
	if got := app.readClaudeLoginObservation(t.Context(), capture, app.Now()); got != nil && got.State == constants.ClaudeLoginRejected {
		t.Fatal("a rewritten login stayed rejected")
	}
	revision.Modified = revision.Modified.Add(-time.Second)
	// Selecting a generation again publishes a new selection.
	selector := filepath.Join(filepath.Dir(home), claudeNativeSelectorName)
	writeFile(t, selector+".next", fixtureClaudeNativeStoreName+"\n")
	if err := os.Rename(selector+".next", selector); err != nil {
		t.Fatal(err)
	}
	if got := app.readClaudeLoginObservation(t.Context(), capture, app.Now()); got != nil && got.State == constants.ClaudeLoginRejected {
		t.Fatal("a newly selected login stayed rejected")
	}
}

func TestScheduledClaudeBrowserRenewsARejectedLoginBeforeItsDeadline(t *testing.T) {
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
	record := claudeOAuthAccount("fixture-user", "you@example.com")
	capture := account.Account{
		Tool: constants.ToolClaude, Name: name, Identity: "you@example.com",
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
	revision := keychain.LoginItemRevision{Identity: [32]byte{1}, Modified: app.Now().Add(-time.Hour).Truncate(time.Second)}
	savedReader := selectedClaudeBrowserRevision
	t.Cleanup(func() { selectedClaudeBrowserRevision = savedReader })
	selectedClaudeBrowserRevision = func(context.Context, *App, string) (keychain.LoginItemRevision, error) { return revision, nil }
	const approval = "https://claude.ai/oauth/authorize?state=first&redirect_uri=http%3A%2F%2F127.0.0.1%3A1455%2Fcallback"
	stubHeadlessReloginTimeout(t, approval, os.ErrDeadlineExceeded, true)
	attempts, observed := 0, 0
	stage := func(ctx context.Context, _ string, _ adapter.Env, _ string, open func(context.Context, string) error) (claude.BrowserLoginIdentity, func(context.Context) error, error) {
		attempts++
		if err := open(ctx, approval); !errors.Is(err, errScheduledBrowserApproval) {
			t.Fatalf("expected headless user handoff: %v", err)
		}
		return claude.BrowserLoginIdentity{}, nil, os.ErrInvalid
	}
	schedule := func() *claudeBrowserSchedule {
		return &claudeBrowserSchedule{
			configuredData: app.Paths.DataDir, capture: capture,
			allowed: func(context.Context) bool { return true },
			observe: func(ctx context.Context, _ string, _ adapter.Env, _ string, check func(context.Context) error) (claude.LoginDeadline, error) {
				observed++
				return claude.LoginDeadline{Reported: true, Latest: app.Now().Add(30 * 24 * time.Hour)}, check(ctx)
			},
		}
	}
	owner := app.claudeDeadlineOwner(t.Context(), capture, selected)
	// A rejection of another item revision does not apply: the login is not due.
	recordClaudeLoginRejection(t, app, name, owner, keychain.LoginItemRevision{Identity: [32]byte{2}, Modified: revision.Modified})
	other := schedule()
	if got := claudeScheduledBrowserStatus(app.reloginManagedClaudeWithSchedule(t.Context(), name, stage, false, other)); got != constants.ReloginWatchNotDue ||
		attempts != 0 || observed != 1 || other.observed.rejected {
		t.Fatalf("an unrelated rejection: status %s, attempts %d, observed %d", got, attempts, observed)
	}
	recordClaudeLoginRejection(t, app, name, owner, revision)
	rejected := schedule()
	if got := claudeScheduledBrowserStatus(app.reloginManagedClaudeWithSchedule(t.Context(), name, stage, false, rejected)); got != constants.ReloginWatchReloginNeeded ||
		attempts != 1 || observed != 1 || !rejected.observed.rejected {
		t.Fatalf("a rejected login was not renewed in the browser: status %s, attempts %d, observed %d", got, attempts, observed)
	}
	check := claudeAutomaticCheck(name, constants.ReloginWatchReloginNeeded, claudePassObservation{rejected: true}, app.Now())
	if check.Reason != constants.ReloginAutomaticLoginRejected {
		t.Fatalf("check = %+v", check)
	}
	_, text := captureStdout(t, func() int { printAutomaticChecks(constants.ToolClaude, []automaticAccountCheck{check}); return 0 })
	if !strings.Contains(text, "The login of claude/main is no longer valid; to sign in again, run: kae relogin claude main") {
		t.Fatalf("status lacks the rejection: %q", text)
	}
}
