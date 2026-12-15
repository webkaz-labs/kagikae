package overview

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

func TestManagementReloginGuideWithdrawsExpiredCodexLoginWhileIdle(t *testing.T) {
	a := New(true)
	a.live = true
	var view *ui.Tester
	var start time.Time
	a.Now = func() time.Time {
		if view == nil {
			return testNow
		}
		return testNow.Add(view.Now().Sub(start))
	}
	row := Account{Tool: "codex", Name: "main", managedLogin: codexLoginObservation{codexLoginSignedIn, testNow}}
	view = ui.NewTester(func(c *ui.Context) { a.managementReloginView(c, row) }, 450, 600)
	start = view.Now()
	scope := a.text("codexManagedLogin") + testSeparator(a.Japanese)
	if !view.HasText(scope + a.text("codexLoginSignedIn")) {
		t.Fatal("guide did not show the confirmed login")
	}
	view.Advance(managedLoginFreshness)
	if !view.HasText(scope + a.text("codexLoginUnverified")) {
		t.Fatal("guide kept the expired login without any user action", view.Texts())
	}
}

// claudeCommand is the relogin_command the CLI reports for a Claude account.
func claudeCommand(name string) []string { return []string{"kae", "relogin", "claude", name} }

func withReloginCommand(row Account, argv ...string) Account {
	row.ReloginCommand = argv
	if argv == nil {
		row.ReloginCommand = []string{}
	}
	return row
}

func TestClaudeGlobalReloginGuideCopiesCLICommand(t *testing.T) {
	a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("copying the command invoked the runner")
		return runner.ReadResult{}, errRead
	})
	a.Manage = func() {}
	a.Publish = func(func()) { t.Error("copying published a CLI result") }
	row := Account{Tool: "claude", Name: "side", Active: true, GlobalMode: "shared", Credential: "expiring", ReloginCommand: claudeCommand("side")}
	a.Accounts = []Account{row}
	view := ui.NewTester(a.View, 360, 600)
	if err := openOverviewPanel(a, view, "claude/side"); err != nil {
		t.Fatal(err)
	}
	openAdvancedReloginIfAvailable(t, a, view)
	guide := ui.NewTester(a.ManagementView, 360, 600)
	copyLabel := a.text("reloginClaudeTerminalCopy")
	if runtime.GOOS == "darwin" {
		if guide.HasText(copyLabel) || guide.HasText(a.text("reloginBrowserVerify")) {
			t.Fatal("alternate sign-in actions must start collapsed", guide.Texts())
		}
		if err := guide.Click(a.text("reloginBrowserOptions")); err != nil || !guide.HasText(a.text("reloginBrowserVerify")) {
			t.Fatal("temporary Chrome verification must remain a separate action", err, guide.Texts())
		}
	}
	if !guide.HasText(a.text("reloginClaudeTerminal")) {
		t.Fatal("the copy action needs visible global scope", guide.Texts())
	}
	guide.SetClipboard("existing")
	guide.FailClipboard(errors.New("fixture denied copying"))
	if err := guide.Click(copyLabel); err != nil || guide.Clipboard() != "existing" || !guide.HasText(a.text("reloginCommandCopyFailed")) {
		t.Fatal("denied copy did not preserve the clipboard and show feedback", err, guide.Texts())
	}
	guide.FailClipboard(nil)
	if err := guide.Click(copyLabel); err != nil || guide.Clipboard() != "kae relogin claude side" || !guide.HasText(a.text("reloginCommandCopied")) {
		t.Fatal("the copy action did not copy the CLI's relogin_command", err, guide.Clipboard(), guide.Texts())
	}
	a.setManagementSection(managementAccount)
	a.ManagementAccount = row.key()
	a.Switcher = nil
	a.Accounts[0].Credential = "stale"
	guide.Frame()
	if err := guide.Click(a.text("reloginGuide")); err != nil || !guide.HasText(copyLabel) || guide.HasText(a.text("reloginBrowserVerify")) {
		t.Fatal("the account tab did not open the copy guide independently of browser verification", err, guide.Texts())
	}

	for _, tc := range []struct {
		name, key string
		rows      []Account
	}{
		{"inactive", row.key(), []Account{{Tool: "claude", Name: "side", GlobalMode: "shared"}, {Tool: "claude", Name: "main", Active: true, GlobalMode: "shared"}}},
		{"missing", row.key(), nil},
		{"isolated", row.key(), []Account{{Tool: "claude", Name: "side", Active: true, GlobalMode: "isolated", IsolatedAccount: "side"}}},
		{"unknown mode", row.key(), []Account{{Tool: "claude", Name: "side", Active: true, GlobalMode: "unknown"}}},
		{"ambiguous selection", row.key(), []Account{row, {Tool: "claude", Name: "main", Active: true, GlobalMode: "shared"}}},
		{"unsafe name", "claude/side;true", []Account{{Tool: "claude", Name: "side;true", Active: true, GlobalMode: "shared"}}},
		{"flag-like name", "claude/--yes", []Account{{Tool: "claude", Name: "--yes", Active: true, GlobalMode: "shared"}}},
		{"other tool", "codex/side", []Account{{Tool: "codex", Name: "side", Active: true, GlobalMode: "shared"}}},
		// The app copies only the CLI's command for this account, never one it composes.
		{"no command", row.key(), []Account{withReloginCommand(row)}},
		{"global scope", row.key(), []Account{withReloginCommand(row, "kae", "relogin", "claude", "side", "--scope", "global")}},
		{"another account", row.key(), []Account{withReloginCommand(row, claudeCommand("main")...)}},
		{"another tool", row.key(), []Account{withReloginCommand(row, "kae", "relogin", "codex", "side")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := slices.Clone(tc.rows)
			for i := range rows {
				if rows[i].ReloginCommand == nil {
					rows[i].ReloginCommand = []string{"kae", "relogin", rows[i].Tool, rows[i].Name}
				}
			}
			a.Accounts = rows
			if a.managementOrigin != reloginGuidePrefix+tc.key {
				a.enterReloginGuide(tc.key, reloginFromOverview)
			}
			guide.Frame()
			if guide.HasText(copyLabel) || guide.HasText(a.text("reloginCommandCopied")) {
				t.Fatal("the wrong guide showed the global Claude handoff", guide.Texts())
			}
		})
	}
}

