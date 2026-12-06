package overview

import (
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
)

// A recorded period is display evidence only. Keep it out of Usage, ETA
// calculations and reads that use the latest measurement to choose an account.
type rememberedQuotaPeriod struct {
	Window
	at time.Time
}

func claudeQuotaObservation(row Account, now time.Time) time.Time {
	if row.Usage != nil && row.Usage.Source == "local" {
		return row.Usage.displayObservationTime()
	}
	return row.quotaResponseAt(now)
}

func rememberClaudePeriods(row, prior Account, now time.Time) []rememberedQuotaPeriod {
	if row.Tool != "claude" || row.Name == "" || row.QuotaGeneration.IsZero() || row.QuotaState == "credential_changed" || row.QuotaState == "clock_reversed" {
		return nil
	}
	matchingRegistration := row.key() == prior.key() && row.QuotaGeneration.Equal(prior.QuotaGeneration.Time) &&
		row.SharedConfigLoginAt.Equal(prior.SharedConfigLoginAt) && prior.QuotaState != "credential_changed" && prior.QuotaState != "clock_reversed"
	previousAt := claudeQuotaObservation(prior, now)
	currentAt := claudeQuotaObservation(row, now)
	var periods []rememberedQuotaPeriod
	for _, id := range []string{"five_hour", "seven_day"} {
		var latest rememberedQuotaPeriod
		consider := func(w Window, at time.Time) {
			const retention = 7 * 24 * time.Hour
			if w.ID == id && validQuotaWindow(w) && !w.ResetsAt.IsZero() && at.After(latest.at) &&
				!at.Before(row.QuotaGeneration.Time) && !at.After(now) && now.Sub(at) <= retention {
				latest = rememberedQuotaPeriod{Window: w, at: at}
			}
		}
		if matchingRegistration {
			for _, previous := range prior.rememberedPeriods {
				consider(previous.Window, previous.at)
			}
			if !previousAt.IsZero() {
				for _, w := range prior.Usage.Windows {
					consider(w, previousAt)
				}
			}
		}
		// The CLI projects history for this account's current registration.
		for _, h := range row.QuotaHistory {
			if len(h.Trend) != 0 {
				last := h.Trend[len(h.Trend)-1]
				consider(Window{ID: h.ID, Minutes: h.Minutes, Used: last.used, ResetsAt: h.LatestResetsAt.Time}, last.at)
			}
		}
		present := row.Usage != nil && slices.ContainsFunc(row.Usage.Windows, func(w Window) bool { return w.ID == id })
		if !latest.at.IsZero() && (!present || latest.at.After(currentAt)) {
			periods = append(periods, latest)
		}
	}
	return periods
}

func (row Account) rememberedPeriod(id string) (rememberedQuotaPeriod, bool) {
	for _, period := range row.rememberedPeriods {
		if period.ID == id {
			return period, true
		}
	}
	return rememberedQuotaPeriod{}, false
}

func (a *App) rememberedQuotaDescription(period rememberedQuotaPeriod) string {
	return a.previousWindowText(period.Window) + " · " + a.text("observed") + " " + a.fullResetTime(period.at)
}

func (a *App) previousQuotaLabel(at time.Time) string {
	label := a.text("previousReading")
	if !at.IsZero() {
		label += " " + at.Local().Format("01/02 15:04")
	}
	return label
}

func (a *App) rememberedQuotaMeter(c *ui.Context, row Account, period rememberedQuotaPeriod, now time.Time) {
	t := c.Theme()
	help := a.rememberedQuotaDescription(period)
	ui.Column(c).FillWidth().MinWidth(0).Gap(t.Space(.5)).Tooltip(help).Children(func() {
		if !period.ResetsAt.After(now) {
			a.overviewResetMeter(c, period.Window, "", "")
		} else {
			ui.Column(c).FillWidth().MinWidth(0).Gap(t.Space(.25)).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(.5)).TextColor(t.TextMuted).Children(func() {
					ui.Text(c, windowName(period.Window)).Grow(1).MinWidth(0).SingleLine().FontSize(t.Rem(.85))
					ui.Icon(c, actionIcons["clock"]).Size(t.Rem(.75), t.Rem(.75)).AccessHidden(true).Shrink(0)
					ui.Text(c, usagePercent(period.Used)).SingleLine().Shrink(0).FontSize(t.Rem(.85)).Description(help)
				})
				a.meter(c, row, period.Window, true).Height(t.Space(.75)).Radius(t.Space(.375)).AccessHidden(true)
			})
		}
		ui.Text(c, a.previousQuotaLabel(period.at)).FillWidth().MinWidth(0).FontSize(t.Rem(.75)).TextColor(t.TextMuted)
	})
}
