package overview

import (
	"context"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

func TestApproveInChromeRunsReviewAndApplyInOnePress(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the CLI browser login requires macOS")
	}
	ready := `{` + claudeApplyTarget + `,"occupancy":"unknown","apply_supported":true,"chrome_profile":{"dedicated":true,"directory_status":"directory_present"},"chrome_review_id":"` + fixtureChromeReview + `"}`
	inUse := `{` + claudeApplyTarget + `,"occupancy":"in_use","apply_supported":true,"chrome_profile":{"dedicated":true,"directory_status":"directory_present"},"chrome_review_id":"` + fixtureChromeReview + `"}`
	conflict := `{` + claudeApplyTarget + `,"occupancy":"unknown","reason":"claude_settings_conflict"}`
	pending := func(a *App) { a.claudeRenewal.report.pendingBrowserAccounts = []string{"side"} }
	for _, tc := range []struct {
		name     string
		due      func(a *App)
		preview  runner.ReadResult
		apply    bool
		want     string
		stop     string
		selected bool
		busy     bool
	}{
		{"pending approval applies", pending, runner.ReadResult{Stdout: []byte(ready)}, true, "reloginBrowserClaudeApplied", "", false, false},
		{"relogin needed on the selected account reviews shared-config", func(a *App) {
			a.claudeRenewal.report.lastChecks = []automaticRenewalCheck{{Account: "side", Result: "relogin_needed", CheckedAt: time.Now()}}
		}, runner.ReadResult{Stdout: []byte(ready)}, true, "reloginBrowserClaudeApplied", "", true, false},
		{"store in use stops at the review", pending, runner.ReadResult{Stdout: []byte(inUse)}, false, "reloginBrowserClaudeInUse", "reloginOneStepStopped", false, false},
		{"settings conflict stops at the review", pending, runner.ReadResult{Stdout: []byte(conflict)}, false, "reloginBrowserClaudeSettingsConflict", "reloginOneStepStopped", false, false},
		{"unreadable review stops", pending, runner.ReadResult{Stdout: []byte("{")}, false, "reloginBrowserPreviewFailed", "reloginOneStepStopped", false, false},
		{"a busy collection stops with Continue offered", pending, runner.ReadResult{Stdout: []byte(ready)}, false, "reloginBrowserClaudeReady", "reloginOneStepStoppedContinue", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			updates := make(chan func(), 2)
			requests := make(chan runner.ReadRequest, 4)
			a := switchApp(t, func(ctx context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
				requests <- req
				if slices.Contains(req.Args, "--dry-run") {
					return tc.preview, nil
				}
				return runner.ReadResult{Stdout: []byte(`{` + claudeApplyTarget + `,"status":"applied"}`)}, nil
			})
			t.Cleanup(a.Close)
			a.Publish = func(update func()) { updates <- update }
			a.Accounts = []Account{{Tool: "codex", Name: "main"}, {Tool: "claude", Name: "side"}}
			if tc.selected {
				a.Accounts[1].Active, a.Accounts[1].GlobalMode = true, "shared"
				a.Accounts[1].QuotaGeneration = quotaRecordTime{Time: testNow.Add(-time.Hour)}
			}
			a.Manage = func() {}
			tc.due(a)
			overview := ui.NewTester(a.View, 360, 600)
			row := a.Accounts[1]
			label := a.approveInChromeLabel(row)
			if !overview.HasText(a.text("reloginGuide") + (a.separator() + "claude / side")) {
				t.Fatal("the row lost its key button", overview.Texts())
			}
			desc := a.approveInChromeDescription(row)
			if !strings.Contains(desc, "claude / side") || !strings.Contains(desc, a.text("reloginInlineScope")) {
				t.Fatal("the button does not name the account and the login store before the press", desc)
			}
			expect := func(preview bool) {
				t.Helper()
				args := []string{"relogin", "claude", "side", "--json", "--scope", "shared-config"}
				if preview {
					args = append(args, "--dry-run")
				}
				select {
				case req := <-requests:
					if !slices.Equal(req.Args, args) || req.BrowserRelogin == preview || !preview && req.ReviewedChromeProfile != fixtureChromeReview {
						t.Fatalf("unexpected request: %+v", req)
					}
				case <-time.After(2 * time.Second):
					t.Fatal("missing Claude CLI request")
				}
			}
			for range 12 {
				if overview.Focused(label) {
					break
				}
				overview.Key(0, ui.KeyTab)
			}
			if !overview.Focused(label) {
				t.Fatal("could not focus Approve in Chrome with the keyboard", overview.Texts())
			}
			overview.KeyDown(ui.KeyEnter)
			expect(true)
			a.collectionBusy = tc.busy
			receiveUpdate(t, updates)()
			a.collectionBusy = false
			overview.Frame()
			// A held key must reach neither the Apply nor its Cancel.
			overview.KeyRepeat(0, ui.KeyEnter)
			overview.KeyUp(ui.KeyEnter)
			if tc.apply {
				expect(false)
				if a.CanQuit() || !overview.HasText(a.text("reloginBrowserUpdating")) ||
					a.browserRelogin == nil || a.browserRelogin.stopping || !overview.Focused(a.text("reloginBrowserCancel")) {
					t.Fatal("the Apply did not start with Cancel focused and untouched", overview.Texts())
				}
				receiveUpdate(t, updates)()
				overview.Frame()
			} else if len(requests) != 0 || a.mutationRunning() {
				t.Fatal("a review that cannot continue still applied", overview.Texts())
			}
			stops := []string{"reloginOneStepStopped", "reloginOneStepStoppedContinue"}
			if !a.CanQuit() || !overview.HasText(a.text(tc.want)) ||
				slices.ContainsFunc(stops, func(key string) bool { return overview.HasText(a.text(key)) != (key == tc.stop) }) {
				t.Fatal("unexpected final state", overview.Texts())
			}
			again := "reloginBrowserReviewAgain"
			if tc.stop == "reloginOneStepStoppedContinue" {
				again = "reloginBrowserContinueChrome"
			}
			if tc.stop != "" && !overview.HasText(a.text(again)) {
				t.Fatal("the stopped approval did not return to the ordinary review", overview.Texts())
			}
		})
	}
}

