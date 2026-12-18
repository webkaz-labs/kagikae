package overview

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestHomeShortPath(t *testing.T) {
	for _, tc := range []struct{ path, home, want string }{
		{"/fixture/home/.local/share/kagikae/dir", "/fixture/home", "~/.local/share/kagikae/dir"},
		{"/fixture/home/.local/share/kagikae/dir", "/fixture/home/", "~/.local/share/kagikae/dir"},
		{"/fixture/homework/dir", "/fixture/home", "/fixture/homework/dir"},
		{"/fixture/home", "/fixture/home", "/fixture/home"},
		{"/fixture/data/dir", "", "/fixture/data/dir"},
	} {
		if got := homeShortPath(tc.path, tc.home); got != tc.want {
			t.Errorf("homeShortPath(%q, %q) = %q, want %q", tc.path, tc.home, got, tc.want)
		}
	}
}

func TestProfileNameExampleIsNotAnExistingName(t *testing.T) {
	list := func(names ...string) *profileList {
		l := &profileList{}
		for _, name := range names {
			l.Profiles = append(l.Profiles, profileChoice{Name: name})
		}
		return l
	}
	for _, tc := range []struct {
		list *profileList
		want string
	}{
		{list(), "side"},
		{list("main"), "side"},
		{list("main", "side"), "alt"},
		{list("side", "alt"), "main"},
		{list("main", "side", "alt"), ""},
	} {
		if got := profileNameExample(tc.list); got != tc.want {
			t.Errorf("%v: example %q, want %q", tc.list.Profiles, got, tc.want)
		}
	}
}

// TestProfileFormLaysTheAccountChoicesInAGrid opens the creation form with
// four tools and expects one column at 360 points, two side by side at 820
// and every tool on one line at 1600, with the name field no wider than its
// cap.
func TestProfileFormLaysTheAccountChoicesInAGrid(t *testing.T) {
	for _, tc := range []struct{ width, columns int }{{360, 1}, {820, 2}, {1600, 4}} {
		t.Run(fmt.Sprint(tc.width), func(t *testing.T) {
			a, published := profilesApp(t, &profileFake{})
			a.Accounts = append(a.Accounts, Account{Tool: "copilot", Name: "main"})
			tt := ui.NewTester(a.ManagementView, tc.width, 1100)
			settle(t, tt, published)
			a.openProfileEditor(nil)
			tt.Frame()
			if a.profilesReading.list == nil {
				t.Fatal("no profile list")
			}
			tops := map[float32]int{}
			for _, tool := range a.profileEditorTools(a.profileEdit) {
				field, ok := tt.AccessByRole(ui.RoleComboBox, tool)
				if !ok {
					field, ok = tt.Access(tool)
				}
				if !ok {
					t.Fatalf("no %s choice: %v", tool, tt.Texts())
				}
				tops[field.Bounds.Y]++
			}
			first := 0
			for _, n := range tops {
				first = max(first, n)
			}
			if first != tc.columns {
				t.Fatalf("%d choices share a line, want %d: %v", first, tc.columns, tops)
			}
			name, ok := tt.AccessByRole(ui.RoleTextField, a.text("profileName"))
			if !ok {
				t.Fatal("no name field")
			}
			// 24 rem is about 310 points at the standard text size.
			if name.Bounds.W > 400 {
				t.Fatalf("name field %v wide", name.Bounds.W)
			}
			assertWithinWidth(t, tt, tc.width)
		})
	}
}
