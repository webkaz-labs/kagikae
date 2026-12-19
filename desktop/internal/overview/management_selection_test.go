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
	openManagementTab(t, view, a, "managementSettings")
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
	if a.ManagementAccount != "claude/main" || a.switchPlan == nil || !tt.HasText(a.text("accountsTableTitle")) {
		t.Fatal("opening the Account section changed the selection or left its table")
	}
	for i := 0; i < 20 && !tt.Focused("codex main"); i++ {
		tt.Key(0, ui.KeyTab)
	}
	tt.Key(0, ui.KeyEnter)
	if a.ManagementAccount != "codex/main" || a.switchPlan != nil {
		t.Fatal("keyboard choice did not select the row's account and invalidate the previous plan", a.ManagementAccount)
	}
	tt.Key(0, ui.KeyEscape)
	a.switchPlan = &switchOutcome{Target: switchTarget{Tool: "codex", Account: "main"}, Confirmed: true}
	if err := tt.Click("codex side"); err != nil {
		t.Fatal(err)
	}
	if a.ManagementAccount != "codex/side" || a.switchPlan != nil {
		t.Fatal("account choice did not change the inspection target and invalidate its preview")
	}
	a.applySwitch()
	target, ok := a.switchTarget()
	_, saved := tt.AccessByRole(ui.RoleImage, a.text("authSnapshot")+": "+a.credentialSummary(a.Accounts[3]))
	if !ok || target.Tool != "codex" || target.Account != "side" || !saved {
		t.Fatal("inspection, saved authentication and recorded global selection were conflated")
	}
	if !tt.HasText(a.text("globalRecorded") + ": main") {
		t.Fatal("inspection changed recorded global selection", tt.Texts())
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
			a.SessionTool = "codex"
			tt := ui.NewTester(a.ManagementView, 360, 1000)
			openManagementTab(t, tt, a, "managementAccount")
			if _, ok := a.switchTarget(); ok {
				t.Fatal("the page chose an account before a row was")
			}
			if err := tt.Click("codex " + name); err != nil {
				t.Fatal(err)
			}
			if a.ManagementAccount != "codex/"+name || !tt.HasText(a.text("switchNameUnsupported")) {
				t.Fatal("unsupported account cannot be inspected or lacks its refusal label")
			}
			if _, ok := a.switchTarget(); ok {
				t.Fatal("account choice bypassed the existing switch eligibility")
			}
			if tt.HasText(a.quickSwitchActionLabel(switchTarget{Tool: "codex", Account: name})) {
				t.Fatal("the row offered a switch the Overview row would not")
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
			a.SessionTool = "codex"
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
			if tt.HasText(a.text("switchPreview")) {
				t.Fatal("the page offered a switch preview for absent or synthetic inventory")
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
					a.SessionTool = "codex"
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
					choice, ok := tt.AccessByRole(ui.RoleButton, "codex side")
					if !ok || !choice.Focusable || choice.Checked || choice.Bounds.X < 0 || choice.Bounds.X+choice.Bounds.W > float32(width)+1 {
						t.Fatal("the row's account choice is missing, not focusable or overflows narrow management", choice)
					}
					if err := tt.Click("codex side"); err != nil {
						t.Fatal(err)
					}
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
					details := a.text("accountCheckDetails")
					if err := tt.Click(details); err != nil {
						t.Fatal(err)
					}
					if node, ok := tt.AccessByRole(ui.RoleDisclosure, details); !ok || !node.Expanded || !tt.HasText(stamp) || !tt.HasText(savedLabel) {
						t.Fatal("expanded credential details omitted the check time", node)
					}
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
		table, hasTable := view.AccessByRole(ui.RoleGroup, a.text("accountsTableTitle"))
		operation, found := view.AccessByRole(ui.RoleGroup, fmt.Sprintf(a.text("switchTitleTarget"), "codex / side"))
		right := operation.Bounds
		if !found || right.W <= 0 || hasTable != size.paired {
			t.Fatalf("%+v: missing operation group, or the table shown=%v", size, hasTable)
		}
		if size.paired && right.X <= table.Bounds.X+table.Bounds.W {
			t.Fatalf("%+v: the details are not beside the table: %v / %v", size, table.Bounds, right)
		}
		// The details lead with the account's heading and quota; the switch
		// preview follows within the details.
		preview := a.text("switchPreview")
		button, ok := view.AccessByRole(ui.RoleButton, preview)
		rect, drawn := view.Find(preview)
		// The details put the heading and quota first, so only the smallest
		// window at enlarged text scrolls to the preview.
		scrolls := size.width < 400 && size.scale > 1
		if !ok || !button.Focusable || button.Disabled || !drawn || rect.X < right.X ||
			rect.X+rect.W > right.X+right.W || !scrolls && (button.Offscreen || rect.Y+rect.H > float32(size.height)) {
			t.Fatalf("%+v: preview is not available in the operation group: %+v / %v", size, button, rect)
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
			if !ok || !tab.Selected {
				t.Fatal("Accounts did not select the Account tab", tab)
			}
			choice, ok := management.AccessByRole(ui.RoleButton, "claude main")
			if !ok || !choice.Checked || !choice.Focused || a.managementLoading || calls.Load() != 0 {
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
	if row, ok := management.AccessByRole(ui.RoleButton, "codex side"); !ok || row.Checked {
		t.Fatal("the table marks an account nobody chose", row)
	}
	if err := management.Click("claude side"); err != nil {
		t.Fatal(err)
	}
	if a.ManagementAccount != "claude/side" || calls.Load() != 0 {
		t.Fatal("explicit pick failed or invoked IO", a.ManagementAccount, calls.Load())
	}
}

func TestManagementRefreshRemovesFocusedAccount(t *testing.T) {
	for _, tc := range []struct {
		removed, fallback string
		removeTool        bool
	}{
		{"opencode/main", "claude/main", true},
		{"claude/main", "claude/side", false},
		{"codex/main", "codex/side", false},
		{"codex/main", "claude/main", true},
	} {
		t.Run(fmt.Sprintf("%s-to-%s", tc.removed, tc.fallback), func(t *testing.T) {
			a, calls := managementNavigationFixture(t)
			a.setManagementSection(managementAccount)
			view := ui.NewTester(a.ManagementView, 820, 650)
			label := strings.Replace(tc.removed, "/", " ", 1)
			if err := view.Click(label); err != nil || !view.Focused(label) || a.ManagementAccount != tc.removed {
				t.Fatal("could not select", label, err)
			}
			tool, name, _ := strings.Cut(tc.removed, "/")
			a.Accounts = slices.DeleteFunc(a.Accounts, func(row Account) bool { return row.Tool == tool && (tc.removeTool || row.Name == name) })
			a.reconcile()
			view.Frame()
			fallback := strings.Replace(tc.fallback, "/", " ", 1)
			row, ok := view.AccessByRole(ui.RoleButton, fallback)
			if !ok || row.Checked || !row.Focused || a.ManagementAccount != "" {
				t.Fatalf("fallback row checked=%v focused=%v account=%q focus=%q", row.Checked, row.Focused, a.ManagementAccount, a.managementFocusTarget)
			}
			if !view.HasText(a.text("accountChooseRow")) {
				t.Fatal("the details did not ask for a new choice", view.Texts())
			}
			if _, ok := a.switchTarget(); ok || calls.Load() != 0 {
				t.Fatal("inventory replacement enabled a stale switch or invoked IO")
			}
		})
	}
}

func TestSessionsLeaveTheGlobalSelectionToAccountDetails(t *testing.T) {
	for _, connected := range []bool{false, true} {
		t.Run(fmt.Sprintf("connected=%v", connected), func(t *testing.T) {
			a := testApp()
			if connected {
				a, _ = managementNavigationFixture(t)
			}
			a.setSessionTool("codex")
			for _, origin := range []string{"", "sessions-open"} {
				a.setManagementSection(managementSessions)
				a.managementOrigin = origin
				tt := ui.NewTester(a.ManagementView, 820, 650)
				if !hasPanelHeading(tt, a.text("sessionsTitle")) || tt.HasText(a.text("globalRecorded")+": main") || tt.HasText(a.text("directories")) {
					t.Fatal("the session page lost its list or kept the global selection or tool directories", origin, tt.Texts())
				}
			}
			a.SetManagementAccount("codex/main")
			a.setManagementSection(managementAccount)
			tt := ui.NewTester(a.ManagementView, 820, 650)
			heading, headed := tt.AccessByRole(ui.RoleHeading, "codex main")
			global, found := tt.Find(a.text("globalRecorded") + ": main")
			if !headed || !found || global.Y < heading.Bounds.Y {
				t.Fatal("the account's details do not state the tool's recorded global selection under its heading", tt.Texts())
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
					for _, key := range []string{"managementAccount", "managementSessions", "managementProject", "managementSettings"} {
						tab, ok := tt.AccessByRole(ui.RoleTab, a.text(key))
						if !ok || !tab.Focusable || tab.Selected != (key == "managementProject") || tab.Bounds.X < 0 || tab.Bounds.X+tab.Bounds.W > float32(width) {
							t.Fatalf("%s is not a visible management choice with the expected selection: %+v", key, tab)
						}
					}
					writeTestPNG(t, os.Getenv("KAE_MANAGEMENT_NAVIGATION_RENDER_DIR"), name+"-top", tt.Image())
					openManagementTab(t, tt, a, "managementSettings")
					location, ok := tt.Find(a.text("settingsLocation"))
					if !ok || location.Y < 0 || location.Y+location.H >= float32(height) {
						t.Fatal("kae location heading is outside the App tab's initial viewport", location)
					}
					writeTestPNG(t, os.Getenv("KAE_MANAGEMENT_NAVIGATION_RENDER_DIR"), name+"-locations", tt.Image())
					if !tt.HasText(a.text("directories")) {
						t.Fatal("Settings lost the tool directories beside kae's location")
					}
					openManagementTab(t, tt, a, "managementSessions")
					if tt.HasText(a.text("directories")) || tt.HasText(a.text("settingsLocation")) {
						t.Fatal("the session page kept a location that Settings shows")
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
			label := "Project bindings (20)"
			if _, ok := tt.AccessByRole(ui.RoleTable, label); !ok || !tt.HasText(label) {
				t.Fatal("the bindings are not listed as a table under their count")
			}
			if _, ok := tt.AccessByRole(ui.RoleDisclosure, label); ok {
				t.Fatal("the bindings are still behind a disclosure")
			}
			if !tt.HasText(a.text("partial")) || calls.Load() != 0 {
				t.Fatal("the listed inventory hides the partial state or read data")
			}
			for _, pin := range a.management.Pins {
				if !tt.HasText(pin.Directory) {
					t.Fatal("full path missing", pin.Directory)
				}
			}
			for _, pin := range a.management.Pins[18:] {
				label := "Choose this project · " + pin.Directory
				if _, ok := tt.AccessByRole(ui.RoleButton, label); !ok {
					t.Fatal("same-name directory lacked a distinct action", label)
				}
			}
			a.collectionBusy = busy
			tt.Frame()
			// One Tab goes from a row's action to the next row's, so every row is reachable.
			choose := func(i int) string { return "Choose this project · " + a.management.Pins[i].Directory }
			for i := 0; i < 80 && !tt.Focused(choose(18)); i++ {
				tt.Key(0, ui.KeyTab)
			}
			if !tt.Focused(choose(18)) {
				t.Fatal("the bound directories are not keyboard reachable")
			}
			tt.Key(0, ui.KeyTab)
			if !tt.Focused(choose(19)) {
				t.Fatal("Tab did not move to the next row's action")
			}
			tt.Key(0, ui.KeySpace)
			tt.Frame()
			if a.Project != a.management.Pins[19].Directory || a.managementLoading == busy {
				t.Fatal("selection changed scope incorrectly or did not respect collection busy state")
			}
			target := a.text("project")
			if !tt.Focused(target) {
				t.Fatal("selection did not focus the chosen project", target)
			}
			if a.focusTarget != "overview-untouched" || a.management.Scope.Project == a.Project {
				t.Fatal("management stole overview focus or relabelled old scope")
			}
			info, _ := tt.Access(target)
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
			if !tt.HasText(pin.Stores["codex"]) {
				t.Fatal("the bindings table omits the recorded store")
			}
			if _, ok := tt.AccessByRole(ui.RoleButton, "この作業先を選択、"+pin.Directory); ok {
				t.Fatal("the selected binding offers a redundant selection action")
			}
			a.setProject(filepath.Join(pin.Directory, "nested"))
			tt.Frame()
			const missing = "この取得結果に、選択したパスと完全一致する固定はありません。"
			if _, ok := tt.AccessByRole(ui.RoleStatus, missing); !ok || !tt.HasText(a.text("partial")) || tt.HasText("固定の内容、"+filepath.Base(pin.Directory)) || calls.Load() != 0 {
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
	if _, ok := tt.AccessByRole(ui.RoleButton, "Inspect account · claude / alt"); ok || !tt.HasText("claude / alt") {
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
	// The details list the projects bound to the account, not the Project
	// page's reading.
	if tt.HasText(a.text("inventoryContext")+": "+snapshot.InventoryDir) || tt.HasText("claude / alt") || snapshot.Scope != scope ||
		!tt.HasText(pin.Directory) {
		t.Fatal("Account showed Project inventory, relabeled its scope or lost the account's bound project")
	}
	tt.KeyDown(ui.KeySpace)
	tt.KeyRepeat(0, ui.KeySpace)
	tt.KeyUp(ui.KeySpace)
	if a.managementSection != managementProject || a.Project != pin.Directory || a.management != snapshot ||
		a.managementScope() != scope || !tt.Focused(link) {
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
	if !tt.HasText(label) || !tt.HasText(a.text("unavailable")) || tt.HasText(a.text("noEntries")) {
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
				tt := ui.NewTester(a.ManagementView, width, 2600)
				openManagementTab(t, tt, a, "managementSettings")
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
			// Passing through Profiles selects it, and the page reads its list
			// then; only the other reads count here.
			fixtureRead := a.Reader.run
			a.Reader.run = func(ctx context.Context, req runner.ReadRequest) (runner.ReadResult, error) {
				if slices.Equal(req.Args, []string{"profile", "list", "--json"}) {
					return runner.ReadResult{}, errRead
				}
				return fixtureRead(ctx, req)
			}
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
			toolTab, toolOK := tt.AccessByRole(ui.RoleTab, a.text("managementProject"))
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
				{tc.next, managementProfiles, "managementProfiles"},
				{tc.next, managementProject, "managementProject"},
				{tc.next, managementCompanions, "managementCompanions"},
				{tc.next, managementSessions, "managementSessions"},
				{ui.KeyEnd, managementSettings, "managementSettings"},
				{ui.KeyHome, managementAccount, "managementAccount"},
				{tc.previous, managementSettings, "managementSettings"},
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

// TestManagementPurposeEntry is the table of Management's entries: where each
// lands, what holds focus there and where focus returns in Overview.
func TestManagementPurposeEntry(t *testing.T) {
	for _, width := range []int{360, 560, 820} {
		for _, entry := range []struct {
			origin, action, heading string
			// focused says the action holds focus on arrival; back is the
			// Overview focus key after the return; tool, when set, is the
			// session tool the entry opens.
			focused    bool
			back, tool string
		}{
			{"settings", "system", "managementSettings", true, "settings", ""},
			{"sessions-open", "sessionsRead", "sessionsAction", false, "sessions-open", "codex"},
			// A first Sessions entry with no filter and a connected CLI opens Codex.
			{"sessions-first", "sessionsRead", "sessionsAction", false, "sessions-open", "codex"},
			{"manage", "refreshProject", "management", false, paletteButtonKey, ""},
			{"accounts-open", "codex side", "management", true, paletteButtonKey, ""},
			{"detail-manage", "codex side", "management", true, "detail-manage", ""},
			// While a switch runs, the entries open the page on its account.
			{"accounts-open-running", "codex side", "management", true, paletteButtonKey, ""},
			{"detail-manage-running", "codex side", "management", true, "detail-manage", ""},
			{"operation", "switchApplying", "management", false, "", ""},
		} {
			origin := entry.origin
			t.Run(fmt.Sprintf("%s/%d", origin, width), func(t *testing.T) {
				a, calls := managementNavigationFixture(t)
				a.Japanese = true
				a.Manage = func() {}
				a.ReturnOverview = func() {}
				a.selected = "codex/side"
				switch origin {
				case "settings":
					a.requestSettings()
				case "sessions-open":
					a.chooseFilter("codex")
					a.requestSessions()
				case "sessions-first":
					a.SessionTool = ""
					a.requestSessions()
				case "accounts-open-running", "detail-manage-running":
					a.switchApplying = true
					a.switchRunningTarget = switchTarget{Tool: "codex", Account: "side"}
					a.selected, a.detailOpen = "claude/main", true
					if origin == "accounts-open-running" {
						a.requestManagement(managementAccount)
					} else {
						a.requestManagementFor(managementAccount, "claude/main", "detail-manage")
					}
				case "manage":
					a.requestManagement(managementProject)
				case "accounts-open":
					a.requestManagement(managementAccount)
				case "detail-manage":
					a.detailOpen = true
					a.requestManagementFor(managementAccount, "codex/side", "detail-manage")
				case "operation":
					a.switchApplying = true
					a.switchRunningTarget = switchTarget{Tool: "codex", Account: "side"}
					a.ShowManagementOperation()
				}
				tt := ui.NewTesterWith(a.ManagementView, width, 500, ui.TesterOptions{Preferences: ui.Preferences{TextScale: 1.5}})
				// Enlarged text replaces the navigation rail with tabs, so the
				// heading names the entry's destination.
				if _, ok := tt.AccessByRole(ui.RoleHeading, a.text(entry.heading)); !ok {
					t.Fatal("entry did not expose the destination as its heading", a.text(entry.heading))
				}
				action := a.text(entry.action)
				if action == "" {
					action = entry.action
				}
				node, ok := tt.Access(action)
				if !ok || node.Offscreen || node.Bounds.Y+node.Bounds.H > 500 || calls.Load() != 0 {
					t.Fatal("entry action is outside the initial viewport or started a read", node)
				}
				if entry.focused && !tt.Focused(action) {
					t.Fatalf("%s did not focus %q", origin, action)
				}
				if entry.tool != "" && a.sessionTool() != entry.tool {
					t.Fatalf("%s opened the %s sessions, want %s", origin, a.sessionTool(), entry.tool)
				}
				if a.ManagementAccount != "codex/side" {
					t.Fatal("the entry did not open the account selected in Overview", a.ManagementAccount)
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
				if origin == "accounts-open" && !tt.Focused("codex side") {
					t.Fatal("Accounts did not focus the selected account's row")
				}
				if origin == "operation" {
					return
				}
				a.RestoreManagementFocus()
				if a.focusTarget != entry.back {
					t.Fatalf("return focused %q, want %q", a.focusTarget, entry.back)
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
			a.requestSettings()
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
			cliChoice, hasCLI := tt.AccessByRole(ui.RoleButton, "CLI の記録")
			demoChoice, hasDemo := tt.AccessByRole(ui.RoleButton, "架空のデモ")
			if !hasSource || !hasCLI || !hasDemo || cliChoice.Current != ui.CurrentItem || demoChoice.Current != ui.CurrentNone {
				t.Fatalf("the source choice must name both sources with the CLI selected at width %d, scale %.1f: %v, %v", width, scale, cliChoice, demoChoice)
			}
			for _, choice := range []ui.AccessInfo{cliChoice, demoChoice} {
				if choice.Offscreen || choice.Bounds.X < 0 || choice.Bounds.X+choice.Bounds.W > float32(width) ||
					choice.Bounds.Y+choice.Bounds.H <= source.Bounds.Y {
					t.Fatalf("source choice outside the pane at width %d, scale %.1f: %v", width, scale, choice.Bounds)
				}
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
				read, found := tt.AccessByRole(ui.RoleButton, "CLI の記録")
				if !found || read.Offscreen || read.Bounds.X+read.Bounds.W > float32(width) {
					t.Fatalf("the CLI source choice must fit while accounts are pending: %+v", read)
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
	a.requestSettings()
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
