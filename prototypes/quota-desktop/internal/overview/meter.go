package overview

import (
	"fmt"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
)

func (a *App) readingStale(row Account, now time.Time) bool {
	reading := row.Usage
	fromWatch := row.QuotaState != "" || (reading != nil && reading.fromWatch)
	if a.switchApplying || a.collectionState == "switchPaused" || (a.live && a.collectionState == "starting") || a.preSwitchUsage(row) ||
		a.replacingOverview() || a.failed || (fromWatch && a.quotaStopped()) {
		return true
	}
	observedAt := reading.displayObservationTime()
	if readingTooOld(observedAt, now) || now.Before(observedAt) {
		return true
	}
	if !reading.hasElapsedReset(now) {
		return false
	}
	// An elapsed sibling window prompts a refresh without expiring another window.
	watchSample := a.collectionState == "collecting" && (row.QuotaState == "sampled" || a.currentQuotaResponse(row, now))
	localReading := a.hasRecordedQuota(reading)
	freshSample := a.live && (watchSample || localReading) &&
		!observedAt.IsZero() && !now.Before(observedAt)
	return !freshSample || len(currentWindows(row, now)) == 0
}

func (a *App) hasRecordedQuota(reading *Reading) bool {
	return reading.hasLocalQuotaProvenance() && (a.localQuotaOnly() || reading.Source == "local")
}

type switchUsageObservation struct {
	account string
	at      time.Time
	basis   switchUsageTimeBasis
}

type switchUsageTimeBasis uint8

const (
	switchUsagePrecise switchUsageTimeBasis = iota
	switchUsageFallback
	switchUsageUnverifiedFile
	switchUsageResponse
)

func (a *App) preSwitchUsage(row Account) bool {
	if !a.live || a.switchUsageAfter.IsZero() || row.Usage == nil {
		return false
	}
	key := switchUsageKey(row)
	_, previouslySeen := a.switchFutureUsage[key]
	if previouslySeen || !key.at.After(a.switchUsageAfter) {
		return true
	}
	if key.basis == switchUsageResponse {
		return false
	}
	_, unverifiedFile := a.switchFutureUsage[switchUsageObservation{row.key(), row.Usage.ObservedAt.UTC(), switchUsageUnverifiedFile}]
	return unverifiedFile
}

func switchUsageKey(row Account) switchUsageObservation {
	if obs := row.Usage.Observation; obs != nil && obs.Delivery == "remote_response" && obs.TimeBasis == "client_response" && !obs.At.IsZero() {
		return switchUsageObservation{row.key(), obs.At.UTC(), switchUsageResponse}
	}
	basis := switchUsagePrecise
	if row.Usage.recordedAt().IsZero() {
		basis = switchUsageFallback
	}
	return switchUsageObservation{row.key(), row.Usage.displayObservationTime().UTC(), basis}
}

