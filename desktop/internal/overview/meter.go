package overview

import (
	"fmt"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
)

func (a *App) quotaReadingHeld(row Account) bool {
	reading := row.Usage
	fromWatch := row.QuotaState != "" || (reading != nil && reading.fromWatch)
	return a.switchApplying || a.collectionState == "switchPaused" || (a.live && a.collectionState == "starting") ||
		a.preSwitchUsage(row) || a.replacingOverview() || a.failed || (fromWatch && a.quotaStopped())
}

func (a *App) readingStale(row Account, now time.Time) bool {
	if a.quotaReadingHeld(row) {
		return true
	}
	reading := row.Usage
	observedAt := reading.displayObservationTime()
	if (a.live && reading != nil && observedAt.IsZero()) || readingTooOld(observedAt, now) || now.Before(observedAt) {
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

// A recorded deadline can stay legible while refresh and forecasts continue to
// use their original freshness rules.
func (a *App) displayWindowStale(row Account, w Window, now time.Time) bool {
	observedAt := row.Usage.displayObservationTime()
	if !w.ResetsAt.After(now) || observedAt.IsZero() || observedAt.After(now) {
		return a.readingStale(row, now)
	}
	return a.quotaReadingHeld(row) || now.Sub(observedAt) >= row.Usage.displayFreshness()
}

func (a *App) displayReadingStale(row Account, windows []Window, now time.Time) bool {
	return slices.ContainsFunc(windows, func(w Window) bool { return a.displayWindowStale(row, w, now) })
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

type quotaUpdate struct {
	icon, reason, recordingTime string
}

func (update quotaUpdate) text() string {
	if update.reason == "" {
		return update.recordingTime
	}
	if update.recordingTime == "" {
		return update.reason
	}
	return update.reason + " · " + update.recordingTime
}

// Snapshot publication and client response times describe different events,
// especially when a collector replays a cache.
func (a *App) quotaRowUpdate(row Account, now time.Time) quotaUpdate {
	if !a.live {
		return quotaUpdate{}
	}
	display := row
	if row.Usage != nil && len(row.Usage.Windows) == 0 {
		if f := row.openStatuslinePeriod(now); f != nil {
			display.Usage = f.localAccount(row).Usage
		}
	}
	hasReading := display.Usage != nil && len(display.Usage.Windows) > 0
	providerWatch := !a.localQuotaOnly()
	update := quotaUpdate{icon: "clock"}
	switch providerLabel := a.providerQuotaStateLabel(display); {
	case row.RequestAuthentication == quotaRequestAuthRejected:
		update = quotaUpdate{icon: "warning", reason: a.text("quotaRowAuthRejected")}
		if source := a.retainedQuotaSource(display.Usage); source != "" {
			update.reason += " · " + source
		}
		return update
	case providerWatch && row.UnavailableReason == quotaSavedAccessExpired && a.claudeQuotaIncomplete(row, now):
		update = quotaUpdate{icon: "info", reason: a.text("quotaSavedAccessExpired")}
	case providerWatch && row.UnavailableReason == quotaSavedCredentialUnreadable:
		update = quotaUpdate{icon: "info", reason: a.text("quotaSavedCredentialUnreadable")}
	case row.QuotaState == "pending" && !a.failed && !a.loading && (a.collectionState == "starting" || a.collectionState == "collecting"):
		update = quotaUpdate{icon: "refresh", reason: a.text("quotaRowPending")}
	case providerWatch && row.UnavailableReason == quotaClaudeCredentialFallback:
		update = quotaUpdate{icon: "warning", reason: a.text("quotaClaudeCredentialFallback")}
	case providerWatch && row.UnavailableReason == quotaClaudeRevisionChanged:
		update = quotaUpdate{icon: "info", reason: a.text("quotaClaudeRevisionChanged")}
	case providerWatch && row.UnavailableReason == quotaClaudeWorkerWaitEnded:
		update = quotaUpdate{icon: "refresh", reason: a.text("quotaClaudeWorkerWaitEnded")}
	case row.QuotaState == "request_failed":
		update = quotaUpdate{icon: "warning", reason: a.text("quotaRowFailed")}
	case providerWatch && row.QuotaState == "credential_changed":
		update = quotaUpdate{icon: "info", reason: a.text("quotaRowCredentialChanged")}
		if row.Usage != nil && row.Usage.Observation != nil && row.Usage.Observation.Delivery == "cache_replay" {
			update.reason += " · " + a.text("quotaRowReplay")
		}
		return update
	case providerWatch && providerLabel != "":
		update.reason = providerLabel
		if row.QuotaState == "clock_reversed" || row.QuotaState == "unavailable" && !row.quotaRefreshProjection {
			update.icon = "info"
		}
	case a.loading && hasReading:
		update = quotaUpdate{icon: "refresh", reason: a.text("quotaRowRefreshing")}
	case a.failed && hasReading:
		update = quotaUpdate{icon: "warning", reason: a.text("quotaRowRefreshFailed")}
	default:
		if !a.displayReadingStale(display, currentWindows(display, now), now) {
			return quotaUpdate{}
		}
	}
	if display.Usage != nil && !display.Usage.ObservedAt.IsZero() {
		update.recordingTime = a.quotaEvidenceTime(display.Usage, "01/02 15:04")
	}
	return update
}

func (a *App) claudeQuotaIncomplete(row Account, now time.Time) bool {
	windows := currentWindows(row, now)
	return slices.ContainsFunc(overviewPeriodSlots(row, windows), func(slot overviewPeriodSlot) bool { return slot.index < 0 }) ||
		a.displayReadingStale(row, windows, now)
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
	}
	if source := a.retainedQuotaSource(row.Usage); source != "" {
		return source
	}
	return a.text("quotaRowUnavailable")
}

func (a *App) retainedQuotaSource(reading *Reading) string {
	if reading == nil || len(reading.Windows) == 0 {
		return ""
	}
	switch reading.Source {
	case "local":
		return a.text("quotaRetainedLocal")
	case "cache":
		return a.text("quotaRetainedCache")
	}
	return ""
}

func (a *App) quotaEvidenceTime(reading *Reading, layout string) string {
	if o := reading.Observation; o != nil {
		if !o.AppServerReceivedAt.IsZero() {
			return a.text("quotaAppServerReceived") + " " + o.AppServerReceivedAt.Local().Format(layout)
		}
		if reading.Source == "app_server" && !o.At.IsZero() {
			return a.text("quotaAppServerReceived") + " " + o.At.Local().Format(layout)
		}
	}
	if receiptAt := reading.claudeReplayReceivedAt(); !receiptAt.IsZero() {
		return a.text("quotaClaudeReplayReceived") + " " + receiptAt.Local().Format(layout)
	}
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
	return a.quotaEvidenceTime(reading, localDateTimePrecise) + " · " +
		a.text("quotaFileUpdated") + " " + reading.ObservedAt.Local().Format(localDateTimePrecise)
}

func meterColor(c *ui.Context, w Window, held bool) ui.Color {
	t := c.Theme()
	if c.Preferences().HighContrast {
		return t.Text
	}
	if held {
		return t.TextMuted
	}
	return quotaUsageColor(t, w.Used)
}

func quotaUsageColor(t *ui.Theme, used float64) ui.Color {
	if used >= 100 {
		return t.Danger
	}
	if used >= 80 {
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

func (a *App) meter(c *ui.Context, row Account, w Window, old bool) ui.Element {
	value := usagePercent(w.Used) + " " + a.text("used")
	owner := row.key()
	if row.Tool == "claude" && row.Name == "" {
		owner = a.text("sharedClaudeQuota")
	}
	label := owner + " " + windowName(w) + " " + value
	bar := ui.Progress(c, w.Used/100).FillWidth().TextColor(meterColor(c, w, a.quotaReadingHeld(row))).
		Background(c.Theme().Border).Label(label).Value(value).IgnoreInput(true)
	if old {
		bar.Description(a.text("stale"))
	}
	return bar
}

func expectsOverviewPeriods(row Account) bool {
	return row.Tool == "claude" || row.Tool == "codex"
}

type overviewPeriodSlot struct {
	id    string
	index int
}

func overviewPeriodSlots(row Account, windows []Window) []overviewPeriodSlot {
	var slots []overviewPeriodSlot
	if row.Name != "" && expectsOverviewPeriods(row) {
		for _, id := range []string{"five_hour", "seven_day"} {
			i := slices.IndexFunc(windows, func(w Window) bool { return w.ID == id })
			if i < 0 && row.Tool == "codex" {
				continue
			}
			slots = append(slots, overviewPeriodSlot{id, i})
		}
	}
	expected := slots
	for i, w := range windows {
		if !slices.ContainsFunc(expected, func(slot overviewPeriodSlot) bool { return slot.index == i }) {
			slots = append(slots, overviewPeriodSlot{w.ID, i})
		}
	}
	return slots
}

func overviewMissingPeriods(row Account, windows []Window, now time.Time) []string {
	var missing []string
	fallback := row.openStatuslinePeriod(now)
	for _, slot := range overviewPeriodSlots(row, windows) {
		if slot.index >= 0 || fallback.matches(slot.id) {
			continue
		}
		_, superseded := row.rememberedPeriod(slot.id)
		if !superseded && row.Usage != nil && slices.ContainsFunc(row.Usage.Windows, func(w Window) bool {
			return w.ID == slot.id && !w.ResetsAt.IsZero() && validQuotaWindow(w)
		}) {
			continue
		}
		missing = append(missing, slot.id)
	}
	return missing
}

func (a *App) overviewMeters(c *ui.Context, row Account, now time.Time) {
	t := c.Theme()
	windows := append(currentWindows(row, now), pastWindows(row, now)...)
	slots := overviewPeriodSlots(row, windows)
	if len(windows) == 0 && len(slots) == 0 {
		label, hint := a.text("quotaUnsupported"), ""
		if expectsOverviewPeriods(row) {
			label, hint = a.text("noReading"), a.text("noReadingHint")
		}
		ui.Text(c, label).FontSize(t.Rem(.8)).TextColor(t.TextMuted).Tooltip(hint)
		return
	}
	columns := 2
	if c.Preferences().TextScale > 1 || len(slots) == 1 {
		columns = 1
	}
	grid := ui.Grid(c).FillWidth().MinWidth(0).Columns(columns).AlignItems(ui.Start).GapX(t.Space(2)).GapY(t.Space(.75))
	grid.Children(func() {
		for _, slot := range slots {
			if slot.index >= 0 {
				window := windows[slot.index]
				a.overviewMeter(c, row, window, true, a.displayWindowStale(row, window, now), now)
			} else if f := row.openStatuslinePeriod(now); f.matches(slot.id) {
				local := f.localAccount(row)
				a.overviewMeter(c, local, f.Window, true, a.displayWindowStale(local, f.Window, now), now)
			} else if remembered, ok := row.rememberedPeriod(slot.id); ok && remembered.visibleAt(now) {
				a.rememberedQuotaMeter(c, row, remembered, now)
			} else {
				a.overviewMeter(c, row, Window{ID: slot.id}, false, false, now)
			}
		}
	})
}

func (a *App) statuslineConflictHint(row Account, id string, now time.Time) string {
	conflict := row.Usage.windowConflict(id)
	hint := a.text("statuslineConflictHint") + " · " + a.recordedResetDescription(conflict.ResetsAt)
	if previous := a.lastStatuslineReading(row, conflict, now, true); previous != "" {
		hint += " · " + previous
	}
	return hint
}

func (a *App) lastStatuslineReading(row Account, conflict windowConflict, now time.Time, includeObservedAt bool) string {
	previous := conflict.LastCallback
	if previous == nil || previous.UsedPercent == nil || !conflict.ResetsAt.After(now) ||
		row.QuotaGeneration.IsZero() || previous.ObservedAt.Before(row.QuotaGeneration.Time) ||
		previous.ObservedAt.After(now) || now.Sub(previous.ObservedAt) >= rememberedQuotaRetention {
		return ""
	}
	window := Window{ID: conflict.ID, Used: *previous.UsedPercent, ResetsAt: conflict.ResetsAt}
	if !validQuotaWindow(window) {
		return ""
	}
	percent := usagePercent(window.Used)
	if includeObservedAt {
		return a.text("previousReading") + " " + percent + " · " + a.text("observed") + " " + a.fullResetTime(previous.ObservedAt)
	}
	return a.text("previous") + " " + percent
}

func (a *App) overviewMeter(c *ui.Context, row Account, w Window, present, old bool, now time.Time) {
	t := c.Theme()
	period := windowName(w)
	elapsed := present && w.resetElapsed(now)
	if elapsed {
		a.overviewResetMeter(c, w, a.nextWeeklyResetHint(row, w, now))
		return
	}
	if present && w.Used >= 100 {
		a.overviewReachedMeter(c, row, w, old, a.resetDescription(w, now, old))
		return
	}
	deadline := w.ResetsAt
	value, description, color := "—", a.text("unknown"), t.TextMuted
	if present {
		value, description, color = usagePercent(w.Used), a.resetDescription(w, now, old), meterColor(c, w, a.quotaReadingHeld(row))
	} else if conflict := row.Usage.windowConflict(w.ID); conflict.ResetsAt.After(now) {
		deadline = conflict.ResetsAt
		description = a.statuslineConflictHint(row, w.ID, now)
		if previous := a.lastStatuslineReading(row, conflict, now, false); previous != "" {
			value = previous
		}
	}
	countingDown := deadline.After(now)
	ui.Column(c).FillWidth().MinWidth(0).Gap(t.Space(.25)).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(.5)).Children(func() {
			caption := ui.Text(c, period).SingleLine().FontSize(t.Rem(.85)).TextColor(t.TextMuted)
			if countingDown {
				caption.Shrink(0)
			} else {
				caption.Grow(1).MinWidth(0)
			}
			if w.ID == "seven_day" {
				caption.Tooltip(a.text("weeklyPeriod"))
			}
			if countingDown {
				a.overviewResetCountdown(c, deadline.Sub(now), description)
			}
			number := ui.Text(c, value).Shrink(0).SingleLine().Bold().FontSize(t.Rem(.85)).TextColor(color).
				Description(description).Tooltip(description)
			if !present {
				number.Padding(0, t.Space(1.5)).Radius(t.Radius).Background(t.SurfaceHover)
			}
		})
		if !present {
			track := t.Border.Alpha(.45)
			if c.Preferences().HighContrast {
				track = t.Text
			}
			overviewEmptyTrack(c, track).FillWidth()
			return
		}
		a.meter(c, row, w, old).Height(t.Space(.75)).Radius(t.Space(.375)).Tooltip(description)
	})
}

func (a *App) overviewResetCountdown(c *ui.Context, remaining time.Duration, description string) {
	t := c.Theme()
	countdown := compactDuration(remaining)
	if a.Japanese {
		countdown = japaneseResetDuration.Replace(countdown)
	}
	ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(t.Space(.25)).TextColor(t.TextMuted).Children(func() {
		ui.Icon(c, actionIcons["clock"]).Size(t.Rem(.72), t.Rem(.72)).Shrink(0).IgnoreInput(true).AccessHidden(true)
		ui.Text(c, countdown).MinWidth(0).SingleLine().FontSize(t.Rem(.85)).AccessHidden(true).Tooltip(description)
	})
}

func (a *App) overviewReachedMeter(c *ui.Context, row Account, w Window, old bool, description string) {
	t := c.Theme()
	color := meterColor(c, w, a.quotaReadingHeld(row))
	value := usagePercent(w.Used)
	reset := a.text("resetUnknown")
	if !w.ResetsAt.IsZero() {
		reset = a.text("resetHeading") + " " + a.localResetTime(w.ResetsAt, false)
	}
	if old {
		value = a.text("previous") + value
	}
	ui.Column(c).FillWidth().MinWidth(0).Gap(t.Space(.25)).Children(func() {
		ui.Row(c).FillWidth().MinWidth(0).Wrap().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(t.Space(.5)).
			FontSize(t.Rem(.85)).Children(func() {
			ui.Text(c, windowName(w)).SingleLine().Shrink(0).TextColor(t.TextMuted)
			ui.Text(c, reset).SingleLine().Shrink(0).TextColor(color).Description(description).Tooltip(description)
			ui.Text(c, value).SingleLine().Shrink(0).Bold().TextColor(color)
		})
		ui.Box(c).Height(t.Space(.75)).AccessHidden(true)
	})
}

func overviewEmptyTrack(c *ui.Context, color ui.Color) ui.Element {
	t := c.Theme()
	return ui.Box(c).Height(t.Space(.75)).Radius(t.Space(.375)).Background(color).AccessHidden(true)
}

func (a *App) overviewResetMeter(c *ui.Context, w Window, nextResetHint string) {
	t := c.Theme()
	status := a.text("quotaResetElapsed")
	description := a.recordedResetDescription(w.ResetsAt)
	if nextResetHint != "" {
		description += " · " + nextResetHint
	}
	color, track := t.TextMuted, t.Border
	if c.Preferences().HighContrast {
		color, track = t.Text, t.Text
	}
	inlineTrack := c.Preferences().TextScale > 1
	ui.Column(c).FillWidth().MinWidth(0).Gap(t.Space(.25)).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(.5)).TextColor(color).Children(func() {
			ui.Text(c, windowName(w)).SingleLine().Shrink(0).FontSize(t.Rem(.85))
			if inlineTrack {
				overviewEmptyTrack(c, track).Grow(1).MinWidth(0)
			} else {
				ui.Box(c).Grow(1).AccessHidden(true)
			}
			ui.Icon(c, actionIcons["refresh"]).Size(t.Rem(.85), t.Rem(.85)).Shrink(0).
				Role(ui.RoleImage).Label(windowName(w) + " " + status).Description(description).Tooltip(status + " · " + description)
		})
		if !inlineTrack {
			overviewEmptyTrack(c, track).FillWidth()
		}
	})
}

