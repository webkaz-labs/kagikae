package overview

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

func openManagementTab(t *testing.T, tt *ui.Tester, a *App, label string) {
	t.Helper()
	if err := tt.Click(a.text(label)); err != nil {
		t.Fatal(err)
	}
}

func TestAppSettingsCopiesClaudeStatuslineForTheConnectedCLI(t *testing.T) {
	a, calls := managementNavigationFixture(t)
	a.Japanese = true
	a.Reader.binary = "/fixture/it's $HOME/kae"
	view := ui.NewTester(a.ManagementView, 360, 650)
	openManagementTab(t, view, a, "managementApp")
	view.SetClipboard("existing")
	setup := a.text("claudeStatuslineSettings")
	copyLabel := a.text("claudeStatuslineCopy")
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		if view.HasText(setup) {
			t.Fatal("POSIX setup appeared on an unsupported platform")
		}
		return
	}
	if _, ok := view.AccessByRole(ui.RoleDisclosure, setup); !ok || view.HasText(copyLabel) {
		t.Fatal("expected collapsed Claude setup in App Settings", view.Texts())
	}
	if err := view.Click(setup); err != nil || view.Clipboard() != "existing" {
		t.Fatal("opening setup changed the clipboard", err)
	}
	view.Advance(time.Second)
	view.FailClipboard(errors.New("fixture denied copying"))
	if err := view.Click(copyLabel); err != nil || view.Clipboard() != "existing" || !view.HasText(a.text("claudeStatuslineCopyFailed")) {
		t.Fatal("copy denial did not leave the clipboard intact and show feedback", err, view.Texts())
	}
	view.FailClipboard(nil)
	if err := view.Click(copyLabel); err != nil {
		t.Fatal(err)
	}
	var settings map[string]map[string]string
	if err := json.Unmarshal([]byte(view.Clipboard()), &settings); err != nil {
		t.Fatal(err)
	}
	want := map[string]map[string]string{"statusLine": {
		"type": "command", "command": `'/fixture/it'"'"'s $HOME/kae' statusline claude`,
	}}
	if !reflect.DeepEqual(settings, want) || !view.HasText(a.text("claudeStatuslineCopied")) || calls.Load() != 0 {
		t.Fatalf("unexpected settings or extra IO: %v, %v, calls=%d", settings, view.Texts(), calls.Load())
	}
}

func TestManagementAccountChoiceIsExplicitAndInvalidatesPlan(t *testing.T) {
	var calls atomic.Int32
	a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		calls.Add(1)
		return runner.ReadResult{}, errRead
	})
	a.Reader.run = func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		calls.Add(1)
		return runner.ReadResult{}, errRead
	}
	a.Publish = func(fn func()) { fn() }
	a.SetManagementAccount("claude/main")
	a.setManagementSection(managementAccount)
	a.switchPlan = &switchOutcome{Target: switchTarget{Tool: "claude", Account: "main"}, Confirmed: true}
	tt := ui.NewTester(a.ManagementView, 450, 1000)
	openManagementTab(t, tt, a, "managementAccount")
	if err := tt.Click("codex"); err != nil {
		t.Fatal(err)
	}
	if a.ManagementAccount != "claude/main" || a.switchPlan != nil {
		t.Fatal("tool choice selected an account or kept its previous plan")
	}
	if _, ok := a.switchTarget(); ok || !tt.HasText(a.text("accountNotRead")) {
		t.Fatal("tool-only view became an execution target")
	}
	tt.Key(0, ui.KeyTab)
	if !tt.Focused("Inspect account") {
		t.Fatal("management has no keyboard-accessible account choice after tool choice")
	}
	tt.Key(0, ui.KeyEnter)
	tt.Key(0, ui.KeyHome)
	tt.Key(0, ui.KeyEnter)
	if a.ManagementAccount != "codex/main" {
		t.Fatal("keyboard choice did not select the loaded main account", a.ManagementAccount)
	}
	a.switchPlan = &switchOutcome{Target: switchTarget{Tool: "codex", Account: "main"}, Confirmed: true}
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Key(0, ui.KeyEnd)
	tt.Key(0, ui.KeyEnter)
	if a.ManagementAccount != "codex/side" || a.switchPlan != nil {
		t.Fatal("account choice did not change the inspection target and invalidate its preview")
	}
	a.applySwitch()
	target, ok := a.switchTarget()
	_, saved := tt.AccessByRole(ui.RoleImage, a.text("authSnapshot")+": "+a.credentialSummary(a.Accounts[3]))
	if !ok || target.Tool != "codex" || target.Account != "side" || !saved {
		t.Fatal("inspection, saved authentication and recorded global selection were conflated")
	}
	openManagementTab(t, tt, a, "managementTool")
	if !tt.HasText(a.text("globalRecorded") + ": main") {
		t.Fatal("inspection changed recorded global selection")
	}
	if calls.Load() != 0 || a.switchApplying {
		t.Fatal("navigation or Apply without a matching new preview invoked CLI IO")
	}
}

func TestManagementAccountChoicePreservesEligibility(t *testing.T) {
	for _, name := range []string{"-", "--", "--config", "--yes"} {
		t.Run(name, func(t *testing.T) {
			a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				t.Error("unsupported selected account reached switch runner")
				return runner.ReadResult{}, errRead
			})
			a.Accounts = []Account{{Tool: "codex", Name: name}}
			a.ManagementAccount = ""
			a.ManagementTool = "codex"
			tt := ui.NewTester(a.ManagementView, 360, 1000)
			openManagementTab(t, tt, a, "managementAccount")
			if err := tt.Click(a.text("chooseAccount")); err != nil {
				t.Fatal(err)
			}
			if err := tt.Click(name); err != nil {
				t.Fatal(err)
			}
			if a.ManagementAccount != "codex/"+name || !tt.HasText(a.text("switchNameUnsupported")) {
				t.Fatal("unsupported account cannot be inspected or lacks its refusal label")
			}
			if _, ok := a.switchTarget(); ok {
				t.Fatal("account choice bypassed the existing switch eligibility")
			}
			a.previewSwitch()
			a.applySwitch()
		})
	}
	for _, state := range []string{"empty", "other-tool", "synthetic", "unread"} {
		t.Run(state, func(t *testing.T) {
			a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				t.Error("nonlive or absent inventory reached switch runner")
				return runner.ReadResult{}, errRead
			})
			a.ManagementTool = "codex"
			switch state {
			case "empty":
				a.Accounts = nil
			case "other-tool":
				a.ManagementAccount = ""
				a.Accounts = []Account{{Tool: "claude", Name: "main"}}
			case "synthetic", "unread":
				a.live = false
				a.managementCLI = state == "unread"
			}
			tt := ui.NewTester(a.ManagementView, 360, 1000)
			openManagementTab(t, tt, a, "managementAccount")
			if _, ok := tt.AccessByRole(ui.RolePopUpButton, "Inspect account"); ok {
				t.Fatal("account choice offered absent or synthetic inventory")
			}
			if _, ok := a.switchTarget(); ok {
				t.Fatal("absent or synthetic inventory became an execution target")
			}
			a.previewSwitch()
			a.applySwitch()
		})
	}
}

