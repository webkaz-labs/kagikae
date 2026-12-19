package overview

import (
	"context"
	"fmt"
	"math"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

var accountsTableNow = time.Date(2026, 11, 16, 17, 0, 0, 0, time.Local)

func accountsTableApp(t *testing.T) *App {
	t.Helper()
	a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("an unrequested CLI call")
		return runner.ReadResult{}, errRead
	})
	t.Cleanup(a.Close)
	a.Publish, a.Manage = func(func()) {}, func() {}
	now := accountsTableNow
	a.Now = func() time.Time { return now }
	saved := reloginWarningSavedCredential
	a.Accounts = []Account{
		{Tool: "claude", Name: "main", Credential: "ok", ReloginWarningStore: saved, Active: true},
		{Tool: "claude", Name: "side", Credential: "stale", ReloginWarningStore: saved, ReloginBy: now.Add(-time.Hour)},
		{Tool: "claude", Name: "alt", Credential: "ok", ReloginWarningStore: saved},
		{Tool: "claude", Name: "beta", Credential: "expiring", ReloginWarningStore: saved, ReloginBy: now.Add(48 * time.Hour)},
		{Tool: "claude", Name: "zeta", Credential: "ok", ReloginWarningStore: reloginWarningManagedLogin, SharedConfigLoginAt: now.Add(-time.Hour)},
		{Tool: "codex", Name: "alt", Credential: "expiring", ReloginWarningStore: saved, ReloginBy: now.Add(48 * time.Hour)},
		{Tool: "codex", Name: "main", Credential: "stale", ReloginWarningStore: saved, ReloginBy: now.Add(-48 * time.Hour)},
		{Tool: "codex", Name: "side", Credential: "ok", managedLogin: codexLoginObservation{state: codexLoginRequired, observedAt: now.Add(-time.Minute)}},
		{Tool: "opencode", Name: "main", Credential: "ok"},
		{Tool: "claude", Name: "gamma", Credential: "stale", ReloginWarningStore: reloginWarningManagedLogin},
		{Tool: "claude", Name: "delta", Credential: "stale"},
		{Tool: "codex", Name: "zeta"},
	}
	if runtime.GOOS == "darwin" {
		a.claudeRenewal.report.pendingBrowserAccounts = []string{"alt"}
	}
	a.ManagementAccount = "claude/main"
	a.setManagementSection(managementAccount)
	return a
}

func TestAccountAuthWordMatchesTheOverviewJudgment(t *testing.T) {
	a := accountsTableApp(t)
	ok := func(*App, Account) string { return a.text("authOK") }
	relogin := func(*App, Account) string { return a.text("rowReloginNeeded") }
	expiring := func(*App, Account) string { return a.text("savedAuthCompactExpiring") + " 11/18" }
	approval := func(*App, Account) string { return a.text("rowApprovalNeeded") }
	if runtime.GOOS != "darwin" {
		approval = ok
	}
	for _, tc := range []struct {
		key  string
		want func(*App, Account) string
		// warn is the warning flag; a filled-in stale word warns only when the
		// inspector's re-login key would.
		warn func(*App, Account) bool
	}{
		{"claude/main", ok, never},
		{"claude/side", relogin, always},
		{"claude/alt", approval, func(*App, Account) bool { return runtime.GOOS == "darwin" }},
		{"claude/beta", expiring, always},
		// A managed-login warning source reads the shared login's word.
		{"claude/zeta", func(a *App, row Account) string { return a.sharedLoginCompact(row) }, never},
		// No shared login observed, or no warning source: nothing to warn about.
		{"claude/gamma", ok, never},
		{"claude/delta", ok, never},
		// Codex's saved credential is filled in from the CLI's judgment.
		{"codex/alt", expiring, always},
		{"codex/main", relogin, func(*App, Account) bool { return runtime.GOOS == "darwin" }},
		{"codex/side", relogin, always},
		{"codex/zeta", ok, never},
		{"opencode/main", ok, never},
	} {
		tool, name, _ := strings.Cut(tc.key, "/")
		row := accountRegistration(a.Accounts, tool, name)
		word, warn := a.accountAuthWord(row)
		if want := tc.want(a, row); word != want || warn != tc.warn(a, row) {
			t.Errorf("%s: got %q warn=%v, want %q warn=%v", tc.key, word, warn, want, tc.warn(a, row))
		}
	}
}

