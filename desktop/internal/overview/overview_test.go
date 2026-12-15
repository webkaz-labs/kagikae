package overview

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

var testNow = time.Date(2026, 11, 16, 9, 0, 0, 0, time.UTC)

func testApp() *App {
	a := New(false)
	a.Now = func() time.Time { return testNow }
	a.Accounts = demo(testNow)
	a.fixture = demoManagement(testNow)
	return a
}

func TestWindowsStayIndependent(t *testing.T) {
	a := testApp()
	row := a.Accounts[0]
	if got := a.summary(row, testNow); got != "5h 16% · 7d 95%" {
		t.Fatal(got)
	}
	row.Usage.Windows[0].ResetsAt = testNow
	if got := a.summary(row, testNow); got != "7d 95%" {
		t.Fatal(got)
	}
	row.Usage.Windows = nil
	if got := a.summary(row, testNow); got != "No reading" {
		t.Fatal(got)
	}
}

func TestAccountDisclosureNames(t *testing.T) {
	for _, tc := range []struct {
		locale, missing, measured string
	}{
		{"en", "codex / main · Active (global) · No reading", "codex / side · 5h 0%"},
		{"ja", "codex / main、全体で有効、記録なし", "codex / side、5h 0%"},
	} {
		t.Run(tc.locale, func(t *testing.T) {
			a := testApp()
			a.Japanese = tc.locale == "ja"
			a.Accounts = a.Accounts[2:4]
			a.Accounts[0].Usage = nil
			usage := a.Accounts[1].Usage
			usage.Windows = usage.Windows[:1]
			usage.Windows[0].Used = 0
			tt := ui.NewTester(a.View, 360, 500)
			for _, name := range []string{tc.missing, tc.measured} {
				row, ok := tt.AccessByRole(ui.RoleDisclosure, name)
				if !ok || !row.Focusable || row.Expanded {
					t.Fatalf("missing collapsed, focusable account disclosure %q", name)
				}
				for _, part := range strings.Split(name, testSeparator(a.Japanese)) {
					if strings.Contains(row.Description, part) {
						t.Fatalf("account help repeats %q from its name: %q", part, row.Description)
					}
				}
			}
		})
	}
}

func TestNearLimitUsageKeepsItsMeter(t *testing.T) {
	a := testApp()
	a.Accounts = a.Accounts[:1]
	a.Accounts[0].Usage.Windows[0].Used = 99.8
	tt := ui.NewTester(a.View, 360, 500)
	row := accountDisclosure(t, a.Japanese, tt, "claude / main")
	if !strings.Contains(row.Name, "5h <100%") {
		t.Fatal("account summary lost the below-limit reading", row)
	}
	if _, ok := tt.Find("claude/main 5h <100% " + a.text("used")); !ok {
		t.Fatal("below-limit reading lost its usage meter")
	}
}

func TestLiveReadBoundary(t *testing.T) {
	calls := 0
	source, err := Live("/fixture/kae", func(ctx context.Context, binary string, args ...string) ([]byte, error) {
		calls++
		if binary != "/fixture/kae" || strings.Join(args, " ") != "ls account --json" {
			t.Fatalf("unexpected command %q %q", binary, args)
		}
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > 20*time.Second {
			t.Fatal("missing bounded deadline")
		}
		return []byte(`{"schema_version":1,"accounts":[{"tool":"claude","account":"main","active":true,"usage":{"source":"cache","windows":[{"id":"window_360","minutes":360,"used_percent":45}]}},{"tool":"cursor","account":"main"}]}`), nil
	})
	if err != nil || calls != 0 {
		t.Fatal("construction executed command", err)
	}
	rows, err := source(context.Background())
	if err != nil || calls != 1 || len(rows) != 2 || rows[1].Tool != "cursor" || windowName(rows[0].Usage.Windows[0]) != "6h0m" {
		t.Fatal(rows, err, calls)
	}
	for _, raw := range []string{`{"schema_version":2}`, `{"schema_version":1,"accounts":[{"tool":"claude","account":"token\nsecret"}]}`, `private credential payload`} {
		_, err := decode([]byte(raw))
		if err != errRead || strings.Contains(err.Error(), "secret") {
			t.Fatal(err)
		}
	}
	if _, err := Live("relative-kae", nil); err == nil {
		t.Fatal("accepted relative path")
	}
	source, _ = Live("/fixture/kae", func(context.Context, string, ...string) ([]byte, error) { return nil, errors.New("token=secret") })
	if _, err := source(context.Background()); err != errRead {
		t.Fatal(err)
	}
}