func TestOverviewRejectedRequestOffersReloginWithFreshCapture(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the overview offers this browser flow on macOS")
	}
	for _, tool := range []string{"claude", "codex"} {
		t.Run(tool, func(t *testing.T) {
			a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				t.Error("opening guidance invoked the runner")
				return runner.ReadResult{}, nil
			})
			row := Account{Tool: tool, Name: "side", Credential: "ok", RequestAuthentication: quotaRequestAuthRejected}
			if tool == "codex" {
				row.managedLogin = codexLoginObservation{codexLoginSignedIn, a.Now()}
			}
			a.Accounts = []Account{row}
			a.Manage = func() {}
			a.Publish = func(func()) { t.Error("navigation published a CLI result") }
			overview := ui.NewTester(a.View, 360, 600)
			if err := openOverviewPanel(a, overview, tool+"/side"); err != nil {
				t.Fatal(err)
			}
			if !overview.HasText(a.text("reloginRequestRejected")) || !overview.HasText(a.text("reloginBrowserReview")) {
				t.Fatal("rejected request did not lead to the account's panel", overview.Texts())
			}
			if tool == "codex" {
				saved := a.text("authSnapshot") + ": " + a.text("authOK")
				if !overview.HasText(a.loginStatusDescription(row)) || !overview.HasText(saved) || overview.HasText(a.text("reloginInlineScope")) {
					t.Fatal("the rejected request obscured Codex login or mislabeled the saved status", overview.Texts())
				}
			}
		})
	}
}

func openAdvancedReloginIfAvailable(t *testing.T, a *App, overview *ui.Tester) {
	t.Helper()
	if runtime.GOOS == "darwin" {
		if err := overview.Click(a.text("reloginAdvanced")); err != nil {
			t.Fatal(err, overview.Texts())
		}
	}
}

// overviewKeyLabel is the label of an Overview row's key: Approve in Chrome on a
// Claude row offering the one-step approval, the re-login guide otherwise.
func overviewKeyLabel(a *App, tool, name string) string {
	if row := accountRegistration(a.Accounts, tool, name); a.claudeOneStepOffered(row) {
		return a.approveInChromeLabel(row)
	}
	return a.text("reloginGuide") + testSeparator(a.Japanese) + tool + " / " + name
}

// openOverviewPanel opens a row's sign-in panel without starting a review, as a
// key pressed during a collection does, so a test can reach the panel's own
// actions on a Claude row whose key is the one-step approval.
func openOverviewPanel(a *App, view *ui.Tester, key string) error {
	if !slices.ContainsFunc(a.visibleAccounts(), func(row Account) bool { return row.key() == key }) {
		return fmt.Errorf("no visible account %s", key)
	}
	a.openReloginGuide(key, ui.Rect{})
	view.Frame()
	return nil
}

