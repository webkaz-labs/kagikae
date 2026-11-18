package overview

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
)

func (a *App) collectionStatus() string {
	text := a.text("collection_" + a.collectionState)
	if a.collectionWarning {
		text += " · " + a.text("collectionWarning")
	}
	return text
}

func (a *App) quotaDetail(c *ui.Context, row Account, now time.Time) {
	if row.QuotaState == "" && !a.live {
		return
	}
	t := c.Theme()
	old := a.readingStale(row, now)
	windows := currentWindows(row, now)
	priority := func(w Window) time.Duration {
		if !old && w.Used >= 100 {
			return 0
		}
		if remaining := a.remainingForecast(row, w, now); remaining > 0 {
			return remaining
		}
		return math.MaxInt64
	}
	slices.SortStableFunc(windows, func(x, y Window) int { return cmp.Compare(priority(x), priority(y)) })
	for _, w := range windows {
		ui.Column(c).FillWidth().Gap(t.Space(.5)).Padding(t.Space(1.5)).Background(t.Background).Radius(t.Radius).Children(func() {
			used := fmt.Sprintf("%.0f%%", w.Used)
			if old {
				used = a.text("previous") + used
			}
			ui.Row(c).FillWidth().Wrap().Gap(t.Space(2)).Children(func() {
				ui.Text(c, windowName(w)+" · "+used).Bold().FontSize(t.Rem(.85)).TextColor(meterColor(c, w, old))
				if row.QuotaState == "" {
					return
				}
				reason := a.forecastExplanation(row, w, now)
				if w.Used >= 100 && row.QuotaState == "sampled" {
					reason = a.text("forecast_reached")
				}
				label := ui.Text(c, reason).FontSize(t.Rem(.8)).TextColor(t.Text)
				if a.remainingForecast(row, w, now) > 0 {
					label.Description(a.text("conditionalPace")).Tooltip(a.text("conditionalPace"))
				}
			})
			reset := a.text("resetUnknown")
			if !w.ResetsAt.IsZero() {
				key := "reset"
				if old {
					key = "recordedReset"
				}
				reset = a.text(key) + " " + duration(w.ResetsAt.Sub(now)) + " · " + w.ResetsAt.Local().Format("01/02 ") + a.localWeekday(w.ResetsAt) + w.ResetsAt.Local().Format(" 15:04")
			}
			resetDetails := a.resetDescription(w, now, old)
			ui.Text(c, reset).FontSize(t.Rem(.75)).TextColor(t.TextMuted).Description(resetDetails).Tooltip(resetDetails)
		})
	}
	if row.QuotaState == "" {
		return
	}
	if len(windows) > 0 {
		ui.Text(c, a.text("conditionalPace")).FontSize(t.Rem(.75)).TextColor(t.TextMuted)
	}
	if row.Usage != nil && row.Usage.Observation != nil {
		o := row.Usage.Observation
		if o.TimeBasis == "client_response" && !o.At.IsZero() {
			ui.Text(c, a.text("clientResponseTime")+": "+o.At.Local().Format("2006-01-02 15:04:05 MST (UTC-07:00)")).FontSize(t.Rem(.75)).TextColor(t.TextMuted)
		} else {
			ui.Text(c, a.text("responseTimeUnknown")).FontSize(t.Rem(.75)).TextColor(t.TextMuted)
		}
	}
	if row.GlobalMode == "unknown" {
		ui.Text(c, a.text("selectionUnknown")).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
	}
	if row.GlobalMode == "isolated" {
		ui.Text(c, a.text("isolatedGlobal")+": "+row.IsolatedAccount).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
	}
}

func globalMarked(row Account) bool {
	return row.Active || row.GlobalMode == "isolated" && row.IsolatedAccount == row.Name
}
