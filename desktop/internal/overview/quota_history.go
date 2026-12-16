package overview

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

type quotaOverviewHistory []Forecast

func (history *quotaOverviewHistory) UnmarshalJSON(raw []byte) error {
	*history = nil
	var periods []Forecast
	if strictJSON(raw, &periods) && len(periods) <= 2 {
		*history = periods
	}
	return nil
}

func (history quotaOverviewHistory) through(now time.Time) quotaOverviewHistory {
	seen := map[string]bool{}
	return slices.DeleteFunc(history, func(f Forecast) bool {
		if !(f.ID == "five_hour" && f.Minutes == 300 || f.ID == "seven_day" && f.Minutes == 10080) ||
			len(f.Trend) == 0 || f.Trend[len(f.Trend)-1].at.After(now) || seen[f.ID] {
			return true
		}
		seen[f.ID] = true
		return false
	})
}

func (row Account) usesSavedDetailPoints(now time.Time) bool {
	return row.Usage != nil && row.Usage.Source == "cache" && row.quotaResponseAt(now).IsZero()
}

func (row Account) hasSavedDetailPoint(w Window, now time.Time) bool {
	return row.usesSavedDetailPoints(now) &&
		slices.ContainsFunc(row.QuotaHistory, func(f Forecast) bool { return f.matchesLatestWindow(w) })
}

func (f Forecast) latestReset() time.Time {
	if f.LatestResetsAt.IsZero() {
		return f.ResetsAt
	}
	return f.LatestResetsAt.Time
}

func (f Forecast) matchesLatestWindow(w Window) bool {
	return windowKey(f.ID, f.Minutes) == windowKey(w.ID, w.Minutes) && f.latestReset().Equal(w.ResetsAt) &&
		len(f.Trend) > 0 && f.Trend[len(f.Trend)-1].used == w.Used
}

func (a *App) quotaHistoryDetails(c *ui.Context, row Account, now time.Time, current []Window) {
	if !a.live || !expectsOverviewPeriods(row) {
		return
	}
	periods := slices.Clone(row.QuotaHistory)
	at, verified := row.quotaDetailObservation(now)
	if row.Usage != nil {
		if !at.IsZero() && !at.After(now) {
			for _, w := range row.Usage.Windows {
				key := windowKey(w.ID, w.Minutes)
				shown := slices.ContainsFunc(current, func(other Window) bool { return windowKey(other.ID, other.Minutes) == key })
				if period, ok := row.rememberedPeriod(w.ID); ok && period.supersedesReplay {
					continue
				}
				if !shown && (w.ID == "five_hour" || w.ID == "seven_day") && validQuotaWindow(w) &&
					!slices.ContainsFunc(periods, func(f Forecast) bool { return windowKey(f.ID, f.Minutes) == key }) {
					f := Forecast{ID: w.ID, Minutes: w.Minutes, Trend: forecastTrend{{at: at, used: w.Used}}}
					if verified {
						f.LatestResetsAt.Time = w.ResetsAt
					}
					periods = append(periods, f)
				}
			}
		}
	}
	if len(periods) == 0 && len(current) == 0 {
		ui.Text(c, a.text("forecastHistoryEmpty")).FontSize(c.Theme().Rem(.8)).TextColor(c.Theme().TextMuted)
		return
	}
	resetTolerance := quotaResetTolerance(row)
	for _, f := range periods {
		w := Window{ID: f.ID, Minutes: f.Minutes}
		key := windowKey(w.ID, w.Minutes)
		// The card or the chart already shows this segment; a chart carries its estimate.
		if a.savedSegmentPlacement(row, f, current, at, now) != savedListed {
			continue
		}
		// ResetsAt can be an earlier bound for the estimate.
		w.ResetsAt = f.LatestResetsAt.Time
		if w.ResetsAt.IsZero() && row.usesSavedDetailPoints(now) {
			if i := slices.IndexFunc(row.Usage.Windows, f.matchesLatestWindow); i >= 0 {
				w = row.Usage.Windows[i]
			}
		}
		if !w.ResetsAt.IsZero() && !f.ResetsAt.IsZero() {
			if delta := w.ResetsAt.Sub(f.ResetsAt); delta < 0 || delta > resetTolerance {
				w.ResetsAt = time.Time{}
			}
		}
		a.quotaHistoryPeriod(c.Key("history:"+key), w, f, verifiedQuotaChartPeriod(w, f.Trend), true)
	}
}

// currentCardCovers reports whether the period card already shows f: a live
// trend for its window, or the same single observation as its dated point.
func (a *App) currentCardCovers(row Account, f Forecast, current []Window, at, now time.Time) bool {
	key := windowKey(f.ID, f.Minutes)
	return slices.ContainsFunc(current, func(shown Window) bool {
		if windowKey(shown.ID, shown.Minutes) != key {
			return false
		}
		return len(a.currentQuotaTrend(row, shown, now)) > 0 ||
			!row.hasSavedDetailPoint(shown, now) && len(f.Trend) == 1 && f.Trend[0].at.Equal(at) && f.Trend[0].used == shown.Used
	})
}