func TestOrdinaryClaudeReloginOpensInOverview(t *testing.T) {
	a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Fatal("opening the ordinary re-login guide invoked the CLI")
		return runner.ReadResult{}, errRead
	})
	a.Manage = func() { t.Fatal("opening the ordinary guide left Overview") }
	a.Japanese = true
	generation := quotaRecordTime{Time: testNow.Add(-time.Hour)}
	a.Accounts = []Account{
		{Tool: "claude", Name: "main", Active: true, GlobalMode: "shared", QuotaGeneration: generation, ReloginCommand: claudeCommand("main")},
		{Tool: "claude", Name: "side", GlobalMode: "shared", ReloginCommand: claudeCommand("side")},
	}
	a.claudeRenewal.report = automaticRenewalReport{
		status: "active", ordinaryReloginAccount: "main", ordinaryReloginGeneration: generation,
		ordinaryReloginCommand: "kae relogin claude",
	}
	view := ui.NewTester(a.View, 360, 500)
	key := func() string { return overviewKeyLabel(a, "claude", "main") }
	if _, candidates := a.reloginOverviewAccounts(); len(candidates) != 1 || candidates[0].Name != "main" {
		t.Fatalf("ordinary warning attached to the wrong account: %+v", candidates)
	}
	if err := openOverviewPanel(a, view, "claude/main"); err != nil {
		t.Fatal(err, view.Texts())
	}
	view.Frame()
	if !view.Focused(a.text("reloginClaudeTerminalCopy")) {
		t.Fatal("the ordinary panel did not focus the global command", view.Texts())
	}
	view.Key(0, ui.KeyEscape)
	if !view.Focused(key()) {
		t.Fatal("closing the ordinary panel did not restore focus")
	}
	a.Accounts[0].Active, a.Accounts[1].Active = false, true
	if _, candidates := a.reloginOverviewAccounts(); len(candidates) != 0 {
		t.Fatalf("changing the global account kept a stale ordinary warning: %+v", candidates)
	}
	a.Accounts[0].Active, a.Accounts[1].Active = true, false
	if runtime.GOOS == "darwin" {
		a.Publish = func(func()) { t.Fatal("opening a guide unexpectedly published a result") }
		a.claudeRenewal.report.pendingBrowserAccounts = []string{"main"}
		browserCtx, cancel := context.WithCancel(t.Context())
		defer cancel()
		a.browserRelogin = &browserRelogin{key: "claude/main", mode: browserApplyClaude, cancel: cancel}
		if err := openOverviewPanel(a, view, "claude/main"); err != nil {
			t.Fatal(err)
		}
		view.Frame()
		cancelLabel := a.text("reloginBrowserCancel")
		if !view.Focused(cancelLabel) || !view.HasText(a.text("reloginClaudeTerminal")) {
			t.Fatal("the managed Cancel action and ordinary command did not coexist", view.Texts())
		}
		if err := view.Click(cancelLabel); err != nil || browserCtx.Err() == nil {
			t.Fatalf("managed cancellation did not reach the browser operation: %v", err)
		}
		view.Key(0, ui.KeyEscape)
		a.browserRelogin = nil
		a.claudeRenewal.report = automaticRenewalReport{status: "active", ordinaryStore: ordinaryClaudeStoreEstimate{
			account: "main", generation: generation, deadline: testNow.Add(24 * time.Hour),
		}}
		view.Frame()
		if a.reloginRowWarns(a.Accounts[0]) {
			t.Fatal("an ordinary estimate alone triggered a warning")
		}
		if err := openOverviewPanel(a, view, "claude/main"); err != nil {
			t.Fatal(err, view.Texts())
		}
		view.Frame()
		copyLabel := a.text("reloginClaudeTerminalCopy")
		if !view.Focused(a.text("reloginBrowserReview")) {
			t.Fatal("the ordinary estimate displaced the managed primary action", view.Texts())
		}
		if err := view.Click(copyLabel); err != nil || view.Clipboard() != "kae relogin claude main" {
			t.Fatal("the ordinary command was not available in the panel", err, view.Clipboard(), view.Texts())
		}
		a.Accounts[0].QuotaGeneration = quotaRecordTime{Time: testNow}
		view.SetClipboard("existing")
		if err := view.Click(copyLabel); err != nil {
			t.Fatal(err)
		}
		view.Frame()
		if view.Clipboard() != "existing" || view.HasText(copyLabel) {
			t.Fatal("a recaptured registration kept the previous command", view.Clipboard(), view.Texts())
		}
		view.Key(0, ui.KeyEscape)
	}
	a.Accounts[0].QuotaGeneration = generation
	a.claudeRenewal.report = automaticRenewalReport{status: "active", ordinaryStore: ordinaryClaudeStoreEstimate{
		account: "main", generation: generation, deadline: testNow.Add(24 * time.Hour),
	}}
	a.Switcher = nil
	a.focusTarget = a.reloginGuideFocus("claude/main")
	view.SetClipboard("existing")
	view.Frame()
	if !view.Focused(key()) {
		t.Fatal("the ordinary re-login entry did not receive focus", view.Texts())
	}
	view.KeyDown(ui.KeyEnter)
	view.Frame()
	if !view.Focused(a.text("reloginClaudeTerminalCopy")) {
		t.Fatal("the ordinary command did not open and receive focus when browser re-login was unavailable", view.Texts())
	}
	view.KeyRepeat(0, ui.KeyEnter)
	view.KeyUp(ui.KeyEnter)
	if view.Clipboard() != "existing" {
		t.Fatal("held Enter copied the ordinary command", view.Clipboard())
	}
	view.Key(0, ui.KeyEnter)
	if view.Clipboard() != "kae relogin claude main" {
		t.Fatal("Enter did not copy the ordinary command", view.Clipboard())
	}
}

