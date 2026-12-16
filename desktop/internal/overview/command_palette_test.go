package overview

import (
	"context"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

func chooseOverviewCommand(t *testing.T, view *ui.Tester, a *App, title string) {
	t.Helper()
	if err := view.Click(a.text("commandPalette")); err != nil {
		t.Fatal(err)
	}
	view.Type(title)
	if option, ok := view.AccessByRole(ui.RoleOption, title); !ok || !option.Selected {
		t.Fatalf("palette did not select %q", title)
	}
	view.Key(0, ui.KeyEnter)
}

func TestOverviewCommandPaletteFocus(t *testing.T) {
	a := testApp()
	dismissed := false
	a.Dismiss = func() { dismissed = true }
	tt := ui.NewTester(a.View, 450, 620)

	palette, paletteOK := tt.AccessByRole(ui.RoleButton, a.text("commandPalette"))
	refresh, refreshOK := tt.AccessByRole(ui.RoleButton, a.text("refresh"))
	if !paletteOK || !refreshOK || palette.Bounds.Y != refresh.Bounds.Y || palette.Bounds.X >= refresh.Bounds.X {
		t.Fatalf("palette and refresh controls do not share the utility row: %v and %v", palette.Bounds, refresh.Bounds)
	}
	if err := tt.Click(a.text("commandPalette")); err != nil {
		t.Fatal(err)
	}
	if _, ok := tt.AccessByRole(ui.RoleDialog, a.text("commandPalette")); !ok {
		t.Fatal("palette button did not open the palette")
	}
	tt.Key(0, ui.KeyEscape)
	if dismissed || a.palette.Open || !tt.Focused(a.text("commandPalette")) {
		t.Fatal("Escape did not return focus to the palette button")
	}

	tt.Key(ui.Cmd, ui.KeyF)
	tt.Key(ui.Cmd, ui.KeyK)
	if a.palette.Open || !a.accountSearchOpen || !tt.Focused("Search accounts") {
		t.Fatal("Cmd/Ctrl+K displaced the existing account search input")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Key(ui.Cmd, ui.KeyK)
	if _, ok := tt.AccessByRole(ui.RoleDialog, "Command palette"); !ok {
		t.Fatal("Cmd/Ctrl+K did not open the command palette")
	}
	if dir := os.Getenv("KAE_WINDOW_DETAIL_RENDERS"); dir != "" {
		writeTestPNG(t, dir, "command-palette", tt.Image())
	}
	tt.Type("missing command")
	if !tt.HasText("No matching commands") {
		t.Fatal("missing localized empty state")
	}
	tt.KeyDown(ui.KeyEscape)
	tt.KeyRepeat(0, ui.KeyEscape)
	tt.KeyUp(ui.KeyEscape)
	if dismissed || a.palette.Open || a.palette.Query != "" || !tt.Focused("Search accounts") {
		t.Fatal("Escape did not close the palette and restore search button focus")
	}
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Type("missing command")
	if err := tt.Click(a.text("commandClose")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if dismissed || a.palette.Open || a.palette.Query != "" || !tt.Focused("Search accounts") {
		t.Fatal("Close did not dismiss only the palette and restore the opener")
	}

	tt.Key(ui.Cmd, ui.KeyK)
	tt.Key(0, ui.KeyTab)
	if !tt.Focused(a.text("commandClose")) {
		t.Fatal("Tab did not focus Close")
	}
	tt.KeyDown(ui.KeyEnter)
	tt.KeyRepeat(0, ui.KeyEnter)
	if !a.palette.Open {
		t.Fatal("Close restored focus before Enter was released")
	}
	tt.KeyUp(ui.KeyEnter)
	if dismissed || a.palette.Open || a.accountSearchOpen || !tt.Focused("Search accounts") {
		t.Fatal("holding Enter on Close activated the restored control")
	}

	tt.Key(ui.Cmd, ui.KeyF)
	tt.Type("side")
	if !a.accountSearchOpen || a.accountQuery != "side" {
		t.Fatal("Cmd/Ctrl+F no longer focuses the account search")
	}
}

func TestOverviewCommandPaletteSwitchReview(t *testing.T) {
	requests := make(chan runner.ReadRequest, 2)
	updates := make(chan func(), 2)
	a := switchApp(t, func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
		requests <- request
		return runner.ReadResult{Stdout: []byte(switchJSON(true, false))}, nil
	})
	a.Publish = func(fn func()) { updates <- fn }
	a.Accounts = nil
	for i := range 40 {
		a.Accounts = append(a.Accounts, Account{Tool: "codex", Name: fmt.Sprintf("alt%02d", i)})
	}
	a.Accounts = append(a.Accounts, Account{Tool: "codex", Name: "side"})
	a.chooseFilter("codex")
	a.focusTarget = "account-search"
	const height = 420
	tt := ui.NewTester(a.View, 450, height)
	if action, found := tt.Access("Review switch to codex / side (Global / shared)"); found &&
		action.Bounds.H > 0 && action.Bounds.Y < height && action.Bounds.Y+action.Bounds.H > 0 {
		t.Fatal("test account must start offscreen")
	}
	before := a.listScroll.Y
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Type("switch account side")
	tt.KeyDown(ui.KeyEnter)
	receiveUpdate(t, updates)()
	tt.Frame()
	tt.KeyRepeat(0, ui.KeyEnter)
	tt.KeyUp(ui.KeyEnter)
	request := <-requests
	if !a.quickSwitchOpen || a.switchApplying || len(requests) != 0 ||
		!slices.Contains(request.Args, "--dry-run") || !slices.Contains(request.Args, "side") {
		t.Fatalf("command did not stop at the requested account preview: %v", request.Args)
	}
	tt.Key(0, ui.KeyEscape)
	if a.quickSwitchOpen || !tt.Focused("Search accounts") || a.listScroll.Y != before {
		t.Fatal("returning from the offscreen account review lost the original focus or scroll position")
	}
}

func TestOverviewCommandPaletteLongAccountName(t *testing.T) {
	a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("looking up a command invoked the switch runner")
		return runner.ReadResult{}, nil
	})
	a.Japanese = true
	const name = "side-project-integration-batch-end-to-end-test-account"
	a.Accounts = []Account{{Tool: "codex", Name: name}}
	dismissed := false
	a.Dismiss = func() { dismissed = true }
	tt := ui.NewTesterWith(a.View, 360, 500, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{TextScale: 1.5}})
	if err := tt.Click(a.text("commandPalette")); err != nil {
		t.Fatal(err)
	}
	tt.Type("integration")
	tt.Frame()
	label := name + (testSeparator(a.Japanese) + "codex" + testSeparator(a.Japanese)) + a.text("commandReviewSwitch")
	option, ok := tt.AccessByRole(ui.RoleOption, label)
	if !ok || !option.Selected || option.Offscreen {
		t.Fatal("the clipped command lost its full accessible name or selection", option)
	}
	writeTestPNG(t, os.Getenv("KAE_WINDOW_DETAIL_RENDERS"), "command-palette-long-ja-dark", tt.Image())
	tt.Move(option.Bounds.X+option.Bounds.W/2, option.Bounds.Y+option.Bounds.H/2)
	tt.Advance(2 * time.Second)
	if _, ok := tt.AccessByRole(ui.RoleTooltip, label); !ok {
		t.Fatal("the truncated command has no full-title tooltip")
	}
	tt.Key(0, ui.KeyEscape)
	if dismissed || a.palette.Open || !tt.Focused(a.text("commandPalette")) {
		t.Fatal("Escape did not dismiss the tooltip and palette and restore focus")
	}
	tt.Key(0, ui.KeyEscape)
	if !dismissed {
		t.Fatal("a later Escape should still dismiss the overview")
	}
}