func TestManagementAccountChoiceViews(t *testing.T) {
	for _, japanese := range []bool{false, true} {
		for _, dark := range []bool{false, true} {
			for _, width := range []int{360, 450} {
				name := fmt.Sprintf("ja%v-dark%v-%d", japanese, dark, width)
				t.Run(name, func(t *testing.T) {
					a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
						t.Error("synthetic view invoked switch runner")
						return runner.ReadResult{}, errRead
					})
					a.Japanese = japanese
					a.ManagementTool = "codex"
					a.ManagementAccount = "claude/main"
					a.accountObservedAt = testNow
					for i := range a.Accounts {
						if a.Accounts[i].key() == "codex/side" {
							a.Accounts[i].Credential = "ok"
						}
					}
					view := func(c *ui.Context) {
						ui.Column(c).Fill().Children(func() {
							ui.Text(c, "Synthetic / 架空データ").Padding(8)
							ui.Box(c).Grow(1).FillWidth().Children(func() { a.ManagementView(c) })
						})
					}
					tt := ui.NewTesterWith(view, width, 1000, ui.TesterOptions{Dark: dark})
					openManagementTab(t, tt, a, "managementAccount")
					choice, ok := tt.AccessByRole(ui.RolePopUpButton, a.text("inspectAccount"))
					if !ok || !choice.Focusable || choice.Value != a.text("chooseAccount") || choice.Bounds.X < 0 || choice.Bounds.X+choice.Bounds.W > float32(width)+1 {
						t.Fatal("account choice is missing, not focusable or overflows narrow management", choice)
					}
					if choice.Bounds.W > float32(width)*.8 {
						t.Fatal("account choice stretched across the content", choice.Bounds)
					}
					if err := tt.Click(a.text("chooseAccount")); err != nil {
						t.Fatal(err)
					}
					tt.Key(0, ui.KeyEnd)
					tt.Key(0, ui.KeySpace)
					if a.ManagementAccount != "codex/side" {
						t.Fatal("localized account choice failed or overwrote recorded global account")
					}
					preview, ok := tt.AccessByRole(ui.RoleButton, a.text("switchPreview"))
					if !ok || preview.Bounds.W >= float32(width)-24 {
						t.Fatal("switch preview should fit its label", preview)
					}
					writeTestPNG(t, os.Getenv("KAE_MANAGEMENT_SELECTION_RENDER_DIR"), name, tt.Image())
					stamp := a.text("authCheckedAt") + ": " + testNow.Local().Format("01/02 15:04")
					savedLabel := a.text("authSnapshot") + ": " + a.text("authOK")
					_, saved := tt.AccessByRole(ui.RoleImage, savedLabel)
					if tt.HasText(stamp) || !saved {
						t.Fatal("account status must stay visible with routine timing collapsed")
					}
					details := a.text("toolReadingDetails")
					if err := tt.Click(details); err != nil {
						t.Fatal(err)
					}
					if node, ok := tt.AccessByRole(ui.RoleDisclosure, details); !ok || !node.Expanded || !tt.HasText(stamp) || !tt.HasText(savedLabel) {
						t.Fatal("expanded credential details omitted the check time", node)
					}
					openManagementTab(t, tt, a, "managementTool")
					if !tt.HasText(a.text("globalRecorded") + ": main") {
						t.Fatal("localized account choice overwrote recorded selection")
					}
				})
			}
		}
	}
}

func TestManagementAccountGrid(t *testing.T) {
	a, calls := managementNavigationFixture(t)
	a.Japanese = true
	a.Manage = func() {}
	a.ReturnOverview = func() {}
	a.Publish = func(func()) { t.Fatal("layout started a worker") }
	a.Collector = &Collector{}
	a.collectionEnabled = true
	a.collectionState = "collecting"
	a.accountObservedAt = testNow
	a.requestManagementFor(managementAccount, "codex/side", "detail-manage")
	for i := range a.Accounts {
		if a.Accounts[i].key() == "codex/side" {
			a.Accounts[i].managedLogin = codexLoginObservation{codexLoginSignedIn, a.Now()}
			a.Accounts[i].Credential = "ok"
		}
	}

	view := ui.NewTester(a.ManagementView, 820, 650)
	for _, size := range []struct {
		width, height int
		scale         float32
		paired        bool
	}{{820, 650, 1, true}, {1100, 700, 1, true}, {450, 620, 1, false}, {360, 550, 1.5, false}, {820, 650, 1.5, false}} {
		view.SetSize(size.width, size.height)
		view.SetPreferences(ui.Preferences{TextScale: size.scale, ReduceMotion: true})
		view.Frame()
		target, ok := view.AccessByRole(ui.RoleGroup, a.text("inspectAccount"))
		operation, found := view.AccessByRole(ui.RoleGroup, a.text("switchTitle"))
		left, right := target.Bounds, operation.Bounds
		if !ok || !found || left.W <= 0 || right.W <= 0 {
			t.Fatalf("%+v: missing target or operation group", size)
		}
		if size.paired {
			if right.X <= left.X+left.W || left.Y != right.Y || left.W != right.W {
				t.Fatalf("%+v: groups do not share equal columns: %v / %v", size, left, right)
			}
		} else if left.X != right.X || right.Y < left.Y+left.H {
			t.Fatalf("%+v: expected stacked groups: %v / %v", size, left, right)
		}
		preview := a.text("switchPreview")
		button, ok := view.AccessByRole(ui.RoleButton, preview)
		rect, drawn := view.Find(preview)
		if !ok || !button.Focusable || button.Disabled || button.Offscreen || !drawn || rect.X < right.X ||
			rect.X+rect.W > right.X+right.W || rect.Y+rect.H > float32(size.height) {
			t.Fatalf("%+v: preview is not fully available in the operation group: %+v / %v", size, button, rect)
		}
		if a.ManagementAccount != "codex/side" || calls.Load() != 0 {
			t.Fatal("reflow changed the selection or issued a request")
		}
	}
}

