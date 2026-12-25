package overview

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

// A re-login that leaves settings behind says so, by kind and count, on the review,
// while Chrome is open and on the result, and still runs in one press.
func TestReloginNamesUncarriedSettingsBeforeChrome(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the CLI browser login requires macOS")
	}
	for _, tc := range []struct {
		name, settings string
		en, ja         []string
	}{
		{
			"left behind", `{"kind":"mcp_servers","count":1,"outcome":"left_behind"},{"kind":"account_move_approvals","count":2,"outcome":"left_behind"}`,
			[]string{"Not carried into the new login: MCP servers, account-move approvals (2)."},
			[]string{"MCP サーバー、アカウント移動の許可 2 件。"},
		},
		{
			"missing file", `{"kind":"workspace_trust","count":3,"outcome":"not_inherited"},{"kind":"theme","count":1,"outcome":"follows_shared"}`,
			[]string{"not carried over: workspace trust (3).", "Following your shared Claude settings: theme."},
			[]string{"作業先の信頼 3 件。", "共有元の設定に従うもの: テーマ。"},
		},
		{"a kind of a later CLI", `{"kind":"CANARY","count":1,"outcome":"left_behind"}`, []string{"Not carried into the new login: other settings."}, []string{"その他の設定。"}},
		{"nothing to say", `{"kind":"theme","count":0,"outcome":"left_behind"},{"kind":"theme","count":1,"outcome":"CANARY"}`, nil, nil},
	} {
		for _, inline := range []bool{true, false} {
			for _, japanese := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/inline%t/ja%t", tc.name, inline, japanese), func(t *testing.T) {
					updates := make(chan func(), 2)
					applied := make(chan struct{})
					a := switchApp(t, func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
						if slices.Contains(req.Args, "--dry-run") {
							return runner.ReadResult{Stdout: []byte(`{` + claudeApplyTarget + `,"occupancy":"unknown","apply_supported":true,"chrome_profile":{"dedicated":true,"directory_status":"directory_present"},"chrome_review_id":"` + fixtureChromeReview + `","uncarried_settings":[` + tc.settings + `]}`)}, nil
						}
						<-applied
						return runner.ReadResult{Stdout: []byte(`{` + claudeApplyTarget + `,"status":"applied"}`)}, nil
					})
					t.Cleanup(a.Close)
					a.Publish = func(update func()) { updates <- update }
					a.Manage = func() {}
					a.Japanese = japanese
					a.Accounts = []Account{{Tool: "claude", Name: "side"}}
					row := a.Accounts[0]
					screen := a.ManagementView
					if inline {
						screen = a.View
						a.openInlineRelogin(row, ui.Rect{})
					} else {
						a.showReloginGuide(row.key(), reloginFromManagement)
					}
					view := ui.NewTester(screen, 760, 900)
					want := tc.en
					if japanese {
						want = tc.ja
					}
					check := func(stage string) {
						t.Helper()
						view.Frame()
						texts := strings.Join(view.Texts(), "\n")
						for _, text := range want {
							if !strings.Contains(texts, text) {
								t.Fatalf("%s does not say %q: %s", stage, text, texts)
							}
						}
						if strings.Contains(texts, "CANARY") || want == nil && strings.Contains(texts, a.text("reloginSetting:theme")) {
							t.Fatalf("%s says more than the preview reported: %s", stage, texts)
						}
						if strings.Contains(texts, a.text("reloginUncarriedChecked")) != (stage == "the result" && want != nil) {
							t.Fatalf("%s does not say when the settings were checked: %s", stage, texts)
						}
					}
					a.runBrowserRelogin(row, "preview", browserSharedScope, false, inline)
					receiveUpdate(t, updates)()
					check("the review")
					a.runBrowserRelogin(row, browserApplyClaude, browserSharedScope, false, inline)
					check("the open Chrome approval")
					close(applied)
					receiveUpdate(t, updates)()
					check("the result")
				})
			}
		}
	}
}

