package overview

import (
	"cmp"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
)

type limitEvent struct {
	account string
	window  Window
	eta     time.Duration
}

func (a *App) limitEvents(now time.Time) []limitEvent {
	var events []limitEvent
	for _, row := range a.visibleAccounts() {
		if !a.currentForecastSample(row, now) {
			continue
		}
		currentUsage := !a.readingStale(row, now) && !row.Usage.ObservedAt.IsZero() && !row.Usage.ObservedAt.After(now)
		for _, w := range currentWindows(row, now) {
			eta := a.remainingForecast(row, w, now)
			if (currentUsage && w.Used == 100) || eta > 0 {
				events = append(events, limitEvent{row.Tool + " / " + row.Name, w, eta})
			}
		}
	}
	slices.SortFunc(events, func(x, y limitEvent) int {
		if order := cmp.Compare(x.eta, y.eta); order != 0 {
			return order
		}
		if x.eta == 0 {
			// Unscheduled resets follow the known reset times.
			if x.window.ResetsAt.IsZero() && !y.window.ResetsAt.IsZero() {
				return 1
			}
			if y.window.ResetsAt.IsZero() && !x.window.ResetsAt.IsZero() {
				return -1
			}
			if order := x.window.ResetsAt.Compare(y.window.ResetsAt); order != 0 {
				return order
			}
		}
		return cmp.Or(cmp.Compare(x.account, y.account), cmp.Compare(x.window.Minutes, y.window.Minutes), cmp.Compare(x.window.ID, y.window.ID))
	})
	return events
}

func (a *App) toggleForecast() {
	a.forecastOpen = !a.forecastOpen
	a.focusTarget = "forecast"
	a.forecastList = ui.ListState{}
}

func (a *App) forecastPanel(c *ui.Context, now time.Time) {
	t := c.Theme()
	events := a.limitEvents(now)
	ui.Column(c.Key("forecast-panel")).FillWidth().Grow(1).Padding(t.Space(1), t.Space(2)).Gap(t.Space(1)).Children(func() {
		ui.Text(c, a.text("forecastOverview")).Role(ui.RoleHeading).Level(2).Bold().FontSize(t.Rem(.88))
		if len(events) == 0 {
			a.forecastList = ui.ListState{}
			if !a.loading && !a.failed && !a.overviewPending {
				ui.Text(c, a.text("forecastEmpty")).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
			}
			return
		}
		a.forecastList.Key = func(i int) any {
			e := events[i]
			return e.account + "/" + windowKey(e.window.ID, e.window.Minutes)
		}
		ui.List(c.Key("events"), &a.forecastList, len(events), func(i int) {
			e := events[i]
			ui.Column(c).FillWidth().Children(func() {
				ui.Text(c, e.account+" · "+windowName(e.window)).FillWidth().FontSize(t.Rem(.78)).TextColor(t.TextMuted)
				value, hint, color := a.forecastEstimateLabel(e.eta), a.text("conditionalPace"), t.Text
				if e.eta == 0 {
					reset := a.text("resetUnknown")
					if !e.window.ResetsAt.IsZero() {
						reset = a.text("reset") + " " + a.reachedCountdown(e.window, now)
					}
					value, hint = "100% · "+reset, a.resetDescription(e.window, now, false)
					color = meterColor(c, e.window, false)
				}
				ui.Text(c, value).FillWidth().FontSize(t.Rem(.85)).Bold().TextColor(color).Description(hint).Tooltip(hint)
			})
		}).FillWidth().Grow(1).Gap(t.Space(1)).Focusable().Label(a.text("forecastEvents"))
	})
}