func managementNavigationFixture(t *testing.T) (*App, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		calls.Add(1)
		return runner.ReadResult{}, errRead
	})
	a.Reader.run = func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		calls.Add(1)
		return runner.ReadResult{}, errRead
	}
	// Inert absolute path values: no filesystem or credential reader sees them.
	root := "/private/tmp/kagikae-management-navigation-trial/fixture"
	a.Project = filepath.Join(root, "main-app")
	a.management = &managementResult{Scope: a.managementScope(), ObservedAt: time.Date(2026, 11, 18, 0, 0, 0, 0, time.UTC), InventoryDir: root, PinsState: "partial", PlacesState: "partial", KaeState: "available"}
	for i := 0; i < 20; i++ {
		dir := filepath.Join(root, fmt.Sprintf("side-project-%02d", i))
		if i >= 18 {
			dir = filepath.Join(dir, strings.Repeat("long-directory-component/", 5), "side-project")
		}
		pin := binding{Directory: dir, Mode: "shared", Accounts: map[string]string{"codex": "side"}, Stores: map[string]string{"codex": filepath.Join(root, "stores", fmt.Sprintf("side-%02d", i))}}
		if i%2 == 0 {
			pin.Mode = "isolated"
		}
		if i == 0 {
			pin.Mode = "tree"
			pin.Profile = "main"
			pin.Accounts["claude"] = "main"
		}
		if i == 1 {
			pin.Stores = nil
		}
		a.management.Pins = append(a.management.Pins, pin)
	}
	a.management.Places = []place{{Group: "tool", Kind: "config", Path: filepath.Join(root, "tool-config"), Exists: true, InEffect: true}, {Group: "tool", Kind: "sessions", Path: filepath.Join(root, "tool-sessions")}}
	a.management.Kae = []place{{Group: "kae", Kind: "config", Path: filepath.Join(root, "kae-config"), Exists: true}, {Group: "kae", Kind: "data", Path: filepath.Join(root, "kae-data")}}
	return a, &calls
}

func TestOverviewAccountsPaletteNavigation(t *testing.T) {
	for _, tc := range []struct {
		locale, accounts string
	}{
		{"en", "Accounts"},
		{"ja", "アカウント"},
	} {
		t.Run(tc.locale, func(t *testing.T) {
			a, calls := managementNavigationFixture(t)
			a.Japanese = tc.locale == "ja"
			a.chooseFilter("claude")
			a.openDetail("claude/main")
			a.back()
			opened := false
			a.Manage = func() { opened = true }
			a.Dismiss = func() {}
			a.ReturnOverview = func() {
				opened = false
				a.CloseManagement()
				a.RestoreManagementFocus()
			}
			const width, height = 360, 500
			options := ui.TesterOptions{Preferences: ui.Preferences{TextScale: 1.5}}
			overview := ui.NewTesterWith(a.View, width, height, options)
			toolbar, ok := overview.AccessByRole(ui.RoleToolbar, a.text("actions"))
			if !ok {
				t.Fatal("missing overview toolbar")
			}
			var buttons []string
			for _, node := range overview.AccessAll() {
				b := node.Bounds
				if node.Role == ui.RoleButton && !node.Offscreen && toolbar.Bounds.Contains(b.X+b.W/2, b.Y+b.H/2) {
					buttons = append(buttons, node.Name)
				}
			}
			palette := a.text("commandPalette")
			want := []string{a.text("sessionsAction"), a.text("settingsAction"), a.text("hide")}
			if !slices.Equal(buttons, want) {
				t.Fatalf("toolbar at %d×%d and 1.5× text scale = %v, want %v", width, height, buttons, want)
			}
			for i := 0; i < 12 && !overview.Focused(want[0]); i++ {
				overview.Key(0, ui.KeyTab)
			}
			overview.Key(0, ui.KeyRight)
			if !overview.Focused(a.text("settingsAction")) {
				t.Fatal("Right did not move from Sessions to Settings")
			}
			for range 24 {
				if overview.Focused(palette) {
					break
				}
				overview.Key(0, ui.KeyTab)
			}
			if !overview.Focused(palette) {
				t.Fatal("Command palette is not keyboard reachable")
			}
			overview.Key(0, ui.KeyEnter)
			overview.Type(tc.accounts)
			overview.Key(0, ui.KeyEnter)
			if !opened || a.ManagementAccount != "claude/main" {
				t.Fatal("Accounts did not open management for the selected overview account", a.ManagementAccount)
			}
			management := ui.NewTesterWith(a.ManagementView, width, height, options)
			tab, ok := management.AccessByRole(ui.RoleTab, a.text("managementAccount"))
			if !ok || !tab.Selected || !tab.Focused {
				t.Fatal("Accounts did not select and focus the Account tab", tab)
			}
			choice, ok := management.AccessByRole(ui.RolePopUpButton, a.text("inspectAccount"))
			if !ok || choice.Value != "main" || a.managementLoading || calls.Load() != 0 {
				t.Fatal("Accounts did not show the selected account without starting a read", choice)
			}
			management.Key(0, ui.KeyEscape)
			overview.Frame()
			if opened || !overview.Focused(palette) || a.selected != "claude/main" || a.filter != "claude" || a.detailOpen {
				t.Fatal("return did not restore palette focus and the selected overview context")
			}
		})
	}
}