func never(*App, Account) bool  { return false }
func always(*App, Account) bool { return true }

func TestManagementAccountsTable(t *testing.T) {
	for _, tc := range []struct {
		name     string
		width    int
		scale    float32
		japanese bool
		table    bool
	}{
		{"wide en", 820, 1, false, true},
		{"wide ja", 820, 1, true, true},
		{"narrow ja", 450, 1, true, false},
		{"scaled ja", 360, 1.5, true, false},
		{"wide scaled ja", 820, 1.5, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := accountsTableApp(t)
			a.Japanese = tc.japanese
			tt := ui.NewTesterWith(a.ManagementView, tc.width, 2200, ui.TesterOptions{Preferences: ui.Preferences{TextScale: tc.scale}})
			if _, table := tt.AccessByRole(ui.RoleTable, a.text("accountsTableTitle")); table != tc.table {
				t.Fatal("table or card layout chosen wrongly", tt.Texts())
			}
			if !tc.table && !tt.HasText(a.text("accountsColumnDeadline")) {
				t.Fatal("a card's deadline has no heading")
			}
			by := a.Accounts[3].ReloginBy
			for _, want := range []string{
				a.text("accountsTableTitle"), a.text("rowReloginNeeded"), a.text("savedAuthCompactExpiring") + " 11/18",
				a.text("authOK"), a.text("authDeadlineUnavailable"), shortTime(by), a.sharedLoginCompact(a.Accounts[4]),
			} {
				if !tt.HasText(want) {
					t.Fatal("missing", want, tt.Texts())
				}
			}
			if node, ok := tt.Access(shortTime(by)); !ok || node.Description != exactTime(by) {
				t.Fatal("the exact time is not the deadline's description", node)
			}
			if dir := os.Getenv("KAE_ACCOUNTS_RENDER_DIR"); dir != "" {
				writeTestPNG(t, dir, tc.name, tt.Image())
			}
			if runtime.GOOS == "darwin" && !tt.HasText(a.text("rowApprovalNeeded")) {
				t.Fatal("the pending approval has no word", tt.Texts())
			}
			// Only rows whose tool has a guide offer the re-login action; the
			// opencode row does not.
			if tt.HasText(a.text("accountReloginOpen") + testSeparator(a.Japanese) + "opencode main") {
				t.Fatal("an opencode row offered a re-login action")
			}
			if err := tt.Click(a.text("accountReloginOpen") + testSeparator(a.Japanese) + "claude side"); err != nil {
				t.Fatal(err)
			}
			if !a.managementReloginGuide || a.managementOrigin != reloginGuidePrefix+"claude/side" {
				t.Fatal("the re-login action did not open the guide")
			}
		})
	}
}

