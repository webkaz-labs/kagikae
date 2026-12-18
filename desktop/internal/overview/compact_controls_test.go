package overview

import (
	"context"
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/currentactivity"
)

// TestManagementButtonsKeepTheirContentWidth opens each management view whose
// button once stretched across the page and expects the button no wider than
// 24 rem at 820 and 1400 points, and inside the window at 360.
func TestManagementButtonsKeepTheirContentWidth(t *testing.T) {
	for _, tc := range []struct {
		name, button string
		open         func(t *testing.T) *App
	}{
		{"claude saved record", "保存した作業記録を開く、side-project / 入力検証", func(t *testing.T) *App {
			a := New(true)
			t.Cleanup(a.Close)
			a.setSessionTool("claude")
			a.setManagementSection(managementSessions)
			return a
		}},
		{"codex saved records", "保存記録を開く", func(t *testing.T) *App {
			a := New(true)
			t.Cleanup(a.Close)
			a.setSessionTool("codex")
			a.setManagementSection(managementSessions)
			a.ConfigureDesktopLinkActivity(func(currentactivity.DesktopThread) (func(context.Context) currentactivity.Result, func()) {
				t.Fatal("rendering the link control opened a source")
				return nil, nil
			}, func(func()) {})
			return a
		}},
	} {
		for _, width := range []int{360, 820, 1400} {
			t.Run(fmt.Sprint(tc.name, "-", width), func(t *testing.T) {
				a := tc.open(t)
				var cap float32
				tt := ui.NewTester(func(c *ui.Context) { cap = c.Theme().Rem(24); a.ManagementView(c) }, width, 900)
				tt.SetLocale("ja")
				tt.Frame()
				button, ok := tt.AccessByRole(ui.RoleButton, tc.button)
				if !ok {
					t.Fatalf("no %q button: %v", tc.button, tt.Texts())
				}
				if button.Bounds.W > cap+.5 {
					t.Fatalf("%q is %v wide, cap %v", tc.button, button.Bounds.W, cap)
				}
				assertWithinWidth(t, tt, width)
			})
		}
	}
}