func TestOverviewAccountsEmptySearchRequiresExplicitPick(t *testing.T) {
	a, calls := managementNavigationFixture(t)
	a.SetManagementAccount("codex/side")
	a.chooseFilter("claude")
	a.accountQuery = "no match"
	a.reconcile()
	opened := false
	a.Manage = func() { opened = true }
	overview := ui.NewTester(a.View, 560, 650)
	chooseOverviewCommand(t, overview, a, a.text("accounts"))
	if !opened {
		t.Fatal("empty search lost the Accounts discovery path")
	}
	management := ui.NewTester(a.ManagementView, 560, 650)
	if _, ok := a.switchTarget(); ok || management.HasText(a.text("switchPreview")) || a.ManagementAccount != "" {
		t.Fatal("empty search reused the previous management account")
	}
	if err := management.Click("claude"); err != nil {
		t.Fatal(err)
	}
	if _, ok := a.switchTarget(); ok {
		t.Fatal("provider selection chose an account")
	}
	if err := management.Click(a.text("chooseAccount")); err != nil {
		t.Fatal(err)
	}
	management.Key(0, ui.KeyEnd)
	management.Key(0, ui.KeyEnter)
	if a.ManagementAccount != "claude/side" || calls.Load() != 0 {
		t.Fatal("explicit pick failed or invoked IO", a.ManagementAccount, calls.Load())
	}
}

func TestManagementRefreshRemovesFocusedProvider(t *testing.T) {
	for _, tc := range []struct {
		tool, fallback          string
		focusDetails, removeAll bool
	}{
		{"cursor", "claude", false, true},
		{"cursor", "claude", true, true},
		{"claude", "claude", true, false},
		{"codex", "codex", true, false},
		{"codex", "claude", true, true},
	} {
		t.Run(fmt.Sprintf("%s-to-%s/details=%v", tc.tool, tc.fallback, tc.focusDetails), func(t *testing.T) {
			a, calls := managementNavigationFixture(t)
			a.SetManagementAccount("claude/main")
			if tc.focusDetails {
				a.SetManagementAccount(tc.tool + "/main")
				a.accountObservedAt = testNow
				for i := range a.Accounts {
					a.Accounts[i].Credential = "ok"
				}
			}
			a.setManagementSection(managementAccount)
			view := ui.NewTester(a.ManagementView, 560, 650)
			label := tc.tool
			if tc.focusDetails {
				label = a.text("toolReadingDetails")
			}
			if err := view.Click(label); err != nil || !view.Focused(label) {
				t.Fatal("could not focus", label, err)
			}
			a.Accounts = slices.DeleteFunc(a.Accounts, func(row Account) bool { return row.Tool == tc.tool && (tc.removeAll || row.Name == "main") })
			a.reconcile()
			view.Frame()
			provider, ok := view.AccessByRole(ui.RoleButton, tc.fallback)
			if !ok || !provider.Checked || !provider.Focused || a.ManagementAccount != "" {
				t.Fatalf("replacement provider selected=%v focused=%v tool=%q account=%q focus=%q", provider.Checked, provider.Focused, a.ManagementTool, a.ManagementAccount, a.managementFocusTarget)
			}
			view.Key(0, ui.KeyTab)
			if !view.Focused(a.text("inspectAccount")) || !view.HasText(a.text("chooseAccount")) {
				t.Fatal("replacement provider lacks a reachable neutral account picker")
			}
			if _, ok := a.switchTarget(); ok || calls.Load() != 0 {
				t.Fatal("inventory replacement enabled a stale switch or invoked IO")
			}
		})
	}
}

func TestToolSelectionAndSessionOrderFollowEntry(t *testing.T) {
	for _, connected := range []bool{false, true} {
		t.Run(fmt.Sprintf("connected=%v", connected), func(t *testing.T) {
			a := testApp()
			if connected {
				a, _ = managementNavigationFixture(t)
			}
			a.setManagementTool("codex")
			a.setManagementSection(managementTool)
			tt := ui.NewTester(a.ManagementView, 820, 650)
			global, found := tt.Find(a.text("globalRecorded") + ": main")
			sessions, ok := tt.Find(a.text("sessionsTitle"))
			if !found || !ok || global.Y+global.H > sessions.Y {
				t.Fatal("recorded selection must precede sessions", global, sessions)
			}
			if !connected && !tt.HasText(a.text("directoryUnconnected")) {
				t.Fatal("the missing Codex directory fixture must stay visible with details collapsed")
			}
			a.managementOrigin = "sessions-open"
			tt.Frame()
			global, found = tt.Find(a.text("globalRecorded") + ": main")
			sessions, ok = tt.Find(a.text("sessionsTitle"))
			if !found || !ok || sessions.Y+sessions.H > global.Y {
				t.Fatal("entering from Sessions must put session information first", sessions, global)
			}
		})
	}
}

func TestManagementNavigationViews(t *testing.T) {
	for _, ja := range []bool{false, true} {
		for _, dark := range []bool{false, true} {
			for _, width := range []int{360, 450, 820} {
				name := fmt.Sprintf("ja%v-dark%v-%d", ja, dark, width)
				t.Run(name, func(t *testing.T) {
					a, calls := managementNavigationFixture(t)
					a.Japanese = ja
					height := 650
					if width == 450 {
						height = 500
					}
					tt := ui.NewTesterWith(a.ManagementView, width, height, ui.TesterOptions{Dark: dark, Preferences: ui.Preferences{TextScale: 1.5, HighContrast: true, ReduceMotion: true}})
					if _, ok := tt.AccessByRole(ui.RoleTabList, a.text("managementNavigation")); !ok {
						t.Fatal("management sections lost their tab list")
					}
					if _, ok := tt.AccessByRole(ui.RoleTabPanel, a.text("managementProject")); !ok {
						t.Fatal("active section has no labelled tab panel")
					}
					for _, key := range []string{"managementAccount", "managementTool", "managementProject", "managementApp"} {
						tab, ok := tt.AccessByRole(ui.RoleTab, a.text(key))
						if !ok || !tab.Focusable || tab.Selected != (key == "managementProject") || tab.Bounds.X < 0 || tab.Bounds.X+tab.Bounds.W > float32(width) {
							t.Fatalf("%s is not a visible management choice with the expected selection: %+v", key, tab)
						}
					}
					writeTestPNG(t, os.Getenv("KAE_MANAGEMENT_NAVIGATION_RENDER_DIR"), name+"-top", tt.Image())
					openManagementTab(t, tt, a, "managementApp")
					location, ok := tt.Find(a.text("settingsLocation"))
					if !ok || location.Y < 0 || location.Y+location.H >= float32(height) {
						t.Fatal("kae location heading is outside the App tab's initial viewport", location)
					}
					writeTestPNG(t, os.Getenv("KAE_MANAGEMENT_NAVIGATION_RENDER_DIR"), name+"-locations", tt.Image())
					openManagementTab(t, tt, a, "managementTool")
					if !tt.HasText(a.text("directories")) || tt.HasText(a.text("settingsLocation")) {
						t.Fatal("tool directories and kae location share an owner")
					}
					if calls.Load() != 0 {
						t.Fatal("opening or scrolling invoked IO")
					}
				})
			}
		}
	}
}