func TestManagementAccountsRowSelectsTheAccount(t *testing.T) {
	a := accountsTableApp(t)
	tt := ui.NewTester(a.ManagementView, 820, 2200)
	if err := tt.Click("codex side"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.ManagementAccount != "codex/side" || !tt.Focused("codex side") {
		t.Fatal("the row did not select its account and keep focus beside the details", a.ManagementAccount, a.managementFocusTarget)
	}
	row, ok := tt.AccessByRole(ui.RoleButton, "codex side")
	heading, headed := tt.AccessByRole(ui.RoleHeading, "codex side")
	if !ok || !row.Checked || !headed || heading.Bounds.X < row.Bounds.X+row.Bounds.W {
		t.Fatal("the selected row is not marked or its details are not beside the table", row.Checked, row.Bounds, headed, heading.Bounds, tt.Texts())
	}
	// Overview selects the same account when Management returns to it.
	a.RestoreManagementFocus()
	if a.selected != "codex/side" || a.focusTarget != "" {
		t.Fatal("Overview did not share the account Management selected", a.selected, a.focusTarget)
	}
}

func TestManagementAccountsNarrowListLeadsToDetails(t *testing.T) {
	for _, tc := range []struct {
		width int
		scale float32
	}{{450, 1}, {820, 1.5}} {
		t.Run(fmt.Sprintf("%d@%g", tc.width, tc.scale), func(t *testing.T) {
			a := accountsTableApp(t)
			a.ReturnOverview = func() {}
			tt := ui.NewTesterWith(a.ManagementView, tc.width, 2200, ui.TesterOptions{Preferences: ui.Preferences{TextScale: tc.scale}})
			if err := tt.Click("codex side"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if a.ManagementAccount != "codex/side" || tt.HasText(a.text("accountsTableTitle")) || !tt.Focused("codex side") {
				t.Fatal("choosing a row did not open its details in place of the table with focus on their heading", tt.Texts())
			}
			heading, ok := tt.AccessByRole(ui.RoleHeading, "codex side")
			if !ok || !heading.Focused {
				t.Fatal("the details' heading does not hold focus", heading)
			}
			tt.Key(0, ui.KeyEscape)
			if !tt.HasText(a.text("accountsTableTitle")) || !tt.Focused("codex side") || a.ManagementAccount != "codex/side" {
				t.Fatal("Escape did not return to the table with focus on the row", tt.Texts())
			}
			if err := tt.Click("codex side"); err != nil {
				t.Fatal(err)
			}
			if err := tt.Click(a.text("backToAccounts")); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if !tt.HasText(a.text("accountsTableTitle")) || !tt.Focused("codex side") {
				t.Fatal("Back did not return to the table with focus on the row", tt.Texts())
			}
		})
	}
}

func TestManagementAccountsDemo(t *testing.T) {
	a := testApp()
	a.setManagementSection(managementAccount)
	tt := ui.NewTester(a.ManagementView, 820, 1400)
	by := a.fixture.auth["claude/side"].by
	for _, want := range []string{a.text("accountsTableTitle"), a.text("rowReloginNeeded"), a.text("savedAuthCompactExpiring") + " " + by.Local().Format("01/02")} {
		if !tt.HasText(want) {
			t.Fatal("demo table missing", want, tt.Texts())
		}
	}
	if tt.HasText(a.text("accountReloginOpen")) {
		t.Fatal("a demo row offered a re-login action")
	}
	if err := tt.Click("claude side"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.ManagementAccount != "claude/side" || a.managementFocusTarget != accountsSelectKey("claude/side") {
		t.Fatal("the demo row chose the wrong target", a.ManagementAccount, a.managementFocusTarget)
	}
	if _, ok := tt.AccessByRole(ui.RoleHeading, "claude side"); !ok || !tt.HasText("~/code/side-project") {
		t.Fatal("the demo details lack the account's heading or its bound project", tt.Texts())
	}
}

func TestManagementAccountsFocusFollowsTableToCards(t *testing.T) {
	a := accountsTableApp(t)
	tt := ui.NewTester(a.ManagementView, 820, 2600)
	action := "codex side"
	for i := 0; i < 80 && !tt.Focused(action); i++ {
		tt.Key(0, ui.KeyTab)
	}
	if !tt.Focused(action) {
		t.Fatal("the row's select control is not keyboard reachable")
	}
	// Nothing rebinds the focus: the row and cell keys alone carry it.
	a.managementFocusTarget = ""
	tt.SetSize(450, 2600)
	tt.Frame()
	if tt.HasText(a.text("accountsColumnState")) || !tt.Focused(action) {
		t.Fatal("focus did not follow the row from the table to its card", tt.HasText(a.text("accountsColumnState")))
	}
}

func TestManagementAccountsRowSwitchTakesTheOverviewRoute(t *testing.T) {
	previews := make(chan runner.ReadRequest, 1)
	a := switchApp(t, func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
		previews <- req
		return runner.ReadResult{}, errRead
	})
	a.Publish = func(func()) {}
	setFixtureSwitchSelection(a.Accounts, "codex", "main", switchShared)
	for i := range a.Accounts {
		if a.Accounts[i].key() == "codex/main" {
			a.Accounts[i].Active, a.Accounts[i].GlobalMode = true, "shared"
		}
	}
	a.setManagementSection(managementAccount)
	tt := ui.NewTester(a.ManagementView, 820, 1400)
	main, _ := a.switchAccountTarget("codex/main", false)
	side, _ := a.switchAccountTarget("codex/side", false)
	if node, ok := tt.AccessByRole(ui.RoleButton, a.quickSwitchActionLabel(main)); ok {
		t.Fatal("the row of the selection in effect offered a switch", node.Name, a.Accounts)
	}
	label := a.quickSwitchActionLabel(side)
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	select {
	case req := <-previews:
		if !slices.Contains(req.Args, "--dry-run") || !slices.Contains(req.Args, "side") {
			t.Fatal("the row's switch did not start the Overview's preview", req.Args)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the row's switch did not start a preview")
	}
	if target := a.quickSwitchTarget; target == nil || target.Tool != "codex" || target.Account != "side" || a.quickSwitchSource != "codex/side" {
		t.Fatal("the row's switch did not take the Overview row's route", a.quickSwitchTarget)
	}
}

func TestManagementAccountsRowChoiceClearsAnotherCodexRestart(t *testing.T) {
	a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("choosing a row invoked the CLI")
		return runner.ReadResult{}, errRead
	})
	a.setManagementSection(managementAccount)
	a.setSwitchRestart(true)
	if a.switchRestartAccount != "codex/side" {
		t.Fatal("fixture did not allow the restart", a.switchRestartAccount)
	}
	tt := ui.NewTester(a.ManagementView, 820, 1400)
	if err := tt.Click("codex main"); err != nil {
		t.Fatal(err)
	}
	if a.switchRestartAccount != "" {
		t.Fatal("choosing another Codex account kept the restart allowed for the previous one")
	}
}

func TestManagementAccountsQuotaLeadsToOverviewHistory(t *testing.T) {
	a := accountsTableApp(t)
	returned := false
	a.ReturnOverview = func() { returned = true; a.RestoreManagementFocus() }
	a.selected = "claude/main"
	a.SetManagementAccount("codex/side")
	tt := ui.NewTester(a.ManagementView, 820, 2200)
	if err := tt.Click(a.text("accountQuotaHistory")); err != nil {
		t.Fatal(err)
	}
	if !returned || a.selected != "codex/side" || !a.detailOpen || a.focusTarget != accountDrawerHeadingKey {
		t.Fatal("the quota panel did not open the account's Overview details", returned, a.selected, a.detailOpen, a.focusTarget)
	}
}

func TestManagementSessionsEntryKeepsSessionsAndTheirTool(t *testing.T) {
	a, _ := managementNavigationFixture(t)
	a.Manage = func() {}
	a.SessionTool = "codex"
	a.SetManagementAccount("codex/main")
	truncated := false
	a.sessions = &sessionReport{ObservedAt: testNow, State: "available", Truncated: &truncated}
	a.selected = "opencode/main"
	a.requestSessions()
	if a.ManagementAccount != "opencode/main" || a.sessionTool() != "codex" || a.sessions == nil || a.sessionStale {
		t.Fatal("the Sessions entry did not adopt the Overview account while keeping its tool and list",
			a.ManagementAccount, a.sessionTool(), a.sessionStale)
	}
	tt := ui.NewTester(a.ManagementView, 820, 1400)
	openManagementTab(t, tt, a, "managementAccount")
	if err := tt.Click("claude side"); err != nil {
		t.Fatal(err)
	}
	if a.sessionTool() != "codex" || a.sessionStale || a.selected != "claude/side" {
		t.Fatal("choosing an account changed the session tool, aged the list or left Overview behind", a.sessionTool(), a.sessionStale, a.selected)
	}
}

func TestManagementAccountsToolWithoutBindingsOrSessions(t *testing.T) {
	a := accountsTableApp(t)
	a.SetManagementAccount("opencode/main")
	tt := ui.NewTester(a.ManagementView, 820, 2200)
	if !tt.HasText(a.text("switchToolUnsupported")) || tt.HasText(a.text("accountPinsTitle")) ||
		tt.HasText(a.text("accountReloginOpen")+testSeparator(a.Japanese)+"opencode main") {
		t.Fatal("a Tier 2 account's details lost the switch refusal or offered bindings or re-login", tt.Texts())
	}
}

func TestManagementTableChoiceDoesNotOutliveItsVisit(t *testing.T) {
	a := accountsTableApp(t)
	returned := 0
	a.ReturnOverview = func() { returned++; a.RestoreManagementFocus() }
	tt := ui.NewTester(a.ManagementView, 820, 2200)
	if err := tt.Click("codex side"); err != nil {
		t.Fatal(err)
	}
	if a.selected != "codex/side" {
		t.Fatal("the table's choice did not become the Overview selection", a.selected)
	}
	// Close Management, choose in Overview, then come back through Sessions.
	a.HideManagement()
	a.CloseManagementWindow()
	a.selected = "claude/main"
	a.requestSessions()
	a.RestoreManagementFocus()
	if a.selected != "claude/main" || a.ManagementAccount != "claude/main" {
		t.Fatal("an earlier table choice replaced the Overview selection", a.selected, a.ManagementAccount)
	}
}

func TestManagementAccountsRowSwitchReviewOpensInOverview(t *testing.T) {
	for _, known := range []bool{false, true} {
		t.Run(fmt.Sprintf("known=%v", known), func(t *testing.T) {
			a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				return runner.ReadResult{}, errRead
			})
			updates := make(chan func(), 2)
			a.Publish = func(fn func()) { updates <- fn }
			if known {
				setFixtureSwitchSelection(a.Accounts, "codex", "main", switchShared)
				for i := range a.Accounts {
					if a.Accounts[i].key() == "codex/main" {
						a.Accounts[i].Active, a.Accounts[i].GlobalMode = true, "shared"
					}
				}
			}
			overview := 0
			a.ReturnOverview = func() { overview++; a.RestoreManagementFocus() }
			a.setManagementSection(managementAccount)
			tt := ui.NewTester(a.ManagementView, 450, 1600)
			side, _ := a.switchAccountTarget("codex/side", false)
			if err := tt.Click(a.quickSwitchActionLabel(side)); err != nil {
				t.Fatal(err)
			}
			if known {
				// The failed preview asks for the review once it is published.
				if overview != 0 || a.quickSwitchOpen {
					t.Fatal("the review opened before the preview finished")
				}
				receiveUpdate(t, updates)()
			}
			if overview != 1 || !a.quickSwitchOpen || a.focusTarget != quickSwitchBackKey || a.quickSwitchSource != "codex/side" {
				t.Fatal("the review did not open in a front Overview", overview, a.quickSwitchOpen, a.focusTarget)
			}
			tt.Frame()
			if !tt.HasText(a.text("quickSwitchInOverview")) {
				t.Fatal("the table does not say where the review is", tt.Texts())
			}
			main, _ := a.switchAccountTarget("claude/side", false)
			if node, ok := tt.AccessByRole(ui.RoleButton, a.quickSwitchActionLabel(main)); !ok || !node.Disabled {
				t.Fatal("another row could replace the open review", node)
			}
			a.startManagementRowSwitch("claude/side")
			if a.quickSwitchTarget == nil || a.quickSwitchSource != "codex/side" {
				t.Fatal("a second row replaced the open review")
			}
			if err := tt.Click(a.text("quickSwitchReviewInOverview")); err != nil || overview != 2 {
				t.Fatal("the notice did not bring the review forward", err, overview)
			}
		})
	}
}

