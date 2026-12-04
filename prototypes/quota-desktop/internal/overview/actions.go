package overview

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
)

const markPath = "M5 7h14m-3-3 3 3-3 3M19 17H5m3-3-3 3 3 3"

// Small geometric action glyphs share a stroke and inherit platform text colors.
var actionIcons = func() map[string]*ui.SVG {
	paths := map[string]string{
		"clock":    "M21 12a9 9 0 1 1-18 0 9 9 0 1 1 18 0ZM12 6v6l4 2",
		"search":   "M19.5 19.5l-5-5m2-5a7 7 0 1 1-14 0 7 7 0 0 1 14 0",
		"activity": "M5 4v16M10 6h9M10 12h9M10 18h9",
		"palette":  "M4 5h16v14H4zM7 9h10m-10 4h6",
		"sessions": "M4 5h16v11H4zM8 20h8M8 9l2 2-2 2M13 13h3",
		"mark":     markPath,
		"back":     "M15 5 8 12l7 7",
		"parent":   "M12 19V5m-5 5 5-5 5 5",
		"close":    "m6 6 12 12M18 6 6 18",
		"check":    "m5 12 4 4L19 6",
		"copy":     "M9 8h11v13H9zM15 8V3H4v13h5",
		"refresh":  "M20 11a8 8 0 1 0-2 7M20 4v7h-7",
		"play":     "M8 5l12 7-12 7z",
		"pause":    "M9 5v14m6-14v14",
		"settings": "M4 6h16M4 12h16M4 18h16M8 3v6M16 9v6M10 15v6",
		"manage":   "M4 5h16v14H4zM4 9h16M10 9v10",
		"info":     "M22 12a10 10 0 1 1-20 0 10 10 0 1 1 20 0ZM12 11v6m0-10h.01",
		"warning":  "M12 3 2 21h20L12 3Zm0 6v5m0 3h.01",
		"folder":   "M3 7V5h7l2 2h9v12H3z",
		"key":      "M14.5 4a4.5 4.5 0 1 1-3.4 7.5L5.5 17v3H3v-3l6-6a4.5 4.5 0 0 1 5.5-7zM15 8h.01",
	}
	icons := make(map[string]*ui.SVG, len(paths))
	for name, path := range paths {
		icons[name] = ui.MustParseSVG([]byte(fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path d="%s"/></svg>`, path)))
	}
	return icons
}()

func actionButton(c *ui.Context, icon, label string, showText bool) ui.Element {
	button := actionButtonBase(c, icon, label, showText)
	if icon != "back" && icon != "close" {
		button.Tooltip(label)
	}
	return button
}

func actionButtonBase(c *ui.Context, icon, label string, showText bool) ui.Element {
	t := c.Theme()
	button := ui.Button(c, "").Label(label).FontSize(t.Rem(.8)).Padding(t.Space(1.5))
	if !showText {
		button.Background(ui.Transparent).BorderColor(ui.Transparent)
		if c.Preferences().HighContrast {
			button.Background(t.Surface).DrawOver(func(p *ui.Painter, r ui.Rect) {
				p.Stroke(r, t.Text, t.Radius, 1)
			})
		}
		switch {
		case button.Pressed():
			button.Background(t.SurfacePressed.Mix(t.Text, .10))
		case button.Hovered():
			button.Background(t.SurfaceHover)
		}
	}
	return button.Children(func() {
		ui.Icon(c, actionIcons[icon]).Size(16, 16).AccessHidden(true)
		if showText {
			ui.Text(c, label)
		}
	})
}

const (
	overviewActionSize       = 34
	accountActionGlyphSize   = 18
	accountActionIdleOpacity = .1
)

func managementIconAction(c *ui.Context, icon, label string) ui.Element {
	return actionButtonBase(c, icon, label, false).Tooltip(label).
		Size(overviewActionSize, overviewActionSize).Shrink(0).Padding(0).Center()
}

func accountAction(c *ui.Context, icon, label string, warning bool, disabledReason string, size, glyphSize float32) ui.Element {
	t := c.Theme()
	tone := t.Accent
	if warning {
		tone = t.Warning
	}
	disabled := disabledReason != ""
	button := ui.ButtonBase(c).Label(label).Size(size, size).
		Radius(size / 2).Center().Shrink(0).Disabled(disabled).
		Background(tone.Alpha(accountActionIdleOpacity)).TextColor(tone)
	if disabled {
		button.Description(disabledReason).Tooltip(label + " · " + disabledReason)
	} else {
		button.Tooltip(label)
	}
	switch {
	case c.Preferences().HighContrast:
		button.Background(t.Surface).TextColor(t.Text).Border(1, t.Text)
		if warning {
			button.Background(t.Text).TextColor(t.Surface)
		}
	case disabled:
		button.Background(t.SurfaceHover).TextColor(t.TextMuted)
	case button.Pressed():
		button.Background(tone.Alpha(.25))
	case button.Hovered():
		button.Background(tone.Alpha(.18))
	}
	button.Children(func() {
		ui.Icon(c, actionIcons[icon]).Size(glyphSize, glyphSize).AccessHidden(true)
	})
	return button
}

func toolIdentity(c *ui.Context, tool string) {
	toolIdentityWithMark(c, tool, providerMark)
}

func toolIdentityWithMark(c *ui.Context, tool string, mark func(*ui.Context, string, float32) bool) {
	t := c.Theme()
	initial := tool
	if len(initial) > 2 {
		initial = initial[:2]
	}
	ui.Row(c).Gap(t.Space(1.5)).Children(func() {
		if !mark(c, tool, 18) {
			ui.Box(c).Size(18, 18).Radius(6).Center().Background(t.SurfaceHover).AccessHidden(true).Children(func() { ui.Text(c, strings.ToUpper(initial)).FontSize(t.Rem(.65)).Bold().TextColor(t.TextMuted) })
		}
		ui.Text(c, tool).Bold().FontSize(t.Rem(.85))
	})
}