func (a *App) accountMeters(c *ui.Context, row Account, now time.Time) {
	t := c.Theme()
	windows := currentWindows(row, now)
	forecastStale := a.readingStale(row, now)
	if len(windows) == 0 {
		a.overviewMeters(c, row, now)
		return
	}
	short := slices.IndexFunc(windows, func(w Window) bool { return w.ID == "five_hour" })
	week := slices.IndexFunc(windows, func(w Window) bool { return w.ID == "seven_day" })
	slots := overviewPeriodSlots(row, windows)
	columns := 2
	if c.Preferences().TextScale > 1 || (row.Tool == "codex" && len(slots) == 1) ||
		(len(windows) == 1 && short < 0 && week < 0 && (row.Name == "" || !expectsOverviewPeriods(row))) {
		columns = 1
	}
	ui.Grid(c).FillWidth().Columns(columns).AlignItems(ui.Start).Gap(t.Space(2)).Children(func() {
		for _, slot := range slots {
			i := slot.index
			if i < 0 {
				if f := row.openStatuslinePeriod(now); f.matches(slot.id) {
					local := f.localAccount(row)
					a.overviewMeter(c, local, f.Window, true, a.displayWindowStale(local, f.Window, now), now)
					continue
				}
				a.overviewMeter(c, row, Window{ID: slot.id}, false, false, now)
				continue
			}
			w := windows[i]
			old := a.displayWindowStale(row, w, now)
			color := meterColor(c, w, a.quotaReadingHeld(row))
			estimate := a.numericForecast(row, w, now)
			status := a.compactForecastLabel(a.currentForecastState(row, w, now, forecastStale))
			meterLine := columns == 2 && w.Used < 100 && (i == short || i == week)
			inlinePeriod := meterLine && estimate == "" && status == "" && !(old && len(windows) == 1)
			percentByMeter := meterLine || (estimate != "" && columns > 1)
			period := ui.Column(c).FillWidth().MinWidth(0).Gap(t.Space(.5)).TextColor(t.Text)
			if columns == 2 && row.Name == "" {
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
							ui.Text(c, used).Bold().FontSize(t.Rem(.85)).TextColor(color)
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
							TextColor(color).AccessHidden(true)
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
	if !w.ResetsAt.After(now) {
		return a.recordedResetDescription(w.ResetsAt)
	}
	if old {
		return a.recordedResetDescription(w.ResetsAt) + " · " + duration(w.ResetsAt.Sub(now))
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
	return reset.Local().Format(localDateTimeMinutes) + " " + a.localWeekday(reset)
}

func (a *App) localWeekday(instant time.Time) string {
	local := instant.Local()
	if a.Japanese {
		return []string{"日", "月", "火", "水", "木", "金", "土"}[local.Weekday()]
	}
	return local.Format("Mon")
}