func TestManagementAccountsWideChoiceKeepsFocusWhenNarrowed(t *testing.T) {
	a := accountsTableApp(t)
	tt := ui.NewTester(a.ManagementView, 820, 2200)
	if err := tt.Click("codex side"); err != nil || !tt.Focused("codex side") {
		t.Fatal("choosing beside the details did not keep the row's focus", err)
	}
	tt.SetSize(450, 2200)
	tt.Frame()
	if !tt.HasText(a.text("accountsTableTitle")) || !tt.Focused("codex side") {
		t.Fatal("narrowing the window lost the chosen row's focus", tt.Texts())
	}
}

func TestManagementAccountsTableBesideTheDetailsAlignsItsColumns(t *testing.T) {
	a := accountsTableApp(t)
	tt := ui.NewTester(a.ManagementView, 820, 2200)
	if !managementAccountSplitAt(820, 1) || managementAccountSplitAt(760, 1) {
		t.Fatal("the side-by-side condition does not follow the table and details' widths")
	}
	if _, ok := tt.AccessByRole(ui.RoleTable, a.text("accountsTableTitle")); !ok {
		t.Fatal("the account states are no longer a table")
	}
	// Each row's cells follow it in order; the nth cell of every row starts
	// at one x.
	columns := map[int]float32{}
	cell, rows := -1, 0
	for _, node := range tt.AccessAll() {
		switch node.Role {
		case ui.RoleRow:
			cell = 0
			rows++
		case ui.RoleRowHeader, ui.RoleCell:
			if cell < 0 {
				continue
			}
			if x, seen := columns[cell]; seen && math.Abs(float64(x-node.Bounds.X)) > .5 {
				t.Fatalf("cell %d starts at %v in one row and %v in another", cell, x, node.Bounds.X)
			}
			columns[cell] = node.Bounds.X
			cell++
		}
	}
	// Beside the details the table has the account cell and the actions.
	if rows < 3 || len(columns) != 2 {
		t.Fatal("the table beside the details lacks its rows or cells", rows, columns)
	}
	if _, ok := tt.AccessByRole(ui.RoleColumnHeader, a.text("accountsColumnActive")); ok {
		t.Fatal("the table beside the details repeats the global column the account cell carries")
	}
	if !tt.HasText(a.activeLabel(a.Accounts[0])) {
		t.Fatal("the account cell dropped the global selection")
	}
}