func TestOverviewCommandPaletteNavigation(t *testing.T) {
	for _, tc := range []struct {
		query, title, origin string
		section              managementSection
	}{
		{"見通し", "上限の見通し", "", managementProject},
		{"セッション", "セッション", "sessions-open", managementSessions},
		{"作業先", "作業先", "manage", managementProject},
		{"設定", "設定", "settings", managementSettings},
		{"アカウント", "アカウント", "accounts-open", managementAccount},
	} {
		t.Run(tc.title, func(t *testing.T) {
			a := testApp()
			a.Japanese = true
			a.chooseFilter("codex")
			a.selected = "codex/side"
			managed := 0
			a.Manage = func() { managed++ }
			tt := ui.NewTester(a.View, 450, 620)
			tt.Key(ui.Cmd, ui.KeyK)
			if _, ok := tt.AccessByRole(ui.RoleDialog, "コマンドパレット"); !ok {
				t.Fatal("missing Japanese palette label")
			}
			if _, ok := tt.AccessByRole(ui.RoleOption, "再ログインを確認"); ok {
				t.Fatal("demo offered re-login review")
			}
			tt.Type(tc.query)
			if option, ok := tt.AccessByRole(ui.RoleOption, tc.title); !ok || !option.Selected {
				t.Fatalf("Japanese query did not select %q", tc.title)
			}
			tt.KeyDown(ui.KeyEnter)
			tt.KeyRepeat(0, ui.KeyEnter)
			tt.KeyUp(ui.KeyEnter)
			if a.palette.Open {
				t.Fatal("selection did not close the palette")
			}
			if tc.origin == "" {
				if !a.forecastOpen || managed != 0 {
					t.Fatal("selection did not open quota outlook")
				}
				return
			}
			if managed != 1 || a.managementOrigin != tc.origin || a.managementSection != tc.section {
				t.Fatalf("management opened %d times with origin %q and section %d", managed, a.managementOrigin, a.managementSection)
			}
			if tc.section == managementAccount && a.ManagementAccount != "codex/side" {
				t.Fatalf("account review opened for %q", a.ManagementAccount)
			}
		})
	}
}

