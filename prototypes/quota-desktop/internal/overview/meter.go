package overview

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
)

func (a *App) readingStale(row Account, now time.Time) bool {
	if a.switchApplying || a.collectionState == "switchPaused" || (a.live && a.collectionState == "starting") || a.loading || a.failed || (row.QuotaState != "" && a.quotaStopped()) {
		return true
	}
	if !stale(row, now) {
		return false
	}
	reading := row.Usage
	// An elapsed sibling window prompts a refresh without expiring another window.
	watchSample := a.collectionState == "collecting" && row.QuotaState == "sampled"
	localReading := a.localQuotaOnly() && reading.hasLocalQuotaProvenance()
	freshSample := a.live && (watchSample || localReading) &&
		reading != nil && !reading.ObservedAt.IsZero() && !now.Before(reading.ObservedAt) && !readingTooOld(reading, now)
	return !freshSample || len(currentWindows(row, now)) == 0
}

// Use the reading's own time. Snapshot publication and client response times
// describe different events, especially when a collector replays a cache.
func (a *App) quotaRowUpdate(row Account, now time.Time) string {
	if !a.live {
		return ""
	}
	hasReading := row.Usage != nil && len(row.Usage.Windows) > 0
	providerWatch := !a.localQuotaOnly()
	var state string
	switch {
	case row.RequestAuthentication == quotaRequestAuthRejected:
		state = a.text("quotaRowAuthRejected")
	case row.QuotaState == "pending" && !a.failed && !a.loading && (a.collectionState == "starting" || a.collectionState == "collecting"):
		state = a.text("quotaRowPending")
	case row.QuotaState == "request_failed":
		state = a.text("quotaRowFailed")
	case providerWatch && row.QuotaState == "unavailable":
		state = a.text("quotaRowUnavailable")
	case providerWatch && row.QuotaState == "cache_replay":
		state = a.text("quotaRowReplay")
	case a.loading && hasReading:
		state = a.text("quotaRowRefreshing")
	case a.failed && hasReading:
		state = a.text("quotaRowRefreshFailed")
	default:
		if !a.readingStale(row, now) || len(currentWindows(row, now)) == 0 {
			return ""
		}
	}
	if row.Usage == nil || row.Usage.ObservedAt.IsZero() {
		return state
	}
	if state != "" {
		state += " · "
	}
	return state + a.quotaEvidenceTime(row.Usage, "01/02 15:04")
}

