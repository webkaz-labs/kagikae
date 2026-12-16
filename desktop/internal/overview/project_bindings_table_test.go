package overview

import (
	"fmt"
	"os"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
)

// bindingsSize is a window size and whether the bindings fit as a table there.
type bindingsSize struct {
	width int
	scale float32
	table bool
}

var bindingsSizes = []bindingsSize{{820, 1, true}, {450, 1, false}, {360, 1, false}, {450, 1.5, false}}

func TestDemoBindingsAreOneTableWithTheStoreAsAColumn(t *testing.T) {
	fixture := demoManagement(testNow).pins
	for _, tc := range []struct {
		language string
		japanese bool
		title    string
		columns  []string
		actions  string
		none     string
		storeCol string
	}{
		{"en", false, "Project bindings", []string{"Project", "Account", "Mode", "Store"}, "Actions", "No store", "Storage paths"},
		{"ja", true, "作業先の固定", []string{"作業先", "アカウント", "モード", "保存先"}, "操作", "保存先なし", "保存先のパス"},
	} {
		for _, size := range bindingsSizes {
			t.Run(fmt.Sprint(tc.language, size.width, size.scale), func(t *testing.T) {
				a := testApp()
				a.Japanese = tc.japanese
				a.Manage = func() {}
				a.setManagementSection(managementProject)
				tt := ui.NewTesterWith(a.ManagementView, size.width, 900, ui.TesterOptions{Preferences: ui.Preferences{TextScale: size.scale}})
				if _, ok := tt.AccessByRole(ui.RoleHeading, tc.title); !ok {
					t.Fatal("no section heading", tc.title)
				}
				if _, ok := tt.AccessByRole(ui.RoleTable, tc.title); ok != size.table {
					t.Fatalf("table present = %v, want %v", ok, size.table)
				}
				wants := []string{"~/code/side-project", "~/code/main-app", "claude / side", "claude / main", tc.none}
				for _, pin := range fixture {
					wants = append(wants, pin.store)
				}
				for _, want := range append(wants, tc.columns...) {
					if !tt.HasText(want) {
						t.Fatalf("bindings omit %q", want)
					}
				}
				if tt.HasText(tc.actions) {
					t.Fatal("the demo table has an action column")
				}
				if size.table {
					for _, column := range tc.columns {
						if _, ok := tt.AccessByRole(ui.RoleColumnHeader, column); !ok {
							t.Fatal("no column header", column)
						}
					}
				}
				if _, ok := tt.AccessByRole(ui.RoleDisclosure, tc.storeCol); ok {
					t.Fatal("the store paths are still behind a disclosure")
				}
				name := fmt.Sprintf("project-bindings-%s-%d-%.1f", tc.language, size.width, size.scale)
				writeTestPNG(t, os.Getenv("KAE_PROJECT_BINDINGS_RENDER_DIR"), name, tt.Image())
			})
		}
	}
}

func TestConnectedBindingsAreAlwaysATableWithTheirActions(t *testing.T) {
	for _, size := range bindingsSizes {
		t.Run(fmt.Sprint(size.width, size.scale), func(t *testing.T) {
			a, calls := managementNavigationFixture(t)
			a.Japanese = true
			pins := a.management.Pins
			tt := ui.NewTesterWith(a.ManagementView, size.width, 900, ui.TesterOptions{Preferences: ui.Preferences{TextScale: size.scale}})
			const heading = "作業先の固定（20 件）"
			if _, ok := tt.AccessByRole(ui.RoleTable, heading); ok != size.table {
				t.Fatalf("table present = %v, want %v", ok, size.table)
			}
			if _, ok := tt.AccessByRole(ui.RoleDisclosure, heading); ok || !tt.HasText(heading) {
				t.Fatal("the count heading is missing or still a disclosure")
			}
			if _, ok := tt.AccessByRole(ui.RoleGroup, heading); !ok {
				t.Fatal("the bindings do not sit in a panel named by their heading")
			}
			for _, want := range []string{
				"作業先", "アカウント", "モード", "保存先", "codex / side", "ツリーモード / main",
				pins[0].Stores["codex"], pins[2].Stores["codex"], "保存先の記録なし", "記録上の保存先。存在は未確認",
			} {
				if !tt.HasText(want) {
					t.Fatalf("bindings omit %q", want)
				}
			}
			if tt.HasText("保存先なし") {
				t.Fatal("a connected binding with no recorded store used the demo's missing-store word")
			}
			if _, ok := tt.AccessByRole(ui.RoleButton, "この作業先を選択、"+pins[2].Directory); !ok {
				t.Fatal("a row lost its choose action")
			}
			name := fmt.Sprintf("connected-bindings-%d-%.1f", size.width, size.scale)
			writeTestPNG(t, os.Getenv("KAE_PROJECT_BINDINGS_RENDER_DIR"), name, tt.Image())
			if calls.Load() != 0 {
				t.Fatal("listing the bindings invoked the CLI")
			}
		})
	}
}

func TestTwoRecordsForOneDirectoryListTwoRows(t *testing.T) {
	for _, placement := range []struct {
		name   string
		insert func(pins []binding) []binding
	}{
		{"appended", func(pins []binding) []binding { return append(pins, pins[2]) }},
		{"adjacent", func(pins []binding) []binding { return slices.Insert(pins, 3, pins[2]) }},
	} {
		for _, size := range bindingsSizes {
			t.Run(fmt.Sprint(placement.name, size.width, size.scale), func(t *testing.T) {
				a, _ := managementNavigationFixture(t)
				a.Japanese = true
				a.management.Pins = placement.insert(a.management.Pins)
				directory := a.management.Pins[2].Directory
				a.managementFocusTarget = bindingChooseFocus(directory)
				tt := ui.NewTesterWith(a.ManagementView, size.width, 900, ui.TesterOptions{Preferences: ui.Preferences{TextScale: size.scale}})
				name := "この作業先を選択、" + directory
				focused, count := 0, 0
				for _, node := range tt.AccessAll() {
					if node.Role == ui.RoleButton && node.Name == name {
						count++
						if node.Focused {
							focused++
						}
					}
				}
				if count != 2 || focused != 1 {
					t.Fatalf("a repeated directory should list two actions, one of them focused: actions=%d focused=%d", count, focused)
				}
				if !tt.HasText("作業先の固定（21 件）") {
					t.Fatal("the count heading omits the repeated record")
				}
				if !size.table {
					return
				}
				// The second record's action has no focus target of its own, so
				// only the row and cell keys carry its focus from the table to
				// the cards.
				second := func() bool {
					index := 0
					for _, node := range tt.AccessAll() {
						if node.Role == ui.RoleButton && node.Name == name {
							if index == 1 {
								return node.Focused
							}
							index++
						}
					}
					return false
				}
				for i := 0; i < 80 && !second(); i++ {
					tt.Key(0, ui.KeyTab)
				}
				if !second() {
					t.Fatal("the second record's action is not keyboard reachable")
				}
				tt.SetSize(450, 900)
				tt.Frame()
				if _, table := tt.AccessByRole(ui.RoleTable, "作業先の固定（21 件）"); table || !second() {
					t.Fatalf("focus did not follow the second record from the table to its card: table=%v", table)
				}
			})
		}
	}
}