// quotaResetTolerance is how far a saved reset may move and stay the same
// period; the CLI's projection uses the same tolerance.
func quotaResetTolerance(row Account) time.Duration {
	if row.Tool == "claude" {
		return time.Second
	}
	return 0
}

// displayedResetTolerance is quotaResetTolerance between a displayed window and
// a saved series. A Claude local reading shows statusline resets, which are
// compared with provider ones within the CLI's statusline reset tolerance
// (PRODUCT.md § Early provider resets).
func displayedResetTolerance(row Account) time.Duration {
	if row.Tool == "claude" && row.Usage != nil && row.Usage.Source == "local" {
		return 1500 * time.Millisecond
	}
	return quotaResetTolerance(row)
}

// withinResetTolerance reports whether a displayed window's reset and a saved
// series' reset name the same period.
func withinResetTolerance(row Account, x, y time.Time) bool {
	tolerance, delta := displayedResetTolerance(row), x.Sub(y)
	return delta >= -tolerance && delta <= tolerance
}

// savedPlacement is where account details show a saved segment.
type savedPlacement int

const (
	// savedListed draws the segment on its own line.
	savedListed savedPlacement = iota
	// savedCovered leaves it to the period card, which already shows it.
	savedCovered
	// savedCharted leaves it to the reset-period chart, with its estimate under it.
	savedCharted
)

// savedSegmentPlacement decides where the detail shows f. The chart takes it
// only when it plots f's window and f ends in the chart's reset period.
func (a *App) savedSegmentPlacement(row Account, f Forecast, current []Window, at, now time.Time) savedPlacement {
	if a.currentCardCovers(row, f, current, at, now) {
		return savedCovered
	}
	key := windowKey(f.ID, f.Minutes)
	i := slices.IndexFunc(current, func(shown Window) bool { return windowKey(shown.ID, shown.Minutes) == key })
	if i < 0 {
		return savedListed
	}
	if _, ok := a.quotaPeriodFor(row, current[i]); !ok {
		return savedListed
	}
	if reset := f.latestReset(); !reset.IsZero() && withinResetTolerance(row, reset, current[i].ResetsAt) {
		return savedCharted
	}
	return savedListed
}

// savedEstimate is a saved segment's estimate at its last observation.
type savedEstimate struct{ text, description string }

func (a *App) savedEstimateOf(f Forecast) savedEstimate {
	return savedEstimate{a.historicalQuotaEstimate(f, f.Trend[len(f.Trend)-1].at), a.quotaHistoryDescription(f)}
}

// chartedSavedEstimates gives, by window key, the estimate of each saved segment
// that the reset-period chart takes over from the detail's saved lines.
func (a *App) chartedSavedEstimates(row Account, current []Window, now time.Time) map[string]savedEstimate {
	if !a.live || !expectsOverviewPeriods(row) {
		return nil
	}
	at, _ := row.quotaDetailObservation(now)
	var estimates map[string]savedEstimate
	for _, f := range row.QuotaHistory {
		if len(f.Trend) == 0 || a.savedSegmentPlacement(row, f, current, at, now) != savedCharted {
			continue
		}
		if estimates == nil {
			estimates = map[string]savedEstimate{}
		}
		estimates[windowKey(f.ID, f.Minutes)] = a.savedEstimateOf(f)
	}
	return estimates
}

func (a *App) savedQuotaOutlook(c *ui.Context) {
	if !a.live {
		return
	}
	rows := slices.DeleteFunc(a.visibleAccounts(), func(row Account) bool { return len(row.QuotaHistory) == 0 })
	if len(rows) == 0 {
		return
	}
	t := c.Theme()
	ui.Text(c, a.text("forecastHistoryTitle")).Role(ui.RoleHeading).Level(3).FontSize(t.Rem(.85)).TextColor(t.TextMuted)
	ui.Scroll(c.Key("saved-quota-outlook")).FillWidth().Grow(1).Children(func() {
		for _, row := range rows {
			key := forecastSavedPrefix + row.key()
			button := ui.ButtonBase(c.Key(key)).FillWidth().Padding(t.Space(1.5)).Radius(t.Radius).Background(t.Surface).
				Label(strings.Replace(row.key(), "/", " / ", 1)).Description(a.savedQuotaSummary(row)+a.separator()+a.text("forecastOpenAccount")).
				FocusBind(&a.focusTarget, key).OnClick(func() {
				a.openForecastDetail(forecastDetailRoute{account: row.key(), event: key})
			})
			if button.Hovered() {
				button.Background(t.SurfaceHover)
			}
			sharedAt, shared := sharedHistoryRecordedAt(row.QuotaHistory)
			button.Children(func() {
				ui.Column(c).FillWidth().Gap(t.Space(.75)).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(t.Space(1)).Children(func() {
						toolIdentity(c, row.Tool)
						ui.Text(c, row.Name).Bold().FontSize(t.Rem(.85)).Grow(1)
						if shared {
							ui.Text(c, fmt.Sprintf(a.text("forecastHistoryRecorded"), quotaPeriodTime(sharedAt))).
								FontSize(t.Rem(.75)).TextColor(t.TextMuted)
						}
					})
					for _, entry := range row.QuotaHistory {
						w := Window{ID: entry.ID, Minutes: entry.Minutes}
						a.quotaHistoryPeriod(c.Key(entry.ID), w, entry, quotaChartSpan{}, !shared)
					}
				})
			})
		}
	})
}

