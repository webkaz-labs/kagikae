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
	for _, tc := range []struct {
		name    string
		due     func(a *App)
		preview runner.ReadResult
		apply   bool
		want    string
		stopped bool
	}{
		{
			"pending approval applies", func(a *App) { a.claudeRenewal.report.pendingBrowserAccounts = []string{"side"} },
			runner.ReadResult{Stdout: []byte(ready)},
			true, "reloginBrowserClaudeApplied", false,
		},
		{"relogin needed applies", func(a *App) {
			a.claudeRenewal.report.lastChecks = []automaticRenewalCheck{{Account: "side", Result: "relogin_needed", CheckedAt: time.Now()}}
		}, runner.ReadResult{Stdout: []byte(ready)}, true, "reloginBrowserClaudeApplied", false},
		{"rejected login applies", func(a *App) {
			a.claudeRenewal.report.lastChecks = []automaticRenewalCheck{{Account: "side", Result: "unavailable", Reason: "login_rejected", CheckedAt: time.Now()}}
		}, runner.ReadResult{Stdout: []byte(ready)}, true, "reloginBrowserClaudeApplied", false},
		{
			"store in use stops at the review", func(a *App) { a.claudeRenewal.report.pendingBrowserAccounts = []string{"side"} },
			runner.ReadResult{Stdout: []byte(inUse)},
			false, "reloginBrowserClaudeInUse", true,
		},
		{
			"settings conflict stops at the review", func(a *App) { a.claudeRenewal.report.pendingBrowserAccounts = []string{"side"} },
			runner.ReadResult{Stdout: []byte(conflict)},
			false, "reloginBrowserClaudeSettingsConflict", true,
		},
		{
			"unreadable review stops", func(a *App) { a.claudeRenewal.report.pendingBrowserAccounts = []string{"side"} },
			runner.ReadResult{Stdout: []byte("{")},
			false, "reloginBrowserPreviewFailed", true,
		},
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
			a.Manage = func() {}
			tc.due(a)
			overview := ui.NewTester(a.View, 360, 600)
			row := a.Accounts[1]
			label := a.approveInChromeLabel(row)
			if !overview.HasText(a.text("reloginGuide") + " · claude / side") {
				t.Fatal("the row lost its key button", overview.Texts())
			}
			desc := a.approveInChromeDescription(row, true)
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
			receiveUpdate(t, updates)()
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
			if !a.CanQuit() || !overview.HasText(a.text(tc.want)) || overview.HasText(a.text("reloginOneStepStopped")) != tc.stopped ||
				overview.HasText(a.text("reloginBrowserContinueChrome")) && tc.want != "reloginBrowserPreviewFailed" && !tc.stopped {
				t.Fatal("unexpected final state", overview.Texts())
			}
			if tc.stopped && !overview.HasText(a.text("reloginBrowserReviewAgain")) {
				t.Fatal("the stopped approval did not return to the ordinary review", overview.Texts())
			}
		})
	}
}

func TestApproveInChromeOnlyForAccountsThatNeedAPerson(t *testing.T) {
	a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("an unrequested CLI call")
		return runner.ReadResult{}, errRead
	})
	t.Cleanup(a.Close)
	a.Publish = func(func()) {}
	a.Manage = func() {}
	a.Accounts = []Account{{Tool: "codex", Name: "main"}, {Tool: "claude", Name: "side"}, {Tool: "claude", Name: "alt"}}
	a.claudeRenewal.report.pendingBrowserAccounts = []string{"side"}
	a.automaticRenewal.report.pendingBrowserAccounts = []string{"main"}
	a.claudeRenewal.report.lastChecks = []automaticRenewalCheck{
		{Account: "alt", Result: "not_due", CheckedAt: time.Now()},
	}
	for _, tc := range []struct {
		row  Account
		want bool
	}{{a.Accounts[0], false}, {a.Accounts[1], runtime.GOOS == "darwin"}, {a.Accounts[2], false}} {
		if got := a.claudeApprovalDue(tc.row); got != tc.want {
			t.Fatalf("%s due = %v, want %v", tc.row.key(), got, tc.want)
		}
	}
	a.claudeRenewal.failed = true
	if a.claudeApprovalDue(a.Accounts[1]) {
		t.Fatal("an unreadable renewal status offered the approval")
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
	if !a.managementReloginGuide || a.managementOrigin != reloginGuidePrefix+"claude/side" {
		t.Fatal("the press did not open the account's guide")
	}
}