func TestOverviewInlineReloginPreservesScrolledAccount(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the CLI browser login requires macOS")
	}
	a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("navigation invoked the runner")
		return runner.ReadResult{}, errRead
	})
	a.Publish = func(func()) { t.Error("navigation published a CLI result") }
	opened := false
	a.Manage = func() { opened = true }
	a.ReturnOverview = func() {
		a.HideManagement()
		a.RestoreManagementFocus()
		opened = false
	}
	a.Accounts = manyAccountRows()
	a.chooseFilter("codex")
	a.Japanese = true
	overview := ui.NewTesterWith(func(c *ui.Context) {
		theme := *c.Theme()
		theme.TooltipDelay = -1
		c.SetTheme(&theme)
		a.View(c)
	}, 360, 500, ui.TesterOptions{Preferences: ui.Preferences{TextScale: 1.5}})
	list, _ := overview.AccessByRole(ui.RoleList, a.text("accounts"))
	overview.Scroll(180, list.Bounds.Y+30, 0, 500.375)
	account := firstWholeAccountInViewport(t, a, overview)
	top := accountViewportTop(t, a, overview, account)
	if a.listScroll.Y <= 0 {
		t.Fatal("fixture did not scroll")
	}
	keyLabel := a.text("reloginGuide") + testSeparator(a.Japanese) + strings.Replace(account, "/", " / ", 1)
	assertReturn := func() {
		t.Helper()
		overview.Frame()
		if got := accountViewportTop(t, a, overview, account); math.Abs(float64(got-top)) > 1 ||
			!overview.Focused(keyLabel) || a.filter != "codex" || opened {
			t.Fatalf("return moved the account from %.3f to %.3f or lost filter or focus", top, got)
		}
	}
	if err := overview.Click(keyLabel); err != nil {
		t.Fatal(err)
	}
	if err := overview.Click(a.text("closeReloginPanel")); err != nil {
		t.Fatal(err)
	}
	assertReturn()

	overview.Key(0, ui.KeyEnter)
	primary, reachable := overview.AccessByRole(ui.RoleButton, a.text("reloginBrowserReview"))
	if !reachable || primary.Offscreen || !overview.Focused(primary.Name) {
		t.Fatal("the review action was not visible and focused at 150% text size", primary)
	}
	label := a.text("reloginAdvanced")
	advanced, found := overview.AccessByRole(ui.RoleButton, label)
	if !found || advanced.Bounds.X+advanced.Bounds.W > 360 {
		t.Fatal("the advanced action was clipped at the narrow width", advanced)
	}
	overview.Move(advanced.Bounds.X+advanced.Bounds.W/2, advanced.Bounds.Y+advanced.Bounds.H/2)
	overview.Frame()
	if _, shown := overview.AccessByRole(ui.RoleTooltip, label); !shown {
		t.Fatal("hover did not open the advanced action's tooltip")
	}
	overview.Key(0, ui.KeyEscape)
	if _, open := overview.AccessByRole(ui.RoleDialog, ""); open {
		t.Fatal("the tooltip intercepted Escape")
	}
	assertReturn()

	overview.Key(0, ui.KeyEnter)
	openAdvancedReloginIfAvailable(t, a, overview)
	management := ui.NewTester(a.ManagementView, 360, 600)
	if !opened || a.managementOrigin != reloginGuidePrefix+account || !management.HasText(a.text("reloginBrowserReview")) {
		t.Fatal("Advanced did not open the exact account guide", management.Texts())
	}
	if err := management.Click(a.text("managementOverview")); err != nil {
		t.Fatal(err)
	}
	assertReturn()
}