// managementAccountSplitAt reports the side-by-side layout for a window width
// and text scale.
func managementAccountSplitAt(width int, scale float32) bool {
	split := false
	tt := ui.NewTesterWith(func(c *ui.Context) { split = managementAccountSplit(c) }, width, 600, ui.TesterOptions{Preferences: ui.Preferences{TextScale: scale}})
	tt.Frame()
	return split
}

func TestManagementAccountsDetailEntryThenWideChoiceKeepsFocusWhenNarrowed(t *testing.T) {
	a := accountsTableApp(t)
	a.Manage = func() {}
	a.requestManagementFor(managementAccount, "claude/main", "detail-manage")
	tt := ui.NewTester(a.ManagementView, 820, 2200)
	if err := tt.Click("codex side"); err != nil || !tt.Focused("codex side") {
		t.Fatal("choosing beside the details did not keep the row's focus", err)
	}
	tt.SetSize(450, 2200)
	tt.Frame()
	if !tt.HasText(a.text("accountsTableTitle")) || !tt.Focused("codex side") || a.managementAccountDetail {
		t.Fatal("the entry's details replaced the table after a choice beside them", tt.Texts())
	}
}

func TestManagementToolChoiceKeepsTheAccountsSwitchPlan(t *testing.T) {
	a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("choosing a tool invoked the CLI")
		return runner.ReadResult{}, errRead
	})
	target, ok := a.switchTarget()
	if !ok {
		t.Fatal("missing management target")
	}
	plan := &switchOutcome{Target: target, Confirmed: true}
	a.switchPlan = plan
	a.setSessionTool("claude")
	if a.switchPlan != plan || a.sessionTool() != "claude" {
		t.Fatal("the session and places tool discarded the account's switch plan")
	}
}

