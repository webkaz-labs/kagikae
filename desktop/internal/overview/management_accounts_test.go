package overview

import (
	"context"
	"os"
	"runtime"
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
		{Tool: "cursor", Name: "main", Credential: "ok"},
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
		{"cursor/main", ok, never},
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
			if tt.HasText(a.text("accountsColumnState")) != tc.table {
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
			// Cursor row does not.
			if tt.HasText(a.text("accountReloginOpen") + testSeparator(a.Japanese) + "cursor main") {
				t.Fatal("a Cursor row offered a re-login action")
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

func TestManagementAccountsInspectAction(t *testing.T) {
	a := accountsTableApp(t)
	selected := a.selected
	tt := ui.NewTester(a.ManagementView, 820, 2200)
	if err := tt.Click(a.text("accountInspect") + " · codex side"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.ManagementAccount != "codex/side" || a.selected != selected {
		t.Fatal("the inspect action did not select the account for inspection only", a.ManagementAccount, a.selected)
	}
	if !tt.Focused(a.text("accountCheckDetailsChrome")) {
		t.Fatal("focus did not move to the inspector's details", a.managementFocusTarget)
	}
}

func TestManagementAccountsDemo(t *testing.T) {
	a := testApp()
	a.setManagementSection(managementAccount)
	selected := a.selected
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
	if err := tt.Click(a.text("accountInspect") + " · claude side"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.ManagementAccount != "claude/side" || a.selected != selected || a.managementFocusTarget != "management-account-details:claude/side" {
		t.Fatal("the demo inspect action chose the wrong target", a.ManagementAccount, a.selected, a.managementFocusTarget)
	}
	if !tt.Focused("side") {
		t.Fatal("focus did not move to the inspected account's heading")
	}
}

func TestManagementAccountsFocusFollowsTableToCards(t *testing.T) {
	a := accountsTableApp(t)
	tt := ui.NewTester(a.ManagementView, 820, 2600)
	action := a.text("accountInspect") + " · codex side"
	for i := 0; i < 80 && !tt.Focused(action); i++ {
		tt.Key(0, ui.KeyTab)
	}
	if !tt.Focused(action) {
		t.Fatal("the row's inspect action is not keyboard reachable")
	}
	// Nothing rebinds the focus: the row and cell keys alone carry it.
	a.managementFocusTarget = ""
	tt.SetSize(450, 2600)
	tt.Frame()
	if tt.HasText(a.text("accountsColumnState")) || !tt.Focused(action) {
		t.Fatal("focus did not follow the row from the table to its card", tt.HasText(a.text("accountsColumnState")))
	}
}