// savedQuotaSummary gives each saved period's usage, estimate, recording time and
// trend for the card's accessible description, which replaces its inner texts.
func (a *App) savedQuotaSummary(row Account) string {
	parts := make([]string, 0, len(row.QuotaHistory))
	for _, entry := range row.QuotaHistory {
		if len(entry.Trend) == 0 {
			continue
		}
		last := entry.Trend[len(entry.Trend)-1]
		label := a.windowName(Window{ID: entry.ID, Minutes: entry.Minutes}) + a.separator() + usagePercent(last.used) + " " + a.text("used")
		parts = append(parts, strings.Join([]string{
			label, a.historicalQuotaEstimate(entry, last.at),
			fmt.Sprintf(a.text("forecastHistoryRecorded"), quotaPeriodTime(last.at)), a.quotaHistoryDescription(entry),
		}, a.separator()))
	}
	return strings.Join(parts, "; ")
}

// savedOutlookCardShown reports whether the saved Outlook draws this card now.
func (a *App) savedOutlookCardShown(event string, events []limitEvent) bool {
	return a.live && len(events) == 0 && slices.ContainsFunc(a.visibleAccounts(), func(row Account) bool {
		return len(row.QuotaHistory) != 0 && forecastSavedPrefix+row.key() == event
	})
}

func isSavedForecastEvent(event string) bool { return strings.HasPrefix(event, forecastSavedPrefix) }

func (a *App) quotaHistoryDescription(f Forecast) string {
	hint := a.quotaTrendHint(f.Trend)
	if hint == "" {
		hint = a.text("forecastHistoryOne")
	}
	return a.joinParts(a.exactMinuteTime(f.Trend[len(f.Trend)-1].at), hint)
}

// sharedHistoryRecordedAt gives the recording minute every saved period ends at,
// so the Outlook card can show it once.
func sharedHistoryRecordedAt(history quotaOverviewHistory) (time.Time, bool) {
	var at time.Time
	for i, f := range history {
		if len(f.Trend) == 0 {
			return time.Time{}, false
		}
		last := f.Trend[len(f.Trend)-1].at.Truncate(time.Minute)
		if i > 0 && !last.Equal(at) {
			return time.Time{}, false
		}
		at = last
	}
	return at, len(history) > 0
}

// quotaHistoryPeriod draws one saved segment; recorded is false when the
// Outlook card already shows its recording time.
func (a *App) quotaHistoryPeriod(c *ui.Context, w Window, f Forecast, guide quotaChartSpan, recorded bool) {
	t := c.Theme()
	last := f.Trend[len(f.Trend)-1]
	timeLabel := a.exactMinuteTime(last.at)
	estimate := a.savedEstimateOf(f)
	chartDescription := a.quotaChartDescription(estimate.description, guide)
	ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(1)).Children(func() {
		group := ui.Row(c).AlignItems(ui.Center).Gap(t.Space(.75)).Tooltip(chartDescription)
		group.Children(func() {
			label := a.joinParts(a.windowName(w), usagePercent(last.used)+" "+a.text("used"))
			ui.Text(c, label).Bold().FontSize(t.Rem(.85)).Description(chartDescription)
			quotaSparkline(c, f.Trend, true, guide)
		})
		ui.Text(c, estimate.text).FontSize(t.Rem(.8)).TextColor(t.TextMuted).Tooltip(estimate.description)
		if recorded {
			ui.Text(c, fmt.Sprintf(a.text("forecastHistoryRecorded"), quotaPeriodTime(last.at))).
				FontSize(t.Rem(.75)).TextColor(t.TextMuted).Description(timeLabel)
		}
	})
}

func (a *App) historicalQuotaEstimate(f Forecast, at time.Time) string {
	if len(f.Trend) < 2 {
		return a.text("forecastHistoryOne")
	}
	if f.State == "numeric" && f.SecondsToLimit != nil && *f.SecondsToLimit > 0 && *f.SecondsToLimit <= math.MaxInt64/int64(time.Second) {
		eta := time.Duration(*f.SecondsToLimit) * time.Second
		if eta < f.ResetsAt.Sub(at) {
			return fmt.Sprintf(a.text("forecastHistoryReference"), a.forecastEstimateLabel(eta))
		}
	}
	if rough, _ := a.roughQuotaOutlook(f.Trend, f, at); rough != "" {
		return fmt.Sprintf(a.text("forecastHistoryReference"), rough)
	}
	if f.Trend[0].used == f.Trend[len(f.Trend)-1].used && f.State != "reached" {
		return a.text("forecastFlatCompact")
	}
	switch f.State {
	case "reset_first", "reached":
		return fmt.Sprintf(a.text("forecastHistoryReference"), a.text("forecast_"+f.State))
	case "missing_reset", "unstable":
		return a.text("forecast_" + f.State)
	default:
		return a.text("forecast_insufficient_history")
	}
}