func TestManagementBoundDirectoryLoadsAndFocusesSelectedProject(t *testing.T) {
	for _, busy := range []bool{false, true} {
		t.Run(fmt.Sprint(busy), func(t *testing.T) {
			a, calls := managementNavigationFixture(t)
			publish := make(chan func(), 1)
			a.Publish = func(fn func()) { publish <- fn }
			var requests []runner.ReadRequest
			a.Reader.run = func(_ context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
				requests = append(requests, req)
				return runner.ReadResult{}, errRead
			}
			a.focusTarget = "overview-untouched"
			tt := ui.NewTester(a.ManagementView, 820, 650)
			label := fmt.Sprintf(a.text("projectBindingsCount"), 20)
			// Keyboard focus reveals the native disclosure without a second navigation mechanism.
			for i := 0; i < 12 && !tt.Focused(label); i++ {
				tt.Key(0, ui.KeyTab)
			}
			if !tt.Focused(label) {
				t.Fatal("disclosure not keyboard reachable")
			}
			info, ok := tt.Access(label)
			if !ok || info.Role != ui.RoleDisclosure || info.Expanded {
				t.Fatal("collapsed state absent", info)
			}
			if !tt.HasText(a.text("partial")) {
				t.Fatal("collapsed inventory hides partial state")
			}
			tt.Key(0, ui.KeySpace)
			expanded, _ := tt.Access(label)
			if !a.managementBindingsOpen || !expanded.Expanded || calls.Load() != 0 {
				t.Fatal("opening bindings read data")
			}
			tt.Key(0, ui.KeySpace)
			if a.managementBindingsOpen || !tt.Focused(label) || calls.Load() != 0 {
				t.Fatal("collapse moved focus or performed IO")
			}
			tt.Key(0, ui.KeySpace)
			for _, pin := range a.management.Pins {
				if !tt.HasText(pin.Directory) {
					t.Fatal("full path missing", pin.Directory)
				}
			}
			for _, pin := range a.management.Pins[18:] {
				label := ("Choose this project" + a.separator()) + pin.Directory
				if _, ok := tt.AccessByRole(ui.RoleButton, label); !ok {
					t.Fatal("same-name directory lacked a distinct action", label)
				}
			}
			a.collectionBusy = busy
			tt.Frame()
			// Disclosure retains focus; the next twenty Tab presses traverse the existing cards.
			for i := 0; i < 20; i++ {
				tt.Key(0, ui.KeyTab)
			}
			if !tt.Focused(("Choose this project" + a.separator()) + a.management.Pins[19].Directory) {
				t.Fatal("twentieth bound directory not keyboard reachable")
			}
			tt.Key(0, ui.KeySpace)
			tt.Frame()
			if a.Project != a.management.Pins[19].Directory || a.managementBindingsOpen || a.managementLoading == busy {
				t.Fatal("selection changed scope incorrectly or did not respect collection busy state")
			}
			target := a.text("project")
			if !tt.Focused(target) {
				t.Fatal("selection did not focus the chosen project", target)
			}
			if a.focusTarget != "overview-untouched" || a.management.Scope.Project == a.Project {
				t.Fatal("management stole overview focus or relabelled old scope")
			}
			info, _ = tt.Access(target)
			if info.Bounds.Y < 0 || info.Bounds.Y+info.Bounds.H > 650 {
				t.Fatal("return focus is offscreen", info)
			}
			if a.managementScroll.Y != 0 {
				t.Fatal("selection did not reset management scroll", a.managementScroll.Y)
			}
			t.Logf("20th directory selected; target=%q bounds=%+v scrollY=%.1f runnerCalls=%d", target, info.Bounds, a.managementScroll.Y, calls.Load())
			if !busy {
				receiveUpdate(t, publish)()
				want := []runner.ReadRequest{{Binary: a.Reader.binary, Dir: a.Reader.dir, Args: []string{"ls", "pin", "--json"}}, {Binary: a.Reader.binary, Dir: a.Reader.dir, Args: []string{"ls", "kae", "--json"}}, {Binary: a.Reader.binary, Dir: a.Project, Args: []string{"ls", "codex", "--places-only", "--json"}}}
				if !reflect.DeepEqual(requests, want) || a.management.Scope.Project != a.Project {
					t.Fatal("automatic read lost selected scope", requests)
				}
			}
		})
	}
}

func TestManagementCollapsedProjectBinding(t *testing.T) {
	for _, width := range []int{360, 450} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			a, calls := managementNavigationFixture(t)
			a.Japanese = true
			inventory := a.management
			pin := a.management.Pins[0]
			a.setProject(pin.Directory)
			tt := ui.NewTester(a.ManagementView, width, 900)
			writeTestPNG(t, os.Getenv("KAE_MANAGEMENT_NAVIGATION_RENDER_DIR"), fmt.Sprintf("selected-pin-%d", width), tt.Image())
			target, ok := tt.AccessByRole(ui.RolePopUpButton, a.text("pinPreviewTarget"))
			if !ok || target.Bounds.W >= float32(width)-24 {
				t.Fatal("project rebind choice should fit its label", target)
			}
			if !tt.HasText("固定の内容、"+filepath.Base(pin.Directory)) || !tt.HasText("ツリーモード / main") || !tt.HasText("codex / side") || !tt.HasText("claude / main") {
				t.Fatal("collapsed Project omits the recorded mode, profile or accounts")
			}
			if tt.HasText(pin.Stores["codex"]) || tt.HasText(a.text("chooseProject")) {
				t.Fatal("collapsed Project shows inventory details or a redundant selection action")
			}
			a.setProject(filepath.Join(pin.Directory, "nested"))
			tt.Frame()
			const missing = "この取得結果に、選択したパスと完全一致する固定はありません。"
			if _, ok := tt.AccessByRole(ui.RoleStatus, missing); !ok || !tt.HasText(a.text("partial")) || tt.HasText("ツリーモード / main") || calls.Load() != 0 {
				t.Fatal("nested project lacked scoped guidance, retained another directory's record or invoked IO", tt.Texts())
			}
			if !tt.HasText(a.text("inventoryContext")+": "+inventory.InventoryDir) ||
				!tt.HasText(a.text("observed")+": "+inventory.ObservedAt.Local().Format("01/02 15:04")) {
				t.Fatal("retained inventory lacks its original scope and timestamp", tt.Texts())
			}
		})
	}
}