func TestDemoExpiryEvidenceOpensFromKeyboard(t *testing.T) {
	a := testApp()
	view := ui.NewTesterWith(a.View, 450, 500, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	account := accountDisclosure(t, a.Japanese, view, "claude / side")
	deadline := testNow.Add(48 * time.Hour).Local().Format("2006-01-02 15:04:05")
	if !strings.Contains(account.Description, deadline) {
		t.Fatal("missing saved expiry estimate in row help", account.Description)
	}
	a.focusTarget = "account:claude/side"
	view.Frame()
	view.Key(0, ui.KeyEnter)
	label := a.text("accountReadingDetails")
	_, shortEvidence, _ := a.quotaAuthText(a.Accounts[1], shortForm)
	if !a.detailOpen || view.HasText(deadline) || view.HasText(shortEvidence) {
		t.Fatal("initial detail must keep the exact deadline behind its disclosure", view.Texts())
	}
	for i := 0; i < 20 && !view.Focused(label); i++ {
		view.Key(0, ui.KeyTab)
	}
	if !view.Focused(label) {
		t.Fatal("keyboard did not reach reading details")
	}
	view.Key(0, ui.KeyEnter)
	view.Key(0, ui.KeyPageDown)
	view.Advance(time.Second)
	detail, found := view.Access(shortEvidence)
	viewport, _ := view.AccessByRole(ui.RoleScroll, a.text("details"))
	if !found || !strings.Contains(detail.Description, deadline) || detail.Offscreen ||
		detail.Bounds.Y < viewport.Bounds.Y || detail.Bounds.Y+detail.Bounds.H > viewport.Bounds.Y+viewport.Bounds.H+1 {
		t.Fatalf("keyboard could not reveal the exact expiry in the drawer: %+v (viewport %v)", detail, viewport.Bounds)
	}
	observed := testNow.Add(-22 * time.Minute).Local()
	age, found := view.Access(fmt.Sprintf(a.text("usageAsOf"), observed.Format("01/02 15:04")))
	if !found || age.Description != observed.Format("2006-01-02 15:04:05") || !view.HasText(fmt.Sprintf(a.text("usageAgo"), "22m")) {
		t.Fatal("reading age lost its full accessible timestamp", age)
	}
	view.Key(0, ui.KeyEscape)
	if a.detailOpen || !view.Focused(account.Name) {
		t.Fatal("Escape from the expanded evidence did not restore account focus")
	}
}

func TestLongAccountDetailLeavesRoomForQuotaAtMinimumSize(t *testing.T) {
	app := testApp()
	app.Japanese = true
	name := strings.Repeat("WWWWWWW-", 7) + "WWWWWWWW"
	app.Accounts = app.Accounts[:1]
	app.Accounts[0].Name = name
	app.reconcile()
	view := ui.NewTesterWith(app.View, 360, 420, ui.TesterOptions{
		Preferences: ui.Preferences{TextScale: 1.5, ReduceMotion: true},
	})
	account := accountDisclosure(t, app.Japanese, view, "claude / "+name)
	if err := view.Click(account.Name); err != nil {
		t.Fatal(err)
	}
	if _, ok := view.AccessByRole(ui.RoleHeading, app.text("details")+": claude/"+name); !ok {
		t.Fatal("full account name is missing from the accessible heading")
	}
	body, ok := view.AccessByRole(ui.RoleScroll, app.text("details"))
	if !ok || body.Bounds.H < 55 {
		t.Fatalf("the account heading crowded out the detail body: %v", body.Bounds)
	}
	// The 7d period at 95% is near its limit, so it comes first.
	if first, ok := view.AccessByRole(ui.RoleHeading, "7d、残り 5%"); !ok || first.Offscreen {
		t.Fatal("first quota reading is hidden")
	}
	second := scrollToDetailItem(t, app, view, "5h、残り 84%")
	if first, _ := view.AccessByRole(ui.RoleHeading, "7d、残り 5%"); second.Bounds.Y <= first.Bounds.Y {
		t.Fatal("scrolling cannot reach the second quota reading")
	}
}

func TestOverviewGlobalMarkKeepsAccountNamesAligned(t *testing.T) {
	a := testApp()
	a.Accounts = []Account{
		{Tool: "codex", Name: "main", Active: true, GlobalMode: "shared"},
		{Tool: "codex", Name: "side", GlobalMode: "shared"},
	}
	a.Japanese = true
	for _, width := range []int{360, 450} {
		view := ui.NewTester(a.View, width, 620)
		main, mainOK := view.Find("main")
		side, sideOK := view.Find("side")
		if !mainOK || !sideOK || main.X != side.X {
			t.Fatalf("name positions differ at %d: %v %v", width, main, side)
		}
		if !strings.Contains(accountDisclosure(t, a.Japanese, view, "codex / main").Name, "全体で有効") {
			t.Fatal("the row lost its announced global status")
		}
	}
}

func drawerHeading(a *App) string {
	return a.text("details") + ": " + a.selected
}

func clickBehindDrawer(t *testing.T, view *ui.Tester, label string) {
	t.Helper()
	box, ok := view.Find(label)
	if !ok {
		t.Fatal("missing overview control behind drawer:", label)
	}
	view.ClickAt(box.X+box.W/2, box.Y+box.H/2)
}

func TestAccountDrawerClosesWhenFocusLeaves(t *testing.T) {
	for _, direction := range []ui.Modifiers{0, ui.Shift} {
		a := switchApp(t, func(_ context.Context, _ runner.ReadRequest) (runner.ReadResult, error) {
			t.Fatal("keyboard traversal must not trigger a switch")
			return runner.ReadResult{}, nil
		})
		a.openDetail("codex/side")
		view := ui.NewTester(a.View, 450, 620)
		if !view.Focused(drawerHeading(a)) {
			t.Fatal("the drawer heading did not receive initial focus")
		}
		reachedSwitch := false
		for range 20 {
			view.Key(direction, ui.KeyTab)
			if !a.detailOpen {
				break
			}
			reachedSwitch = reachedSwitch || view.Focused(a.text("quickSwitchOptions"))
		}
		if a.detailOpen || direction == 0 && !reachedSwitch {
			t.Fatalf("tab direction %v did not preserve the intended drawer route: open %t, switch %t",
				direction, a.detailOpen, reachedSwitch)
		}
	}
}

func TestAccountSelectionAndFilter(t *testing.T) {
	a := testApp()
	tt := ui.NewTester(a.View, 450, 620)
	if tt.HasText("Account details") {
		t.Fatal("default list eagerly shows detail")
	}
	if node := accountDisclosure(t, a.Japanese, tt, "codex / side"); node.Expanded {
		t.Fatal("fresh account did not expose its collapsed disclosure state")
	}
	if err := tt.Click(accountDisclosure(t, a.Japanese, tt, "codex / side").Name); err != nil {
		t.Fatal(err)
	}
	if !a.detailOpen || a.selected != "codex/side" || !tt.Focused(drawerHeading(a)) {
		t.Fatal("selection did not open focused detail")
	}
	if node := accountDisclosure(t, a.Japanese, tt, "codex / side"); !node.Expanded || !strings.Contains(node.Name, "5h 100%") {
		t.Fatal("account did not expose its expanded state or usage value")
	}
	heading, ok := tt.AccessByRole(ui.RoleHeading, drawerHeading(a))
	if !ok {
		t.Fatal("open detail lacks its heading")
	}
	tt.ClickAt(heading.Bounds.X+heading.Bounds.W/2, heading.Bounds.Y+heading.Bounds.H/2)
	if !a.detailOpen {
		t.Fatal("clicking within the drawer dismissed it")
	}
	for _, test := range []struct {
		name   string
		active bool
	}{{"claude / main", true}, {"codex / main", true}, {"codex / side", false}} {
		row := accountDisclosure(t, a.Japanese, tt, test.name)
		if strings.Contains(row.Name, a.text("activeCompact")) != test.active || strings.Contains(row.Description, a.text("globalRecorded")) != test.active {
			t.Fatal("inspection selection changed the CLI global Active marker", test.name)
		}
	}
	activeCount := 0
	for _, text := range tt.Texts() {
		if text == a.text("activeCompact") {
			activeCount++
		}
	}
	if activeCount != 2 {
		t.Fatal("active label moved with detail selection", activeCount)
	}
	clickBehindDrawer(t, tt, accountDisclosure(t, a.Japanese, tt, "codex / side").Name)
	if node := accountDisclosure(t, a.Japanese, tt, "codex / side"); node.Expanded || a.detailOpen || !tt.Focused(node.Name) {
		t.Fatal("second row click did not expose the collapsed state and restore focus")
	}
	tt.Key(0, ui.KeyEnter)
	if !a.detailOpen || a.selected != "codex/side" {
		t.Fatal("Enter did not reopen the selected row")
	}
	clickBehindDrawer(t, tt, accountDisclosure(t, a.Japanese, tt, "codex / main").Name)
	if a.detailOpen || a.selected != "codex/side" || !tt.Focused(accountDisclosure(t, a.Japanese, tt, "codex / side").Name) {
		t.Fatal("clicking another row must dismiss the drawer without activating that row")
	}
	if err := tt.Click(accountDisclosure(t, a.Japanese, tt, "codex / side").Name); err != nil {
		t.Fatal(err)
	}
	tt.ClickAt(5, 5)
	if a.detailOpen || !tt.Focused(accountDisclosure(t, a.Japanese, tt, "codex / side").Name) {
		t.Fatal("outside click did not restore selected account focus")
	}
	tt.Key(0, ui.KeyTab)
	if !tt.Focused(accountDisclosure(t, a.Japanese, tt, "cursor / main").Name) {
		t.Fatal("Tab did not move to the next account")
	}
	tt.Key(0, ui.KeyEnter)
	if a.selected != "cursor/main" || !a.detailOpen || !tt.HasText(a.text("quotaUnsupported")) {
		t.Fatal("Enter did not open focused account")
	}
	tt.Key(0, ui.KeyEscape)
	if a.detailOpen || !tt.Focused(accountDisclosure(t, a.Japanese, tt, "cursor / main").Name) {
		t.Fatalf("Escape did not restore selected account focus: open=%t, target=%q", a.detailOpen, a.focusTarget)
	}
	if err := tt.Click("claude"); err != nil {
		t.Fatal(err)
	}
	if a.selected != "claude/main" || tt.HasText("codex / side") {
		t.Fatal("filter failed to preserve a visible selection")
	}
	a.Accounts = append(a.Accounts, Account{Tool: "agy", Name: "main"})
	tt.Frame()
	all, ok := tt.AccessByRole(ui.RoleButton, a.text("allCompact"))
	if !ok {
		t.Fatal("text-only All filter lost its accessible name")
	}
	for _, name := range []string{"claude", "codex", "cursor", "agy"} {
		control, ok := tt.AccessByRole(ui.RoleButton, name)
		if !ok || control.Name != name || math.Abs(float64(control.Bounds.H-all.Bounds.H)) > .01 {
			t.Fatalf("filter mark changed label or text-only row height: %s %+v versus %+v", name, control, all.Bounds)
		}
	}
	if err := tt.Click("agy"); err != nil {
		t.Fatal(err)
	}
	if a.filter != "agy" || a.selected != "agy/main" {
		t.Fatal("unknown-artwork tool lost its text filter fallback")
	}
	tt.Key(0, ui.KeyTab)
	if !tt.Focused("claude") {
		t.Fatal("decorative filter image changed keyboard traversal")
	}
	tt.Key(0, ui.KeyEnter)
	if a.filter != "claude" || a.selected != "claude/main" {
		t.Fatal("Enter did not activate the focused filter")
	}
	dismissed := false
	a.Dismiss = func() { dismissed = true }
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	if !dismissed {
		t.Fatal("Escape on list did not dismiss panel")
	}
}

func TestViewStatesAndLocales(t *testing.T) {
	for _, japanese := range []bool{false, true} {
		for _, dark := range []bool{false, true} {
			for _, highContrast := range []bool{false, true} {
				a := testApp()
				a.Japanese = japanese
				dismissed := false
				a.Dismiss = func() { dismissed = true }
				a.openDetail("claude/main")
				tt := ui.NewTesterWith(a.View, 450, 500, ui.TesterOptions{Dark: dark, Preferences: ui.Preferences{TextScale: 1.5, HighContrast: highContrast, Accent: ui.Hex("#0066cc")}})
				for _, name := range []string{drawerHeading(a), a.text("settingsAction"), a.text("hide")} {
					control, ok := tt.Access(name)
					bounds := control.Bounds
					if !ok || bounds.W <= 0 || bounds.H <= 0 || bounds.X < 0 || bounds.X+bounds.W > 450 || bounds.Y < 0 || bounds.Y+bounds.H > 500 {
						t.Fatalf("detail header control %q is outside450x500 (ja=%v dark=%v highContrast=%v): %+v", name, japanese, dark, highContrast, bounds)
					}
				}
				if _, ok := tt.AccessByRole(ui.RoleButton, a.text("backToAccounts")); ok {
					t.Fatal("drawer displays a separate Back button")
				}
				clickBehindDrawer(t, tt, a.text("hide"))
				if dismissed || a.detailOpen {
					t.Fatal("first click on the toolbar should only dismiss the drawer")
				}
				if err := tt.Click(a.text("hide")); err != nil {
					t.Fatal(err)
				}
				if !dismissed {
					t.Fatal("visible Hide action did not dismiss the panel")
				}
				refresh, ok := tt.AccessByRole(ui.RoleButton, a.text("refresh"))
				if !tt.HasText("kagikae") || !tt.HasText(a.text("managementDemo")) || !ok ||
					!strings.Contains(refresh.Description, a.text("demoCompact")) {
					t.Fatal(tt.Texts())
				}
				a.live = true
				tt.Frame()
				if _, ok := tt.AccessByRole(ui.RoleButton, a.text("refreshLive")); !ok {
					t.Fatal("live refresh lacks its CLI action name")
				}
				if _, ok := tt.AccessByRole(ui.RoleButton, a.text("refresh")); ok {
					t.Fatal("live refresh is announced as demo work")
				}
				a.live = false
				a.loading = true
				tt.Frame()
				if !tt.HasText(a.text("loading")) {
					t.Fatal(tt.Texts())
				}
				a.loading = false
				a.failed = true
				tt.Frame()
				if !tt.HasText(a.text("failure")) {
					t.Fatal(tt.Texts())
				}
				a.Accounts = nil
				a.failed = false
				a.reconcile()
				tt.Frame()
				if !tt.HasText(a.text("empty")) {
					t.Fatal(tt.Texts())
				}
			}
		}
	}
}

func TestThemeRetainsAccessibility(t *testing.T) {
	base := ui.DarkTheme()
	base.FontSize = 23
	base.Spacing = 7
	high := nativeTheme(base, ui.Preferences{HighContrast: true})
	if *high != *base {
		t.Fatal("high contrast theme changed")
	}
	accent := ui.Hex("#0066cc")
	base.Accent = accent
	theme := nativeTheme(base, ui.Preferences{Accent: accent})
	if theme.Accent != accent || theme.FontSize != 23 || theme.Spacing != 7 {
		t.Fatal("platform theme preferences lost")
	}
}

func TestRefreshKeepsOldReadingsUntilCompletion(t *testing.T) {
	a := testApp()
	a.live = true
	a.cliIntent = true
	published := make(chan func(), 1)
	release := make(chan struct{})
	a.Publish = func(fn func()) { published <- fn }
	a.LiveSource = func(context.Context) ([]Account, error) { <-release; return nil, errRead }
	a.refresh(true)
	if !a.loading || len(a.Accounts) != 5 {
		t.Fatal("old readings lost while loading")
	}
	close(release)
	select {
	case fn := <-published:
		fn()
	case <-time.After(time.Second):
		t.Fatal("refresh did not finish")
	}
	if a.loading || !a.failed || len(a.Accounts) != 5 || !a.live {
		t.Fatal("failed refresh replaced old data")
	}
}

func TestAccountMetersKeepValuesAndSelectionDistinct(t *testing.T) {
	for _, test := range []struct {
		name                                string
		used                                float64
		old, loading, highContrast, missing bool
		color                               string
	}{
		{name: "known zero", used: 0},
		{name: "below warning", used: 79, color: "#217b5c"},
		{name: "warning", used: 80, color: "#8b6015"},
		{name: "at limit", used: 100, color: "#b43f4f"},
		{name: "stale warning retains usage color", used: 95, old: true, color: "#8b6015"},
		{name: "stale at limit retains usage color", used: 100, old: true, color: "#b43f4f"},
		{name: "refreshing", used: 95, loading: true, color: "#596172"},
		{name: "high contrast", used: 95, highContrast: true},
		{name: "missing", missing: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			a := testApp()
			row := a.Accounts[0]
			row.Usage.Windows = []Window{{ID: "window_360", Minutes: 360, Used: test.used}}
			if test.old {
				row.Usage.ObservedAt = testNow.Add(-11 * time.Minute)
				withCLIDeadlines(row.Usage, testNow)
			}
			if test.missing {
				row.Usage = nil
			}
			a.Accounts = []Account{row}
			a.selected = ""
			a.loading = test.loading
			prefs := ui.Preferences{HighContrast: test.highContrast, Accent: ui.Hex("#0066cc")}
			tt := ui.NewTesterWith(a.View, 450, 500, ui.TesterOptions{Preferences: prefs})
			if test.missing {
				if _, ok := tt.AccessByRole(ui.RoleProgress, ""); ok {
					t.Fatal("missing reading fabricated a numerical meter")
				}
				account := accountDisclosure(t, a.Japanese, tt, "claude / main")
				for _, period := range []string{"5h", "7d"} {
					if _, found := tt.Find(period); !found || !strings.Contains(account.Description, period+" Unknown usage") {
						t.Fatalf("missing %s reading lost its period or unknown status: %s", period, account.Description)
					}
				}
				if _, dash := tt.Find(a.missingValue()); !dash || tt.HasText("0%") {
					t.Fatalf("missing reading must show a dash without a value: %v", tt.Texts())
				}
				before := append([]byte(nil), tt.Image().Pix...)
				tt.Advance(100 * time.Millisecond)
				if !bytes.Equal(before, tt.Image().Pix) {
					t.Fatal("unknown placeholder animates")
				}
				return
			}
			label := fmt.Sprintf("claude/main 6h0m %.0f%% used", test.used)
			bounds, ok := tt.Find(label)
			if test.used >= 100 {
				if ok {
					t.Fatal("reached limit retained a progress bar")
				}
				value := fmt.Sprintf("%.0f%%", test.used)
				if test.old || test.loading {
					value = fmt.Sprintf(a.text("previousValue"), value)
				}
				bounds, ok = tt.Find(value)
			}
			account := accountDisclosure(t, a.Japanese, tt, "claude / main")
			if !ok || !strings.Contains(account.Name, fmt.Sprintf("6h0m %.0f%%", test.used)) {
				t.Fatal("account does not expose its meter value", account)
			}
			if (test.old || test.loading) && !strings.Contains(account.Name, "Stale reading") {
				t.Fatal("stale value lacks an explicit label")
			}
			if test.old || test.loading {
				stale, found := tt.Find(a.text("staleCompact"))
				if !found || stale.W <= 0 || stale.Y < account.Bounds.Y || stale.Y+stale.H > account.Bounds.Y+account.Bounds.H ||
					(test.used >= 100 && !tt.HasText(fmt.Sprintf(a.text("previousValue"), "100%"))) {
					t.Fatalf("stale reading lost its visible status within the account row: %v", stale)
				}
				observed := row.Usage.ObservedAt
				row.Usage.ObservedAt = testNow
				withCLIDeadlines(row.Usage, testNow)
				a.loading = false
				tt.Frame()
				fresh := accountDisclosure(t, a.Japanese, tt, "claude / main")
				if tt.HasText(a.text("staleCompact")) || strings.Contains(fresh.Name, a.text("stale")) || tt.HasText(fmt.Sprintf(a.text("previousValue"), "100%")) {
					t.Fatal("fresh reading retained stale status")
				}
				row.Usage.ObservedAt = observed
				withCLIDeadlines(row.Usage, testNow)
				a.loading = test.loading
				tt.Frame()
			}
			want := ui.Hex("#000000")
			if test.used == 0 && !tt.HasText("0%") {
				t.Fatal("measured zero lacks a visible percentage")
			}
			if test.highContrast {
				want = ui.LightTheme().WithPreferences(prefs).Text
			} else if test.color != "" {
				want = ui.Hex(test.color)
			}
			x, y := int(bounds.X+bounds.W*.1), int(bounds.Y+bounds.H/2)
			got := tt.Image().RGBAAt(x, y)
			if test.used >= 100 {
				matched := false
				for py := int(bounds.Y); py < int(bounds.Y+bounds.H); py++ {
					for px := int(bounds.X); px < int(bounds.X+bounds.W); px++ {
						color := tt.Image().RGBAAt(px, py)
						if math.Abs(float64(color.R)-float64(want.R)) <= 1 && math.Abs(float64(color.G)-float64(want.G)) <= 1 && math.Abs(float64(color.B)-float64(want.B)) <= 1 {
							matched = true
						}
					}
				}
				if !matched {
					t.Fatal("reached-limit value lost semantic/neutral text color")
				}
			} else if test.used > 0 && (math.Abs(float64(got.R)-float64(want.R)) > 1 || math.Abs(float64(got.G)-float64(want.G)) > 1 || math.Abs(float64(got.B)-float64(want.B)) > 1) {
				t.Fatalf("meter color=%v want=%v", got, want)
			}
			tt.ClickAt(float32(x), float32(y))
			if a.selected != "claude/main" || !a.detailOpen || !tt.Focused(drawerHeading(a)) {
				t.Fatal("meter click did not open focused account detail")
			}
			account = accountDisclosure(t, a.Japanese, tt, "claude / main")
			if !strings.Contains(account.Name, fmt.Sprintf("6h0m %.0f%%", test.used)) || !tt.HasText("Account details: claude/main") {
				t.Fatal("expanded account lost its numerical value or inspection context")
			}
			if _, ok := tt.AccessByRole(ui.RoleProgress, label); ok {
				t.Fatal("expansion repeated a large usage meter")
			}
		})
	}
}

