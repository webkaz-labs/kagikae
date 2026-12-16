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
		a.awaitingWatchQuota(row) ||
		a.preSwitchUsage(row) || a.replacingOverview() || a.failed || (fromWatch && a.quotaStopped())
}

func (a *App) readingStale(row Account, now time.Time) bool {
	if a.quotaReadingHeld(row) {
		return true
	}
	reading := row.Usage
	if reading != nil && !reading.freshAt(now) {
		return true
	}
	observedAt := reading.displayObservationTime()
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
	if !w.ResetsAt.After(now) || row.Usage == nil || row.Usage.DisplayFreshUntil.IsZero() {
		return a.readingStale(row, now)
	}
	return a.quotaReadingHeld(row) || !row.Usage.displayFreshAt(now)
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

func (update quotaUpdate) text(separator string) string {
	if update.reason == "" {
		return update.recordingTime
	}
	if update.recordingTime == "" {
		return update.reason
	}
	return update.reason + separator + update.recordingTime
}

// quotaReasonUpdate is the indicator and text of the row's reason when its
// rule has the given state. An unavailable reason also needs an unavailable
// row; a request_failed reason does not look at the row state. A saved
// access token expiry shows only on an incomplete reading.
func (a *App) quotaReasonUpdate(row Account, state string, now time.Time) (quotaUpdate, bool) {
	rule, known := quotaReasons[row.UnavailableReason]
	if !known || rule.state != state || (state == "unavailable" && row.QuotaState != state) ||
		row.UnavailableReason == quotaSavedAccessExpired && !a.claudeQuotaIncomplete(row, now) {
		return quotaUpdate{}, false
	}
	key := rule.textKey
	if key == "" {
		key = "quotaReason_" + row.UnavailableReason
	}
	return quotaUpdate{icon: rule.icon, reason: a.text(key)}, true
}

// Snapshot publication and client response times describe different events,
// especially when a collector replays a cache.
func (a *App) quotaRowUpdate(row Account, now time.Time) quotaUpdate {
	var reasonShown quotaUpdate
	reasonUpdate := func(state string) bool {
		var ok bool
		reasonShown, ok = a.quotaReasonUpdate(row, state, now)
		return ok
	}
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
			update.reason = a.joinParts(update.reason, source)
		}
		return update
	case a.awaitingWatchQuota(row):
		update = quotaUpdate{icon: "refresh", reason: a.text("quotaRowAwaitingWatch")}
	case providerWatch && reasonUpdate("unavailable"):
		update = reasonShown
	case row.QuotaState == "pending" && !a.failed && !a.loading && (a.collectionState == "starting" || a.collectionState == "collecting"):
		update = quotaUpdate{icon: "refresh", reason: a.text("quotaRowPending")}
	case providerWatch && reasonUpdate("request_failed"):
		update = reasonShown
	case row.QuotaState == "request_failed":
		update = quotaUpdate{icon: "warning", reason: a.text("quotaRowFailed")}
	case providerWatch && row.QuotaState == "credential_changed":
		update = quotaUpdate{icon: "info", reason: a.text("quotaRowCredentialChanged")}
		if row.Usage != nil && row.Usage.Observation != nil && row.Usage.Observation.Delivery == "cache_replay" {
			update.reason = a.joinParts(update.reason, a.text("quotaRowReplay"))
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
	return a.quotaEvidenceTime(reading, localDateTimePrecise) + a.separator() +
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
	if used >= nearLimitPercent {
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
	return a.meterBar(c, a.meterOwner(row), w, old, a.quotaReadingHeld(row))
}

// meterOwner は利用量バーの読み上げ名に付ける行の名前。
func (a *App) meterOwner(row Account) string {
	if row.Tool == "claude" && row.Name == "" {
		return a.text("sharedClaudeQuota")
	}
	return row.key()
}

func (a *App) meterBar(c *ui.Context, owner string, w Window, old, held bool) ui.Element {
	value := usagePercent(w.Used) + " " + a.text("used")
	label := owner + " " + a.windowName(w) + " " + value
	bar := ui.Progress(c, w.Used/100).FillWidth().TextColor(meterColor(c, w, held)).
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
	a.overviewMetersIn(c, row, now, 2)
}

// overviewMetersIn draws the Overview row's meters in at most maxColumns
// columns, for a narrower place that shows the same values.
func (a *App) overviewMetersIn(c *ui.Context, row Account, now time.Time, maxColumns int) {
	t := c.Theme()
	periods, empty, hint := a.overviewPeriods(row, now)
	if empty != "" {
		ui.Text(c, empty).FontSize(t.Rem(.8)).TextColor(t.TextMuted).Tooltip(hint)
		return
	}
	columns := maxColumns
	if c.Preferences().TextScale > 1 || len(periods) == 1 {
		columns = 1
	}
	grid := ui.Grid(c).FillWidth().MinWidth(0).Columns(columns).AlignItems(ui.Start).GapX(t.Space(2)).GapY(t.Space(.75))
	grid.Children(func() {
		for _, p := range periods {
			a.overviewPeriodView(c, p)
		}
	})
}

func (a *App) statuslineConflictHint(row Account, id string, now time.Time) string {
	return a.statuslineConflictHintIn(row, id, now, exactForm)
}

// statuslineConflictHintIn is statuslineConflictHint with its instants in form.
func (a *App) statuslineConflictHintIn(row Account, id string, now time.Time, form timeForm) string {
	conflict := row.Usage.windowConflict(id)
	if conflict.isEarlyReset() {
		if hint := a.earlyResetHint(conflict, now, form); hint != "" {
			return hint
		}
		if s := conflict.StaleReading; s != nil && !s.ResetsAt.IsZero() && !s.ResetsAt.After(now) {
			return a.joinParts(a.text("earlyResetEnded"), a.recordedResetDescription(conflict.ResetsAt, form))
		}
		return a.text("unknown")
	}
	hint := a.joinParts(a.text("statuslineConflictHint"), a.recordedResetDescription(conflict.ResetsAt, form))
	if previous := a.lastStatuslineReading(row, conflict, now, true, form); previous != "" {
		hint = a.joinParts(hint, previous)
	}
	return hint
}

// earlyResetHint describes an unconfirmed early reset: the stale provider
// reading with its observation and reset times, then the unconfirmed value and
// why it is unconfirmed (PRODUCT.md § Early provider resets).
func (a *App) earlyResetHint(conflict windowConflict, now time.Time, form timeForm) string {
	stale, unconfirmed, ok := conflict.earlyReset(now)
	if !ok {
		return ""
	}
	return a.text("earlyResetStale") + " " + usagePercent(stale.Used) + a.separator() + a.text("observed") + " " +
		a.observedTime(conflict.StaleReading.ObservedAt, form) + a.separator() + a.recordedResetDescription(stale.ResetsAt, form) + "\n" +
		fmt.Sprintf(a.text("earlyResetUnconfirmed"), usagePercent(unconfirmed.Used)) + a.separator() + a.text("observed") + " " +
		a.observedTime(conflict.Unconfirmed.ObservedAt, form)
}

func (a *App) lastStatuslineReading(row Account, conflict windowConflict, now time.Time, includeObservedAt bool, form timeForm) string {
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
		return a.joinParts(a.text("previousReading")+" "+percent, a.text("observed")+" "+a.observedTime(previous.ObservedAt, form))
	}
	return a.text("previous") + " " + percent
}

func (a *App) overviewMeter(c *ui.Context, row Account, w Window, present, old bool, now time.Time) {
	a.overviewPeriodView(c, a.overviewPeriod(row, w, present, old, now))
}

func (a *App) overviewPeriodView(c *ui.Context, p overviewPeriod) {
	t := c.Theme()
	switch p.kind {
	case overviewPeriodElapsed:
		if p.tooltip == "" {
			a.overviewResetMeter(c, p.window, p.hint)
			return
		}
		ui.Column(c).FillWidth().MinWidth(0).Gap(t.Space(.25)).Tooltip(p.tooltip).Children(func() {
			a.overviewResetMeter(c, p.window, p.hint)
		})
		return
	case overviewPeriodReached:
		a.overviewReachedMeter(c, p)
		return
	case overviewPeriodRemembered:
		a.rememberedQuotaMeter(c, p)
		return
	}
	present := p.kind == overviewPeriodCurrent
	color := t.TextMuted
	if present {
		color = meterColor(c, p.window, p.held)
	}
	countingDown := p.countdown > 0
	ui.Column(c).FillWidth().MinWidth(0).Gap(t.Space(.25)).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(.5)).Children(func() {
			caption := ui.Text(c, a.windowName(p.window)).SingleLine().FontSize(t.Rem(.85)).TextColor(t.TextMuted)
			if countingDown {
				caption.Shrink(0)
			} else {
				caption.Grow(1).MinWidth(0)
			}
			if p.window.ID == "seven_day" {
				caption.Tooltip(a.text("weeklyPeriod"))
			}
			if countingDown {
				a.overviewResetCountdown(c, p.countdown, p.description)
			}
			number := ui.Text(c, p.value).Shrink(0).SingleLine().Bold().FontSize(t.Rem(.85)).TextColor(color).
				Description(p.description).Tooltip(p.description)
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
			if p.secondary != "" {
				ui.Text(c, p.secondary).FontSize(t.Rem(.75)).TextColor(t.TextMuted).Description(p.description).Tooltip(p.description)
			}
			return
		}
		a.meterBar(c, p.owner, p.window, p.old, p.held).Height(t.Space(.75)).Radius(t.Space(.375)).Tooltip(p.description)
	})
}

