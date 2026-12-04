package overview

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestOverviewAppearanceSettings(t *testing.T) {
	prefs := OverviewAppearancePreferences{Path: filepath.Join(t.TempDir(), "appearance.json")}
	openSettings := func(a *App) *ui.Tester {
		a.managementSection = managementApp
		a.ConfigureOverviewAppearance(prefs)
		return ui.NewTester(a.ManagementView, 820, 650)
	}

	a := New(true)
	mt := openSettings(a)
	if a.OverviewBackground() != OverviewStandard {
		t.Fatal("new installation must use its current background")
	}
	for _, tc := range []struct {
		label string
		want  OverviewBackground
	}{
		{"すりガラス", OverviewTranslucent},
		{"ダークガラス", OverviewWhiteText},
		{"クリアガラス", OverviewGlass},
		{"不透明", OverviewStandard},
	} {
		if err := mt.Click(tc.label); err != nil {
			t.Fatal(err)
		}
		if a.OverviewBackground() != tc.want {
			t.Fatalf("choosing %s gave %q", tc.label, a.OverviewBackground())
		}
		a = New(true)
		mt = openSettings(a)
		if a.OverviewBackground() != tc.want {
			t.Fatalf("relaunch did not load %s", tc.label)
		}
	}
}

func TestOverviewAppearanceSettingsSaveFailure(t *testing.T) {
	prefs := OverviewAppearancePreferences{Path: filepath.Join(t.TempDir(), "appearance.json")}
	if err := os.Mkdir(prefs.Path, 0o700); err != nil {
		t.Fatal(err)
	}
	a := New(true)
	a.managementSection = managementApp
	a.ConfigureOverviewAppearance(prefs)
	mt := ui.NewTester(a.ManagementView, 820, 650)
	if err := mt.Click("すりガラス"); err != nil {
		t.Fatal(err)
	}
	if a.OverviewBackground() != OverviewStandard || !mt.HasText(a.text("overviewAppearanceSaveFailed")) {
		t.Fatal("a failed write changed the selected background or omitted its warning")
	}
}

func TestOverviewAppearancePreservesLayout(t *testing.T) {
	a := testApp()
	view := ui.NewTester(a.View, 450, 620)
	view.SetVibrancy(true)
	labels := []string{"kagikae", a.text("refresh"), a.text("accountSearch"), a.Accounts[0].Name}
	bounds := make(map[string]ui.Rect)
	for _, background := range overviewBackgrounds {
		a.overviewBackground = background
		view.Frame()
		for _, label := range labels {
			got, found := view.Find(label)
			if !found || got.W <= 0 || got.H <= 0 {
				t.Fatalf("%s: missing %q", background, label)
			}
			if background == OverviewStandard {
				bounds[label] = got
			} else if got != bounds[label] {
				t.Errorf("%s moved %q from %v to %v", background, label, bounds[label], got)
			}
		}
	}
}