func TestEveryAccountWindowHasItsOwnMeter(t *testing.T) {
	now := time.Date(2026, 11, 16, 18, 0, 0, 0, time.Local)
	shortReset, longReset := now.Add(2*time.Hour+12*time.Minute), now.Add(4*time.Hour)
	for _, japanese := range []bool{false, true} {
		for _, width := range []int{450, 360} {
			for _, test := range []struct {
				name                string
				short, long         float64
				third, unknown, old bool
				summary             string
				prominent           []string
				bars                []bool
			}{
				{"ordinary windows", 16, 95, false, false, false, "5h 16% · 7d 95%", nil, []bool{true, true}},
				{"independent third", 16, 95, true, false, false, "5h 16% · 7d 95% · 6h0m 45%", nil, []bool{true, true, true}},
				{"full5h", 100, 95, false, false, false, "5h 100% · 7d 95%", []string{"2h12m"}, []bool{false, true}},
				{"full7d", 16, 100, false, false, false, "5h 16% · 7d 100%", []string{"4h0m"}, []bool{true, false}},
				{"both full", 100, 100, false, false, false, "5h 100% · 7d 100%", []string{"2h12m", "4h0m"}, []bool{false, false}},
				{"unknown reset", 100, 95, false, true, false, "5h 100% · 7d 95%", nil, []bool{false, true}},
				{"stale full", 100, 100, false, false, true, "5h 100% · 7d 100%", nil, []bool{false, false}},
				{"stale below limit", 16, 95, false, false, true, "5h 16% · 7d 95%", nil, []bool{true, true}},
			} {
				t.Run(fmt.Sprintf("%s/%d/ja=%v", test.name, width, japanese), func(t *testing.T) {
					a := testApp()
					a.Japanese = japanese
					a.Now = func() time.Time { return now }
					a.Accounts = a.Accounts[:1]
					row := &a.Accounts[0]
					row.Usage.ObservedAt = now.Add(-time.Minute)
					if test.old {
						row.Usage.ObservedAt = now.Add(-quotaDisplayFreshness)
						row.QuotaState = "sampled"
					}
					withCLIDeadlines(row.Usage, now)
					row.Usage.Windows = []Window{{ID: "five_hour", Minutes: 300, Used: test.short, ResetsAt: shortReset}, {ID: "seven_day", Minutes: 10080, Used: test.long, ResetsAt: longReset}}
					if test.unknown {
						row.Usage.Windows[0].ResetsAt = time.Time{}
					}
					if test.third {
						row.Usage.Windows = append(row.Usage.Windows, Window{ID: "window_360", Minutes: 360, Used: 45})
					}
					labels := []string{fmt.Sprintf("claude/main 5h %.0f%% %s", test.short, a.text("used")), fmt.Sprintf("claude/main 7d %.0f%% %s", test.long, a.text("used"))}
					if test.third {
						labels = append(labels, fmt.Sprintf("claude/main 6h0m 45%% %s", a.text("used")))
					}
					tt := ui.NewTester(a.View, width, 500)
					account := accountDisclosure(t, a.Japanese, tt, "claude / main")
					var moments []string
					if test.name == "ordinary windows" || test.third {
						moments = []string{"Resets at 20:12 (Mon)", "Resets at 22:00 (Mon)"}
						if japanese {
							moments = []string{"リセット 20:12（月）", "リセット 22:00（月）"}
						}
						for _, moment := range moments {
							if tt.HasText(moment) {
								t.Fatalf("collapsed row displayed per-period reset detail: %q", moment)
							}
						}
						if !strings.Contains(account.Description, a.text("reset")+" 2h12m") {
							t.Fatal("account accessibility description lost its reset countdown")
						}
					}
					for i, label := range labels {
						bounds, ok := tt.Find(label)
						if ok != test.bars[i] {
							t.Fatalf("window bar presence=%v want=%v: %s", ok, test.bars[i], label)
						}
						if ok && (bounds.W <= 0 || bounds.X < account.Bounds.X || bounds.X+bounds.W > account.Bounds.X+account.Bounds.W ||
							bounds.Y < account.Bounds.Y || bounds.Y+bounds.H > account.Bounds.Y+account.Bounds.H) {
							t.Fatalf("meter overflowed its account: %s", label)
						}
					}
					if !strings.Contains(account.Name, strings.ReplaceAll(test.summary, " · ", testSeparator(a.Japanese))) {
						t.Fatal("account accessibility lost independent window values")
					}
					resetDates := map[string]string{"2h12m": "Reset Mon 20:12", "4h0m": "Reset Mon 22:00"}
					if japanese {
						resetDates = map[string]string{"2h12m": "リセット 月 20:12", "4h0m": "リセット 月 22:00"}
					}
					for _, relative := range test.prominent {
						period, right := "7d", account.Bounds.X+account.Bounds.W
						if relative == "2h12m" {
							period = "5h"
							weekly, _ := tt.Find("7d")
							right = weekly.X
						}
						heading, headingFound := tt.Find(period)
						moment, found := tt.Find(resetDates[relative])
						if !headingFound || !found || moment.W <= 0 || math.Abs(float64(moment.H-heading.H)) > 1 ||
							moment.X < heading.X || moment.X+moment.W > right ||
							moment.Y+moment.H > account.Bounds.Y+account.Bounds.H {
							t.Fatalf("collapsed local reset time %q left the %s cell: %+v", resetDates[relative], period, moment)
						}
						if !strings.Contains(account.Description, a.text("reset")+" "+relative) {
							t.Fatalf("collapsed row lost the accessible countdown %s", relative)
						}
					}
					if len(test.prominent) > 0 && !strings.Contains(account.Description, "2026-11-16 20:12") {
						t.Fatal("reset description lost full local datetime")
					}
					if len(test.prominent) > 0 && strings.Contains(account.Description, "UTC") {
						t.Fatal("reset description includes a timezone offset")
					}
					if test.unknown && (!tt.HasText(a.text("resetUnknown")) || tt.HasText("11/16 20:12") || tt.HasText("2h12m")) {
						t.Fatal("unknown reset fabricated countdown or datetime")
					}
					var recorded []string
					if test.old {
						label := "Previous 11/16 17:00"
						if japanese {
							label = "前回の記録 11/16 17:00"
						}
						if tt.HasText(label) || !strings.Contains(account.Description, "2026-11-16 17:00") {
							t.Fatalf("stale observation time belongs in the disclosure description: %q", account.Description)
						}
						count := 0
						for _, label := range tt.Texts() {
							if label == a.text("staleCompact") {
								count++
							}
						}
						if count != 1 {
							t.Fatalf("got %d visible stale labels for one account", count)
						}
						day := "Mon"
						if japanese {
							day = "月"
						}
						for _, clock := range []string{"20:12", "22:00"} {
							date := "11/16 " + day + " " + clock
							recorded = append(recorded, a.text("recordedReset")+" "+date)
							if tt.HasText(date) {
								t.Fatalf("collapsed stale row displayed a recorded reset footer: %q", date)
							}
						}
						if !strings.Contains(account.Name, a.text("stale")) ||
							!strings.Contains(account.Description, a.text("recordedReset")) ||
							!strings.Contains(account.Description, "2h12m") || !strings.Contains(account.Description, "4h0m") {
							t.Fatal("stale reset lost its recorded timestamp or countdown")
						}
						if test.short == 100 && !tt.HasText(fmt.Sprintf(a.text("previousValue"), "100%")) {
							t.Fatal("stale 100% was shown as a definite current limit")
						}
					}
					if err := tt.Click(accountDisclosure(t, a.Japanese, tt, "claude / main").Name); err != nil {
						t.Fatal(err)
					}
					for _, window := range row.Usage.Windows {
						capacity := usagePercent(window.Used)
						if test.old {
							capacity = fmt.Sprintf(a.text("previousValue"), capacity)
						} else if window.Used < 100 {
							capacity = fmt.Sprintf(a.text("quotaCapacity"), usagePercent(100-window.Used))
						}
						if _, ok := tt.AccessByRole(ui.RoleHeading, windowName(window)+testSeparator(a.Japanese)+capacity); !ok {
							t.Fatalf("detail lacks its %s capacity heading", windowName(window))
						}
						found := false
						for _, node := range tt.AccessAll() {
							if node.Description == a.resetDescription(window, now, test.old) {
								found = true
								break
							}
						}
						if !found {
							t.Fatalf("detail lacks exact %s reset", windowName(window))
						}
					}
					for i, label := range labels {
						if _, ok := tt.Find(label); ok != test.bars[i] {
							t.Fatalf("expanded evidence changed window bar presence: %s", label)
						}
					}
					if _, ok := tt.AccessByRole(ui.RoleProgress, ""); ok {
						t.Fatal("expanded evidence repeated list meters")
					}
					for _, label := range recorded {
						// The reset cell puts the label and the date on their own lines.
						if !tt.HasText(a.text("recordedReset")) || !tt.HasText(strings.TrimPrefix(label, a.text("recordedReset")+" ")) {
							t.Fatalf("expanded evidence lost the recorded reset: %q", label)
						}
					}
				})
			}
		}
	}
}

