package overview

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
)

func TestOverviewReloginWarningUsesSelectedLoginScope(t *testing.T) {
	a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("relogin warning classification invoked the CLI runner")
		return runner.ReadResult{}, nil
	})
	a.Manage = func() {}
	a.Japanese = true
	a.Accounts = []Account{
		{
			Tool: "claude", Name: "main", Active: true, GlobalMode: "shared", Credential: "expiring",
			ReloginBy: testNow.Add(72 * time.Hour), SharedConfigLoginAt: testNow.Add(-time.Hour),
		},
		{Tool: "claude", Name: "side", GlobalMode: "shared", Credential: "stale"},
	}
	accounts, warnings := a.reloginOverviewAccounts()
	if len(accounts) != 2 || len(warnings) != 1 || warnings[0].Name != "side" || a.isReloginOverviewCandidate(accounts[0]) {
		t.Fatalf("the selected shared login inherited its saved snapshot warning: accounts=%d warnings=%+v", len(accounts), warnings)
	}
	if a.reloginRowWarns(accounts[0]) || !a.reloginGuideAvailable(accounts[0]) {
		t.Fatal("the selected shared login should keep a neutral re-login action")
	}
	if details := a.credentialDescription(accounts[0]); !strings.Contains(details, a.text("savedAuthDeadline")) ||
		!strings.Contains(details, a.text("claudeSharedLoginDeadlineUnknown")) {
		t.Fatal("the saved estimate and shared login status should stay available in details", details)
	}
	a.Accounts[0].Active, a.Accounts[1].Active = false, true
	if _, warnings := a.reloginOverviewAccounts(); len(warnings) != 1 || warnings[0].Name != "side" || a.reloginRowWarns(a.Accounts[0]) {
		t.Fatal("switching away brought back the managed login's saved-snapshot warning", warnings)
	}
	for i := range a.Accounts {
		a.Accounts[i].GlobalMode, a.Accounts[i].IsolatedAccount = "isolated", "side"
	}
	if a.reloginRowWarns(a.Accounts[0]) {
		t.Fatal("a different account's isolated selection should not affect this managed login")
	}
	for i := range a.Accounts {
		a.Accounts[i].GlobalMode, a.Accounts[i].IsolatedAccount = "isolated", "main"
	}
	if _, warnings := a.reloginOverviewAccounts(); len(warnings) != 2 {
		t.Fatal("a shared login hid a warning for the isolated selection", warnings)
	}
}

func TestOverviewReloginSummaryOpensExactAccountWithoutReading(t *testing.T) {
	a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("relogin summary navigation invoked the CLI runner")
		return runner.ReadResult{}, nil
	})
	a.Japanese = true
	a.Accounts = []Account{
		{Tool: "codex", Name: "main", Credential: "ok"},
		{Tool: "codex", Name: "side", Credential: "expiring", ReloginBy: testNow.Add(time.Hour)},
		{Tool: "claude", Name: "main", Credential: "stale"},
		{Tool: "cursor", Name: "main", Credential: "stale"},
	}
	a.chooseFilter("codex")
	a.detailOpen = true
	opened := false
	a.Manage = func() { opened = true }
	a.ReturnOverview = func() { a.RestoreManagementFocus() }

	overview := ui.NewTester(a.View, 360, 560)
	const label = "再ログイン · 失効 1件 · 期限間近 1件"
	const claude = "再ログイン案内 · claude / main"
	key, ok := overview.AccessByRole(ui.RoleDisclosure, label)
	refresh, hasRefresh := overview.AccessByRole(ui.RoleButton, a.text("refreshLive"))
	if !ok || !key.Focusable || key.Offscreen || key.Bounds.W != 34 || key.Bounds.H != 34 ||
		!hasRefresh || key.Bounds.X+key.Bounds.W > refresh.Bounds.X ||
		key.Bounds.Y >= refresh.Bounds.Y+refresh.Bounds.H || refresh.Bounds.Y >= key.Bounds.Y+key.Bounds.H {
		t.Fatal("warning summary should fit beside Refresh as an accessible icon", key, refresh)
	}
	click := func(view *ui.Tester, label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatal(err, view.Texts())
		}
		view.Frame()
	}
	writeTestPNG(t, os.Getenv("KAE_RELOGIN_BULK_RENDER_DIR"), "overview-collapsed-ja", overview.Image())
	a.focusTarget = reloginToggleKey([]Account{a.Accounts[1]})
	overview.Frame()
	overview.Key(0, ui.KeyEnter)
	if overview.HasText("cursor") || a.filter != "codex" {
		t.Fatal("summary must show only eligible accounts without changing the filter", overview.Texts())
	}
	writeTestPNG(t, os.Getenv("KAE_RELOGIN_BULK_RENDER_DIR"), "overview-candidates-ja", overview.Image())
	click(overview, a.text("backToAccounts"))
	if a.reloginOverviewOpen || !a.detailOpen || !overview.Focused(label) {
		t.Fatal("toolbar Back did not close the candidate list and restore the underlying view")
	}
	overview.Key(0, ui.KeyEnter)
	click(overview, claude)
	management := ui.NewTester(a.ManagementView, 360, 600)
	if !opened || a.managementOrigin != reloginGuidePrefix+"claude/main" {
		t.Fatal("summary did not navigate to the selected account")
	}
	click(management, a.text("managementOverview"))
	overview.Frame()
	if !overview.Focused(claude) {
		t.Fatal("returning from the guide did not restore the candidate's focus")
	}

	a.Accounts[2].Credential = "ok"
	overview.Frame()
	const soonOnly = "再ログイン · 期限間近 1件"
	if !overview.Focused(soonOnly) || overview.HasText(claude) {
		t.Fatal("removed candidate did not restore focus to the summary", overview.Texts())
	}
	overview.Key(0, ui.KeyEscape)
	overview.Frame()
	if a.reloginOverviewOpen || !overview.Focused(soonOnly) || a.filter != "codex" {
		t.Fatalf("Escape must return to the prior account list: open %t, target %q, summary focused %t",
			a.reloginOverviewOpen, a.focusTarget, overview.Focused(soonOnly))
	}

	a.Accounts[1].Credential = "ok"
	overview.Frame()
	if overview.HasText(soonOnly) || !overview.Focused(a.text("reloginAction")) {
		t.Fatal("cleared warnings must retain focus on the neutral key", overview.Texts())
	}

	a.Accounts[2].Credential = "stale"
	a.focusTarget = reloginToggleKey([]Account{a.Accounts[2]})
	overview.Frame()
	overview.Key(0, ui.KeyEnter)
	click(overview, claude)
	management.Frame()
	a.Accounts[2].Credential = "ok"
	overview.Frame()
	click(management, a.text("managementOverview"))
	overview.Frame()
	if a.focusTarget != overviewFilterKey+"codex" || !overview.Focused("codex") {
		t.Fatal("cleared cross-filter candidate did not return to the original filter", overview.Texts())
	}

	a.detailOpen = false
	a.Accounts[2].Credential = "stale"
	overview.Frame()
	click(overview, "再ログイン · 失効 1件")
	a.focusTarget = reloginSummaryBackKey
	overview.Frame()
	if !overview.Focused(a.text("backToAccounts")) {
		t.Fatal("candidate-only toolbar Back did not receive focus")
	}
	a.Accounts[2].Credential = "ok"
	overview.Frame()
	if a.focusTarget != overviewFilterKey+"codex" || !overview.Focused("codex") {
		t.Fatal("removing the candidate-only Back control did not restore the filter focus", overview.Texts())
	}
}