func TestApproveInChromeRunsReviewAndApplyInOnePress(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the CLI browser login requires macOS")
	}
	ready := `{` + claudeApplyTarget + `,"occupancy":"unknown","apply_supported":true,"chrome_profile":{"dedicated":true,"directory_status":"directory_present"},"chrome_review_id":"` + fixtureChromeReview + `"}`
	inUse := `{` + claudeApplyTarget + `,"occupancy":"in_use","chrome_profile":{"dedicated":true,"directory_status":"directory_present"},"chrome_review_id":"` + fixtureChromeReview + `"}`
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
		{"an account that needs no person applies", func(*App) {}, runner.ReadResult{Stdout: []byte(ready)}, true, "reloginBrowserClaudeApplied", "", false, false},
		{"an unreadable renewal status applies", func(a *App) { a.claudeRenewal.failed = true }, runner.ReadResult{Stdout: []byte(ready)}, true, "reloginBrowserClaudeApplied", "", false, false},
		{"the selected account with an ordinary reminder reviews shared-config", func(a *App) {
			a.Accounts[1].ReloginCommand = claudeCommand("side")
			a.claudeRenewal.report.status = "active"
			a.claudeRenewal.report.ordinaryReloginAccount = "side"
			a.claudeRenewal.report.ordinaryReloginGeneration = a.Accounts[1].QuotaGeneration
			a.claudeRenewal.report.ordinaryReloginCommand = "kae relogin claude"
		}, runner.ReadResult{Stdout: []byte(ready)}, true, "reloginBrowserClaudeApplied", "", true, false},
		{"relogin needed on the selected account reviews shared-config", func(a *App) {
			a.claudeRenewal.report.lastChecks = []automaticRenewalCheck{{Account: "side", Result: "relogin_needed", CheckedAt: time.Now()}}
		}, runner.ReadResult{Stdout: []byte(ready)}, true, "reloginBrowserClaudeApplied", "", true, false},
		{"open conversations do not stop it", pending, runner.ReadResult{Stdout: []byte(strings.Replace(ready, "unknown", "in_use", 1))}, true, "reloginBrowserClaudeApplied", "", false, false},
		{"a signed-out login renewed beside open conversations", pending, runner.ReadResult{Stdout: []byte(strings.Replace(ready, "unknown", "in_use", 1))}, true, "reloginBrowserClaudeRenewed", "", false, false},
		{"store in use without support stops at the review", pending, runner.ReadResult{Stdout: []byte(inUse)}, false, "reloginBrowserClaudeInUse", "reloginOneStepStopped", false, false},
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
				applied := `,"status":"applied"`
				if tc.want == "reloginBrowserClaudeRenewed" {
					applied += `,"login_replaced_in_place":true`
				}
				return runner.ReadResult{Stdout: []byte(`{` + claudeApplyTarget + applied + `}`)}, nil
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
			// The Claude key is the one-step approval: one button, no separate key.
			key, ok := overview.AccessByRole(ui.RoleButton, label)
			if !ok || overview.HasText(a.text("reloginGuide")+" · claude / side") {
				t.Fatal("the row's key is not the one-step approval", overview.Texts())
			}
			desc := a.approveInChromeDescription(row)
			if !strings.Contains(key.Description, desc) {
				t.Fatal("the key does not name the account, store and profile before the press", key.Description)
			}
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
			overview.Frame()
			if a.focusTarget != browserPrimaryFocus {
				t.Fatal("the review's progress lost focus to the copy action", overview.Texts())
			}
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
			if check := "kae relogin claude side --scope shared-config --dry-run"; overview.HasText(check) != (tc.want == "reloginBrowserClaudeSettingsConflict") {
				t.Fatal("only a settings conflict names the preview that explains it", overview.Texts())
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

func TestClaudeApprovalDueOnlyForAccountsThatNeedAPerson(t *testing.T) {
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

// A saved approval outcome and a Codex account withhold the one-step approval;
// the press tests above cover the accounts it is offered to.
func TestApproveInChromeWithheld(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the CLI browser login requires macOS")
	}
	for _, tc := range []struct {
		name    string
		row     Account
		outcome bool
	}{
		{name: "a saved approval outcome", row: Account{Tool: "claude", Name: "side"}, outcome: true},
		{name: "a Codex account", row: Account{Tool: "codex", Name: "side"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				t.Error("an unrequested CLI call")
				return runner.ReadResult{}, errRead
			})
			t.Cleanup(a.Close)
			a.Publish, a.Manage = func(func()) {}, func() {}
			a.Accounts = []Account{tc.row}
			a.claudeRenewal.report.pendingBrowserAccounts = []string{tc.row.Name}
			if tc.outcome {
				a.browserApprovalOutcomes = map[string]*browserRelogin{tc.row.key(): {}}
			}
			if a.claudeOneStepOffered(tc.row) || a.claudeApprovalDue(tc.row) {
				t.Fatal("the one-step approval was offered")
			}
		})
	}
}