func TestCursorOverviewShowsExpiryOnlyForStaleSavedCredential(t *testing.T) {
	a := testApp()
	a.live = true
	a.Accounts = []Account{{Tool: "cursor", Name: "main", ReloginBy: testNow.Add(-time.Minute), ReloginWarningStore: reloginWarningSavedCredential}}
	for _, state := range []string{"stale", "expiring", "ok", ""} {
		a.Accounts[0].Credential = state
		tt := ui.NewTester(a.View, 450, 500)
		row := accountDisclosure(t, a.Japanese, tt, "cursor / main")
		const label = "Saved credentials expired"
		if tt.HasText(label) != (state == "stale") || strings.Contains(row.Description, label) != (state == "stale") {
			t.Fatalf("saved credential %q expiry evidence: %s, %v", state, row.Description, tt.Texts())
		}
	}
}

func TestRemainingAccountPeriodKeepsItsColumn(t *testing.T) {
	for _, width := range []int{360, 450, 520} {
		a := testApp()
		row := a.Accounts[0]
		pair := row.Usage.Windows
		view := ui.NewTester(func(c *ui.Context) { a.accountMeters(c, row, a.Now()) }, width, 150)
		for i, label := range []string{"5h", "7d"} {
			row.Usage.Windows = pair
			view.Frame()
			both, found := view.Find(label)
			row.Usage.Windows = pair[i : i+1]
			view.Frame()
			only, present := view.Find(label)
			if !found || !present || both.X != only.X || both.W != only.W ||
				(i == 1 && only.X < float32(width)/2) {
				t.Fatalf("%dpt %s changed columns: pair=%+v single=%+v", width, label, both, only)
			}
		}
	}
}

