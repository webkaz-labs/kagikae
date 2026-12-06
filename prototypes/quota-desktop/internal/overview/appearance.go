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
	prefs := c.Preferences()
	if prefs.HighContrast {
		return &base
	}
	white := background == OverviewWhiteText
	if white {
		base.Dark = true
	}
	t := nativeTheme(&base, prefs)
	accent := ui.Hex("#31566d")
	t.Background, t.Surface, t.SurfaceHover = ui.Hex("#eef2f6"), ui.Hex("#f8fafd"), ui.Hex("#e2eaf2")
	if t.Dark {
		accent = ui.Hex("#cbdff1")
		t.Background, t.Surface, t.SurfaceHover = ui.Hex("#252e38"), ui.Hex("#303b48"), ui.Hex("#404c59")
	}
	if white {
		t.Text = ui.Hex("#ffffff")
		t.TextMuted = ui.Hex("#e1e6f2")
		t.Background, t.Surface = ui.Hex("#28313e"), ui.Hex("#374352")
	} else if background == OverviewGlass {
		t.Background, t.Surface, t.SurfaceHover = ui.Hex("#e5edf4"), ui.Hex("#f5f8fc"), ui.Hex("#e2eaf2")
		if t.Dark {
			t.Background, t.Surface, t.SurfaceHover = ui.Hex("#293542"), ui.Hex("#354352"), ui.Hex("#435263")
		}
	} else if background == OverviewTranslucent {
		t.TextMuted = ui.Hex("#485464")
		if t.Dark {
			t.TextMuted = ui.Hex("#d4dfeb")
		}
	}
	if prefs.Accent.A != 0 {
		accent = accent.Mix(prefs.Accent, .11)
	}
	t.SurfacePressed = t.SurfaceHover
	t = t.WithAccent(accent)
	if t.Dark {
		t.AccentText = ui.Hex("#121a23")
	}
	t.Focus = accent
	return t
}

func overviewPanelBackground(c *ui.Context, panel ui.Element, background OverviewBackground) {
	t := c.Theme()
	fill := overviewBackdrop(t, background)
	if background != OverviewStandard {
		c.Root().Background(ui.Transparent)
	}
	if background == OverviewGlass {
		c.Root().LinearGradient(ui.LinearGradient{From: t.Surface.Alpha(.82), To: fill, Angle: 145})
		return
	}
	panel.Background(fill)
}

func overviewBackdrop(t *ui.Theme, background OverviewBackground) ui.Color {
	switch background {
	case OverviewTranslucent:
		return t.Background.Alpha(.78)
	case OverviewWhiteText:
		return t.Background.Alpha(.86)
	case OverviewGlass:
		return t.Background.Alpha(.82)
	default:
		return t.Background
	}
}

func overviewGlassBezel(c *ui.Context) {
	ui.Box(c.Key("overview-glass-bezel")).Absolute().Top(1).Left(1).Right(1).Bottom(1).
		ZIndex(-1).Radius(9).Opacity(.18).PassThrough().AccessHidden(true).
		Material(glass.Glass{Style: glass.Clear, Clarity: .8})
}

func overviewRaisedSurface(c *ui.Context, background OverviewBackground) (fill, edge ui.Color) {
	t := c.Theme()
	if c.Preferences().HighContrast {
		return t.Surface, t.Border
	}
	edge = t.Border.Mix(t.Surface, .65)
	switch background {
	case OverviewTranslucent, OverviewWhiteText:
		return t.Surface.Alpha(.98), edge
	case OverviewGlass:
		return t.Surface.Alpha(.97), edge
	default:
		return t.Surface, edge
	}
}