func TestOverviewReloginKeyOpensUnknownAccountsWithoutWarning(t *testing.T) {
	a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("manual relogin navigation invoked the CLI runner")
		return runner.ReadResult{}, nil
	})
	a.Japanese = true
	a.Accounts = []Account{
		{Tool: "claude", Name: "main"},
		{Tool: "codex", Name: "side", Credential: "ok"},
		{Tool: "cursor", Name: "main"},
	}
	a.Manage = func() {}
	a.ReturnOverview = a.RestoreManagementFocus
	view := ui.NewTester(a.View, 360, 560)
	const keyLabel = "再ログイン"
	const accountLabel = "再ログイン案内 · claude / main"
	const folder = "KAE_RELOGIN_BULK_RENDER_DIR"
	tap := func(view *ui.Tester, label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatal(err, view.Texts())
		}
		view.Frame()
	}
	if _, ok := view.AccessByRole(ui.RoleDisclosure, keyLabel); !ok {
		t.Fatal("missing neutral re-login key")
	}
	writeTestPNG(t, os.Getenv(folder), "overview-relogin-key-ja", view.Image())
	tap(view, keyLabel)
	if !view.Focused(accountLabel) {
		t.Fatal("opening with the key did not focus the first account")
	}
	if !view.HasText(a.text("authUnknown")) || !view.HasText(a.text("authOK")) || view.HasText("cursor") {
		t.Fatal("manual re-login list should show registered supported accounts with their known verdicts", view.Texts())
	}
	tap(view, accountLabel)
	guide := ui.NewTester(a.ManagementView, 360, 620)
	if a.managementOrigin != reloginGuidePrefix+"claude/main" || !guide.HasText(a.text("reloginVerdictMissing")) ||
		!guide.HasText(a.text("reloginCLIHelp")) {
		t.Fatal("the selected account's guide must explain recovery even when the verdict is unknown", guide.Texts())
	}
	tap(guide, a.text("managementOverview"))
	view.Frame()
	if !view.Focused(accountLabel) {
		t.Fatal("return did not restore focus to the chosen account")
	}

	a.Accounts[1].Credential = "stale"
	view.Frame()
	const warning = "再ログイン · 失効 1件"
	if _, stillListed := view.AccessByRole(ui.RoleButton, accountLabel); stillListed || !view.Focused(warning) {
		t.Fatal("new warning did not switch the open list and restore focus to the summary", view.Texts())
	}
}

func TestManagementBatchReloginEntryIsFictionalOnly(t *testing.T) {
	a := New(true)
	a.managementSection = managementAccount
	management := ui.NewTester(a.ManagementView, 450, 680)
	label := a.text("batchReloginDemo")
	if err := management.Click(label); err != nil {
		t.Fatal(err, management.Texts())
	}
	management.Frame()
	if a.managementBatchRelogin == nil || !management.HasText("一括再ログインのデモ") {
		t.Fatal("demo did not open", management.Texts())
	}
	writeTestPNG(t, os.Getenv("KAE_RELOGIN_BULK_RENDER_DIR"), "batch-selection-ja", management.Image())
	management.Key(0, ui.KeyEscape)
	management.Frame()
	if a.managementBatchRelogin != nil || !management.Focused(label) {
		t.Fatal("Escape did not return focus to the batch demo entry")
	}

	a.cliIntent = true
	management.Frame()
	if management.HasText(label) || a.canDemoBatchRelogin() {
		t.Fatal("the fictional demo entry appeared in CLI-connected mode")
	}
}
