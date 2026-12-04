package overview

import (
	"slices"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
)

type OverviewBackground string

const (
	OverviewStandard    OverviewBackground = "standard"
	OverviewTranslucent OverviewBackground = "translucent"
	OverviewWhiteText   OverviewBackground = "white-text"
	OverviewGlass       OverviewBackground = "glass"
)

var overviewBackgrounds = [...]OverviewBackground{
	OverviewStandard, OverviewTranslucent, OverviewWhiteText, OverviewGlass,
}

type OverviewAppearancePreferences struct{ Path string }

type overviewAppearancePreference struct {
	Background OverviewBackground `json:"background"`
}

func DefaultOverviewAppearancePreferences() OverviewAppearancePreferences {
	path, _ := desktopPreferencePath("appearance.json")
	return OverviewAppearancePreferences{Path: path}
}

func (p OverviewAppearancePreferences) load() (OverviewBackground, error) {
	data, err := readDesktopPreference(p.Path)
	if err != nil || data == nil {
		return OverviewStandard, err
	}
	var preference overviewAppearancePreference
	if decodeDesktopPreference(data, &preference) != nil || !slices.Contains(overviewBackgrounds[:], preference.Background) {
		return OverviewStandard, errRead
	}
	return preference.Background, nil
}

func (a *App) ConfigureOverviewAppearance(prefs OverviewAppearancePreferences) {
	a.overviewAppearancePrefs = &prefs
	background, err := prefs.load()
	a.overviewBackground = background
	a.overviewAppearanceNotice = ""
	if err != nil {
		a.overviewAppearanceNotice = "overviewAppearanceReadFailed"
	}
}

func (a *App) OverviewBackground() OverviewBackground {
	if a.overviewBackground == "" {
		return OverviewStandard
	}
	return a.overviewBackground
}

func (a *App) setOverviewBackground(background OverviewBackground) {
	if a.overviewAppearancePrefs == nil || a.OverviewBackground() == background {
		return
	}
	if err := writeDesktopPreference(a.overviewAppearancePrefs.Path, overviewAppearancePreference{Background: background}); err != nil {
		a.overviewAppearanceNotice = "overviewAppearanceSaveFailed"
		return
	}
	a.overviewBackground = background
	a.overviewAppearanceNotice = ""
	if a.OverviewBackgroundChanged != nil {
		a.OverviewBackgroundChanged()
	}
}

func (a *App) effectiveOverviewBackground(c *ui.Context) OverviewBackground {
	if !c.Vibrancy() || c.Preferences().ReduceTransparency || c.Preferences().HighContrast {
		return OverviewStandard
	}
	return a.OverviewBackground()
}

func overviewTheme(c *ui.Context, background OverviewBackground) *ui.Theme {
	base := *c.Theme()
	white := background == OverviewWhiteText || background == OverviewGlass
	if white {
		base.Dark = true
	}
	t := nativeTheme(&base, c.Preferences())
	if white {
		t.Text = ui.Hex("#ffffff")
		t.TextMuted = ui.Hex("#e1e6f2")
	}
	return t
}

func overviewPanelBackground(c *ui.Context, panel ui.Element, background OverviewBackground) {
	if background == OverviewStandard {
		panel.Background(c.Theme().Background)
		return
	}
	c.Root().Background(ui.Transparent)
	switch background {
	case OverviewWhiteText:
		panel.Background(overviewDarkBackground())
	case OverviewGlass:
		c.Root().LinearGradient(ui.LinearGradient{
			From:  ui.RGBA(19, 32, 55, .28),
			To:    ui.RGBA(36, 27, 58, .31),
			Angle: 145,
		})
	}
}

func overviewGlassBezel(c *ui.Context) {
	ui.Box(c.Key("overview-glass-bezel")).Absolute().Top(1).Left(1).Right(1).Bottom(1).
		ZIndex(-1).Radius(9).Opacity(.18).PassThrough().AccessHidden(true).
		Material(glass.Glass{Style: glass.Clear, Clarity: .8})
}

func overviewGlassRow(c *ui.Context, selected bool) {
	tint := ui.RGBA(140, 164, 222, .055)
	if selected {
		tint = ui.RGBA(120, 166, 242, .20)
	}
	ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).ZIndex(-1).
		Radius(10).Opacity(.22).PassThrough().AccessHidden(true).
		Material(glass.Glass{Tint: tint})
}

var (
	overviewDarkTint  = ui.RGB(13, 18, 28)
	overviewGlassTint = ui.RGB(12, 18, 30)
)

func overviewDarkBackground() ui.Color { return overviewDarkTint.Alpha(.73) }

func overviewGlassShade() ui.Color { return overviewGlassTint.Alpha(.54) }

func overviewRaisedSurface(c *ui.Context, background OverviewBackground) (fill, edge ui.Color) {
	t := c.Theme()
	if c.Preferences().HighContrast {
		return t.Surface, t.Border
	}
	edge = t.Border.Mix(t.Surface, .65)
	switch background {
	case OverviewTranslucent:
		return t.Surface.Alpha(.98), edge
	case OverviewWhiteText:
		return overviewDarkTint.Mix(t.Surface, .35).Alpha(.98), edge
	case OverviewGlass:
		return overviewGlassTint.Mix(t.Surface, .65).Alpha(.97), edge
	default:
		return t.Surface, edge
	}
}

func overviewTextSurface(e ui.Element, background OverviewBackground) ui.Element {
	if background == OverviewGlass {
		e.Background(overviewGlassShade())
	}
	return e
}

func overviewAppearanceSection(c *ui.Context, background OverviewBackground, fill bool, content func()) {
	if background != OverviewGlass {
		content()
		return
	}
	section := ui.Column(c).FillWidth().Background(overviewGlassShade())
	if fill {
		section.Grow(1).MinHeight(0)
	}
	section.Children(content)
}