func TestOverviewCommandPaletteReloginReview(t *testing.T) {
	a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("palette navigation invoked the switch runner")
		return runner.ReadResult{}, errRead
	})
	a.Accounts = []Account{{Tool: "codex", Name: "side"}}
	a.selected = "codex/side"
	managed := 0
	a.Manage = func() { managed++ }
	tt := ui.NewTester(a.View, 450, 620)

	tt.Key(ui.Cmd, ui.KeyK)
	tt.Type("re-login")
	tt.KeyDown(ui.KeyEnter)
	tt.KeyRepeat(0, ui.KeyEnter)
	tt.KeyUp(ui.KeyEnter)
	if a.palette.Open || !a.reloginOverviewOpen || managed != 0 || a.browserRelogin != nil {
		t.Fatal("held Enter should stop at the existing re-login account picker")
	}
	row := "Re-login guide · codex / side"
	if !tt.Focused(row) {
		t.Fatal("re-login picker did not focus its first account")
	}
	tt.Key(0, ui.KeyEnter)
	if managed != 1 || !a.managementReloginGuide || a.managementOrigin != reloginGuidePrefix+"codex/side" || a.browserRelogin != nil {
		t.Fatal("fresh Enter should open the existing guide for the selected account")
	}
}

func TestOverviewCommandPaletteWaitsForFreshEnterAfterComposition(t *testing.T) {
	a := testApp()
	a.Japanese = true
	opened := 0
	a.Manage = func() { opened++ }
	view := ui.NewTester(a.View, 450, 620)

	view.Key(ui.Cmd, ui.KeyK)
	view.Compose("せってい", 4)
	view.KeyDown(ui.KeyEnter)
	view.Type("設定")
	view.KeyRepeat(0, ui.KeyEnter)
	view.KeyUp(ui.KeyEnter)
	if !a.palette.Open || a.palette.Query != "設定" || opened != 0 {
		t.Fatal("the Enter held through IME confirmation executed the command")
	}
	view.Key(0, ui.KeyEnter)
	if a.palette.Open || opened != 1 || a.managementSection != managementSettings {
		t.Fatal("a new Enter press did not open App settings")
	}
}