func TestReloginGuideNavigation(t *testing.T) {
	for _, tc := range []struct {
		tool  string
		width int
	}{
		{"claude", 360},
		{"codex", 450},
	} {
		t.Run(fmt.Sprintf("%s/%d", tc.tool, tc.width), func(t *testing.T) {
			a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				t.Error("opening guidance invoked the switch runner")
				return runner.ReadResult{}, nil
			})
			a.Japanese = true
			a.chooseFilter(tc.tool)
			a.selected, a.detailOpen = tc.tool+"/main", false
			a.ManagementAccount = a.selected
			previous := &switchOutcome{Target: switchTarget{Tool: tc.tool, Account: "main"}, Confirmed: true}
			a.switchPlan = previous
			var target *Account
			for i := range a.Accounts {
				if a.Accounts[i].key() == tc.tool+"/side" {
					target = &a.Accounts[i]
				}
			}
			if target == nil {
				t.Fatal("fixture account missing")
			}
			target.Credential = "expiring"
			target.ReloginBy = time.Date(2026, 11, 20, 17, 48, 21, 0, time.Local)
			if tc.tool == "claude" {
				target.ReloginCommand = claudeCommand("side")
			}
			a.accountObservedAt = testNow
			checked := "保存済み認証の確認時刻: " + testNow.Local().Format("01/02 15:04")
			checkedExact := "保存済み認証の確認時刻: " + testNow.Local().Format("2006-01-02 15:04:05")
			opened := false
			a.Manage = func() { opened = true }
			a.ReturnOverview = func() { opened = false; a.RestoreManagementFocus() }
			a.Publish = func(func()) { t.Error("navigation published a CLI result") }
			overview := ui.NewTester(a.View, tc.width, 600)
			label := overviewKeyLabel(a, tc.tool, "side")
			// Enter on a Claude key starts the one-step approval, so the panel
			// opens directly there.
			reopenFromKey := func() {
				t.Helper()
				if tc.tool == "claude" && runtime.GOOS == "darwin" {
					if err := openOverviewPanel(a, overview, target.key()); err != nil {
						t.Fatal(err)
					}
					return
				}
				overview.Key(0, ui.KeyEnter)
			}
			access, ok := overview.AccessByRole(ui.RoleButton, label)
			if !ok || !access.Focusable || access.Offscreen ||
				math.Abs(float64(access.Bounds.W)-34) > .01 || math.Abs(float64(access.Bounds.H)-34) > .01 ||
				access.Bounds.X+access.Bounds.W > float32(tc.width) {
				t.Fatal("re-login icon is not fully visible or keyboard focusable", access)
			}
			if !strings.Contains(access.Description, a.reloginDeadlineLabel(*target)) || !strings.Contains(access.Description, checkedExact) {
				t.Fatal("guidance button lacks its full deadline or check time", access)
			}
			if err := openOverviewPanel(a, overview, target.key()); err != nil {
				t.Fatal(err)
			}
			openAdvancedReloginIfAvailable(t, a, overview)
			management := ui.NewTester(a.ManagementView, tc.width, 600)
			if !opened || a.managementSection != managementAccount || a.managementOrigin != reloginGuidePrefix+target.key() || !management.Focused(a.text("managementOverview")) {
				t.Fatal("did not open exact account with return focus")
			}
			for _, text := range []string{a.text("reloginGuide"), "side", a.text("authExpiring"), a.reloginDeadlineText(*target, shortForm), checked, a.text("reloginScope")} {
				if !management.HasText(text) {
					t.Fatal("guidance missing", text, management.Texts())
				}
			}
			if a.managementLoading || a.switchApplying || a.switchPlan != previous || a.switchResult != nil || target.Active || a.detailOpen || a.selected != tc.tool+"/main" || a.ManagementAccount != a.selected {
				t.Fatal("guidance changed overview state or began an operation")
			}
			optionsLabel := a.text("reloginBrowserOptions")
			if runtime.GOOS == "darwin" {
				_, hasPrimary := management.AccessByRole(ui.RoleButton, "保存先を確認")
				options, hasOptions := management.AccessByRole(ui.RoleDisclosure, optionsLabel)
				if !hasPrimary || management.HasText("まず認証の保存先を確認します。") ||
					!hasOptions || options.Expanded ||
					management.HasText(a.text("reloginBrowserVerify")) || management.HasText(a.text("reloginBrowserSetup")) ||
					management.HasText(a.text("reloginBrowserStart")) || management.HasText(a.text("reloginBrowserContinueChrome")) {
					t.Fatal("the guide must lead with re-login and keep optional actions collapsed", management.Texts())
				}
			}
			namePrefix := fmt.Sprintf("%s-%d-ja", tc.tool, tc.width)
			writeTestPNG(t, os.Getenv("KAE_RELOGIN_GUIDE_RENDER_DIR"), namePrefix+"-overview", overview.Image())
			writeTestPNG(t, os.Getenv("KAE_RELOGIN_GUIDE_RENDER_DIR"), namePrefix+"-guide", management.Image())
			if runtime.GOOS == "darwin" {
				if err := management.Click(optionsLabel); err != nil || !management.HasText(a.text("reloginBrowserVerify")) ||
					!management.HasText(a.text("reloginBrowserSetup")) {
					t.Fatal("optional sign-in actions are unavailable after expanding", err, management.Texts())
				}
				if err := management.Click(optionsLabel); err != nil {
					t.Fatal(err)
				}
			}
			helpLabel := a.text("reloginCLIHelp")
			help, exists := management.AccessByRole(ui.RoleDisclosure, helpLabel)
			if !exists || help.Expanded || management.HasText(a.text("reloginChecks")) || management.HasText("kae relogin "+tc.tool) {
				t.Fatal("terminal recovery guidance must start collapsed", management.Texts())
			}
			if err := management.Click(helpLabel); err != nil {
				t.Fatal(err)
			}
			management.Frame()
			help, exists = management.AccessByRole(ui.RoleDisclosure, helpLabel)
			if !exists || !help.Expanded {
				t.Fatal("terminal recovery disclosure did not expand")
			}
			// Claude has one re-login, the CLI's relogin_command, beside the
			// command for a directory bound to an older per-account store.
			want, absent := []string{"kae add --restore " + tc.tool + " <account>"}, []string{a.text("reloginCommandCopy")}
			if tc.tool == "claude" {
				want, absent = []string{"kae relogin claude side", a.text("reloginClaudeCommand")}, []string{"kae add --restore claude <account>", a.text("reloginGlobalCurrent")}
			}
			for _, text := range append([]string{a.text("reloginChecks"), "kae status\nkae ls --pins", "kae relogin " + tc.tool}, want...) {
				if !management.HasText(text) {
					t.Fatal("expanded terminal guidance missing", text, management.Texts())
				}
			}
			for _, text := range absent {
				if management.HasText(text) {
					t.Fatal("expanded terminal guidance kept", text, management.Texts())
				}
			}
			if tc.tool == "claude" {
				management.SetClipboard("existing")
				if err := management.Click(a.text("reloginCommandCopy")); err != nil || management.Clipboard() != "kae relogin claude side" ||
					!management.HasText(a.text("reloginCommandCopied")) {
					t.Fatal("terminal recovery did not copy the CLI's relogin_command", err, management.Clipboard())
				}
			}
			writeTestPNG(t, os.Getenv("KAE_RELOGIN_GUIDE_RENDER_DIR"), namePrefix+"-expanded", management.Image())
			if err := management.Click(a.text("managementAccount")); err != nil {
				t.Fatal(err)
			}
			if management.HasText(a.text("reloginGuide")) || !management.HasText(a.text("inspectAccount")) {
				t.Fatal("the Account tab did not return to the normal account view", management.Texts())
			}
			if err := management.Click(a.text("managementOverview")); err != nil {
				t.Fatal(err)
			}
			overview.Frame()
			if opened || !overview.Focused(label) || a.filter != tc.tool || a.detailOpen || a.selected != tc.tool+"/main" {
				t.Fatal("return lost overview filter, disclosure, selection or guidance focus")
			}
			reopenFromKey()
			openAdvancedReloginIfAvailable(t, a, overview)
			management.Frame()
			if !opened || management.HasText("kae relogin "+tc.tool) {
				t.Fatal("keyboard activation did not reopen the guide with terminal help collapsed")
			}
			if err := management.Click(a.text("managementTool")); err != nil {
				t.Fatal(err)
			}
			if err := management.Click(a.text("managementAccount")); err != nil {
				t.Fatal(err)
			}
			if management.HasText(a.text("reloginGuide")) || !management.HasText(a.text("inspectAccount")) {
				t.Fatal("returning from Tool reopened the re-login guide")
			}
			target.Credential = "ok"
			if tc.tool == "codex" {
				target.Credential, target.ReloginBy = "", time.Time{}
			}
			management.Frame()
			if err := management.Click(a.text("managementOverview")); err != nil {
				t.Fatal(err)
			}
			overview.Frame()
			if opened || !overview.Focused(label) || a.reloginRowWarns(*target) {
				t.Fatal("a healthy, non-global account should keep its neutral key and return focus")
			}
			reopenFromKey()
			openAdvancedReloginIfAvailable(t, a, overview)
			management.Frame()
			if !opened || a.managementOrigin != reloginGuidePrefix+target.key() || target.Active ||
				!management.HasText(a.text("reloginCLIHelp")) {
				t.Fatal("the neutral key should reopen the account's recovery guide without selecting it", management.Texts())
			}
		})
	}
}