func (a *App) overviewResetCountdown(c *ui.Context, remaining time.Duration, description string) {
	t := c.Theme()
	countdown := compactDuration(remaining)
	if a.Japanese {
		countdown = japaneseResetDuration(countdown)
	}
	ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(t.Space(.25)).TextColor(t.TextMuted).Children(func() {
		ui.Icon(c, actionIcons["clock"]).Size(t.Rem(.72), t.Rem(.72)).Shrink(0).IgnoreInput(true).AccessHidden(true)
		ui.Text(c, countdown).MinWidth(0).SingleLine().FontSize(t.Rem(.85)).AccessHidden(true).Tooltip(description)
	})
}

func (a *App) overviewReachedMeter(c *ui.Context, p overviewPeriod) {
	t := c.Theme()
	color := meterColor(c, p.window, p.held)
	ui.Column(c).FillWidth().MinWidth(0).Gap(t.Space(.25)).Children(func() {
		ui.Row(c).FillWidth().MinWidth(0).Wrap().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(t.Space(.5)).
			FontSize(t.Rem(.85)).Children(func() {
			ui.Text(c, a.windowName(p.window)).SingleLine().Shrink(0).TextColor(t.TextMuted)
			ui.Text(c, p.reset).SingleLine().Shrink(0).TextColor(color).Description(p.description).Tooltip(p.description)
			ui.Text(c, p.value).SingleLine().Shrink(0).Bold().TextColor(color)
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
	description := a.recordedResetDescription(w.ResetsAt, exactForm)
	if nextResetHint != "" {
		description = a.joinParts(description, nextResetHint)
	}
	color, track := t.TextMuted, t.Border
	if c.Preferences().HighContrast {
		color, track = t.Text, t.Text
	}
	inlineTrack := c.Preferences().TextScale > 1
	ui.Column(c).FillWidth().MinWidth(0).Gap(t.Space(.25)).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(.5)).TextColor(color).Children(func() {
			ui.Text(c, a.windowName(w)).SingleLine().Shrink(0).FontSize(t.Rem(.85))
			if inlineTrack {
				overviewEmptyTrack(c, track).Grow(1).MinWidth(0)
			} else {
				ui.Box(c).Grow(1).AccessHidden(true)
			}
			ui.Icon(c, actionIcons["refresh"]).Size(t.Rem(.85), t.Rem(.85)).Shrink(0).
				Role(ui.RoleImage).Label(a.windowName(w) + " " + status).Description(description).Tooltip(a.joinParts(status, description))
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
							label.Tooltip(a.joinParts(a.text("limitEstimate"), a.forecastUnavailableReason(row, w, now)))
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
							ui.Text(c, a.windowName(w)).FontSize(t.Rem(.85)).TextColor(t.TextMuted)
							ui.Text(c, estimate).Grow(1).MinWidth(0).Bold().FontSize(t.Rem(.85)).
								Description(a.text("conditionalPace")).Tooltip(a.text("conditionalPace"))
						} else {
							heading := a.windowName(w)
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
								used = a.previousValue(used)
							}
							ui.Text(c, used).Bold().FontSize(t.Rem(.85)).TextColor(color)
						}
					})
				}
				if percentByMeter {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(.75)).Children(func() {
						if meterLine {
							if inlinePeriod {
								periodLabel(a.windowName(w)).Width(t.Rem(1.45)).Shrink(0)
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
	return a.resetDescriptionIn(w, now, old, exactForm)
}

// resetDescriptionIn is resetDescription with its instant in form.
func (a *App) resetDescriptionIn(w Window, now time.Time, old bool, form timeForm) string {
	if !w.ResetsAt.After(now) {
		return a.recordedResetDescription(w.ResetsAt, form)
	}
	if old {
		return a.joinParts(a.recordedResetDescription(w.ResetsAt, form), duration(w.ResetsAt.Sub(now)))
	}
	return a.joinParts(a.text("reset")+" "+duration(w.ResetsAt.Sub(now)), a.resetTime(w.ResetsAt, form))
}

func (a *App) recordedResetDescription(reset time.Time, form timeForm) string {
	if reset.IsZero() {
		return a.text("resetUnknown")
	}
	return a.text("recordedReset") + " " + a.resetTime(reset, form)
}

func (a *App) localWeekday(instant time.Time) string {
	local := instant.Local()
	if a.Japanese {
		return []string{"日", "月", "火", "水", "木", "金", "土"}[local.Weekday()]
	}
	return local.Format("Mon")
}
