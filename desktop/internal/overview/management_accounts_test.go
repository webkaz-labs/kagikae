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
	approval := a.text("rowApprovalNeeded")
	if runtime.GOOS != "darwin" {
		approval = a.text("authOK")
	}
	for _, tc := range []struct {
		key  string
		word string
		warn bool
	}{
		{"claude/main", a.text("authOK"), false},
		{"claude/side", a.text("rowReloginNeeded"), true},
		{"claude/alt", approval, runtime.GOOS == "darwin"},
		{"claude/beta", a.text("savedAuthCompactExpiring") + " 11/18", true},
		{"claude/zeta", "", false},
		{"codex/alt", a.text("authExpiring"), false},
		{"codex/main", a.text("rowReloginNeeded"), true},
		{"codex/side", a.text("rowReloginNeeded"), true},
		{"cursor/main", a.text("authOK"), false},
	} {
		tool, name, _ := strings.Cut(tc.key, "/")
		row := accountRegistration(a.Accounts, tool, name)
		word, warn := a.accountAuthWord(row)
		if tc.key == "claude/zeta" {
			tc.word = a.sharedLoginCompact(row)
		}
		if word != tc.word || warn != tc.warn {
			t.Errorf("%s: got %q warn=%v, want %q warn=%v", tc.key, word, warn, tc.word, tc.warn)
		}
	}
}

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
			if tt.HasText(a.text("accountReloginOpen") + " · cursor main") {
				t.Fatal("a Cursor row offered a re-login action")
			}
			if err := tt.Click(a.text("accountReloginOpen") + " · claude side"); err != nil {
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
	if !tt.Focused(a.text("toolReadingDetails")) {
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
	if !tt.HasText("side") {
		t.Fatal("the inspected account is not shown")
	}
}
