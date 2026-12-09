package overview

import "github.com/egoist/mygo/ui"

// Preserve platform metrics, accessibility settings and an explicit OS accent.
func nativeTheme(base *ui.Theme, prefs ui.Preferences) *ui.Theme {
	t := *base
	if prefs.HighContrast {
		return &t
	}
	bg, surface, hover, text, muted, border, accent, accentHover, onAccent, good, warn, bad :=
		"#f6f6f9", "#ffffff", "#f0eff6", "#272c38", "#596172", "#7f8799", "#6550d8", "#5440c3", "#ffffff", "#217b5c", "#8b6015", "#b43f4f"
	if t.Dark {
		bg, surface, hover, text, muted, border, accent, accentHover, onAccent, good, warn, bad =
			"#14171f", "#1d202a", "#292d39", "#e8e9f0", "#bdc5d8", "#818ba0", "#a18bff", "#b29fff", "#191c24", "#8bd6b5", "#e3c077", "#ffb0bd"
	}
	t.Background, t.Surface, t.SurfaceHover, t.SurfacePressed = ui.Hex(bg), ui.Hex(surface), ui.Hex(hover), ui.Hex(hover)
	t.Text, t.TextMuted, t.Border = ui.Hex(text), ui.Hex(muted), ui.Hex(border)
	t.Success, t.Warning, t.Danger = ui.Hex(good), ui.Hex(warn), ui.Hex(bad)
	if prefs.Accent.A == 0 {
		t.Accent, t.AccentHover, t.AccentPressed, t.AccentText = ui.Hex(accent), ui.Hex(accentHover), ui.Hex(accentHover), ui.Hex(onAccent)
		t.Selection, t.Focus = t.Accent.Alpha(.25), t.Accent
	}
	return &t
}
