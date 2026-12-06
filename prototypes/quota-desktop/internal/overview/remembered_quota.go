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

func (a *App) rememberedQuotaDescription(period rememberedQuotaPeriod, now time.Time) string {
	description := a.previousWindowText(period.Window) + " · " + a.text("observed") + " " + a.fullResetTime(period.at)
	if period.ResetsAt.After(now) {
		description += " · " + duration(period.ResetsAt.Sub(now))
	}
	return description
}

func (a *App) rememberedQuotaMeter(c *ui.Context, row Account, period rememberedQuotaPeriod, now time.Time) {
	t := c.Theme()
	help := a.rememberedQuotaDescription(period, now)
	if period.Used >= 100 && period.ResetsAt.After(now) {
		a.overviewReachedMeter(c, period.Window, true, help)
		return
	}
	ui.Column(c).FillWidth().MinWidth(0).Gap(t.Space(.25)).Tooltip(help).Children(func() {
		if !period.ResetsAt.After(now) {
			a.overviewResetMeter(c, period.Window, a.nextWeeklyResetHint(row, period.Window, now))
			return
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(.5)).TextColor(t.TextMuted).Children(func() {
			ui.Text(c, windowName(period.Window)).SingleLine().Shrink(0).FontSize(t.Rem(.85))
			a.overviewResetCountdown(c, period.ResetsAt.Sub(now), help)
			ui.Text(c, usagePercent(period.Used)).SingleLine().Shrink(0).FontSize(t.Rem(.85)).Description(help)
		})
		a.meter(c, row, period.Window, true).Height(t.Space(.75)).Radius(t.Space(.375)).AccessHidden(true)
	})
}