func TestApproveInChromeOnlyForAccountsThatNeedAPerson(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the CLI browser login requires macOS")
	}
	now := time.Now()
	check := func(account, result, reason string, at time.Time) automaticRenewalCheck {
		return automaticRenewalCheck{Account: account, Result: result, Reason: reason, CheckedAt: at}
	}
	for _, tc := range []struct {
		name     string
		row      string
		pending  []string
		codex    []string
		checks   []automaticRenewalCheck
		approved time.Time
		outcome  bool
		failed   bool
		want     bool
	}{
		{name: "a pending approval", row: "side", pending: []string{"side"}, want: true},
		{name: "a check that needs a re-login", row: "side", checks: []automaticRenewalCheck{check("side", "relogin_needed", "", now)}, want: true},
		{name: "a rejected login", row: "side", checks: []automaticRenewalCheck{check("side", "unavailable", automaticCheckLoginRejected, now)}, want: true},
		{name: "a check that needs no one", row: "alt", checks: []automaticRenewalCheck{check("alt", "not_due", "", now)}},
		{name: "another account's pending approval", row: "alt", pending: []string{"side"}},
		{name: "a Codex approval is not Claude's", row: "side", codex: []string{"side"}},
		{
			name: "after an Apply the old check does not count", row: "side", pending: []string{"side"},
			checks: []automaticRenewalCheck{check("side", "relogin_needed", "", now.Add(-time.Minute))}, approved: now,
		},
		{
			name: "a check read after the Apply counts again", row: "side",
			checks: []automaticRenewalCheck{check("side", "relogin_needed", "", now.Add(time.Minute))}, approved: now, want: true,
		},
		{name: "a saved approval outcome withdraws the offer", row: "side", pending: []string{"side"}, outcome: true},
		{name: "an unreadable renewal status", row: "side", pending: []string{"side"}, failed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				t.Error("an unrequested CLI call")
				return runner.ReadResult{}, errRead
			})
			t.Cleanup(a.Close)
			a.Publish = func(func()) {}
			a.Manage = func() {}
			a.Accounts = []Account{{Tool: "codex", Name: "main"}, {Tool: "claude", Name: "side"}, {Tool: "claude", Name: "alt"}}
			a.claudeRenewal.report.pendingBrowserAccounts = tc.pending
			a.claudeRenewal.report.lastChecks = tc.checks
			a.claudeRenewal.failed = tc.failed
			a.automaticRenewal.report.pendingBrowserAccounts = tc.codex
			if !tc.approved.IsZero() {
				a.claudeApprovedAt = map[string]time.Time{tc.row: tc.approved}
			}
			if tc.outcome {
				a.browserApprovalOutcomes = map[string]*browserRelogin{"claude/" + tc.row: {}}
			}
			if got := a.claudeApprovalDue(accountRegistration(a.Accounts, "claude", tc.row)); got != tc.want {
				t.Fatalf("due = %v, want %v", got, tc.want)
			}
		})
	}
	a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		return runner.ReadResult{}, errRead
	})
	t.Cleanup(a.Close)
	a.Publish, a.Manage = func(func()) {}, func() {}
	a.Accounts = []Account{{Tool: "codex", Name: "main"}}
	a.automaticRenewal.report.pendingBrowserAccounts = []string{"main"}
	if a.claudeApprovalDue(a.Accounts[0]) {
		t.Fatal("a Codex row was offered the Claude approval")
	}
}

// Settings offers the same press beside the check lines and runs it in the
// Management guide, where Back returns to Management.
func TestApproveInChromeInSettingsOpensTheGuideAndReviews(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the CLI browser login requires macOS")
	}
	requests := make(chan runner.ReadRequest, 2)
	a := switchApp(t, func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
		requests <- req
		return runner.ReadResult{Stdout: []byte("{")}, nil
	})
	t.Cleanup(a.Close)
	a.Publish = func(func()) {}
	a.Manage = func() {}
	a.Accounts = []Account{{Tool: "claude", Name: "side"}, {Tool: "claude", Name: "alt"}}
	a.claudeRenewal.report = automaticRenewalReport{status: "active", lastChecks: []automaticRenewalCheck{
		{Account: "side", Result: "relogin_needed", CheckedAt: time.Now()},
		{Account: "alt", Result: "not_due", CheckedAt: time.Now()},
	}}
	view := ui.NewTester(func(c *ui.Context) { a.renewalSettings(c, false) }, 820, 900)
	if view.HasText(a.approveInChromeLabel(a.Accounts[1])) {
		t.Fatal("an account that needs no person offered the approval")
	}
	if err := view.Click(a.approveInChromeLabel(a.Accounts[0])); err != nil {
		t.Fatal(err, view.Texts())
	}
	select {
	case req := <-requests:
		if !slices.Equal(req.Args, []string{"relogin", "claude", "side", "--json", "--scope", "shared-config", "--dry-run"}) || req.BrowserRelogin {
			t.Fatalf("unexpected request: %+v", req)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("missing review request")
	}
	if !a.managementReloginGuide || a.managementOrigin != reloginGuidePrefix+"claude/side" || a.managementFocusTarget != browserPrimaryFocus {
		t.Fatal("the press did not open the account's guide")
	}
}