func TestDirectManagementReloginBackRevealsAccountOnOverviewActivation(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the CLI browser login requires macOS")
	}
	a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("navigation started a browser re-login operation")
		return runner.ReadResult{}, errRead
	})
	calls := make(chan runner.ReadRequest, 4)
	updates := make(chan func(), 4)
	a.Reader, _ = NewReader(a.Switcher.binary, func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
		calls <- req
		if slices.Equal(req.Args, []string{"ls", "account", "--cached-only", "--json"}) {
			return runner.ReadResult{Stdout: []byte(accountJSON)}, nil
		}
		return runner.ReadResult{ExitCode: 64}, nil
	})
	a.Publish = func(f func()) { updates <- f }
	a.ConfigureAutomaticRenewal(func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("navigation changed automatic renewal")
		return runner.ReadResult{}, errRead
	})
	a.cliIntent, a.overviewStarted = true, true
	a.accountObservedAt = a.Now()
	a.Manage = func() {}
	a.ReturnOverview = func() {
		a.HideManagement()
		a.RestoreManagementFocus()
		a.ActivateOverview()
	}
	a.chooseFilter("claude")
	a.accountQuery = "main"
	a.setManagementSection(managementAccount)
	a.ManagementTool, a.ManagementAccount = "codex", "codex/side"
	guide := ui.NewTester(a.ManagementView, 450, 600)
	if err := guide.Click(a.text("reloginBrowserOpenGuide")); err != nil {
		t.Fatal(err, guide.Texts())
	}
	if a.browserRelogin != nil || a.loading || a.automaticRenewal.request != nil || a.claudeRenewal.request != nil || len(calls) != 0 {
		t.Fatal("opening the guide started a CLI read")
	}
	guide.Key(0, ui.KeyEscape)
	activationReads := map[string]bool{
		"relogin --automatic status --json":        true,
		"relogin --automatic status claude --json": true,
		"ls account --cached-only --json":          true,
	}
	for range len(activationReads) {
		select {
		case req := <-calls:
			command := strings.Join(req.Args, " ")
			if !activationReads[command] || req.BrowserRelogin {
				t.Fatalf("unexpected activation read: %+v", req)
			}
			delete(activationReads, command)
		case <-time.After(2 * time.Second):
			t.Fatal("missing normal overview activation read")
		}
		receiveUpdate(t, updates)()
	}
	overview := ui.NewTester(a.View, 450, 700)
	if a.selected != "codex/side" || !overview.Focused(a.text("reloginGuide")+" · codex / side") {
		t.Fatal("Back did not reveal and focus the account selected in Management", overview.Texts())
	}
	if len(calls) != 0 || a.browserRelogin != nil {
		t.Fatal("Back started an extra CLI read or browser re-login operation")
	}
}

