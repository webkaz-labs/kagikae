package overview

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

func accountsTableApp(t *testing.T) *App {
	t.Helper()
	a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Fatal("unexpected CLI call")
		return runner.ReadResult{}, nil
	})
	a.Manage = func() {}
	by := time.Date(2026, 11, 16, 17, 0, 0, 0, time.Local)
	a.Now = func() time.Time { return by.Add(-24 * time.Hour) }
	a.Accounts = []Account{
		{Tool: "claude", Name: "main", Credential: "ok", Active: true},
		{Tool: "claude", Name: "side", Credential: "stale", ReloginBy: by},
		{Tool: "codex", Name: "alt", Credential: "expiring", ReloginBy: by.Add(48 * time.Hour)},
		{Tool: "codex", Name: "main", Credential: "expiring", ReloginBy: by.Add(-48 * time.Hour)},
		{Tool: "codex", Name: "side"},
	}
	a.ManagementAccount = "claude/main"
	a.setManagementSection(managementAccount)
	return a
}

func TestManagementAccountsTable(t *testing.T) {
	for _, tc := range []struct {
		name          string
		width         int
		scale         float32
		japanese      bool
		wantStale     string
		wantExpiring  string
		wantColumnTop bool
	}{
		{"wide en", 820, 1, false, "Re-login needed", "Expiring 11/18", true},
		{"wide ja", 820, 1, true, "再ログインが必要", "期限間近 11/18", true},
		{"narrow ja", 450, 1, true, "再ログインが必要", "期限間近 11/18", false},
		{"scaled ja", 360, 1.5, true, "再ログインが必要", "期限間近 11/18", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := accountsTableApp(t)
			a.Japanese = tc.japanese
			tt := ui.NewTesterWith(a.ManagementView, tc.width, 1400, ui.TesterOptions{Preferences: ui.Preferences{TextScale: tc.scale}})
			if tt.HasText(a.text("accountsColumnState")) != tc.wantColumnTop {
				t.Fatal("table or card layout chosen wrongly", tt.Texts())
			}
			for _, want := range []string{a.text("accountsTableTitle"), tc.wantStale, tc.wantExpiring, a.text("authOK"), a.text("authUnknown"), a.activeLabel(a.Accounts[0])} {
				if !tt.HasText(want) {
					t.Fatal("missing", want, tt.Texts())
				}
			}
			if dir := os.Getenv("KAE_ACCOUNTS_RENDER_DIR"); dir != "" {
				writeTestPNG(t, dir, tc.name, tt.Image())
			}
			label := a.text("accountInspect") + " · codex side"
			if err := tt.Click(label); err != nil {
				t.Fatal(err)
			}
			if a.ManagementAccount != "codex/side" {
				t.Fatal("the inspect action did not select the account", a.ManagementAccount)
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

func TestManagementAccountsTableDemo(t *testing.T) {
	a := testApp()
	a.setManagementSection(managementAccount)
	tt := ui.NewTester(a.ManagementView, 820, 1000)
	for _, want := range []string{a.text("accountsTableTitle"), a.text("authStale"), a.text("accountStateExpiring") + " " + a.fixture.auth["claude/side"].by.Local().Format("01/02")} {
		if !tt.HasText(want) {
			t.Fatal("demo table missing", want, tt.Texts())
		}
	}
}
