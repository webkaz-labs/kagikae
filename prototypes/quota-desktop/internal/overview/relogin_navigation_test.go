package overview

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
)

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
			opened := false
			a.Manage = func() { opened = true }
			a.ReturnOverview = func() { opened = false; a.RestoreManagementFocus() }
			a.Publish = func(func()) { t.Error("navigation published a CLI result") }
			overview := ui.NewTester(a.View, tc.width, 600)
			name := tc.tool + " / side"
			label := a.text("reloginGuide") + " · " + name
			access, ok := overview.AccessByRole(ui.RoleButton, label)
			if !ok || !strings.Contains(access.Description, a.recordedReloginDeadline(*target)) {
				t.Fatal("separate guidance button lacks its full saved deadline", access)
			}
			if err := overview.Click(label); err != nil {
				t.Fatal(err)
			}
			management := ui.NewTester(a.ManagementView, tc.width, 600)
			if !opened || a.managementSection != managementAccount || a.managementOrigin != reloginGuidePrefix+target.key() || !management.Focused(a.text("managementOverview")) {
				t.Fatal("did not open exact account with return focus")
			}
			for _, text := range []string{a.text("reloginGuide"), "side", a.text("authExpiring"), a.reloginDeadlineLabel(*target), a.text("reloginScope"), a.text("reloginChecks"), "kae status\nkae ls --pins", "kae relogin " + tc.tool, "kae add --restore " + tc.tool + " <account>"} {
				if !management.HasText(text) {
					t.Fatal("guidance missing", text, management.Texts())
				}
			}
			if a.managementLoading || a.switchApplying || a.switchPlan != previous || a.switchResult != nil || target.Active || a.detailOpen || a.selected != tc.tool+"/main" || a.ManagementAccount != a.selected {
				t.Fatal("guidance changed overview state or began an operation")
			}
			namePrefix := fmt.Sprintf("%s-%d-ja", tc.tool, tc.width)
			writeTestPNG(t, os.Getenv("KAE_RELOGIN_GUIDE_RENDER_DIR"), namePrefix+"-overview", overview.Image())
			writeTestPNG(t, os.Getenv("KAE_RELOGIN_GUIDE_RENDER_DIR"), namePrefix+"-guide", management.Image())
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
			if err := overview.Click(label); err != nil {
				t.Fatal(err)
			}
			management.Frame()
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
			management.Frame()
			if err := management.Click(a.text("managementOverview")); err != nil {
				t.Fatal(err)
			}
			overview.Frame()
			if opened || !overview.Focused(name) {
				t.Fatal("return failed to focus the row after its guidance action disappeared")
			}
		})
	}
}
