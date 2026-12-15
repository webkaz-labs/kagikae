package overview

import (
	"context"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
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
				status := a.text("liveCompact") + testItemSlash(a.Japanese) + a.text("usedCompact")
				if tt.HasText(status) || !strings.Contains(cli.Description, a.overviewSourceLabel()+testItemSlash(a.Japanese)+a.text("usedCompact")) {
					t.Fatalf("the connected source should appear only in refresh help: %+v", cli)
				}
				help := a.text("cacheHint") + "\n" + a.text("cacheCompact")
				if !strings.HasSuffix(cli.Description, help) {
					t.Fatalf("single CLI action lost original-reading guidance: got %q want %q", cli.Description, help)
				}
				buttonCount := 0
				for _, node := range tt.AccessAll() {
					if node.Role == ui.RoleButton && node.Name == cliName {
						buttonCount++
					}
				}
				if buttonCount != 1 {
					t.Fatalf("connected state has %d accessible CLI action buttons", buttonCount)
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
				focused := focusedAccess(tt)
				if len(focused) != 1 || focused[0].Name == "" || focused[0].Name == cliName {
					t.Fatalf("Tab after the CLI action did not advance to one distinct focus target: %+v", focused)
				}
			})
		}
	}
}

func TestSyntheticOverviewKeepsSeparateRefreshAndCLIRead(t *testing.T) {
	for _, japanese := range []bool{false, true} {
		t.Run(map[bool]string{true: "ja", false: "en"}[japanese], func(t *testing.T) {
			a := testApp()
			a.Japanese = japanese
			a.Reader, _ = NewReader("/tmp/kae", func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				return runner.ReadResult{}, errRead
			})
			tt := ui.NewTesterWith(a.View, 360, 480, ui.TesterOptions{})
			demoName, cliName := a.text("refresh"), a.text("readCompact")
			demo, demoOK := tt.AccessByRole(ui.RoleButton, demoName)
			cli, cliOK := tt.AccessByRole(ui.RoleButton, cliName)
			if !demoOK || !cliOK || demo.Bounds.W <= 0 || cli.Bounds.W <= 0 {
				t.Fatal("synthetic overview lost its two distinct visible actions")
			}
			if demo.Description != a.overviewSourceLabel()+testItemSlash(a.Japanese)+a.text("usedCompact")+"\n"+demoName ||
				cli.Description != a.text("cacheHint")+"\n"+a.text("cacheCompact") {
				t.Fatalf("synthetic action help changed: demo=%+v cli=%+v", demo, cli)
			}
			seen := map[string]bool{}
			for i := 0; i < 64 && (!seen[demoName] || !seen[cliName]); i++ {
				tt.Key(0, ui.KeyTab)
				for _, node := range focusedAccess(tt) {
					if node.Name == demoName || node.Name == cliName {
						seen[node.Name] = true
					}
				}
			}
			if !seen[demoName] || !seen[cliName] {
				t.Fatalf("synthetic actions are not separate keyboard focus targets: %#v", seen)
			}
		})
	}
}

func focusedAccess(tt *ui.Tester) []ui.AccessInfo {
	var focused []ui.AccessInfo
	for _, node := range tt.AccessAll() {
		if node.Focused {
			focused = append(focused, node)
		}
	}
	return focused
}