func TestManagementProjectBoundAccountRoute(t *testing.T) {
	a, calls := managementNavigationFixture(t)
	a.overviewBackground = OverviewTranslucent
	pin := &a.management.Pins[0]
	a.setProject(pin.Directory)
	a.SetManagementAccount("claude/main")
	a.management.Scope = a.managementScope()
	pin.Accounts["codex"] = "main" // The same name is loaded for both tools.
	pin.Accounts["claude"] = "alt"
	a.Accounts = append(a.Accounts, Account{Tool: "codex", Name: "alt"})
	a.managementOrigin = switchBindingsKey
	tt := ui.NewTester(a.ManagementView, 560, 650)
	tt.SetVibrancy(true)
	const link = "Inspect account · codex / main"
	if _, ok := tt.AccessByRole(ui.RoleButton, link); ok || !tt.HasText("codex / main") {
		t.Fatal("switch bindings offered account inspection")
	}
	a.managementOrigin = "manage"
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleButton, ("Inspect account" + a.separator() + "claude / alt")); ok || !tt.HasText("claude / alt") {
		t.Fatal("a binding with no exact loaded account did not stay text")
	}
	for i := 0; i < 12 && !tt.Focused(link); i++ {
		tt.Key(0, ui.KeyTab)
	}
	if !tt.Focused(link) {
		t.Fatal("the exact loaded binding is not keyboard reachable")
	}
	overviewSelection, snapshot, scope := a.selected, a.management, a.management.Scope
	tt.KeyDown(ui.KeyEnter)
	tt.KeyRepeat(0, ui.KeyEnter)
	tt.KeyUp(ui.KeyEnter)
	back := a.text("projectAccountBack")
	if a.managementSection != managementAccount || a.ManagementAccount != "codex/main" || !tt.Focused(back) {
		t.Fatal("holding Enter did not open just the exact account and focus Back")
	}
	if tt.HasText(snapshot.InventoryDir) || tt.HasText("claude / alt") || snapshot.Scope != scope {
		t.Fatal("Account showed Project inventory or relabeled its scope")
	}
	tt.KeyDown(ui.KeySpace)
	tt.KeyRepeat(0, ui.KeySpace)
	tt.KeyUp(ui.KeySpace)
	if a.managementSection != managementProject || a.Project != pin.Directory || a.management != snapshot ||
		a.managementScope() != scope || a.managementBindingsOpen || !tt.Focused(link) {
		t.Fatal("holding Back did not restore the original Project scope, disclosure and focus")
	}
	tt.Key(0, ui.KeyEnter)
	a.management = nil // An overview update invalidates the saved management reading.
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	if a.managementSection != managementProject || a.management != nil || !tt.Focused(a.text("refreshProject")) {
		t.Fatal("Back to an invalidated reading restored a stale card or lost focus")
	}
	if calls.Load() != 0 || a.selected != overviewSelection {
		t.Fatal("inspection changed the overview selection or invoked IO")
	}
}

func TestManagementUnavailableBindingsStayVisible(t *testing.T) {
	a, calls := managementNavigationFixture(t)
	a.management.Pins = nil
	a.management.PinsState = "unavailable"
	tt := ui.NewTester(a.ManagementView, 820, 650)
	label := fmt.Sprintf(a.text("projectBindingsCount"), 0)
	if _, ok := tt.AccessByRole(ui.RoleDisclosure, label); !ok || !tt.HasText(a.text("unavailable")) || tt.HasText(a.text("noEntries")) {
		t.Fatal("unavailable collapsed inventory presented as successful empty result")
	}
	if _, ok := tt.AccessByRole(ui.RoleStatus, "This reading has no exact binding for the selected directory."); ok {
		t.Fatal("unavailable inventory claimed a missing binding")
	}
	if calls.Load() != 0 {
		t.Fatal("unavailable inventory invoked IO")
	}
}

func TestManagementPlacePathsCanBeCopiedWithoutEditingOrIO(t *testing.T) {
	for _, japanese := range []bool{false, true} {
		for _, width := range []int{360, 450} {
			t.Run(fmt.Sprintf("ja%v-%d", japanese, width), func(t *testing.T) {
				a, calls := managementNavigationFixture(t)
				a.Japanese = japanese
				path := "/code/side-project/" + strings.Repeat("long-directory-component/", 5) + "side-project/config.json"
				a.management.Places = []place{{Group: "tool", Kind: "config", Path: path, Exists: true}}
				tt := ui.NewTester(a.ManagementView, width, 900)
				openManagementTab(t, tt, a, "managementTool")
				if tt.HasText(path) {
					t.Fatal("long location path should be behind the reading details disclosure")
				}
				if err := tt.Click(a.text("toolReadingDetails")); err != nil {
					t.Fatal(err)
				}
				if _, ok := tt.Find(path); !ok {
					t.Fatal("long location path is not rendered")
				}
				if err := tt.Click(path); err != nil {
					t.Fatal(err)
				}
				tt.Key(ui.Cmd, ui.KeyA)
				tt.Key(ui.Cmd, ui.KeyC)
				if got := tt.Clipboard(); got != path {
					t.Fatalf("copied path %q, want %q", got, path)
				}
				tt.Type("changed")
				if _, ok := tt.Find(path); !ok || calls.Load() != 0 {
					t.Fatal("copying or typing changed the display or invoked management IO")
				}
			})
		}
	}
}