func TestReachedWindowResetFitsBesideAccountSwitch(t *testing.T) {
	now := time.Date(2026, 11, 16, 18, 0, 0, 0, time.Local)
	a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Error("rendering a switchable row must not request a switch")
		return runner.ReadResult{}, errRead
	})
	a.Japanese = true
	a.Now = func() time.Time { return now }
	a.Accounts = a.Accounts[:1]
	row := &a.Accounts[0]
	row.Usage.ObservedAt = now.Add(-time.Minute)
	withCLIDeadlines(row.Usage, now)
	row.Usage.Windows = []Window{
		{ID: "five_hour", Minutes: 300, Used: 100, ResetsAt: now.Add(2*time.Hour + 12*time.Minute)},
		{ID: "seven_day", Minutes: 10080, Used: 100, ResetsAt: now.AddDate(0, 0, 3).Add(4 * time.Hour)},
	}
	target, eligible := a.switchTargetForAccount(*row, false)
	if !eligible {
		t.Fatal("test account cannot use quick switch")
	}
	for _, layout := range []struct {
		width int
		scale float32
	}{{360, 1}, {450, 1}, {360, 1.5}} {
		width := layout.width
		ordinary := slices.Clone(row.Usage.Windows)
		for i := range ordinary {
			ordinary[i].Used = 63
		}
		tt := ui.NewTesterWith(a.View, width, 520, ui.TesterOptions{Preferences: ui.Preferences{TextScale: layout.scale}})
		account := accountDisclosure(t, a.Japanese, tt, "claude / main")
		action, actionFound := tt.AccessByRole(ui.RoleButton, a.quickSwitchLabel(target))
		weekly, weeklyFound := tt.Find("7d")
		if !actionFound || !weeklyFound || action.Offscreen || action.Bounds.X+action.Bounds.W > account.Bounds.X+1 {
			t.Fatalf("%d DIP collapsed row lost the switch action or weekly cell: action=%t weekly=%t", width, actionFound, weeklyFound)
		}
		short, _ := tt.Find("5h")
		used, _ := tt.Find("100%")
		right := account.Bounds.X + account.Bounds.W
		shortRight := right
		if layout.scale == 1 {
			shortRight = weekly.X
		}
		for _, reset := range []struct {
			label, countdown, exactDate string
			period                      ui.Rect
			right                       float32
		}{
			{"リセット 月 20:12", "2h12m", "2026-11-16 20:12", short, shortRight},
			{"リセット 木 22:00", "3d4h", "2026-11-19 22:00", weekly, right},
		} {
			box, found := tt.Find(reset.label)
			if !found || box.W <= 0 || box.X < reset.period.X || box.X+box.W > reset.right ||
				box.Y < reset.period.Y-1 || box.Y+box.H > account.Bounds.Y+account.Bounds.H {
				t.Fatalf("%d DIP scale %.1f reset %q exceeds its period: text %v, period %v", width, layout.scale, reset.label, box, reset.period)
			}
			if width == 450 && (math.Abs(float64(box.Y-reset.period.Y)) > 1 || math.Abs(float64(used.Y-short.Y)) > 1) {
				t.Fatalf("%q, percentage and period should share one line: reset=%v, value=%v, period=%v", reset.label, box, used, reset.period)
			}
			if !strings.Contains(account.Description, reset.countdown+testSeparator(a.Japanese)) || !strings.Contains(account.Description, reset.exactDate) {
				t.Fatalf("collapsed account lost the countdown or full reset date: %s", account.Description)
			}
		}
		if width == 450 {
			reached := row.Usage.Windows
			row.Usage.Windows = ordinary
			tt.Frame()
			other := accountDisclosure(t, a.Japanese, tt, "claude / main")
			row.Usage.Windows = reached
			tt.Frame()
			if account.Bounds.H != other.Bounds.H {
				t.Fatalf("reached row height %v differs from ordinary row height %v", account.Bounds.H, other.Bounds.H)
			}
		}
		if err := tt.Click(account.Name); err != nil {
			t.Fatal(err)
		}
		for _, w := range row.Usage.Windows {
			// The reset's short form is one text: the countdown, then the date.
			for _, reset := range []string{fmt.Sprintf(a.text("usageResetIn"), duration(w.ResetsAt.Sub(now))) + map[bool]string{false: " · ", true: "・"}[a.Japanese] + a.localResetTime(w.ResetsAt, true)} {
				scrollToDetailItem(t, a, tt, reset)
				bounds, found := tt.Find(reset)
				if !found || bounds.X < 0 || bounds.X+bounds.W > float32(width) || bounds.H <= 0 {
					t.Fatalf("%d DIP detail lost the reset for %s: %v", width, windowName(w), bounds)
				}
			}
		}
		tt.Key(0, ui.KeyEscape)
		if a.detailOpen {
			t.Fatal("Escape did not restore the collapsed row")
		}
	}
}

func TestManagementFixtureAndLiveAttribution(t *testing.T) {
	for _, japanese := range []bool{false, true} {
		t.Run(fmt.Sprint(japanese), func(t *testing.T) {
			a := testApp()
			a.Japanese = japanese
			managed := ""
			a.Manage = func() { managed = a.ManagementAccount }
			tt := ui.NewTester(a.View, 450, 500)
			if err := tt.Click(accountDisclosure(t, a.Japanese, tt, "claude / side").Name); err != nil {
				t.Fatal(err)
			}
			if _, ok := tt.AccessByRole(ui.RoleButton, a.text("manageAccountAction")); ok {
				t.Fatal("drawer still shows Manage account beside the switch option")
			}
			tt.Key(ui.Cmd, ui.KeyK)
			tt.Type(a.text("accounts"))
			tt.Key(0, ui.KeyEnter)
			if managed != "claude/side" || a.ManagementAccount != "claude/side" {
				t.Fatal("management did not receive the inspected account", managed)
			}
			mt := ui.NewTester(a.ManagementView, 820, 650)
			for _, section := range []struct {
				label   string
				details string
				texts   []string
			}{
				{"managementAccount", "", []string{a.text("managementDemo"), a.authBadge(a.Accounts[1])}},
				{"managementTool", "directories", []string{a.text("globalRecorded") + ": main", a.text("definitionUnconnected")}},
				{"managementProject", "", []string{
					"~/code/side-project", "claude / side", "shared", "isolated",
					map[bool]string{false: "No store", true: "保存先なし"}[japanese],
					map[bool]string{false: "Store", true: "保存先"}[japanese],
					"~/.local/share/kagikae/isolation/demo-side/claude/shared",
					"~/.local/share/kagikae/isolation/demo-main/claude/isolated/main/config",
				}},
				{"managementApp", "settingsLocation", []string{"~/.config/kagikae/config.toml"}},
			} {
				openManagementTab(t, mt, a, section.label)
				if section.details != "" {
					if err := mt.Click(a.text(section.details)); err != nil {
						t.Fatal(err)
					}
				}
				for _, text := range section.texts {
					if !mt.HasText(text) {
						t.Fatalf("management fixture omitted %q from %s", text, section.label)
					}
				}
			}
			// The retained data owns its attribution during a source transition.
			for _, state := range []struct {
				live, loading, failed bool
			}{{false, true, false}, {false, false, true}, {true, false, false}, {true, true, false}, {true, false, true}} {
				a.live, a.loading, a.failed = state.live, state.loading, state.failed
				tt.Frame()
				openManagementTab(t, mt, a, "managementProject")
				managed = ""
				a.requestManagement(managementProject)
				tt.Key(ui.Cmd, ui.KeyK)
				tt.Type(a.text("managementProject"))
				control, ok := tt.AccessByRole(ui.RoleOption, a.text("managementProject"))
				tt.Key(0, ui.KeyEscape)
				if !ok || control.Disabled != state.live {
					t.Fatal("management availability does not match retained source", state, control)
				}
				if state.live {
					if managed != "" || !mt.HasText(a.text("managementUnconnected")) || mt.HasText("~/code/side-project") || mt.HasText("~/.config/kagikae/config.toml") || tt.HasText(a.text("authStale")) {
						t.Fatal("live source exposed synthetic management or authentication", state)
					}
				} else if refresh, ok := tt.AccessByRole(ui.RoleButton, a.text("refresh")); managed != "claude/side" ||
					!ok || !strings.Contains(refresh.Description, a.text("demoCompact")) || !mt.HasText("~/code/side-project") {
					t.Fatal("retained synthetic readings lost their attribution", state)
				}
			}
		})
	}
}

func TestInlineAppearanceAndCompactAccountVisibility(t *testing.T) {
	a := testApp()
	selectedTheme := -1
	settingsOpened := false
	a.Manage = func() { settingsOpened = true }
	a.ThemeChanged = func(index int) { selectedTheme = index }
	tt := ui.NewTester(a.View, 450, 500)
	for _, name := range []string{"claude / main", "claude / side", "codex / main", "codex / side", "cursor / main"} {
		control := accountDisclosure(t, a.Japanese, tt, name)
		if control.Offscreen || control.Bounds.Y+control.Bounds.H > 500 {
			t.Fatalf("compact list omitted a fixture account: %s %+v", name, control.Bounds)
		}
	}
	if err := tt.Click("Settings"); err != nil {
		t.Fatal(err)
	}
	if !settingsOpened || a.managementSection != managementApp {
		t.Fatal("overview settings did not open app management")
	}
	mt := ui.NewTester(a.ManagementView, 450, 500)
	if err := mt.Click("Dark"); err != nil {
		t.Fatal(err)
	}
	if selectedTheme != 2 || a.ThemeIndex != 2 {
		t.Fatal("inline appearance control did not apply native theme selection")
	}
	mt.Key(0, ui.KeyLeft)
	if selectedTheme != 1 || a.ThemeIndex != 1 || !mt.Focused("Light") {
		t.Fatal("keyboard appearance selection did not update the theme and focus")
	}
}

func manyAccountRows() []Account {
	var rows []Account
	for _, tool := range []string{"claude", "codex"} {
		for i := range 50 {
			name := fmt.Sprintf("alt%02d", i-2)
			if i == 0 {
				name = "main"
			} else if i == 1 {
				name = "side"
			}
			row := demo(testNow)[0]
			row.Tool, row.Name, row.Active = tool, name, i == 0
			row.cliSelection = nil
			row.Usage = cloneReading(row.Usage)
			rows = append(rows, row)
		}
	}
	return rows
}

func accountDisclosure(t *testing.T, japanese bool, tt *ui.Tester, identity string) ui.AccessInfo {
	t.Helper()
	var match ui.AccessInfo
	for _, node := range tt.AccessAll() {
		if node.Role != ui.RoleDisclosure || !strings.HasPrefix(node.Name, identity+testSeparator(japanese)) {
			continue
		}
		if match.Name != "" {
			t.Fatalf("multiple account disclosures for %q: %q, %q", identity, match.Name, node.Name)
		}
		match = node
	}
	if match.Name == "" {
		t.Fatalf("account disclosure %q is missing", identity)
	}
	return match
}

func accountViewportTop(t *testing.T, a *App, tt *ui.Tester, key string) float32 {
	t.Helper()
	list, ok := tt.AccessByRole(ui.RoleList, a.text("accounts"))
	viewport := list.Bounds
	if !ok || viewport.H <= 0 {
		t.Fatal("account viewport is unavailable")
	}
	row := accountDisclosure(t, a.Japanese, tt, strings.Replace(key, "/", " / ", 1)).Bounds
	if row.H <= 0 {
		t.Fatalf("account %s is not visible", key)
	}
	return row.Y - viewport.Y
}