// A key pressed while a collection or another operation runs opens its panel and
// starts nothing, leaving the other account's operation in place.
func TestApproveInChromeKeyWhileBusyOpensOnlyThePanel(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the CLI browser login requires macOS")
	}
	for _, tc := range []struct {
		name string
		busy func(a *App)
	}{
		{"a collection", func(a *App) { a.collectionBusy = true }},
		{"another account's operation", func(a *App) {
			done := make(chan struct{})
			close(done)
			a.browserRelogin = &browserRelogin{key: "claude/main", mode: browserApplyClaude, cancel: func() {}, done: done}
		}},
		{"a pin operation", func(a *App) { a.pinOperation = &projectPinOperation{running: true} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				t.Error("a busy press invoked the CLI")
				return runner.ReadResult{}, errRead
			})
			t.Cleanup(a.Close)
			a.Publish = func(func()) { t.Error("a busy press published a result") }
			a.Manage = func() {}
			a.Accounts = []Account{{Tool: "claude", Name: "main"}, {Tool: "claude", Name: "side"}}
			tc.busy(a)
			other := a.browserRelogin
			overview := ui.NewTester(a.View, 360, 600)
			if err := overview.Click(a.approveInChromeLabel(a.Accounts[1])); err != nil {
				t.Fatal(err, overview.Texts())
			}
			overview.Frame()
			if a.inlineReloginKey != "claude/side" || a.browserRelogin != other {
				t.Fatal("the busy press did not only open the panel", a.inlineReloginKey, a.browserRelogin)
			}
		})
	}
}

// The key and the Settings buttons fit a narrow window in both languages, for a
// row that needs a person and one that does not.
func TestApproveInChromeFitsNarrowWindow(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the CLI browser login requires macOS")
	}
	for _, japanese := range []bool{false, true} {
		t.Run(fmt.Sprintf("ja=%t", japanese), func(t *testing.T) {
			a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				t.Error("an unrequested CLI call")
				return runner.ReadResult{}, errRead
			})
			t.Cleanup(a.Close)
			a.Publish, a.Manage = func(func()) {}, func() {}
			a.Japanese = japanese
			a.Accounts = []Account{{Tool: "claude", Name: "main", Active: true, GlobalMode: "shared"}, {Tool: "claude", Name: "side"}, {Tool: "codex", Name: "main"}}
			a.claudeRenewal.report = automaticRenewalReport{status: "active", lastChecks: []automaticRenewalCheck{
				{Account: "side", Result: "relogin_needed", CheckedAt: time.Now()},
				{Account: "main", Result: "not_due", CheckedAt: time.Now()},
			}}
			const width = 450
			overview := ui.NewTester(a.View, width, 600)
			settings := ui.NewTester(func(c *ui.Context) { a.renewalSettings(c, false) }, width, 900)
			lang := map[bool]string{false: "en", true: "ja"}[japanese]
			writeTestPNG(t, os.Getenv("KAE_RELOGIN_BULK_RENDER_DIR"), "approve-key-overview-450-"+lang, overview.Image())
			writeTestPNG(t, os.Getenv("KAE_RELOGIN_BULK_RENDER_DIR"), "approve-key-settings-450-"+lang, settings.Image())
			for _, name := range []string{"main", "side"} {
				label := a.approveInChromeLabel(accountRegistration(a.Accounts, "claude", name))
				for _, view := range []*ui.Tester{overview, settings} {
					button, ok := view.AccessByRole(ui.RoleButton, label)
					if !ok || button.Offscreen || button.Bounds.X < 0 || button.Bounds.X+button.Bounds.W > width {
						t.Fatal("the approval does not fit", name, button, view.Texts())
					}
				}
			}
			for _, name := range []string{"main", "side"} {
				if !settings.HasText(fmt.Sprintf(a.text("reloginOneStepApproveAccount"), name)) {
					t.Fatal("a Settings button does not name its account", settings.Texts())
				}
			}
			if !overview.HasText(a.text("rowApprovalNeeded")) || !overview.HasText(a.text("reloginGuide")+testSeparator(japanese)+"codex / main") {
				t.Fatal("the rows lost the approval word or the Codex key", overview.Texts())
			}
		})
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
	if !view.HasText(a.approveInChromeLabel(a.Accounts[1])) {
		t.Fatal("an account that needs no person lost the approval", view.Texts())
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
