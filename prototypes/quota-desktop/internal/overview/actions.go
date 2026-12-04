package overview

import (
	"bytes"
	"fmt"
	"image/png"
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
		"sessions": "M4 5h16v11H4zM8 20h8M8 9l2 2-2 2M13 13h3",
		"mark":     markPath,
		"back":     "M15 5 8 12l7 7",
		"parent":   "M12 19V5m-5 5 5-5 5 5",
		"close":    "m6 6 12 12M18 6 6 18",
		"check":    "m5 12 4 4L19 6",
		"copy":     "M9 8h11v13H9zM15 8V3H4v13h5",
		"refresh":  "M20 11a8 8 0 1 0-2 7M20 4v7h-7",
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
	return ui.Button(c, "").Label(label).FontSize(c.Theme().Rem(.8)).Padding(c.Theme().Space(1.5)).Children(func() {
		ui.Icon(c, actionIcons[icon]).Size(16, 16).AccessHidden(true)
		if showText {
			ui.Text(c, label)
		}
	})
}

func overviewIconButton(c *ui.Context, icon, label string, selected bool) ui.Element {
	t := c.Theme()
	button := ui.ButtonBase(c).Label(label).Tooltip(label).Size(24, 24).Center().Radius(t.Radius).TextColor(t.Text)
	if c.Preferences().HighContrast {
		button.Background(t.Surface).Border(1, t.Text)
		if selected {
			button.Background(t.Text).TextColor(t.Surface)
			if button.Pressed() {
				button.Border(2, t.Accent)
			} else if button.Hovered() {
				button.Border(2, t.Surface)
			}
		} else if button.Pressed() {
			button.Background(t.SurfacePressed.Mix(t.Text, .10))
		} else if button.Hovered() {
			button.Background(t.SurfaceHover)
		}
	} else {
		if selected {
			button.Background(t.SurfaceHover).TextColor(t.Accent)
		}
		if button.Pressed() {
			button.Background(t.SurfacePressed.Mix(t.Text, .10))
		} else if button.Hovered() {
			tone := t.SurfaceHover
			if selected {
				tone = tone.Mix(t.Accent, .16)
			}
			button.Background(tone)
		}
	}
	return button.Children(func() { ui.Icon(c, actionIcons[icon]).Size(16, 16).AccessHidden(true) })
}

func toolIdentity(c *ui.Context, tool string) {
	t := c.Theme()
	initial := tool
	if len(initial) > 2 {
		initial = initial[:2]
	}
	ui.Row(c).Gap(t.Space(1.5)).Children(func() {
		if !providerMark(c, tool, 18) {
			ui.Box(c).Size(18, 18).Radius(6).Center().Background(t.SurfaceHover).AccessHidden(true).Children(func() { ui.Text(c, strings.ToUpper(initial)).FontSize(t.Rem(.65)).Bold().TextColor(t.TextMuted) })
		}
		ui.Text(c, tool).Bold().FontSize(t.Rem(.85))
	})
}

func MarkPNG(waiting bool) ([]byte, error) {
	icon := actionIcons["mark"]
	if waiting {
		icon = ui.MustParseSVG(fmt.Appendf(nil, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path d="%s" transform="translate(-1 2) scale(.85)" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"/><circle cx="20" cy="5" r="3" fill="currentColor"/></svg>`, markPath))
	}
	image := ui.Render(func(c *ui.Context) {
		c.Root().Background(ui.Transparent)
		ui.Icon(c, icon).Size(32, 32).TextColor(ui.Hex("#000000"))
	}, 32, 32, 1)
	var out bytes.Buffer
	err := png.Encode(&out, image)
	return out.Bytes(), err
}