func firstWholeAccountInViewport(t *testing.T, a *App, tt *ui.Tester) string {
	t.Helper()
	list, ok := tt.AccessByRole(ui.RoleList, a.text("accounts"))
	viewport := list.Bounds
	if !ok || viewport.H <= 0 {
		t.Fatal("account viewport is unavailable")
	}
	key := ""
	top := viewport.Y + viewport.H
	for _, row := range tt.AccessAll() {
		if row.Role != ui.RoleDisclosure {
			continue
		}
		identity, _, _ := strings.Cut(row.Name, testSeparator(a.Japanese))
		tool, account, ok := strings.Cut(identity, " / ")
		bounds := row.Bounds
		if ok && bounds.H > 0 && bounds.Y > viewport.Y+1 && bounds.Y+bounds.H < viewport.Y+viewport.H && bounds.Y < top {
			key, top = tool+"/"+account, bounds.Y
		}
	}
	if key == "" {
		t.Fatal("no whole account is visible")
	}
	return key
}

func TestAccountViewportSurvivesRefresh(t *testing.T) {
	for _, width := range []int{450, 360} {
		for _, japanese := range []bool{false, true} {
			for _, scale := range []float32{1, 1.5} {
				t.Run(fmt.Sprintf("w%d-ja%t-scale%.1f", width, japanese, scale), func(t *testing.T) {
					a := testApp()
					a.Accounts = manyAccountRows()
					a.Japanese = japanese
					a.reconcile()
					options := ui.TesterOptions{Preferences: ui.Preferences{TextScale: scale, ReduceMotion: true}}
					tt := ui.NewTesterWith(a.View, width, 500, options)
					list, _ := tt.AccessByRole(ui.RoleList, a.text("accounts"))
					tt.Scroll(float32(width)/2, list.Bounds.Y+30, 0, 500.375)
					key := firstWholeAccountInViewport(t, a, tt)
					top := accountViewportTop(t, a, tt, key)
					selected := a.selected
					if a.listScroll.Y <= 0 {
						t.Fatal("fixture did not scroll")
					}
					check := func(change string) {
						t.Helper()
						tt.Frame()
						if got := accountViewportTop(t, a, tt, key); math.Abs(float64(got-top)) > 1 {
							t.Fatalf("%s moved %s from %.3f to %.3f viewport DIPs", change, key, top, got)
						}
						if a.selected != selected {
							t.Fatalf("%s changed inspection selection", change)
						}
					}
					inserted := a.Accounts[0]
					inserted.Name = "a0"
					a.replaceOverview(append(a.Accounts, inserted))
					a.reconcile()
					check("prefix insertion")
					a.replaceOverview(a.Accounts[:len(a.Accounts)-1])
					a.reconcile()
					check("prefix removal")
					for i, row := range a.Accounts {
						if row.key() == "claude/alt00" {
							a.Accounts[i].Usage = cloneReading(row.Usage)
							extra := row.Usage.Windows[0]
							extra.ID, extra.Minutes = "extra", 60
							a.Accounts[i].Usage.Windows = append(a.Accounts[i].Usage.Windows, extra)
						}
					}
					check("earlier row height change")
					if err := tt.Click("codex"); err != nil {
						t.Fatal(err)
					}
					if a.filter != "codex" || a.selected != "codex/alt00" {
						t.Fatal("filter did not reconcile its inspection selection")
					}
					for _, node := range tt.AccessAll() {
						if node.Role == ui.RoleDisclosure && strings.HasPrefix(node.Name, "claude / ") && node.Bounds.H > 0 {
							t.Fatal("filter retained an account from another tool")
						}
					}
					filteredKey := firstWholeAccountInViewport(t, a, tt)
					filteredTop := accountViewportTop(t, a, tt, filteredKey)
					if err := tt.Click("codex"); err != nil {
						t.Fatal(err)
					}
					if got := accountViewportTop(t, a, tt, filteredKey); a.selected != "codex/alt00" || math.Abs(float64(got-filteredTop)) > 1 {
						t.Fatal("reselecting the same filter moved the account or selection")
					}
				})
			}
		}
	}
}

func TestAccountKeyboardReachesRowsBeyondViewport(t *testing.T) {
	a := testApp()
	a.Accounts = manyAccountRows()
	a.reconcile()
	tt := ui.NewTester(a.View, 450, 500)
	if err := tt.Click(accountDisclosure(t, a.Japanese, tt, "claude / alt00").Name); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyEscape)
	for i := 1; i <= 15; i++ {
		tt.Key(0, ui.KeyTab)
		name := fmt.Sprintf("claude / alt%02d", i)
		if !tt.Focused(accountDisclosure(t, a.Japanese, tt, name).Name) || a.selected != "claude/alt00" || a.detailOpen {
			t.Fatalf("Tab to %s lost focus or changed inspection", name)
		}
	}
}

func TestQuickSwitchBackPreservesAccountViewport(t *testing.T) {
	updates := make(chan func(), 2)
	var calls atomic.Int32
	sourceAccount := ""
	a := switchApp(t, func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
		calls.Add(1)
		if want := []string{"use", "-s", "--json", "--dry-run", "--no-restart", "codex", sourceAccount}; !slices.Equal(request.Args, want) {
			t.Errorf("unexpected operation argv %q", request.Args)
		}
		raw := strings.ReplaceAll(switchReportJSON, `"account":"side"`, `"account":"`+sourceAccount+`"`)
		return runner.ReadResult{Stdout: []byte(raw)}, nil
	})
	a.Accounts = manyAccountRows()
	a.Japanese = true
	a.chooseFilter("codex")
	a.Publish = func(fn func()) { updates <- fn }
	tt := ui.NewTesterWith(a.View, 360, 500, ui.TesterOptions{Preferences: ui.Preferences{TextScale: 1.5, ReduceMotion: true}})
	label := accountDisclosure(t, a.Japanese, tt, "codex / alt00").Name
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	clickBehindDrawer(t, tt, label)
	if calls.Load() != 0 || a.detailOpen || a.selected != "codex/alt00" {
		t.Fatal("inspection initiated an operation or failed to collapse")
	}
	list, _ := tt.AccessByRole(ui.RoleList, a.text("accounts"))
	tt.Scroll(180, list.Bounds.Y+30, 0, 500.375)
	key := firstWholeAccountInViewport(t, a, tt)
	top := accountViewportTop(t, a, tt, key)
	selected := a.selected
	sourceAccount = strings.TrimPrefix(key, "codex/")
	target, ok := a.switchAccountTarget(key, false)
	if !ok {
		t.Fatal("source action is ineligible")
	}
	action := a.quickSwitchLabel(target)
	if err := tt.Click(action); err != nil {
		t.Fatal(err)
	}
	if !a.quickSwitchOpen || a.selected != selected {
		t.Fatal("switch action changed inspection")
	}
	late := receiveUpdate(t, updates)
	tt.Key(0, ui.KeyEscape)
	late()
	tt.Frame()
	got := accountViewportTop(t, a, tt, key)
	if calls.Load() != 1 || a.quickSwitchOpen || a.switchPlan != nil || a.filter != "codex" || a.selected != selected || !tt.Focused(action) || math.Abs(float64(got-top)) > 1 {
		t.Fatalf("Back lost source state: calls=%d source=%s before=%.3f after=%.3f focus=%t", calls.Load(), key, top, got, tt.Focused(action))
	}
}

func TestAccountBackRestoresOffscreenSelection(t *testing.T) {
	for _, mode := range []string{"Escape", "Outside"} {
		t.Run(mode, func(t *testing.T) {
			a := testApp()
			a.Accounts = manyAccountRows()
			a.reconcile()
			tt := ui.NewTester(a.View, 450, 500)
			label := accountDisclosure(t, a.Japanese, tt, "claude / alt00").Name
			if err := tt.Click(label); err != nil {
				t.Fatal(err)
			}
			if !a.detailOpen || !tt.Focused(drawerHeading(a)) {
				t.Fatal("detail did not open with heading focus")
			}
			viewport, ok := tt.AccessByRole(ui.RoleList, a.text("accounts"))
			if !ok {
				t.Fatal("account viewport is unavailable")
			}
			a.accountList.ScrollToEnd()
			tt.Frame()
			if bounds, built := tt.Find(label); built && bounds.H > 0 {
				t.Fatal("fixture did not scroll the selected account out of view")
			}
			if mode == "Escape" {
				tt.Key(0, ui.KeyEscape)
			} else {
				tt.ClickAt(5, 5)
			}
			tt.Frame()
			bounds, built := tt.Find(label)
			if a.detailOpen || a.selected != "claude/alt00" || !tt.Focused(label) || !built || bounds.H <= 0 {
				t.Fatal("Back did not reveal and focus the offscreen selected account")
			}
			restored := a.listScroll.Y
			viewport, _ = tt.AccessByRole(ui.RoleList, a.text("accounts"))
			tt.Scroll(220, viewport.Bounds.Y+30, 0, 700.375)
			tt.Frame()
			tt.Frame()
			if a.listScroll.Y < restored+500 {
				t.Fatalf("Back kept forcing the selected row into view: scroll %.3f after %.3f", a.listScroll.Y, restored)
			}
			if a.selected != "claude/alt00" || a.detailOpen {
				t.Fatal("scrolling changed inspection")
			}
		})
	}
}