// Snapshot publication and client response times describe different events,
// especially when a collector replays a cache.
func (a *App) quotaRowUpdate(row Account, now time.Time) string {
	if !a.live {
		return ""
	}
	hasReading := row.Usage != nil && len(row.Usage.Windows) > 0
	providerWatch := !a.localQuotaOnly()
	var state string
	switch providerLabel := a.providerQuotaStateLabel(row); {
	case row.RequestAuthentication == quotaRequestAuthRejected:
		state = a.text("quotaRowAuthRejected")
		if hasReading {
			switch row.Usage.Source {
			case "local":
				state += " · " + a.text("quotaRetainedLocal")
			case "cache":
				state += " · " + a.text("quotaRetainedCache")
			}
		}
		return state
	case row.QuotaState == "pending" && !a.failed && !a.loading && (a.collectionState == "starting" || a.collectionState == "collecting"):
		state = a.text("quotaRowPending")
	case row.QuotaState == "request_failed":
		state = a.text("quotaRowFailed")
	case providerWatch && row.QuotaState == "credential_changed":
		restarted := a.text("quotaRowCredentialChanged")
		if row.Usage != nil && row.Usage.Observation != nil && row.Usage.Observation.Delivery == "cache_replay" {
			return restarted + " · " + a.text("quotaRowReplay")
		}
		return restarted
	case providerWatch && providerLabel != "":
		state = providerLabel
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

func (a *App) providerQuotaStateLabel(row Account) string {
	switch row.QuotaState {
	case "unavailable":
		if row.quotaRefreshProjection {
			if a.awaitingSharedForecast(row) {
				return a.text("forecastAwaitingShared")
			}
			return ""
		}
		return a.quotaUnavailableLabel(row)
	case "cache_replay":
		return a.text("quotaRowReplay")
	case "cooldown":
		return a.text("quotaRowCooldown")
	case "clock_reversed":
		return a.text("forecast_clock_reversed")
	default:
		return ""
	}
}

func (a *App) quotaUnavailableLabel(row Account) string {
	switch row.LiveFileStatus {
	case quotaLiveFileNotSelected:
		return a.text("quotaLiveFileNotSelected")
	case quotaLiveFileUnverified:
		return a.text("quotaLiveFileUnverified")
	default:
		return a.text("quotaRowUnavailable")
	}
}

func (a *App) quotaEvidenceTime(reading *Reading, layout string) string {
	if recorded := reading.recordedAt(); !recorded.IsZero() {
		return a.text("quotaRecordTime") + " " + recorded.Local().Format(layout)
	}
	key := "quotaRowReadingTime"
	if reading.Source == "local" {
		key = "quotaFileUpdated"
	}
	return a.text(key) + " " + reading.ObservedAt.Local().Format(layout)
}

func (a *App) quotaRecordingTimeDetails(reading *Reading) string {
	return a.quotaEvidenceTime(reading, time.RFC3339Nano) + " · " +
		a.text("quotaFileUpdated") + " " + reading.ObservedAt.Local().Format(time.RFC3339Nano)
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
	owner := row.key()
	if row.Tool == "claude" && row.Name == "" {
		owner = a.text("sharedClaudeQuota")
	}
	label := owner + " " + windowName(w) + " " + value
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
			description := a.previousDescription(row, now, true)
			ui.Text(c, a.summary(row, now)).FillWidth().SingleLine().FontSize(t.Rem(.8)).TextColor(t.TextMuted).Description(description).Tooltip(description)
			return
		}
		label, hint := "noReading", "noReadingHint"
		if row.Tool == "claude" && row.Name != "" && a.currentSharedClaudeQuota(now) != nil {
			label, hint = "claudeSharedOnly", "claudeSharedOnlyHint"
		}
		ui.Text(c, a.text(label)).FillWidth().FontSize(t.Rem(.85)).TextColor(t.TextMuted).
			Description(a.text(hint)).Tooltip(a.text(hint))
		return
	}
	short := slices.IndexFunc(windows, func(w Window) bool { return w.ID == "five_hour" })
	week := slices.IndexFunc(windows, func(w Window) bool { return w.ID == "seven_day" })
	columns := 2
	if c.Preferences().TextScale > 1 || (len(windows) == 1 && short < 0 && week < 0) {
		columns = 1
	}
	ui.Grid(c).FillWidth().Columns(columns).AlignItems(ui.Start).Gap(t.Space(2)).Children(func() {
		for i, w := range windows {
			estimate := a.numericForecast(row, w, now)
			status := a.compactForecastLabel(a.currentForecastState(row, w, now, old))
			meterLine := columns == 2 && w.Used < 100 && (i == short || i == week)
			inlinePeriod := meterLine && estimate == "" && status == "" && !(old && len(windows) == 1)
			percentByMeter := meterLine || (estimate != "" && columns > 1)
			period := ui.Column(c).FillWidth().MinWidth(0).Gap(t.Space(.5)).TextColor(t.Text)
			if columns == 2 {
				switch i {
				case short:
					period.RowStart(1).ColumnStart(1)
				case week:
					period.RowStart(1).ColumnStart(2)
				}
			}
			period.Children(func() {
				periodLabel := func(text string) ui.Element {
					label := ui.Text(c, text).MinWidth(0).FontSize(t.Rem(.85))
					if w.Used < 100 {
						label.SingleLine()
						if a.live && !a.localQuotaOnly() && row.QuotaState != "" {
							label.Tooltip(a.text("limitEstimate") + " · " + a.forecastUnavailableReason(row, w, now))
						}
					}
					return label
				}
				if !inlinePeriod {
					header := ui.Row(c).FillWidth().Gap(t.Space(1))
					if w.Used >= 100 {
						header.Gap(t.Space(.5))
					}
					header.Children(func() {
						if estimate != "" {
							ui.Text(c, windowName(w)).FontSize(t.Rem(.85)).TextColor(t.TextMuted)
							ui.Text(c, estimate).Grow(1).MinWidth(0).Bold().FontSize(t.Rem(.85)).
								Description(a.text("conditionalPace")).Tooltip(a.text("conditionalPace"))
						} else {
							heading := windowName(w)
							if w.Used >= 100 && !old {
								heading += " " + a.text("resetHeading")
							} else if status != "" {
								heading += " " + status
							}
							periodLabel(heading).Grow(1)
						}
						if old && len(windows) == 1 && w.Used < 100 {
							ui.Text(c, a.text("staleCompact")).FontSize(t.Rem(.82)).Shrink(0).TextColor(t.TextMuted).Description(a.text("stale"))
						}
						if !percentByMeter {
							used := usagePercent(w.Used)
							if old && w.Used >= 100 {
								used = a.text("previous") + used
							}
							ui.Text(c, used).Bold().FontSize(t.Rem(.85)).TextColor(meterColor(c, w, old))
						}
					})
				}
				if percentByMeter {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(.75)).Children(func() {
						if meterLine {
							if inlinePeriod {
								periodLabel(windowName(w)).Width(t.Rem(1.45)).Shrink(0)
							} else {
								ui.Box(c).Width(t.Rem(1.45)).Shrink(0).AccessHidden(true)
							}
						}
						ui.Box(c).Grow(1).MinWidth(0).Children(func() { a.meter(c, row, w, old) })
						ui.Text(c, usagePercent(w.Used)).Width(t.Rem(2.9)).TextAlign(ui.End).Shrink(0).Bold().FontSize(t.Rem(.8)).
							TextColor(meterColor(c, w, old)).AccessHidden(true)
					})
				} else if w.Used < 100 {
					a.meter(c, row, w, old)
				}
				description := a.resetDescription(w, now, old)
				if w.Used >= 100 && !old {
					ui.Row(c).FillWidth().Wrap().Gap(0).FontSize(t.Rem(.85)).Bold().
						Description(description).Tooltip(description).Children(func() {
						if w.ResetsAt.IsZero() {
							ui.Text(c, a.text("resetUnknown")).MinWidth(0).TextColor(t.TextMuted)
							return
						}
						relative, moment := a.reachedResetParts(w, now, false)
						color := meterColor(c, w, old)
						ui.Text(c, relative).Shrink(0).TextColor(color)
						ui.Text(c, moment).MinWidth(0).TextColor(color)
					})
				} else if old && !w.ResetsAt.IsZero() {
					ui.Row(c).FillWidth().Wrap().Gap(t.Space(.25)).FontSize(t.Rem(.82)).TextColor(t.TextMuted).
						Description(description).Tooltip(description).Children(func() {
						ui.Text(c, a.text("recordedReset"))
						ui.Text(c, a.localResetTime(w.ResetsAt, true)).SingleLine().Shrink(0)
					})
				} else {
					reset := a.text("resetUnknown")
					if !w.ResetsAt.IsZero() {
						reset = fmt.Sprintf(a.text("resetAt"), w.ResetsAt.Local().Format("15:04"), a.localWeekday(w.ResetsAt))
					}
					ui.Text(c, reset).FontSize(t.Rem(.85)).TextColor(t.TextMuted).Description(description).Tooltip(description)
				}
			})
		}
	})
}

