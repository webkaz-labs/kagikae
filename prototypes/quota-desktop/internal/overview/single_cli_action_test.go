package overview

import (
	"context"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
)

func TestCLIConnectedStartupUsesOneCLIAction(t *testing.T) {
	for _, japanese := range []bool{false, true} {
		for _, state := range []string{"pending", "stopped", "failed"} {
			t.Run(state+map[bool]string{true: "/ja", false: "/en"}[japanese], func(t *testing.T) {
				a := testApp()
				a.Japanese = japanese
				a.cliIntent = true
				a.overviewPending = state == "pending"
				a.failed = state == "failed"
				tt := ui.NewTester(a.View, 360, 480)
				cliName := a.text("readCompact")
				cli, ok := tt.AccessByRole(ui.RoleButton, cliName)
				if !ok || cli.Bounds.W <= 0 || cli.Bounds.H <= 0 {
					t.Fatalf("connected state lacks visible CLI action %q: %v", cliName, tt.Texts())
				}
				if _, ok := tt.AccessByRole(ui.RoleButton, a.text("refresh")); ok {
					t.Fatal("connected state exposed synthetic refresh")
				}
				other := a.text("refreshLive")
				if cliName == other {
					other = a.text("readCompact")
				}
				if _, ok := tt.AccessByRole(ui.RoleButton, other); ok {
					t.Fatalf("connected state exposed duplicate CLI action %q", other)
				}
				// The single visible CLI action is also the only CLI action in Tab order.
				for i := 0; i < 32; i++ {
					tt.Key(0, ui.KeyTab)
					cli, _ = tt.AccessByRole(ui.RoleButton, cliName)
					if cli.Focused {
						break
					}
				}
				if !cli.Focused {
					t.Fatal("CLI action is not keyboard reachable")
				}
				tt.Key(0, ui.KeyTab)
				for _, name := range []string{a.text("readCompact"), a.text("refreshLive")} {
					if name == cliName {
						continue
					}
					candidate, _ := tt.AccessByRole(ui.RoleButton, name)
					if candidate.Focused {
						t.Fatalf("Tab reached duplicate CLI action %q", name)
					}
				}
			})
		}
	}
}

func TestSyntheticOverviewKeepsSeparateRefreshAndCLIRead(t *testing.T) {
	a := testApp()
	a.Reader, _ = NewReader("/tmp/kae", func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		return runner.ReadResult{}, errRead
	})
	tt := ui.NewTesterWith(a.View, 360, 480, ui.TesterOptions{})
	if _, ok := tt.AccessByRole(ui.RoleButton, a.text("refresh")); !ok {
		t.Fatal("synthetic overview lost its demo refresh")
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, a.text("readCompact")); !ok {
		t.Fatal("synthetic overview lost its explicit CLI read")
	}
}