func TestReloginGuideRefresh(t *testing.T) {
	for _, tc := range []struct {
		name, credential, verdict string
	}{
		{"ok", "ok", "期限の警告なし"},
		{"omitted", "", "保存済みの認証判定はありません。"},
		{"stale", "stale", "再ログインが必要"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				t.Error("guidance invoked switch")
				return runner.ReadResult{}, errRead
			})
			a.Japanese = true
			a.Manage = func() {}
			a.ReturnOverview = a.RestoreManagementFocus
			a.ManagementAccount = "claude/main"
			expires := a.Now().Add(30 * time.Minute)
			snapshot := quotaSnapshot{ObservedAt: a.Now(), Accounts: []quotaAccount{
				{Tool: "claude", Name: "main", ReloginCommand: claudeCommand("main")},
				{Tool: "claude", Name: "side", Credential: "expiring", ReloginBy: expires, ReloginCommand: claudeCommand("side")},
			}}
			a.applyQuota(snapshot)
			overview := ui.NewTester(a.View, 360, 600)
			shortcut := a.text("reloginGuide") + testSeparator(a.Japanese) + "claude / side"
			if err := overview.Click(shortcut); err != nil {
				t.Fatal(err)
			}
			management := ui.NewTester(a.ManagementView, 360, 600)
			command := "kae relogin claude"
			deadline := a.reloginDeadlineText(a.Accounts[1], shortForm)
			if err := management.Click(a.text("reloginCLIHelp")); err != nil {
				t.Fatal(err)
			}
			management.Frame()
			if !management.HasText(command) || deadline == "" || !management.HasText(deadline) {
				t.Fatal("expiring credential lacks its recovery guide or deadline")
			}
			snapshot.Accounts[1].Credential = tc.credential
			if tc.credential == "" {
				snapshot.Accounts[1].ReloginBy = time.Time{}
			}
			snapshot.ObservedAt = snapshot.ObservedAt.Add(time.Minute)
			a.applyQuota(snapshot)
			management.Frame()
			writeTestPNG(t, os.Getenv("KAE_RELOGIN_GUIDE_RENDER_DIR"), "refreshed-"+tc.name, management.Image())
			if !management.HasText(command) || !management.HasText("kae relogin claude side") {
				t.Fatal("refresh removed the opened recovery instructions", management.Texts())
			}
			if !management.HasText(a.text("reloginScope")) || management.HasText(deadline) {
				t.Fatal("refreshed guide lost its scope or retained an expiring-only deadline")
			}
			if !management.HasText("side") || !management.HasText(tc.verdict) || a.ManagementAccount != "claude/main" {
				t.Fatal("refresh lost the guide's account or new verdict", management.Texts())
			}
			if err := management.Click(a.text("managementOverview")); err != nil {
				t.Fatal(err)
			}
			overview.Frame()
			if !overview.Focused(shortcut) {
				t.Fatal("Back did not focus the account's re-login key")
			}
		})
	}
}