func TestManagementTabLayoutAndKeyboardFocus(t *testing.T) {
	for _, tc := range []struct {
		width          int
		scale          float32
		rail           bool
		next, previous ui.Key
	}{
		{560, 1, false, ui.KeyRight, ui.KeyLeft},
		{820, 1, true, ui.KeyDown, ui.KeyUp},
		{820, 1.5, false, ui.KeyRight, ui.KeyLeft},
	} {
		t.Run(fmt.Sprintf("%d-%g", tc.width, tc.scale), func(t *testing.T) {
			a, calls := managementNavigationFixture(t)
			a.setManagementSection(managementAccount)
			a.ReturnOverview = func() {}
			tt := ui.NewTesterWith(a.ManagementView, tc.width, 650, ui.TesterOptions{Preferences: ui.Preferences{TextScale: tc.scale}})
			bar := ui.TitleBar{Height: 26, Left: 80, Bottom: 26}
			tt.SetTitleBar(bar)
			back, backOK := tt.AccessByRole(ui.RoleButton, a.text("managementOverview"))
			if !backOK || back.Bounds.X < bar.Left {
				t.Fatal("the app's back control overlaps the native title-bar buttons", back)
			}
			account := a.text("managementAccount")
			accountTab, ok := tt.AccessByRole(ui.RoleTab, account)
			toolTab, toolOK := tt.AccessByRole(ui.RoleTab, a.text("managementTool"))
			panel, panelOK := tt.AccessByRole(ui.RoleTabPanel, account)
			if !ok || !toolOK || !panelOK {
				t.Fatal("missing management navigation", accountTab, toolTab, panel)
			}
			if tc.rail {
				if toolTab.Bounds.Y < accountTab.Bounds.Y+accountTab.Bounds.H || panel.Bounds.X < accountTab.Bounds.X+accountTab.Bounds.W {
					t.Fatal("expected stacked tabs beside the panel", accountTab.Bounds, toolTab.Bounds, panel.Bounds)
				}
			} else if toolTab.Bounds.X < accountTab.Bounds.X+accountTab.Bounds.W || panel.Bounds.Y < toolTab.Bounds.Y+toolTab.Bounds.H {
				t.Fatal("expected horizontal tabs above the panel", accountTab.Bounds, toolTab.Bounds, panel.Bounds)
			}
			for i := 0; i < 8 && !tt.Focused(account); i++ {
				tt.Key(0, ui.KeyTab)
			}
			if !tt.Focused(account) {
				t.Fatal("the selected Account tab is not keyboard reachable")
			}
			for _, step := range []struct {
				key     ui.Key
				section managementSection
				label   string
			}{
				{tc.next, managementTool, "managementTool"},
				{tc.next, managementProject, "managementProject"},
				{ui.KeyEnd, managementApp, "managementApp"},
				{ui.KeyHome, managementAccount, "managementAccount"},
				{tc.previous, managementApp, "managementApp"},
			} {
				tt.Key(0, step.key)
				if a.managementSection != step.section || !tt.Focused(a.text(step.label)) {
					t.Fatal("tab navigation did not move focus and selection together", step.label, tt.Texts())
				}
			}
			tt.Key(0, ui.KeyTab)
			if !tt.Focused(a.text("system")) || calls.Load() != 0 {
				t.Fatal("Tab did not focus the current theme without a CLI read")
			}
		})
	}
}

func TestManagementPurposeEntry(t *testing.T) {
	for _, width := range []int{360, 560} {
		for _, entry := range []struct{ origin, action, heading string }{
			{"settings", "system", "managementAppSettings"},
			{"sessions-open", "sessionsRead", "sessionsAction"},
			{"manage", "refreshProject", "management"},
		} {
			origin := entry.origin
			t.Run(fmt.Sprintf("%s/%d", origin, width), func(t *testing.T) {
				a, calls := managementNavigationFixture(t)
				a.Japanese = true
				a.Manage = func() {}
				a.ReturnOverview = func() {}
				switch origin {
				case "settings":
					a.requestAppSettings()
				case "sessions-open":
					a.chooseFilter("codex")
					a.requestSessions()
				case "manage":
					a.requestManagement(managementProject)
				}
				tt := ui.NewTesterWith(a.ManagementView, width, 500, ui.TesterOptions{Preferences: ui.Preferences{TextScale: 1.5}})
				if _, ok := tt.AccessByRole(ui.RoleHeading, a.text(entry.heading)); !ok {
					t.Fatal("entry did not expose the destination as its heading")
				}
				node, ok := tt.Access(a.text(entry.action))
				if !ok || node.Offscreen || node.Bounds.Y+node.Bounds.H > 500 || calls.Load() != 0 {
					t.Fatal("entry action is outside the initial viewport or started a read", node)
				}
				if origin == "settings" && !tt.Focused(a.text("system")) {
					t.Fatal("opening Settings did not focus its current appearance")
				}
				t.Logf("%s width=%d action y=%.1f bottom=%.1f", origin, width, node.Bounds.Y, node.Bounds.Y+node.Bounds.H)
				writeTestPNG(t, os.Getenv("KAE_MANAGEMENT_NAVIGATION_RENDER_DIR"), fmt.Sprintf("%s-%d", origin, width), tt.Image())
				if origin == "manage" {
					if !tt.Focused(a.text("project")) {
						t.Fatal("opening Project did not focus its directory field")
					}
					tt.Key(0, ui.KeyTab)
					if !tt.Focused(a.text(entry.action)) || calls.Load() != 0 {
						t.Fatal("Tab did not reach the explicit read action without reading")
					}
				}
			})
		}
	}
}

