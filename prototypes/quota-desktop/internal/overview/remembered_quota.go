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
	at            time.Time
	selectedByCLI bool
}

const rememberedQuotaRetention = 7 * 24 * time.Hour

func (p rememberedQuotaPeriod) visibleAt(now time.Time) bool {
	return !p.selectedByCLI || !p.at.After(now) && now.Sub(p.at) < rememberedQuotaRetention
}

type quotaPreviousPeriod struct {
	Window     Window    `json:"window"`
	ObservedAt time.Time `json:"observed_at"`
}

type quotaPreviousPeriods []quotaPreviousPeriod

func (periods *quotaPreviousPeriods) UnmarshalJSON(raw []byte) error {
	*periods = nil
	var decoded []quotaPreviousPeriod
	if strictJSON(raw, &decoded) && len(decoded) <= 2 {
		*periods = decoded
	}
	return nil
}

func (periods quotaPreviousPeriods) checked(tool string, generation time.Time, usage *Reading, now time.Time, projected bool) quotaPreviousPeriods {
	if tool != "claude" || generation.IsZero() || generation.After(now) {
		return nil
	}
	var fallback *statuslineFallback
	if usage != nil {
		fallback = usage.StatuslineFallback
	}
	for i, p := range periods {
		w, at := p.Window, p.ObservedAt
		if !(w.ID == "five_hour" && w.Minutes == 300 || w.ID == "seven_day" && w.Minutes == 10080) ||
			!validQuotaWindow(w) || at.IsZero() || at.Before(generation) || at.After(now) || !projected && w.ResetsAt.IsZero() ||
			now.Sub(at) >= rememberedQuotaRetention ||
			slices.ContainsFunc(periods[:i], func(prior quotaPreviousPeriod) bool { return prior.Window.ID == w.ID }) ||
			usage.conflictReset(w.ID).After(now) || fallback.openAt(now) && fallback.matches(w.ID) ||
			usage != nil && slices.ContainsFunc(usage.Windows, func(primary Window) bool { return primary.ID == w.ID }) {
			return nil
		}
	}
	return periods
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
	selected := row.QuotaPreviousPeriods.checked(row.Tool, row.QuotaGeneration.Time, row.Usage, now, row.QuotaPreviousPeriodsProjected)
	hasPreviousSelection := slices.ContainsFunc(selected, func(p quotaPreviousPeriod) bool {
		return p.Window.ResetsAt.After(p.ObservedAt)
	})
	var periods []rememberedQuotaPeriod
	for _, id := range []string{"five_hour", "seven_day"} {
		var latest rememberedQuotaPeriod
		if i := slices.IndexFunc(selected, func(p quotaPreviousPeriod) bool { return p.Window.ID == id }); i >= 0 {
			p := selected[i]
			latest = rememberedQuotaPeriod{Window: p.Window, at: p.ObservedAt, selectedByCLI: true}
			if p.Window.ResetsAt.After(p.ObservedAt) {
				periods = append(periods, latest)
				continue
			}
		}
		if latest.ResetsAt.IsZero() && !row.Usage.conflictReset(id).IsZero() {
			continue
		}
		var window Window
		if row.Usage != nil {
			for _, w := range row.Usage.Windows {
				if w.ID == id {
					window = w
					break
				}
			}
		}
		present := window.ID != ""
		var fallback *statuslineFallback
		if row.Usage != nil {
			fallback = row.Usage.StatuslineFallback
		}
		hasFallback := fallback.matches(id) && (latest.at.IsZero() || fallback.openAt(now))
		if hasFallback && (fallback.Window.ResetsAt.IsZero() || fallback.Window.ResetsAt.After(now)) {
			continue
		}
		covered := present || hasFallback
		if hasPreviousSelection && covered {
			continue
		}
		verifiedReplay := present && row.Usage.PreviousVerified
		consider := func(w Window, at time.Time) {
			if w.ID == id && validQuotaWindow(w) && at.After(latest.at) &&
				!at.Before(row.QuotaGeneration.Time) && !at.After(now) && now.Sub(at) < rememberedQuotaRetention &&
				(!verifiedReplay || w.ResetsAt.Sub(window.ResetsAt) > time.Second) {
				latest = rememberedQuotaPeriod{Window: w, at: at}
			}
		}
		if matchingRegistration {
			if prior.Usage != nil && prior.Usage.StatuslineFallback != nil && !prior.Usage.StatuslineFallback.PriorCallback {
				f := prior.Usage.StatuslineFallback
				consider(f.Window, f.ObservedAt)
			}
			for _, previous := range prior.rememberedPeriods {
				if !previous.selectedByCLI || !covered {
					consider(previous.Window, previous.at)
				}
			}
			if !previousAt.IsZero() {
				for _, w := range prior.Usage.Windows {
					consider(w, previousAt)
				}
			}
		}
		recordedReplay := present && row.Usage.Source == "cache" && row.Usage.hasLocalQuotaProvenance() &&
			!row.Usage.ObservedAt.IsZero() && !row.Usage.ObservedAt.After(now)
		// A new CLI already reconciled stored readings for a missing period.
		// A retained or replayed primary can still need the older UI path.
		if !row.QuotaPreviousPeriodsProjected || selected == nil || covered {
			for _, h := range row.QuotaHistory {
				if h.ID == id && len(h.Trend) != 0 {
					last := h.Trend[len(h.Trend)-1]
					if recordedReplay && (!last.at.After(row.Usage.ObservedAt) || h.matchesLatestWindow(window)) {
						continue
					}
					consider(Window{ID: h.ID, Minutes: h.Minutes, Used: last.used, ResetsAt: h.latestReset()}, last.at)
				}
			}
		}
		periodAt := currentAt
		if recordedReplay || verifiedReplay {
			periodAt = row.Usage.ObservedAt
			// A replay of the same measurement can lose receipt precision on the wire.
			if latest.Used == window.Used && latest.ResetsAt.Equal(window.ResetsAt) &&
				latest.at.Truncate(time.Second).Equal(periodAt) {
				periodAt = latest.at
			}
		}
		if hasFallback {
			present, periodAt = true, fallback.ObservedAt
		}
		if !latest.ResetsAt.IsZero() && (!present || latest.at.After(periodAt)) {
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
	observed := a.text("observed") + " " + a.fullResetTime(period.at)
	if !period.ResetsAt.After(period.at) {
		return a.text("quotaResetElapsed") + " " + a.fullResetTime(period.ResetsAt) + " · " + observed
	}
	description := a.previousWindowText(period.Window) + " · " + observed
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

// Keep a display-only local window out of provider forecasts and response history.
func (row Account) statuslinePeriod() *statuslineFallback {
	if row.Usage == nil || row.Usage.StatuslineFallback == nil {
		return nil
	}
	f := row.Usage.StatuslineFallback
	if _, superseded := row.rememberedPeriod(f.Window.ID); superseded {
		return nil
	}
	return f
}

func (row Account) openStatuslinePeriod(now time.Time) *statuslineFallback {
	f := row.statuslinePeriod()
	if !f.openAt(now) {
		return nil
	}
	return f
}

func (f *statuslineFallback) openAt(now time.Time) bool {
	return f != nil && (!f.PriorCallback || f.Window.ResetsAt.After(now))
}

func (f *statuslineFallback) matches(id string) bool { return f != nil && f.Window.ID == id }

func (f *statuslineFallback) localAccount(row Account) Account {
	return Account{Tool: row.Tool, Name: row.Name, Usage: &Reading{
		Source: "local", ObservedAt: f.ObservedAt, Windows: []Window{f.Window},
		Observation: &Observation{Delivery: "local_file", TimeBasis: "unknown"},
		fromWatch:   row.QuotaState != "",
	}}
}

func (a *App) statuslinePeriodDescription(f *statuslineFallback) string {
	return windowName(f.Window) + " " + usagePercent(f.Window.Used) + " · " + a.text("sourceLocal") + " · " + a.fullResetTime(f.ObservedAt)
}