func TestReloginGuideLiveRefresh(t *testing.T) {
	for _, tc := range []struct {
		name        string
		returnEarly bool
	}{
		{name: "guide stays open"},
		{name: "Back before publication", returnEarly: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := testApp()
			t.Cleanup(a.Close)
			a.live, a.managementCLI = true, true
			a.selected, a.ManagementAccount = "claude/main", "claude/main"
			expires := testNow.Add(30 * time.Minute)
			a.Accounts = []Account{
				{Tool: "claude", Name: "main", Credential: "ok"},
				{Tool: "claude", Name: "side", Credential: "expiring", ReloginBy: expires},
			}
			a.Manage = func() {}
			a.ReturnOverview = func() {
				a.HideManagement()
				a.RestoreManagementFocus()
			}
			updates := make(chan func(), 1)
			a.Publish = func(fn func()) { updates <- fn }
			raw := fmt.Sprintf(`{"schema_version":1,"accounts":[{"tool":"claude","account":"main","credential":"ok"},{"tool":"claude","account":"side","credential":"stale","relogin_by":%q}]}`, expires.Format(time.RFC3339))
			reader, err := NewReader(filepath.Join(t.TempDir(), "kae"), func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
				if !slices.Equal(request.Args, []string{"ls", "account", "--json"}) {
					t.Errorf("unexpected CLI request: %v", request.Args)
					return runner.ReadResult{}, errRead
				}
				return runner.ReadResult{Stdout: []byte(raw)}, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			a.ConfigureOverview(reader)
			overview := ui.NewTester(a.View, 450, 600)
			if err := overview.Click(a.text("refreshLive")); err != nil {
				t.Fatal(err)
			}
			shortcut := a.text("reloginGuide") + " · claude / side"
			if err := overview.Click(shortcut); err != nil {
				t.Fatal(err)
			}
			management := ui.NewTester(a.ManagementView, 450, 600)
			deadline := a.reloginDeadlineText(a.Accounts[1], shortForm)
			if deadline == "" || !management.HasText(deadline) {
				t.Fatal("the expiring account's deadline was missing", management.Texts())
			}
			if tc.returnEarly {
				if err := management.Click(a.text("managementOverview")); err != nil {
					t.Fatal(err)
				}
			}
			receiveUpdate(t, updates)()
			if a.loading || a.failed || a.Accounts[1].Credential != "stale" {
				t.Fatal("the live refresh did not publish the stale credential")
			}
			if tc.returnEarly {
				overview.Frame()
				if a.managementReloginGuide {
					t.Fatal("the completed refresh restored the removed guide")
				}
				if !overview.Focused(shortcut) {
					t.Fatal("focus did not stay on the re-login key after refresh")
				}
				return
			}
			management.Frame()
			if !management.HasText("side") || !management.HasText(a.text("authStale")) ||
				!management.HasText(a.text("reloginCLIHelp")) || management.HasText("kae relogin claude") || management.HasText(deadline) ||
				!management.Focused(a.text("managementOverview")) || a.ManagementAccount != "claude/main" {
				t.Fatal("refresh lost the guide's account, new verdict, or focus", management.Texts())
			}
			if err := management.Click(a.text("managementOverview")); err != nil {
				t.Fatal(err)
			}
			overview.Frame()
			if !overview.Focused(shortcut) {
				t.Fatal("Back did not focus the refreshed account's re-login key")
			}
		})
	}
}

func TestReloginGuideTabDuringRefresh(t *testing.T) {
	a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Fatal("unexpected switch call")
		return runner.ReadResult{}, nil
	})
	a.Manage = func() {}
	a.Accounts = []Account{
		{Tool: "codex", Name: "main", Credential: "ok"},
		{Tool: "codex", Name: "side", Credential: "expiring"},
		{Tool: "codex", Name: "zeta", Credential: "ok"},
	}
	a.managementOrigin = reloginGuidePrefix + "codex/side"
	a.RestoreManagementFocus()
	overview := ui.NewTester(a.View, 450, 600)
	if !overview.Focused(a.text("reloginGuide") + " · codex / side") {
		t.Fatal("the shortcut did not acquire focus")
	}

	a.Accounts[1].Credential = "stale"
	overview.Key(0, ui.KeyTab)
	if !overview.Focused(a.quickSwitchLabel(switchTarget{Tool: "codex", Account: "zeta"})) {
		t.Fatal("refresh took focus away from the Tab destination")
	}
}

func TestReloginGuideBackOverridesOldFocus(t *testing.T) {
	for _, update := range []string{"current", "stale", "removed"} {
		a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
			t.Fatal("unexpected switch call")
			return runner.ReadResult{}, nil
		})
		a.Manage = func() {}
		a.ReturnOverview = a.RestoreManagementFocus
		a.Accounts = []Account{
			{Tool: "claude", Name: "main", Credential: "ok"},
			{Tool: "claude", Name: "side", Credential: "expiring"},
			{Tool: "claude", Name: "zeta", Credential: "ok"},
		}
		overview := ui.NewTester(a.View, 450, 600)
		shortcut := a.text("reloginGuide") + " · claude / side"
		if err := overview.Click(shortcut); err != nil {
			t.Fatal(err)
		}
		management := ui.NewTester(a.ManagementView, 450, 600)
		if !overview.Focused(shortcut) {
			t.Fatalf("shortcut did not acquire focus, target %q", a.focusTarget)
		}
		overview.Key(0, ui.KeyTab)
		if !overview.Focused(a.quickSwitchLabel(switchTarget{Tool: "claude", Account: "zeta"})) {
			t.Fatalf("Tab did not establish another prior focus: %q", a.focusTarget)
		}
		if err := management.Click(a.text("managementOverview")); err != nil {
			t.Fatal(err)
		}
		expected := shortcut
		switch update {
		case "stale":
			a.Accounts[1].Credential = "stale"
		case "removed":
			a.Accounts = a.Accounts[:1]
			expected = a.text("commandPalette")
		}
		overview.Frame()
		if !overview.Focused(expected) {
			t.Errorf("refresh=%s: Back did not restore focus to %q, target %q", update, expected, a.focusTarget)
		}
	}
}
