package overview

import (
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestOverviewAppearanceSettings(t *testing.T) {
	prefs := OverviewAppearancePreferences{Path: filepath.Join(t.TempDir(), "appearance.json")}
	openSettings := func(a *App) *ui.Tester {
		a.managementSection = managementSettings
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
	a.managementSection = managementSettings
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

func TestOverviewFilterAccentContrast(t *testing.T) {
	// The lightest accent in Light and the darkest accent in Dark give the
	// lowest text contrast against the selected filter's SurfaceHover.
	for _, background := range overviewBackgrounds {
		for _, scheme := range []struct {
			name string
			dark bool
		}{{"light", false}, {"dark", true}} {
			t.Run(string(background)+"/"+scheme.name, func(t *testing.T) {
				wantDark := scheme.dark || background == OverviewWhiteText
				accent := ui.RGB(255, 255, 255)
				if wantDark {
					accent = ui.RGB(0, 0, 0)
				}
				var theme *ui.Theme
				ui.NewTesterWith(func(c *ui.Context) {
					theme = overviewTheme(c, background)
				}, 120, 60, ui.TesterOptions{Dark: scheme.dark, Preferences: ui.Preferences{Accent: accent}})
				if theme.Dark != wantDark {
					t.Errorf("dark = %t, want %t", theme.Dark, wantDark)
				}
				fg, bg := relativeLuminance(theme.Accent), relativeLuminance(theme.SurfaceHover)
				if ratio := (max(fg, bg) + .05) / (min(fg, bg) + .05); ratio < 4.5 {
					t.Errorf("selected filter text contrast: %.2f, want at least 4.5", ratio)
				}
			})
		}
	}
}

func relativeLuminance(c ui.Color) float64 {
	linear := func(channel uint8) float64 {
		v := float64(channel) / 255
		if v <= .04045 {
			return v / 12.92
		}
		return math.Pow((v+.055)/1.055, 2.4)
	}
	return .2126*linear(c.R) + .7152*linear(c.G) + .0722*linear(c.B)
}

func TestHighContrastIconActionPreservesLayoutAndFeedback(t *testing.T) {
	view := func(c *ui.Context) {
		ui.Toolbar(c, func() { actionButton(c, "settings", "Settings", false).OnClick(func() {}) })
	}
	normal := ui.NewTester(view, 180, 90)
	high := ui.NewTesterWith(view, 180, 90, ui.TesterOptions{Preferences: ui.Preferences{HighContrast: true}})
	base, baseOK := normal.AccessByRole(ui.RoleButton, "Settings")
	control, controlOK := high.AccessByRole(ui.RoleButton, "Settings")
	if !baseOK || !controlOK || control.Bounds != base.Bounds {
		t.Fatalf("high-contrast outline shifted the toolbar button: normal=%+v high=%+v", base.Bounds, control.Bounds)
	}
	x, y := control.Bounds.X+4, control.Bounds.Y+control.Bounds.H/2
	rest := high.Image().RGBAAt(int(x), int(y))
	high.Move(x, y)
	hover := high.Image().RGBAAt(int(x), int(y))
	high.Press(x, y)
	pressed := high.Image().RGBAAt(int(x), int(y))
	high.Release(x, y)
	if hover == rest || pressed == hover || pressed == rest {
		t.Fatalf("high-contrast button feedback was not distinct: rest=%v hover=%v pressed=%v", rest, hover, pressed)
	}
}

func TestIconActionHoverPaintsACircleWithinTheHitTarget(t *testing.T) {
	clicked := false
	view := ui.NewTester(func(c *ui.Context) {
		actionButton(c, "settings", "Settings", false).Size(48, 28).Center().OnClick(func() { clicked = true })
	}, 100, 60)
	button, ok := view.AccessByRole(ui.RoleButton, "Settings")
	if !ok || button.Bounds.W != 48 || button.Bounds.H != 28 {
		t.Fatalf("unexpected icon control bounds: %+v", button)
	}
	box := button.Bounds
	x, y := box.X+3, box.Y+box.H/2
	topX, topY := int(box.X+box.W/2), int(box.Y+3)
	rest := view.Image()
	restEdge, restTop := rest.RGBAAt(int(x), int(y)), rest.RGBAAt(topX, topY)
	view.Move(x, y)
	hover := view.Image()
	if hover.RGBAAt(int(x), int(y)) != restEdge || hover.RGBAAt(topX, topY) == restTop {
		t.Fatal("hover fill should be circular and centered within the wider target")
	}
	view.Move(99, 59)
	if view.Image().RGBAAt(topX, topY) != restTop {
		t.Fatal("hover fill remained after the pointer left the button")
	}
	view.Press(x, y)
	view.Release(x, y)
	if !clicked {
		t.Fatal("the circular fill reduced the clickable area")
	}
}
