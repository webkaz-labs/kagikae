package overview

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
)

func (a *App) readingStale(row Account, now time.Time) bool {
	return stale(row, now) || a.loading || a.failed
}

func meterColor(c *ui.Context, w Window, old bool) ui.Color {
	t := c.Theme()
	if c.Preferences().HighContrast {
		return t.Text
	}
	if old {
		return t.TextMuted
	}
	if w.Used >= 100 {
		return t.Danger
	}
	if w.Used >= 80 {
		return t.Warning
	}
	return t.Success
}

func (a *App) meter(c *ui.Context, row Account, w Window, old bool) {
	label := fmt.Sprintf("%s %s %.0f%% %s", row.key(), windowName(w), w.Used, a.text("used"))
	bar := ui.Progress(c, w.Used/100).FillWidth().TextColor(meterColor(c, w, old)).
		Background(c.Theme().Border).Label(label).Value(fmt.Sprintf("%.0f%% %s", w.Used, a.text("used"))).IgnoreInput(true)
	if old {
		bar.Description(a.text("stale"))
	}
}

func (a *App) accountMeters(c *ui.Context, row Account, now time.Time) {
	t := c.Theme()
	windows := currentWindows(row, now)
	old := a.readingStale(row, now)
	if len(windows) == 0 {
		ui.Column(c).FillWidth().Gap(t.Space(1)).Padding(t.Space(1.5)).Radius(t.Radius).Background(t.Surface).TextColor(t.TextMuted).Children(func() {
			ui.Text(c, a.text("noReading")).FontSize(t.Rem(.85))
			ui.Box(c).FillWidth().Height(t.Space(1.5)).Radius(t.Space(.75)).Background(ui.Transparent).Border(1, t.TextMuted).
				Role(ui.RoleImage).Label(row.key() + " " + a.text("unknown")).Description(a.text("noReadingHint")).IgnoreInput(true)
		})
		return
	}
	if old {
		ui.Text(c, a.text("stale")).FontSize(t.Rem(.8))
	}
	ui.Row(c).FillWidth().Wrap().Gap(t.Space(2)).Children(func() {
		for _, w := range windows {
			ui.Column(c).Width(130).Grow(1).Gap(t.Space(1)).Padding(t.Space(1.5)).Radius(t.Radius).Background(t.Surface).TextColor(t.Text).Children(func() {
				ui.Row(c).FillWidth().Gap(t.Space(1)).Children(func() {
					ui.Text(c, windowName(w)).Grow(1).FontSize(t.Rem(.8))
					ui.Text(c, fmt.Sprintf("%.0f%%", w.Used)).Bold().FontSize(t.Rem(.85)).TextColor(meterColor(c, w, old))
				})
				a.meter(c, row, w, old)
			})
		}
	})
}