func TestOverviewAccountSearch(t *testing.T) {
	a := testApp()
	a.Japanese = true
	a.Accounts = manyAccountRows()
	a.ManagementAccount, a.ManagementTool = "claude/main", "claude"
	var calls atomic.Int32
	a.LiveSource = func(context.Context) ([]Account, error) { calls.Add(1); return nil, errRead }
	a.Publish = func(f func()) { f() }
	a.chooseFilter("codex")
	a.selected = "codex/side"
	before := manyAccountRows()
	tt := ui.NewTesterWith(a.View, 360, 500, ui.TesterOptions{Preferences: ui.Preferences{TextScale: 1.5, HighContrast: true}})
	dir := os.Getenv("KAE_ACCOUNT_SEARCH_RENDER_DIR")
	writeTestPNG(t, dir, "collapsed", tt.Image())
	if opener, ok := tt.AccessByRole(ui.RoleButton, a.text("accountSearch")); !ok || opener.KeyShortcuts == "" {
		t.Fatal("account search shortcut is missing from the accessibility tree", opener)
	}
	if err := tt.Click(a.text("accountSearch")); err != nil {
		t.Fatal(err)
	}
	tt.Type("ID")
	if a.accountQuery != "ID" || a.selected != "codex/side" || len(a.visibleAccounts()) != 1 || !tt.HasText("side") || tt.HasText("main") {
		t.Fatalf("query=%q selected=%s rows=%v", a.accountQuery, a.selected, a.visibleAccounts())
	}
	writeTestPNG(t, dir, "filtered", tt.Image())
	newAccount := Account{Tool: "codex", Name: "alt-side"}
	a.Accounts = append(a.Accounts, newAccount)
	before = append(before, newAccount)
	a.reconcile()
	tt.Frame()
	if a.accountQuery != "ID" || a.selected != "codex/side" || !tt.HasText("alt-side") {
		t.Fatal("refreshed inventory lost the matching account or query")
	}
	tt.Type("x")
	if !tt.HasText(a.text("accountSearchEmpty")) || a.selected != "" {
		t.Fatal("missing search empty state", a.accountQuery, a.selected)
	}
	writeTestPNG(t, dir, "empty", tt.Image())
	tt.Key(0, ui.KeyEscape)
	if a.accountQuery != "" || !a.accountSearchOpen || len(a.visibleAccounts()) != 51 {
		t.Fatal("Escape did not clear the search", a.accountSearchOpen, a.accountQuery)
	}
	tt.Key(0, ui.KeyEscape)
	if a.accountSearchOpen || !tt.Focused(a.text("accountSearch")) {
		t.Fatal("closing search did not restore trigger focus", a.focusTarget)
	}
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Type("SIDE")
	if a.accountQuery != "SIDE" || a.selected != "codex/alt-side" {
		t.Fatal("keyboard search did not focus the input")
	}
	if err := tt.Click("Clear"); err != nil {
		t.Fatal(err)
	}
	if a.accountQuery != "" || a.selected != "codex/alt-side" || !a.accountSearchOpen {
		t.Fatal("clear displaced matching selection", a.selected)
	}
	if calls.Load() != 0 || a.filter != "codex" || a.ManagementAccount != "claude/main" || a.ManagementTool != "claude" || !reflect.DeepEqual(a.Accounts, before) {
		t.Fatal("search changed source or management state")
	}
}

func TestOverviewComparesWindowsAcrossAccountActions(t *testing.T) {
	a := switchApp(t, func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Fatal("comparison invoked the switch runner")
		return runner.ReadResult{}, errRead
	})
	a.Japanese = true
	a.Manage = func() {}
	snapshot, err := decodeQuota(quotaFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	snapshot.Accounts[0].Usage.Windows = append(snapshot.Accounts[0].Usage.Windows,
		Window{ID: "seven_day", Minutes: 10080, Used: 63, ResetsAt: snapshot.ObservedAt.Add(24 * time.Hour)})
	other := snapshot.Accounts[0]
	other.Tool, other.Forecasts = "codex", nil
	snapshot.Accounts = append(snapshot.Accounts, other)
	a.applyQuota(snapshot)
	a.Now = func() time.Time { return snapshot.ObservedAt }
	a.collectionState = "collecting"
	for _, width := range []int{360, 450} {
		view := ui.NewTester(a.View, width, 550)
		// A forecast adds a heading; the Codex re-login action adds a button.
		// Neither should change the scale of the 5h meter.
		first, ok := view.Find("claude/main 5h 30% " + a.text("used"))
		second, found := view.Find("codex/main 5h 30% " + a.text("used"))
		if !ok || !found || first.W <= 0 || math.Abs(float64(first.X-second.X)) > 1 || math.Abs(float64(first.W-second.W)) > 1 {
			t.Fatalf("width %d has inconsistent meter bounds: Claude %v, Codex %v", width, first, second)
		}
	}
}

func TestAccountScrollWithPendingRenewalAtLargeType(t *testing.T) {
	rejectIO := func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
		t.Fatal("scrolling the inventory started an operation")
		return runner.ReadResult{}, errRead
	}
	a := switchApp(t, rejectIO)
	a.cliIntent, a.Japanese = true, true
	a.ConfigureAutomaticRenewal(rejectIO)
	a.automaticRenewal.report.status, a.claudeRenewal.report.status = "pending", "pending"
	for _, tool := range []string{"agy", "copilot", "opencode"} {
		a.Accounts = append(a.Accounts, Account{Tool: tool, Name: "side"})
	}
	view := ui.NewTesterWith(a.View, 360, 420, ui.TesterOptions{Preferences: ui.Preferences{TextScale: 1.5}})
	if _, ok := view.AccessByRole(ui.RoleButton, "copilot"); !ok {
		t.Fatal("Copilot icon filter lost its accessible name")
	}
	list, ok := view.AccessByRole(ui.RoleList, a.text("accounts"))
	viewport := list.Bounds
	if !ok || viewport.H <= 0 {
		t.Fatal("first-use controls displaced the account list", viewport)
	}
	view.Scroll(viewport.X+viewport.W/2, viewport.Y+viewport.H/2, 0, 10000)
	view.Frame()
	row := accountDisclosure(t, a.Japanese, view, "opencode / side")
	if row.Offscreen || row.Bounds.H == 0 {
		t.Fatal("last registered account is unreachable with renewal choices pending", row)
	}
}

func TestStackedAccountsShowProviderAfterScrolling(t *testing.T) {
	a := testApp()
	a.Accounts = nil
	for _, tool := range []string{"claude", "codex", "cursor"} {
		for _, name := range []string{"alt", "beta", "main", "side"} {
			a.Accounts = append(a.Accounts, Account{Tool: tool, Name: name})
		}
	}
	a.reconcile()
	view := ui.NewTesterWith(a.View, 360, 550, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{TextScale: 1.5}})
	list, _ := view.AccessByRole(ui.RoleList, a.text("accounts"))
	view.Scroll(180, list.Bounds.Y+list.Bounds.H/2, 0, 10000)
	view.Frame()
	for _, identity := range []string{"cursor / main", "cursor / side"} {
		row := accountDisclosure(t, a.Japanese, view, identity)
		heading, ok := view.Find(identity)
		if !ok || heading.W <= 0 || heading.H <= 0 || heading.Y < max(row.Bounds.Y, list.Bounds.Y) ||
			heading.Y+heading.H > min(row.Bounds.Y+row.Bounds.H, list.Bounds.Y+list.Bounds.H) {
			t.Errorf("%q heading %v missing from visible row %v", identity, heading, row.Bounds)
		}
	}
}