func TestManagementRowSwitchReviewWaitsOnAnotherPage(t *testing.T) {
	a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		return runner.ReadResult{}, errRead
	})
	updates := make(chan func(), 2)
	a.Publish = func(fn func()) { updates <- fn }
	setFixtureSwitchSelection(a.Accounts, "codex", "main", switchShared)
	overview := 0
	a.ReturnOverview = func() { overview++; a.RestoreManagementFocus() }
	a.setManagementSection(managementAccount)
	a.startManagementRowSwitch("codex/side")
	a.setManagementSection(managementSessions)
	receiveUpdate(t, updates)()
	tt := ui.NewTester(a.ManagementView, 820, 900)
	if overview != 0 || !a.quickSwitchOpen || !tt.HasText(a.text("quickSwitchInOverview")) {
		t.Fatal("the review hid Management over another page's work or left no notice", overview, a.quickSwitchOpen)
	}
	if err := tt.Click(a.text("quickSwitchReviewInOverview")); err != nil || overview != 1 {
		t.Fatal("the notice did not bring the review forward", err, overview)
	}
}

func TestManagementAccountChoiceKeepsProjectRereadNotice(t *testing.T) {
	a, calls := managementNavigationFixture(t)
	a.management.Scope = a.managementScope()
	a.management.pinReadback = "pinRereadDiffers"
	a.setManagementSection(managementProject)
	tt := ui.NewTester(a.ManagementView, 820, 900)
	if !tt.HasText(a.text("pinRereadDiffers")) {
		t.Fatal("fixture did not show the reread notice")
	}
	a.SetManagementAccount("claude/main")
	tt.Frame()
	if !tt.HasText(a.text("pinRereadDiffers")) || a.managementLoading || calls.Load() != 0 {
		t.Fatal("choosing an account dropped the reread notice or read the project again")
	}
}