func TestInlineSettingsLayout(t *testing.T) {
	for _, width := range []int{360, 450, 560, 740, 820} {
		for _, scale := range []float32{1, 1.5} {
			a, calls := managementNavigationFixture(t)
			a.Manage = func() {}
			a.ReturnOverview = func() {}
			a.Collector = &Collector{}
			a.collectionState = "stopped"
			a.ShortcutStatus = ShortcutFailed
			a.Japanese = true
			a.requestAppSettings()
			tt := ui.NewTesterWith(a.ManagementView, width, 500, ui.TesterOptions{Preferences: ui.Preferences{TextScale: scale}})
			for _, control := range []struct {
				key  string
				role ui.Role
			}{
				{"collectionStart", ui.RoleButton},
				{"collectionDetails", ui.RoleDisclosure},
			} {
				node, ok := tt.AccessByRole(control.role, a.text(control.key))
				if !ok || node.Offscreen || node.Bounds.Y+node.Bounds.H > 500 || node.Bounds.X+node.Bounds.W > float32(width) {
					t.Fatalf("%s outside %d×500 at scale %.1f: %+v", control.key, width, scale, node)
				}
				if scale == 1 && node.Bounds.W >= float32(width)-24 {
					t.Fatalf("%s uses the whole pane at %d×500: %+v", control.key, width, node)
				}
			}
			source, hasSource := tt.AccessByRole(ui.RoleHeading, a.text("overviewSource"))
			state, hasState := tt.AccessByRole(ui.RoleStatus, a.overviewSourceLabel())
			if !hasSource || !hasState || state.Bounds.X != source.Bounds.X || state.Bounds.Y < source.Bounds.Y+source.Bounds.H {
				t.Fatalf("source status must sit below its label at width %d, scale %.1f: %v, %v", width, scale, source.Bounds, state.Bounds)
			}
			sourceAction, hasSourceAction := tt.AccessByRole(ui.RoleButton, a.text("useDemo"))
			collectionAction, hasCollectionAction := tt.AccessByRole(ui.RoleButton, a.text("collectionStart"))
			if !hasSourceAction || !hasCollectionAction || sourceAction.Bounds.X != collectionAction.Bounds.X ||
				(sourceAction.Bounds.Y >= state.Bounds.Y+state.Bounds.H) != (width < 400 || scale > 1) {
				t.Fatalf("expected aligned actions alongside their settings at width %d, scale %.1f: %v, %v", width, scale, sourceAction.Bounds, collectionAction.Bounds)
			}
			if width >= 740 && scale == 1 {
				heading, ok := tt.AccessByRole(ui.RoleHeading, a.text("theme"))
				control, found := tt.AccessByRole(ui.RoleRadio, a.text("system"))
				if !ok || !found {
					t.Fatal("missing appearance row", heading, control)
				}
				stacked := control.Bounds.Y >= heading.Bounds.Y+heading.Bounds.H
				if stacked != (width == 740) {
					t.Fatalf("settings row at width %d: heading %v, control %v", width, heading.Bounds, control.Bounds)
				}
			}
			writeTestPNG(t, os.Getenv("KAE_INLINE_SETTINGS_RENDER_DIR"), fmt.Sprintf("settings-%d-%.1f", width, scale), tt.Image())
			if width == 360 && scale > 1 {
				a.live = false
				tt.Frame()
				read, found := tt.AccessByRole(ui.RoleButton, a.text("readCompact"))
				if !found || read.Offscreen || read.Bounds.X+read.Bounds.W > float32(width) {
					t.Fatalf("the second source action must fit while accounts are pending: %+v", read)
				}
			}
			if calls.Load() != 0 {
				t.Fatal("opening settings issued a CLI request")
			}
		}
	}
}

func TestShortcutStatusInAppSettings(t *testing.T) {
	a, calls := managementNavigationFixture(t)
	a.Manage = func() {}
	a.Japanese = true
	a.requestAppSettings()
	tt := ui.NewTester(a.ManagementView, 450, 500)
	if tt.HasText(a.text("globalShortcut")) {
		t.Fatal("shortcut status without launch option")
	}
	heading := a.text("globalShortcut")
	for _, status := range []ShortcutStatus{ShortcutUnassigned, ShortcutFailed, ShortcutWindowOnly} {
		a.ShortcutStatus = status
		tt.Frame()
		role := ui.RoleAlert
		if status == ShortcutWindowOnly {
			role = ui.RoleStatus
		}
		if state, ok := tt.AccessByRole(role, a.text(string(status))); !ok || !tt.HasText(heading) || (role == ui.RoleAlert && !state.Focusable) {
			t.Fatal(status)
		}
	}
	a.ShortcutStatus = ShortcutRegistered
	tt.Frame()
	registered := a.text(string(ShortcutRegistered))
	if node, ok := tt.AccessByRole(ui.RoleDisclosure, heading); !ok || node.Expanded || tt.HasText(registered) {
		t.Fatal("successful shortcut status should start collapsed", node)
	}
	if err := tt.Click(heading); err != nil || !tt.HasText(registered) {
		t.Fatal("registered shortcut status missing from details", err)
	}
	a.ShortcutStatus, a.ShortcutAssignedKeys = ShortcutAssigned, "Ctrl+Alt+."
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleStatus, fmt.Sprintf(a.text("shortcutAssignedKeys"), "Ctrl+Alt+.")); !ok {
		t.Fatal("assigned accelerator missing from details")
	}
	if calls.Load() != 0 {
		t.Fatal("shortcut status triggered a read")
	}
}

func TestProjectPathContextualHelp(t *testing.T) {
	for _, width := range []int{360, 560} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			a, calls := managementNavigationFixture(t)
			a.Japanese = true
			tt := ui.NewTesterWith(a.ManagementView, width, 500, ui.TesterOptions{Preferences: ui.Preferences{TextScale: 1.5}})
			read, _ := tt.Access(a.text("refreshProject"))
			hint := a.text("projectHint")
			t.Logf("read button y=%.0f; hint visible=%v", read.Bounds.Y, tt.HasText(hint))
			if tt.HasText(hint) {
				t.Fatal("Project displays contextual instructions before interaction")
			}
			field, found := tt.AccessByRole(ui.RoleTextField, a.text("project"))
			if !found || field.Description != hint {
				t.Fatal("project input does not expose its help to assistive technology", field)
			}
			tt.Move(field.Bounds.X+field.Bounds.W/2, field.Bounds.Y+field.Bounds.H/2)
			tt.Advance(time.Second)
			if !tt.HasText(hint) {
				t.Fatal("pointer hover did not reveal path help")
			}
			tt.Move(0, 0)
			tt.Advance(time.Second)
			for i := 0; i < 12 && !tt.Focused(a.text("project")); i++ {
				tt.Key(0, ui.KeyTab)
			}
			tt.Frame()
			tip, ok := tt.Find(hint)
			if !tt.Focused(a.text("project")) || !ok || tip.X < 0 || tip.X+tip.W > float32(width)+1 {
				t.Fatal("keyboard focus did not reveal the path instructions within the window", tip)
			}
			tt.Key(0, ui.KeyEscape)
			tt.Frame()
			if tt.HasText(hint) || !tt.Focused(a.text("project")) || calls.Load() != 0 {
				t.Fatal("dismissing path help moved focus or read management data")
			}
		})
	}
}
