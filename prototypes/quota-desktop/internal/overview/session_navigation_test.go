package overview

import (
	"context"
	"os"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
)

func TestOverviewSessionsNavigationPreservesContext(t *testing.T) {
	for _, japanese := range []bool{false, true} {
		a := New(japanese)
		var reads atomic.Int32
		a.Reader = &Reader{binary: "/fixture/kae", dir: "/fixture", run: func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
			reads.Add(1)
			return runner.ReadResult{}, errRead
		}}
		a.Publish = func(fn func()) { fn() }
		a.chooseFilter("claude")
		a.openDetail("claude/main")
		a.ManagementTool = "codex"
		opened := false
		a.Manage = func() { opened = true }
		a.ReturnOverview = func() {
			opened = false
			a.CloseManagement()
			a.RestoreManagementFocus()
		}
		overview := ui.NewTesterWith(a.View, 450, 500, ui.TesterOptions{Preferences: ui.Preferences{TextScale: 1.5}})
		if japanese {
			writeTestPNG(t, os.Getenv("KAE_SESSIONS_RENDER_DIR"), "overview-ja", overview.Image())
		}
		if err := overview.Click(a.text("sessionsAction")); err != nil {
			t.Fatal(err)
		}
		if !opened || a.managementSection != managementTool || a.managementTool() != "claude" {
			t.Fatal("sessions did not open the filtered provider in management")
		}
		management := ui.NewTester(a.ManagementView, 560, 500)
		if japanese {
			writeTestPNG(t, os.Getenv("KAE_SESSIONS_RENDER_DIR"), "claude-management-ja", management.Image())
		}
		if !management.Focused("claude") {
			t.Fatal("sessions did not focus the selected provider")
		}
		if japanese {
			management.KeyRepeat(0, ui.KeyEscape)
			if !opened {
				t.Fatal("held Escape returned to the overview")
			}
			management.Key(0, ui.KeyEscape)
		} else if err := management.Click(a.text("managementOverview")); err != nil {
			t.Fatal(err)
		}
		overview.Frame()
		if japanese {
			overview.KeyRepeat(0, ui.KeyEscape)
		}
		if opened || a.selected != "claude/main" || a.filter != "claude" || !a.detailOpen || !overview.Focused(a.text("sessionsAction")) {
			t.Fatal("return did not restore the overview context and action focus")
		}
		if reads.Load() != 0 {
			t.Fatal("navigation performed a CLI read")
		}

		a.chooseFilter("codex")
		overview.Frame()
		if err := overview.Click(a.text("sessionsAction")); err != nil {
			t.Fatal(err)
		}
		management.Frame()
		if !management.HasText(a.text("sessionsCLIRequired")) || management.HasText(a.text("sessionsRead")) {
			t.Fatal("disconnected Codex route did not explain how to get session data")
		}
	}
}