func TestManagementTableChoiceOpensAllInOverview(t *testing.T) {
	for _, tc := range []struct {
		name, filter, query string
		// wantFilter and wantQuery are Overview's after choosing codex side.
		wantFilter, wantQuery string
	}{
		{"filter hides the row", "claude", "side", "", "side"},
		{"search hides the row", "", "main", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := accountsTableApp(t)
			a.chooseFilter(tc.filter)
			a.accountQuery = tc.query
			tool := a.sessionTool()
			tt := ui.NewTester(a.ManagementView, 820, 2200)
			if err := tt.Click("codex side"); err != nil {
				t.Fatal(err)
			}
			if a.filter != tc.wantFilter || a.accountQuery != tc.wantQuery || a.selected != "codex/side" || a.sessionTool() != tool {
				t.Fatal("the choice did not reveal the row in Overview as wanted, or moved the session tool",
					a.filter, a.accountQuery, a.selected, a.sessionTool())
			}
		})
	}
}

// TestAccountRowsSelectWhereverTheyArePressed presses an account's row away
// from its name, in the table beside the details, the full table and the
// cards, and expects it selected as a press on the name selects it.
func TestAccountRowsSelectWhereverTheyArePressed(t *testing.T) {
	for _, width := range []int{820, 1400, 360} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			a := accountsTableApp(t)
			tt := ui.NewTester(a.ManagementView, width, 2200)
			tt.Frame()
			name, ok := tt.AccessByRole(ui.RoleButton, "claude side")
			if !ok {
				t.Fatalf("no claude side control: %v", tt.Texts())
			}
			tt.ClickAt(name.Bounds.X+name.Bounds.W+24, name.Bounds.Y+name.Bounds.H/2)
			tt.Frame()
			if a.ManagementAccount != "claude/side" {
				t.Fatalf("a press beside the name selected %q", a.ManagementAccount)
			}
		})
	}
}