func TestAccountDisclosureKeepsComparisonGeometry(t *testing.T) {
	for _, tc := range []struct {
		width int
		scale float32
	}{{450, 1}, {360, 1.5}} {
		t.Run(fmt.Sprintf("ja-%d-scale%.1f", tc.width, tc.scale), func(t *testing.T) {
			rejectIO := func(context.Context, runner.ReadRequest) (runner.ReadResult, error) {
				t.Fatal("account disclosure invoked a CLI operation")
				return runner.ReadResult{}, errRead
			}
			a := switchApp(t, rejectIO)
			a.Japanese, a.cliIntent, a.Manage = true, true, func() {}
			a.Dismiss = func() {}
			a.ConfigureAutomaticRenewal(rejectIO)
			a.automaticRenewal.report.status, a.claudeRenewal.report.status = "pending", "pending"
			deadline := time.Date(2026, 12, 6, 17, 42, 13, 0, time.Local)
			a.accountObservedAt = testNow
			const longName = "side-project-archive-secondary"
			neighbors := []string{"beta", "main2", longName}
			filler := manyAccountRows()[50:]
			usage := a.Accounts[0].Usage
			a.Accounts = nil
			for _, name := range neighbors {
				row := Account{Tool: "claude", Name: name, Usage: usage, Credential: "ok", GlobalMode: "shared", ReloginWarningStore: reloginWarningSavedCredential}
				if name == "main2" {
					row.Credential, row.ReloginBy = "expiring", deadline
					row.Active, row.GlobalMode = true, "shared"
				}
				a.Accounts = append(a.Accounts, row)
			}
			a.Accounts = append(a.Accounts, filler...)
			setFixtureSwitchSelection(a.Accounts, "claude", "main2", switchShared)
			a.reconcile()
			badge := a.text("savedAuthCompactExpiring") + " 12/06"
			const name = "main2"
			var textW, lineH, nameW, prefixW float32
			view := ui.NewTesterWith(func(c *ui.Context) {
				a.View(c)
				span := ui.Span{
					Text: name, Size: c.Theme().Rem(.9), Weight: 700,
					Font: "Hiragino Sans, Yu Gothic UI, Meiryo, Noto Sans CJK JP, Noto Sans JP",
				}
				nameW, _ = c.MeasureText(0, span)
				span.Text = "side-project-…"
				prefixW, _ = c.MeasureText(0, span)
				textW, lineH = c.MeasureText(0, ui.Span{
					Text: badge, Size: c.Theme().Rem(.75),
					Font: "Hiragino Sans, Yu Gothic UI, Meiryo, Noto Sans CJK JP, Noto Sans JP",
				})
			}, tc.width, 740, ui.TesterOptions{Preferences: ui.Preferences{TextScale: tc.scale, ReduceMotion: true}})
			if !view.HasText(a.text("automaticRenewalBackground")) {
				t.Fatal("missing pending renewal above the comparison rows")
			}
			// Place the first Claude account at the top, below the renewal and provider rows.
			a.accountList.ScrollTo(2, ui.Start)
			view.Frame()
			scroll := a.listScroll.Y
			if scroll <= 0 {
				t.Fatal("fixture did not scroll")
			}
			bounds := func(label string) ui.Rect {
				t.Helper()
				r, ok := view.Find(label)
				if !ok || r.W <= 0 || r.H <= 0 {
					t.Fatalf("%q has no geometry: %v", label, r)
				}
				return r
			}
			badgeBox := bounds(badge)
			if badgeBox.W+1 < textW || badgeBox.H > lineH+1 {
				t.Fatalf("expiry badge %q uses %v for a %.1f by %.1f line", badge, badgeBox, textW, lineH)
			}
			longBox := bounds(longName)
			if longBox.W < prefixW {
				t.Fatalf("long account name has only %.1f DIP at scale %.1f", longBox.W, tc.scale)
			}
			view.Move(longBox.X+longBox.W/2, longBox.Y+longBox.H/2)
			view.Advance(time.Second)
			if _, ok := view.AccessByRole(ui.RoleTooltip, longName); !ok {
				t.Fatal("hover did not disclose the exact account name")
			}
			nameBox := bounds(name)
			if nameBox.W+1 < nameW {
				t.Fatalf("account name %q requires %.1f DIP, got %v", name, nameW, nameBox)
			}
			if badgeBox.Y >= nameBox.Y+nameBox.H || nameBox.Y >= badgeBox.Y+badgeBox.H {
				t.Fatalf("expiry and name occupy different lines: %v, %v", badgeBox, nameBox)
			}
			row := accountDisclosure(t, a.Japanese, view, "claude / main2")
			full := strings.Join([]string{
				a.text("savedAuthExpiring"), a.text("savedAuthDeadline") + ": " + deadline.Format("2006-01-02 15:04:05"),
				a.text("authCheckedAt") + ": " + testNow.Local().Format("2006-01-02 15:04:05"), a.text("authSessionState"),
			}, testSeparator(a.Japanese))
			view.Move(badgeBox.X+badgeBox.W/2, badgeBox.Y+badgeBox.H/2)
			view.Advance(time.Second)
			exactParts := strings.Join([]string{
				a.text("savedAuthDeadline") + ": " + deadline.Format("2006-01-02 15:04:05"),
				a.text("authCheckedAt") + ": " + testNow.Local().Format("2006-01-02 15:04:05"),
			}, testSeparator(a.Japanese))
			if !view.HasText(full) || !strings.Contains(row.Description, exactParts) {
				t.Fatalf("missing exact deadline evidence: tooltip %t, row help %q", view.HasText(full), row.Description)
			}
			view.Move(0, 0)
			geometry := map[string]ui.Rect{badge: badgeBox}
			toolbar := map[string]ui.Rect{}
			for _, key := range []string{"sessionsAction", "commandPalette", "settingsAction", "hide"} {
				label := a.text(key)
				button, ok := view.AccessByRole(ui.RoleButton, label)
				if !ok || button.Bounds.W == 0 {
					t.Fatalf("missing overview toolbar button %q", label)
				}
				toolbar[label] = button.Bounds
			}
			for _, name := range neighbors {
				r := accountDisclosure(t, a.Japanese, view, "claude / "+name)
				if math.Abs(float64(row.Bounds.H-r.Bounds.H)) > 1 {
					t.Fatalf("equivalent rows differ in height: main %v, %s %v", row.Bounds, name, r.Bounds)
				}
				labels := []string{r.Name, "claude/" + name + " 5h 16% " + a.text("used"), "claude/" + name + " 7d 95% " + a.text("used")}
				if name != "main2" {
					labels = append(labels, "全体で有効にする、claude / "+name)
				}
				for _, label := range labels {
					geometry[label] = bounds(label)
				}
			}
			artifact := fmt.Sprintf("expiry-ja-%d-%.1fx", tc.width, tc.scale)
			writeTestPNG(t, os.Getenv("KAE_WINDOW_DETAIL_RENDERS"), artifact+"-closed", view.Image())
			t.Logf("account=%v expiry=%v scroll=%.2f", row.Bounds, badgeBox, scroll)
			for i, name := range []string{"main2", "beta", "beta", "beta"} {
				label := accountDisclosure(t, a.Japanese, view, "claude / "+name).Name
				if i%2 == 1 {
					clickBehindDrawer(t, view, label)
				} else if err := view.Click(label); err != nil {
					t.Fatal(err)
				}
				view.Frame()
				if i == 0 {
					writeTestPNG(t, os.Getenv("KAE_WINDOW_DETAIL_RENDERS"), artifact+"-open", view.Image())
				}
				open := i%2 == 0
				selected := name
				if i == 1 {
					selected = "main2"
				}
				row := accountDisclosure(t, a.Japanese, view, "claude / "+selected)
				focus := row.Name
				if open {
					focus = drawerHeading(a)
				}
				if a.selected != "claude/"+selected || row.Expanded != open || !view.Focused(focus) {
					t.Fatalf("step %d: selection %q, detail %t, focus %q", i, a.selected, a.detailOpen, a.focusTarget)
				}
				if a.listScroll.Y != scroll {
					t.Fatalf("step %d moved the list from %v to %v", i, scroll, a.listScroll.Y)
				}
				for label, before := range geometry {
					if after := bounds(label); after != before {
						t.Fatalf("step %d moved %q from %v to %v", i, label, before, after)
					}
				}
				for label, before := range toolbar {
					if button, ok := view.AccessByRole(ui.RoleButton, label); !ok || button.Bounds != before {
						t.Fatalf("step %d moved toolbar button %q from %v to %v", i, label, before, button.Bounds)
					}
				}
			}
			if err := view.Click(row.Name); err != nil {
				t.Fatal(err)
			}
			view.Key(ui.Shift, ui.KeyTab)
			if a.detailOpen {
				t.Fatal("reverse Tab left the focused account-list control behind the drawer")
			}
		})
	}
}

func TestLowerAccountDetailDismissalPreservesPosition(t *testing.T) {
	for _, position := range []string{"middle", "end"} {
		t.Run(position, func(t *testing.T) {
			a := testApp()
			a.Japanese = true
			a.Accounts = manyAccountRows()
			a.reconcile()
			view := ui.NewTesterWith(a.View, 450, 500, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
			list, ok := view.AccessByRole(ui.RoleList, a.text("accounts"))
			if !ok {
				t.Fatal("missing account list")
			}
			if position == "end" {
				a.accountList.ScrollToEnd()
			} else {
				view.Scroll(225, list.Bounds.Y+30, 0, 504)
			}
			view.Frame()
			var lowest ui.AccessInfo
			for _, node := range view.AccessAll() {
				if node.Role != ui.RoleDisclosure || node.Offscreen || node.Bounds.Y <= lowest.Bounds.Y {
					continue
				}
				if full, ok := view.Find(node.Name); ok && full.H > 0 && full.Y >= list.Bounds.Y && full.Y+full.H <= list.Bounds.Y+list.Bounds.H {
					lowest = node
				}
			}
			scroll := a.listScroll.Y
			if scroll <= 0 || lowest.Bounds.Y < list.Bounds.Y+list.Bounds.H/2 ||
				(position == "end" && !strings.HasPrefix(lowest.Name, ("codex / side"+testSeparator(a.Japanese)))) {
				t.Fatalf("expected a lower account at %s: scroll %.2f, row %q at %v, list %v", position, scroll, lowest.Name, lowest.Bounds, list.Bounds)
			}
			x, y := lowest.Bounds.X+lowest.Bounds.W/2, lowest.Bounds.Y+lowest.Bounds.H/2
			for _, operation := range []string{"open", "Escape", "open", "Outside"} {
				expanded := operation == "open"
				switch operation {
				case "Escape":
					view.Key(0, ui.KeyEscape)
				case "Outside":
					view.ClickAt(5, 5)
				default:
					view.ClickAt(x, y)
				}
				view.Frame()
				if expanded {
					card, ok := view.AccessByRole(ui.RoleScroll, a.text("details"))
					b := card.Bounds
					if !ok || b.Y < list.Bounds.Y+list.Bounds.H/2 || b.Y+b.H >= list.Bounds.Y+list.Bounds.H ||
						b.X <= list.Bounds.X || b.X+b.W >= list.Bounds.X+list.Bounds.W {
						t.Fatalf("detail card %v must be inset at the bottom of list %v", b, list.Bounds)
					}
				}
				row, ok := view.AccessByRole(ui.RoleDisclosure, lowest.Name)
				if !ok || row.Expanded != expanded || row.Bounds != lowest.Bounds || a.listScroll.Y != scroll {
					t.Fatalf("click (%.1f, %.1f) expecting expanded %t: got %t, bounds %v (was %v), scroll %.2f (was %.2f)",
						x, y, expanded, row.Expanded, row.Bounds, lowest.Bounds, a.listScroll.Y, scroll)
				}
			}
			if position == "middle" {
				view.ClickAt(x, y)
				// The list can re-anchor when records change while the detail stays open.
				a.listScroll.Y += y - list.Bounds.Y - list.Bounds.H*.25
				view.Frame()
				view.Frame()
				row, ok := view.AccessByRole(ui.RoleDisclosure, lowest.Name)
				if !ok || !row.Expanded || row.Bounds.Y >= list.Bounds.Y+list.Bounds.H/2 {
					t.Fatalf("expected selected account in the upper half after scroll: %+v", row)
				}
				view.SetSize(450, 620)
				view.Frame()
				view.Frame()
				row, ok = view.AccessByRole(ui.RoleDisclosure, lowest.Name)
				if !ok || !row.Expanded || row.Offscreen {
					t.Fatalf("selected account became unavailable on resize: %+v", row)
				}
				scroll := a.listScroll.Y
				view.ClickAt(x, row.Bounds.Y+row.Bounds.H/2)
				view.Frame()
				if a.detailOpen || a.listScroll.Y != scroll || !view.Focused(row.Name) {
					t.Fatalf("drawer covered the scrolled selection or moved the list: open=%t, scroll=%.2f (was %.2f)", a.detailOpen, a.listScroll.Y, scroll)
				}
			}
		})
	}
}

func expectedLocalTime(t *testing.T, value string) string {
	t.Helper()
	return mustQuotaTestTime(t, value).Local().Format("2006-01-02 15:04:05.999999999")
}