func (a *App) quotaEvidenceTime(reading *Reading, layout string) string {
	key := "quotaRowReadingTime"
	if reading.Source == "local" {
		key = "quotaFileUpdated"
	}
	return a.text(key) + " " + reading.ObservedAt.Local().Format(layout)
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

func usagePercent(used float64) string {
	if used >= 99.5 && used < 100 {
		return "<100%"
	}
	return fmt.Sprintf("%.0f%%", used)
}

func (a *App) meter(c *ui.Context, row Account, w Window, old bool) {
	value := usagePercent(w.Used) + " " + a.text("used")
	label := row.key() + " " + windowName(w) + " " + value
	bar := ui.Progress(c, w.Used/100).FillWidth().TextColor(meterColor(c, w, old)).
		Background(c.Theme().Border).Label(label).Value(value).IgnoreInput(true)
	if old {
		bar.Description(a.text("stale"))
	}
}

func (a *App) accountMeters(c *ui.Context, row Account, now time.Time) {
	t := c.Theme()
	windows := currentWindows(row, now)
	old := a.readingStale(row, now)
	if len(windows) == 0 {
		if len(pastWindows(row, now)) > 0 {
			description := a.previousDescription(row, now)
			ui.Text(c, a.summary(row, now)).FillWidth().SingleLine().FontSize(t.Rem(.8)).TextColor(t.TextMuted).Description(description).Tooltip(description)
			return
		}
		ui.Column(c).FillWidth().Gap(t.Space(1)).Padding(t.Space(.5)).Radius(t.Radius).Background(t.Surface).TextColor(t.TextMuted).Children(func() {
			ui.Text(c, a.text("noReading")).FontSize(t.Rem(.85))
			ui.Box(c).FillWidth().Height(t.Space(1.5)).Radius(t.Space(.75)).Background(ui.Transparent).Border(1, t.TextMuted).
				Role(ui.RoleImage).Label(row.key() + " " + a.text("unknown")).Description(a.text("noReadingHint")).IgnoreInput(true)
		})
		return
	}
	columns := min(2, len(windows))
	if c.Preferences().TextScale > 1 {
		columns = 1
	}
	ui.Grid(c).FillWidth().Columns(columns).AlignItems(ui.Start).Gap(t.Space(1)).Children(func() {
		for _, w := range windows {
			ui.Column(c).FillWidth().MinWidth(0).Gap(t.Space(1)).Padding(t.Space(.5)).Radius(t.Radius).Background(t.Surface).TextColor(t.Text).Children(func() {
				header := ui.Row(c).FillWidth().Gap(t.Space(1))
				if w.Used >= 100 {
					header.Gap(t.Space(.5))
				}
				header.Children(func() {
					if estimate := a.numericForecast(row, w, now); estimate != "" {
						ui.Text(c, windowName(w)).FontSize(t.Rem(.68)).TextColor(t.TextMuted)
						background := t.Accent.Alpha(.12)
						if c.Preferences().HighContrast {
							background = t.SurfaceHover
						}
						ui.Text(c, estimate).Grow(1).MinWidth(0).Bold().FontSize(t.Rem(.82)).Padding(1, 3).Radius(3).TextColor(t.Text).Background(background).Description(a.text("conditionalPace")).Tooltip(a.text("conditionalPace"))
					} else {
						heading := windowName(w)
						size := t.Rem(.8)
						if w.Used >= 100 {
							heading += " " + a.text("resetHeading")
							size = t.Rem(.75)
						} else if !old && !a.localQuotaOnly() && a.currentForecastSample(row, now) {
							f := windowForecast(row, w)
							if f.State == "insufficient_history" && f.Basis == "client_response" && !w.ResetsAt.IsZero() && f.ResetsAt.Equal(w.ResetsAt) {
								heading += " " + a.text("forecastWarmupCompact")
							}
						}
						label := ui.Text(c, heading).Grow(1).MinWidth(0).FontSize(size)
						if w.Used < 100 {
							label.SingleLine()
						}
						if w.Used < 100 && a.live && !a.localQuotaOnly() && row.QuotaState != "" {
							reason := a.text("limitEstimate") + " · " + a.forecastUnavailableReason(row, w)
							label.Tooltip(reason).Description(reason)
						}
					}
					if old && w.Used < 100 {
						ui.Text(c, a.text("staleCompact")).FontSize(t.Rem(.65)).Shrink(0).TextColor(t.TextMuted).Description(a.text("stale"))
					}
					used := usagePercent(w.Used)
					if old && w.Used >= 100 {
						used = a.text("previous") + used
					}
					ui.Text(c, used).Bold().FontSize(t.Rem(.85)).TextColor(meterColor(c, w, old))
				})
				if w.Used < 100 {
					a.meter(c, row, w, old)
				}
				resetLabel := "reset"
				if old {
					resetLabel = "recordedResetCompact"
				}
				weekday := a.localWeekday(w.ResetsAt)
				description := a.resetDescription(w, now, old)
				if w.Used >= 100 {
					ui.Row(c).FillWidth().Gap(t.Space(.25)).Description(description).Tooltip(description).Children(func() {
						if w.ResetsAt.IsZero() {
							ui.Text(c, a.text("resetUnknown")).Bold().FontSize(t.Rem(.85)).TextColor(t.TextMuted)
							return
						}
						ui.Text(c, a.reachedCountdown(w, now, false)).Bold().FontSize(t.Rem(.85)).Shrink(0).TextColor(meterColor(c, w, old))
					})
				} else {
					reset := a.text("resetUnknown")
					if !w.ResetsAt.IsZero() {
						moment := fmt.Sprintf(a.text("resetMoment"), weekday)
						reset = a.text(resetLabel) + " " + duration(w.ResetsAt.Sub(now)) + moment
					}
					ui.Text(c, reset).FontSize(t.Rem(.65)).TextColor(t.TextMuted).Description(description).Tooltip(description)
				}
			})
		}
	})
}

func (a *App) reachedCountdown(w Window, now time.Time, showDate bool) string {
	reset := w.ResetsAt.Local()
	moment := a.localWeekday(reset) + " " + reset.Format("15:04")
	if showDate {
		moment = reset.Format("01/02") + " " + moment
	}
	return duration(reset.Sub(now)) + fmt.Sprintf(a.text("resetMoment"), moment)
}

func (a *App) resetDescription(w Window, now time.Time, old bool) string {
	if w.ResetsAt.IsZero() {
		return a.text("resetUnknown")
	}
	label := "reset"
	if old {
		label = "recordedReset"
	}
	return a.text(label) + " " + duration(w.ResetsAt.Sub(now)) + "; " + w.ResetsAt.Local().Format("2006-01-02 15:04 MST (UTC-07:00)")
}

func (a *App) localWeekday(instant time.Time) string {
	local := instant.Local()
	if a.Japanese {
		return []string{"日", "月", "火", "水", "木", "金", "土"}[local.Weekday()]
	}
	return local.Format("Mon")
}
