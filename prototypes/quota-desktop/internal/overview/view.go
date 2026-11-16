package overview

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
)

func (a *App) View(c *ui.Context) {
	c.SetTheme(nativeTheme(c.Theme(), c.Preferences()))
	t := c.Theme()
	now := a.Now()
	c.After(time.Minute)
	lang, font := "en", ""
	if a.Japanese {
		lang = "ja"
		font = "Hiragino Sans, Yu Gothic UI, Meiryo, Noto Sans CJK JP, Noto Sans JP"
	}
	c.OnShortcut(ui.Cmd, ui.KeyR, func() { a.refresh(a.live) })
	ui.Column(c).Fill().Lang(lang).Font(font).TextColor(t.Text).Background(t.Background).Children(func() {
		ui.Row(c).FillWidth().Wrap().Padding(t.Space(5), t.Space(6)).Gap(t.Space(4)).Background(t.Surface).Children(func() {
			ui.Column(c).Grow(1).Gap(t.Space(1)).Children(func() {
				ui.Text(c, "kagikae").FontSize(t.Rem(1.6)).Bold()
				ui.Text(c, a.text("title")).FontSize(t.Rem(1.05)).TextColor(t.TextMuted)
			})
			ui.Segmented(c.Key("theme"), &a.ThemeIndex, a.text("system"), a.text("light"), a.text("dark")).Label(a.text("theme")).OnChange(func() {
				if a.ThemeChanged != nil {
					a.ThemeChanged(a.ThemeIndex)
				}
			})
		})
		ui.Scroll(c.Key("page")).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(t.Space(6)).Gap(t.Space(5)).Children(func() {
				ui.Row(c).FillWidth().Wrap().Gap(t.Space(3)).Children(func() {
					ui.Column(c).Grow(1).Gap(t.Space(1)).Children(func() {
						ui.Text(c, a.text("subtitle")).FontSize(t.Rem(1.1)).Bold()
						key := "demo"
						if a.live {
							key = "live"
						}
						ui.Text(c, a.text(key)).TextColor(t.TextMuted)
					})
					key := "refresh"
					if a.live {
						key = "refreshLive"
					}
					ui.Button(c.Key("refresh"), a.text(key)).Disabled(a.loading).OnClick(func() { a.refresh(a.live) })
					if !a.live && a.LiveSource != nil {
						ui.Button(c.Key("live"), a.text("liveAction")).Disabled(a.loading).OnClick(func() { a.refresh(true) })
					}
				})
				if a.LiveSource != nil {
					ui.Text(c, a.text("cacheHint")).TextColor(t.TextMuted).FontSize(t.Rem(.85))
				}
				if a.loading {
					ui.Text(c, a.text("loading")).TextColor(t.Warning).Role(ui.RoleStatus)
				}
				if a.failed {
					ui.Text(c, a.text("failure")).TextColor(t.Danger).Role(ui.RoleAlert)
				}
				ui.Text(c, a.text("legend")).TextColor(t.TextMuted).FontSize(t.Rem(.9))
				width, _ := c.Size()
				var body ui.Element
				if width < 760 {
					body = ui.Column(c).FillWidth().Gap(t.Space(5))
				} else {
					body = ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(t.Space(5))
				}
				body.Children(func() {
					a.list(c, now, width >= 760)
					a.detail(c, now)
				})
				ui.Text(c, a.text("independent")).TextColor(t.TextMuted).FontSize(t.Rem(.9))
			})
		})
	})
}