func (a *App) reachedCountdown(w Window, now time.Time, showDate bool) string {
	relative, moment := a.reachedResetParts(w, now, showDate)
	return relative + moment
}

func (a *App) reachedResetParts(w Window, now time.Time, showDate bool) (string, string) {
	return duration(w.ResetsAt.Sub(now)), fmt.Sprintf(a.text("resetMoment"), a.localResetTime(w.ResetsAt, showDate))
}

func (a *App) localResetTime(reset time.Time, showDate bool) string {
	local := reset.Local()
	moment := a.localWeekday(local) + " " + local.Format("15:04")
	if showDate {
		moment = local.Format("01/02 ") + moment
	}
	return moment
}

func (a *App) recordedResetLabel(reset time.Time) string {
	return a.text("recordedReset") + " " + a.localResetTime(reset, true)
}

func (a *App) resetDescription(w Window, now time.Time, old bool) string {
	if old || !w.ResetsAt.After(now) {
		return a.recordedResetDescription(w.ResetsAt)
	}
	return a.text("reset") + " " + duration(w.ResetsAt.Sub(now)) + " · " + a.fullResetTime(w.ResetsAt)
}

func (a *App) recordedResetDescription(reset time.Time) string {
	if reset.IsZero() {
		return a.text("resetUnknown")
	}
	return a.text("recordedReset") + " " + a.fullResetTime(reset)
}

func (a *App) fullResetTime(reset time.Time) string {
	return reset.Local().Format("2006-01-02 15:04 MST (UTC-07:00)") + " " + a.localWeekday(reset)
}

func (a *App) localWeekday(instant time.Time) string {
	local := instant.Local()
	if a.Japanese {
		return []string{"日", "月", "火", "水", "木", "金", "土"}[local.Weekday()]
	}
	return local.Format("Mon")
}