func (a *App) list(c *ui.Context, now time.Time, wide bool) {
	t := c.Theme()
	pane := ui.Column(c).Gap(t.Space(3))
	if wide {
		pane.Width(310).Shrink(0)
	} else {
		pane.FillWidth()
	}
	pane.Children(func() {
		ui.Text(c, a.text("accounts")).Bold().FontSize(t.Rem(1.15))
		ui.Row(c).Wrap().Gap(t.Space(1)).Label(a.text("filter")).Children(func() {
			filters := []string{""}
			for _, row := range visible(a.Accounts, "") {
				if filters[len(filters)-1] != row.Tool {
					filters = append(filters, row.Tool)
				}
			}
			for _, tool := range filters {
				label := tool
				if tool == "" {
					label = a.text("all")
				}
				ui.Button(c.Key("filter:"+tool), label).Selected(a.filter == tool).OnClick(func() { a.chooseFilter(tool) })
			}
		})
		rows := visible(a.Accounts, a.filter)
		if len(rows) == 0 {
			ui.Text(c, a.text("empty")).TextColor(t.TextMuted)
		}
		last := ""
		for _, row := range rows {
			if row.Tool != last {
				ui.Text(c, row.Tool).Bold().TextColor(t.TextMuted).Margin(t.Space(2), 0, 0, 0)
				last = row.Tool
			}
			ui.Button(c.Key("account:"+row.key()), "").Label(row.Tool + " / " + row.Name).FillWidth().Selected(row.key() == a.selected).
				Description(row.Tool + " · " + a.summary(row, now)).OnClick(func() { a.selected = row.key() }).Children(func() {
				ui.Column(c).FillWidth().Gap(t.Space(1)).Children(func() {
					ui.Row(c).FillWidth().Gap(t.Space(2)).Children(func() {
						ui.Text(c, row.Name).Grow(1).Bold()
						if row.Active {
							ui.Text(c, a.text("active")).FontSize(t.Rem(.8))
						}
					})
					ui.Text(c, a.summary(row, now)).FontSize(t.Rem(.85))
				})
			})
		}
	})
}

func (a *App) summary(row Account, now time.Time) string {
	windows := currentWindows(row, now)
	if len(windows) == 0 {
		return a.text("noReading")
	}
	out := ""
	for _, w := range windows {
		if out != "" {
			out += " · "
		}
		out += fmt.Sprintf("%s %.0f%%", windowName(w), w.Used)
	}
	if stale(row, now) || a.loading || a.failed {
		out += " · " + a.text("stale")
	}
	return out
}

func (a *App) detail(c *ui.Context, now time.Time) {
	t := c.Theme()
	var selected *Account
	for _, row := range visible(a.Accounts, a.filter) {
		if row.key() == a.selected {
			copy := row
			selected = &copy
			break
		}
	}
	ui.Column(c).Grow(1).FillWidth().Padding(t.Space(5)).Gap(t.Space(4)).Radius(t.Radius * 2).Background(t.Surface).Children(func() {
		if selected == nil {
			ui.Text(c, a.text("select"))
			return
		}
		row := *selected
		ui.Text(c, a.text("details")).TextColor(t.TextMuted)
		ui.Text(c, row.Tool+" / "+row.Name).Bold().FontSize(t.Rem(1.6))
		status := "inactive"
		if row.Active {
			status = "active"
		}
		ui.Text(c, a.text(status)).TextColor(t.TextMuted)
		windows := currentWindows(row, now)
		if len(windows) == 0 {
			ui.Text(c, a.text("noReading")).Bold()
			ui.Text(c, a.text("noReadingHint")).TextColor(t.TextMuted)
			return
		}
		if stale(row, now) || a.loading || a.failed {
			ui.Text(c, a.text("stale")).TextColor(t.Warning).Bold()
		}
		if row.Usage.ObservedAt.IsZero() {
			ui.Text(c, a.text("ageUnknown")).TextColor(t.TextMuted)
		} else {
			ui.Text(c, a.text("age")+": "+duration(now.Sub(row.Usage.ObservedAt))).TextColor(t.TextMuted)
		}
		source := "sourceCache"
		if row.Usage.Source == "local" {
			source = "sourceLocal"
		}
		ui.Text(c, a.text(source)).TextColor(t.TextMuted)
		for index, w := range windows {
			ui.Column(c).Key(fmt.Sprintf("window:%d", index)).FillWidth().Gap(t.Space(2)).Padding(t.Space(4)).Radius(t.Radius).Background(t.Background).Children(func() {
				color := t.Success
				if w.Used >= 80 {
					color = t.Warning
				}
				if w.Used >= 100 {
					color = t.Danger
				}
				if c.Preferences().HighContrast {
					color = t.Text
				}
				ui.Row(c).FillWidth().Children(func() {
					ui.Text(c, windowName(w)).Bold().Grow(1)
					ui.Text(c, fmt.Sprintf("%.0f%% %s", w.Used, a.text("used"))).FontSize(t.Rem(1.4)).Bold().TextColor(color)
				})
				ui.Progress(c, w.Used/100).FillWidth().Label(fmt.Sprintf("%s %.0f%% %s", windowName(w), w.Used, a.text("used")))
				reset := a.text("resetUnknown")
				if !w.ResetsAt.IsZero() {
					reset = a.text("reset") + " " + duration(w.ResetsAt.Sub(now))
				}
				ui.Text(c, reset).TextColor(t.TextMuted)
			})
		}
	})
}
