package overview

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

func (a *App) collectionStatus() string {
	text := a.text("collection_" + a.collectionState)
	if a.collectionWarning {
		text = a.joinParts(text, a.text("collectionWarning"))
	}
	return text
}

// detailPeriod is one current period in the account details.
type detailPeriod struct {
	window Window
	eta    time.Duration
	// limitAt is the numeric or rough limit time before the reset.
	limitAt  time.Time
	tier     statusTier
	selected bool
	// reason is the estimate label, or the unavailable reason when the
	// period has neither an estimate nor a current-trend note.
	reason string
	// attention is the short word of a failed, refreshing, waiting or inactive reason.
	attention string
	note      forecastNote
	// noEstimate marks a period with neither an estimate nor a note.
	noEstimate bool
	// folded marks a period whose saved estimate sits under its chart.
	folded bool
}

// detailPeriods orders the current periods: a period selected from Outlook,
// then by status tier. A stale reading never moves a period.
func (a *App) detailPeriods(row Account, current []Window, now time.Time, old, showForecasts bool, savedEstimates map[string]savedEstimate) []detailPeriod {
	reachedObservation := row.QuotaState == "sampled" || a.currentQuotaResponse(row, now)
	accountKey := row.key()
	fromOutlook := a.forecastDetail.account == accountKey && a.forecastDetail.event != ""
	periods := make([]detailPeriod, 0, len(current))
	for _, w := range current {
		eta := a.remainingForecast(row, w, now)
		p := detailPeriod{window: w, eta: eta, tier: tierNormal}
		p.selected = fromOutlook && a.forecastDetail.event == forecastEventKey(accountKey, row.Usage, w)
		switch rough := a.roughForecastExpectedAt(row, w, now); {
		case old:
			// A stale reading keeps its original order.
		case w.Used >= 100:
			p.tier = tierReached
		case eta > 0:
			p.tier, p.limitAt = tierBeforeReset, now.Add(eta)
		case rough.After(now):
			p.tier, p.limitAt = tierBeforeReset, rough
		case w.Used >= nearLimitPercent:
			p.tier = tierNear
		}
		if showForecasts {
			p.reason, p.attention, p.note = a.periodForecastText(row, w, eta, now, old, reachedObservation)
			p.noEstimate = eta == 0 && p.note.label == ""
			_, saved := savedEstimates[windowKey(w.ID, w.Minutes)]
			p.folded = p.noEstimate && p.attention == "" && saved
		}
		periods = append(periods, p)
	}
	slices.SortStableFunc(periods, func(x, y detailPeriod) int {
		if x.selected != y.selected {
			if x.selected {
				return -1
			}
			return 1
		}
		if x.tier != y.tier {
			return cmp.Compare(x.tier, y.tier)
		}
		switch x.tier {
		case tierBeforeReset:
			return x.limitAt.Compare(y.limitAt)
		case tierNear:
			return cmp.Compare(y.window.Used, x.window.Used)
		}
		return 0
	})
	return periods
}

// usageNotices gives the attention band's lines, most severe first.
func (a *App) usageNotices(row Account, periods []detailPeriod, current []Window, now time.Time) []notice {
	// Outlook's selected period leads the rows; the band orders by severity.
	bySeverity := slices.Clone(periods)
	slices.SortStableFunc(bySeverity, func(x, y detailPeriod) int {
		if x.tier != y.tier {
			return cmp.Compare(x.tier, y.tier)
		}
		if x.tier == tierBeforeReset {
			return x.limitAt.Compare(y.limitAt)
		}
		return 0
	})
	var notices []notice
	// The band sorts by severity and keeps ties in order, so the expired
	// credential goes first among the danger lines.
	if a.savedAuthWarningExpired(row, now) {
		notices = append(notices, notice{text: a.text("usageNoticeSavedAuthExpired"), level: noticeDanger})
	}
	for _, p := range bySeverity {
		name, reset := a.windowName(p.window), p.window.ResetsAt
		switch p.tier {
		case tierReached:
			if reset.After(now) {
				notices = append(notices, notice{text: fmt.Sprintf(a.text("usageNoticeReached"), name, duration(reset.Sub(now))), level: noticeDanger})
			} else {
				notices = append(notices, notice{text: fmt.Sprintf(a.text("usageNoticeReachedUnknownReset"), name), level: noticeDanger})
			}
		case tierBeforeReset:
			key := "usageNoticeBeforeReset"
			if p.eta == 0 {
				key = "usageNoticeRoughBeforeReset"
			}
			notices = append(notices, notice{text: fmt.Sprintf(a.text(key), name, compactDuration(p.limitAt.Sub(now)), duration(reset.Sub(now))), level: noticeWarning})
		}
	}
	readFailed := a.text("forecastAttentionReadFailed")
	if row.RequestAuthentication == quotaRequestAuthRejected {
		notices = append(notices, notice{text: a.text("usageNoticeAuthRejected"), level: noticeWarning})
	} else if slices.ContainsFunc(periods, func(p detailPeriod) bool { return p.attention == readFailed }) {
		notices = append(notices, notice{text: a.text("usageNoticeReadFailed"), level: noticeWarning})
	}
	if a.displayReadingStale(row, current, now) {
		notices = append(notices, notice{text: a.text("usageNoticeStale"), level: noticeWarning})
	}
	return notices
}

// quotaDetail draws the attention band, the period cards, and the History and
// Forecast sections of the account details.
func (a *App) quotaDetail(c *ui.Context, row Account, now time.Time) {
	t := c.Theme()
	old := a.readingStale(row, now)
	current := currentWindows(row, now)
	showForecasts := row.QuotaState != "" && !a.localQuotaOnly()
	savedEstimates := a.chartedSavedEstimates(row, current, now)
	periods := a.detailPeriods(row, current, now, old, showForecasts, savedEstimates)
	var unavailable []string
	for _, p := range periods {
		if p.noEstimate {
			unavailable = append(unavailable, a.windowName(p.window)+": "+p.reason)
		}
	}
	a.noticeBand(c, a.usageNotices(row, periods, current, now))
	if advice := row.currentLaunchAdvice(now); advice != nil {
		timedTextBy(c, func(form timeForm) string { return a.launchAdviceText(advice, form) }).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
	}
	ui.Column(c.Key("usage-periods")).FillWidth().Gap(t.Space(1)).Children(func() {
		if len(current) == 0 && (len(pastWindows(row, now)) > 0 || row.openStatuslinePeriod(now) == nil) {
			ui.Text(c, a.summary(row, now)).FontSize(t.Rem(.85)).TextColor(t.TextMuted)
		}
		fromOutlook := a.forecastDetail.account == row.key() && a.forecastDetail.event != ""
		if fromOutlook && !isSavedForecastEvent(a.forecastDetail.event) && (len(periods) == 0 || !periods[0].selected) {
			ui.Text(c, a.forecastDetail.windowLabel+a.separator()+a.text("forecastSelectionLost")).
				FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted).Role(ui.RoleStatus)
		}
		if len(periods) > 0 {
			views := make([]periodView, len(periods))
			for i, p := range periods {
				views[i] = a.newPeriodView(c, row, p, now, old, showForecasts, fromOutlook)
			}
			a.usageCards(c, views)
		}
		if row.Usage != nil {
			if f := row.openStatuslinePeriod(now); f != nil {
				timedTextBy(c, func(form timeForm) string {
					return a.joinParts(a.statuslinePeriodDescription(f, form), a.recordedResetDescription(f.Window.ResetsAt, form))
				}).FontSize(t.Rem(.85)).TextColor(t.TextMuted)
			}
			for _, conflict := range row.Usage.WindowConflicts {
				if conflict.ResetsAt.After(now) {
					a.overviewMeter(c, row, Window{ID: conflict.ID}, false, false, now)
				}
			}
		}
		if row.QuotaState == "" {
			return
		}
		if len(periods) > 0 && !a.localQuotaOnly() && row.Tool == "codex" && a.currentQuotaResponse(row, now) {
			hasShort := slices.ContainsFunc(row.Usage.Windows, func(w Window) bool { return w.ID == "five_hour" })
			hasWeekly := slices.ContainsFunc(row.Usage.Windows, func(w Window) bool { return w.ID == "seven_day" })
			if hasShort != hasWeekly {
				missing := "5h"
				if hasShort {
					missing = "7d"
				}
				ui.Text(c, fmt.Sprintf(a.text("quotaResponseWindowOmitted"), missing)).
					FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted).Role(ui.RoleStatus)
			}
		}
		if row.GlobalMode == "unknown" {
			ui.Text(c, a.text("selectionUnknown")).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
		}
		if row.GlobalMode == "isolated" {
			ui.Text(c, a.text("isolatedGlobal")+": "+row.IsolatedAccount).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
		}
	})
	a.quotaPeriodCharts(c, row, current, now, savedEstimates)
	a.quotaHistoryDetails(c, row, now, current)
	a.forecastSection(c, row, periods, now, showForecasts, unavailable)
}

// periodView draws the parts of one period's card.
type periodView struct {
	period detailPeriod
	// identity draws the period heading, whose text is also its accessible
	// name.
	identity func()
	// trend draws the window's small trend chart, when it has one.
	trend func()
	// reset draws the reset's short form, with its exact form in the tooltip
	// and the accessible description.
	reset func()
	// forecast draws the limit-estimate action, or a note that refreshes.
	forecast func()
	// status draws the Near limit word of a period near its limit.
	status func()
}

func (a *App) newPeriodView(c *ui.Context, row Account, p detailPeriod, now time.Time, old, showForecasts, fromOutlook bool) periodView {
	t := c.Theme()
	w := p.window
	accountKey := row.key()
	displayStale := a.displayWindowStale(row, w, now)
	held := a.quotaReadingHeld(row)
	reading := a.quotaCapacity(w, old)
	if old && !displayStale {
		reading = usagePercent(w.Used) + " " + a.text("used")
	}
	liveTrend := a.currentQuotaTrend(row, w, now)
	trend := liveTrend
	hint := a.quotaTrendHint(liveTrend)
	guide := verifiedQuotaChartPeriod(w, liveTrend)
	if len(trend) == 0 && !row.hasSavedDetailPoint(w, now) {
		if at, verified := row.quotaDetailObservation(now); !at.IsZero() && !at.After(now) {
			trend = forecastTrend{{at: at, used: w.Used}}
			hint = a.joinParts(a.text("forecastHistoryOne"), a.exactMinuteTime(at))
			if verified {
				guide = verifiedQuotaChartPeriod(w, trend)
			}
		}
	}
	heading := a.joinParts(a.windowName(w), reading)
	if p.selected {
		heading = a.joinParts(heading, a.text("forecastSelected"))
	}
	// The card shows the remaining capacity; the description ends with the
	// usage, which an old reading's heading already gives.
	var lines []string
	if chart := a.quotaChartDescription(hint, guide); chart != "" {
		lines = append(lines, chart)
	}
	if p.folded {
		lines = append(lines, p.reason)
	}
	if !old {
		lines = append(lines, a.usageDescription(w))
	}
	description := strings.Join(lines, "\n")
	v := periodView{period: p}
	v.identity = func() {
		ui.Text(c, heading).Bold().Role(ui.RoleHeading).Level(4).FontSize(t.Rem(.85)).
			TextColor(meterColor(c, w, held)).Description(description).Tooltip(description)
	}
	v.trend = func() {
		if hint != "" {
			quotaSparkline(c, trend, true, guide)
		}
	}
	v.reset = func() {
		text := a.text("resetUnknown")
		if !w.ResetsAt.IsZero() {
			if displayStale {
				text = a.joinList(a.text("recordedReset"), a.localResetTime(w.ResetsAt, true))
			} else {
				text = a.joinList(fmt.Sprintf(a.text("usageResetIn"), duration(w.ResetsAt.Sub(now))), a.localResetTime(w.ResetsAt, true))
			}
		}
		details := a.resetDescription(w, now, displayStale)
		label := ui.Text(c, text).FontSize(t.Rem(.75)).TextColor(t.TextMuted).Description(details).Tooltip(details)
		if !displayStale && w.Used == 100 && !w.ResetsAt.IsZero() {
			label.Bold().FontSize(t.Rem(.85)).TextColor(t.Text)
		}
	}
	v.forecast = func() {
		if !showForecasts {
			return
		}
		if p.eta > 0 && fromOutlook {
			// The period opened from Outlook states its estimate as text.
			ui.Text(c, p.reason).FontSize(t.Rem(.8)).TextColor(t.Text).
				Description(a.text("conditionalPace")).Tooltip(a.text("conditionalPace"))
			return
		}
		if p.eta > 0 {
			event := forecastEventKey(accountKey, row.Usage, w)
			key := forecastEstimatePrefix + event
			hint := a.joinParts(a.text("forecastJumpToEstimate"), a.text("forecastOverview"), a.text("conditionalPace"))
			actionButtonBase(c.Key(key), "clock", p.reason, true).Padding(t.Space(.75), t.Space(1)).
				Label(p.reason+a.separator()+a.windowName(w)).Description(hint).Tooltip(hint).
				FocusBind(&a.focusTarget, key).OnClick(func() { a.openForecastEstimate(event) })
			return
		}
		// A note that counts down keeps its place and its refresh here. The
		// other notes are the period's Forecast line.
		if note := p.note; note.label != "" && note.refreshAfter > 0 {
			ui.Text(c, note.label).Bold().FontSize(t.Rem(.8)).Description(note.description).Tooltip(note.description)
			if !c.WindowHidden() {
				c.After(note.refreshAfter)
			}
			return
		}
		// Without an estimate, the short word of a failed, refreshing, waiting
		// or inactive reading stays in the warning color; the full reason is
		// the tooltip, the accessible description and the Forecast line.
		if p.attention != "" {
			ui.Text(c, p.attention).FontSize(t.Rem(.8)).TextColor(t.Warning).Description(p.reason).Tooltip(p.reason)
		}
	}
	v.status = func() {
		// Only a period near its limit has a word: a period at its limit, or
		// with a limit before the reset, is in the attention band. A stale
		// reading, a failed read or a rejected authentication claims no
		// status; the band and the reading section report it.
		failed := row.RequestAuthentication == quotaRequestAuthRejected || p.attention == a.text("forecastAttentionReadFailed")
		if old || failed || p.tier != tierNear {
			return
		}
		a.statusWord(c, p.tier)
	}
	return v
}

// usageDescription gives the remaining capacity with the usage, for the
// accessible description of a current reading's heading.
func (a *App) usageDescription(w Window) string {
	remaining := "0%"
	if w.Used < 100 {
		remaining = usagePercent(100 - w.Used)
		if 100-w.Used < 1 {
			remaining = "<1%"
		}
	}
	return fmt.Sprintf(a.text("usageRemainingUsed"), remaining, usagePercent(w.Used))
}

func (a *App) periodOutline(c *ui.Context) ui.Color {
	if c.Preferences().HighContrast {
		return c.Theme().Text
	}
	return c.Theme().Accent
}

// usageCards gives one card per period: two periods sit side by side when
// there is room (tableFits), otherwise the cards stack. A card is two lines, the
// heading with the small chart and the reset with the status word of a period
// near its limit, then the limit-estimate action when there is one.
func (a *App) usageCards(c *ui.Context, views []periodView) {
	t := c.Theme()
	cards := ui.Column(c.Key("quota-periods")).FillWidth().Gap(t.Space(1.5))
	if len(views) == 2 && tableFits(c) {
		cards.Grid().Columns(2).AlignItems(ui.Stretch)
	}
	cards.Children(func() {
		for _, v := range views {
			w := v.period.window
			card := ui.Column(c.Key(windowKey(w.ID, w.Minutes))).FillWidth().MinWidth(0).Gap(t.Space(.25)).Padding(t.Space(.5), t.Space(1.25)).Background(t.Background).Radius(t.Radius)
			if v.period.selected {
				card.Border(1, a.periodOutline(c))
			}
			card.Children(func() {
				ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).GapX(t.Space(1)).GapY(t.Space(.25)).Children(func() {
					v.identity()
					v.trend()
				})
				ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).GapX(t.Space(1)).GapY(t.Space(.25)).Children(func() {
					v.reset()
					v.status()
				})
				v.forecast()
			})
		}
	})
}

// forecastSection gives each period's estimate, trend note or full reason,
// and the previous-period sentence, before the forecast conditions.
func (a *App) forecastSection(c *ui.Context, row Account, periods []detailPeriod, now time.Time, showForecasts bool, unavailable []string) {
	t := c.Theme()
	type line struct {
		window                 Window
		text, description      string
		warning                bool
		scenario, scenarioFull string
	}
	var lines []line
	for _, p := range periods {
		l := line{window: p.window}
		if s, ok := a.quotaPeriodFor(row, p.window); ok {
			l.scenario, l.scenarioFull = a.quotaPeriodScenarioText(s, now)
		}
		switch {
		case !showForecasts || p.folded:
		case p.eta > 0:
			l.text, l.description = fmt.Sprintf(a.text("forecastLineCurrentPace"), p.reason), a.text("conditionalPace")
		case p.note.label != "":
			l.text, l.description = p.note.label, p.note.description
		case p.noEstimate:
			l.text, l.warning = p.reason, p.attention != ""
		}
		if l.text != "" || l.scenario != "" {
			lines = append(lines, l)
		}
	}
	if !showForecasts && len(lines) == 0 || len(periods) == 0 {
		return
	}
	ui.Column(c.Key("usage-forecast")).FillWidth().Gap(t.Space(.75)).Children(func() {
		sectionHeading(c, a.text("usageForecastTitle"))
		for _, l := range lines {
			ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(t.Space(1)).Children(func() {
				ui.Text(c, a.windowName(l.window)).Bold().FontSize(t.Rem(.8)).Shrink(0).MinWidth(t.Rem(1.75))
				ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(t.Space(.25)).Children(func() {
					if l.text != "" {
						color := t.Text
						if l.warning {
							color = t.Warning
						}
						text := ui.Text(c, l.text).FillWidth().FontSize(t.Rem(.8)).TextColor(color)
						if l.description != "" {
							text.Description(l.description).Tooltip(l.description)
						}
					}
					if l.scenario != "" {
						ui.Text(c, l.scenario).FillWidth().FontSize(t.Rem(.75)).Description(l.scenarioFull).Tooltip(l.scenarioFull)
					}
				})
			})
		}
		if showForecasts {
			a.quotaObservationDetails(c.Key("quota-observation:"+row.key()), row, now, unavailable)
		}
	})
}

// periodForecastText gives a period's estimate label; without one, the current
// trend's note, or else the reason no estimate is shown with the short word of
// a failed, refreshing, waiting or inactive reason.
func (a *App) periodForecastText(row Account, w Window, eta time.Duration, now time.Time, old, reached bool) (reason, attention string, note forecastNote) {
	if label := a.forecastEstimateLabel(eta); label != "" {
		return label, "", forecastNote{}
	}
	if note := a.currentForecastNote(row, w, now, old); note.label != "" {
		return "", "", note
	}
	switch {
	case w.Used >= 100 && reached:
		return a.text("forecast_reached"), "", forecastNote{}
	case row.RequestAuthentication == quotaRequestAuthRejected:
		// The detail states the read failure; forecastUnavailable names the 401 itself.
		return a.text("forecast_read_failed"), a.text("forecastAttentionReadFailed"), forecastNote{}
	}
	reason, attention = a.forecastUnavailable(row, w, now)
	return reason, attention, forecastNote{}
}

func (a *App) quotaCapacity(w Window, old bool) string {
	if old {
		return a.previousValue(usagePercent(w.Used))
	}
	if w.Used >= 100 {
		return usagePercent(w.Used)
	}
	remaining := 100 - w.Used
	amount := usagePercent(remaining)
	if remaining < 1 {
		amount = "<1%"
	}
	return fmt.Sprintf(a.text("quotaCapacity"), amount)
}

func (row Account) quotaResponseAt(now time.Time) time.Time {
	if row.Usage != nil {
		if observed := row.Usage.Observation; observed.hasResponseBy(row.QuotaObservedAt) && !observed.At.After(now) {
			return observed.At
		}
	}
	return time.Time{}
}

func (reading *Reading) claudeReplayReceivedAt() time.Time {
	if reading.hasLocalQuotaProvenance() && reading.Source == "cache" {
		return reading.Observation.claudeProviderAt()
	}
	return time.Time{}
}

func (row Account) quotaDetailObservation(now time.Time) (at time.Time, verified bool) {
	if at := row.quotaResponseAt(now); !at.IsZero() {
		return at, true
	}
	if at := row.Usage.claudeReplayReceivedAt(); !at.IsZero() && !at.After(now) {
		return at, true
	}
	if at := row.Usage.recordedAt(); !at.IsZero() {
		return at, true
	}
	if row.Usage != nil {
		if o := row.Usage.Observation; o != nil && !o.AppServerReceivedAt.IsZero() {
			return o.AppServerReceivedAt.Time, true
		}
		if row.Usage.PreviousVerified {
			return row.Usage.ObservedAt, true
		}
	}
	return row.Usage.displayObservationTime(), false
}

// quotaObservationDetails holds the estimate's condition and each period's
// unavailable reason. When the response time is unknown, the collapsed trigger
// carries that notice as its description.
func (a *App) quotaObservationDetails(c *ui.Context, row Account, now time.Time, unavailable []string) {
	t := c.Theme()
	unknown := ""
	if short, _ := a.responseTime(row, now); short == "" && row.Usage != nil && row.Usage.Observation != nil {
		unknown = a.text("responseTimeUnknown")
	}
	group := ui.Column(c).FillWidth().Gap(t.Space(1))
	open := ui.Local(group, "expanded", func() bool { return false })
	group.Children(func() {
		disclosure := ui.CollapsibleBase(c, open)
		trigger := disclosure.Trigger.Label(a.text("quotaObservationDetails")).FillWidth().AlignItems(ui.Center).Gap(t.Space(1)).Radius(t.Radius)
		if unknown != "" {
			trigger.Description(unknown).Tooltip(unknown)
		}
		if trigger.Hovered() {
			trigger.Background(t.SurfaceHover)
		}
		trigger.Children(func() {
			ui.Icon(c, actionIcons["back"]).Size(12, 12).Rotate(180 + 90*disclosure.Progress()).AccessHidden(true)
			ui.Text(c, a.text("quotaObservationDetails")).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
		})
		if *open {
			trigger.OnShortcut(0, ui.KeyEscape, func() { *open = false })
		}
		disclosure.Panel(func() {
			ui.Text(c, a.text("conditionalPace")).FillWidth().FontSize(t.Rem(.75)).TextColor(t.TextMuted)
			for _, line := range unavailable {
				ui.Text(c, line).FillWidth().FontSize(t.Rem(.75)).TextColor(t.TextMuted)
			}
		}).FillWidth().Gap(t.Space(1))
	})
}

// responseTime names the client response time, or a replayed reading's
// receipt time, in its short form, and gives its exact form.
func (a *App) responseTime(row Account, now time.Time) (short, exact string) {
	value, exact, client := a.responseFact(row, now)
	if client {
		return a.text("clientResponseTime") + ": " + value, exact
	}
	return value, exact
}

// responseFact is the value of the response row: the client response time
// alone (client), or a replayed reading's receipt time with its words.
func (a *App) responseFact(row Account, now time.Time) (short, exact string, client bool) {
	if responseAt := row.quotaResponseAt(now); !responseAt.IsZero() {
		return shortTime(responseAt), exactTime(responseAt), true
	}
	if receiptAt := row.Usage.claudeReplayReceivedAt(); !receiptAt.IsZero() && !receiptAt.After(now) {
		return a.quotaEvidenceTime(row.Usage, localShortDateTime), a.quotaEvidenceTime(row.Usage, localDateTimeSeconds), false
	}
	return "", "", false
}

// responseTimeFact adds the client response time, or the notice that it is
// unknown.
func (a *App) responseTimeFact(list *factList, row Account, now time.Time) {
	if row.QuotaState == "" || a.localQuotaOnly() {
		return
	}
	if short, exact, _ := a.responseFact(row, now); short != "" {
		list.text(a.text("factResponse"), short, exact)
	} else if row.Usage != nil && row.Usage.Observation != nil {
		list.text(a.text("factResponse"), a.text("responseTimeUnknown"), "")
	}
}

// readingNoteFacts adds the reading's time, age with the stale label, and
// source. They appear once, under the Current usage heading that opens
// Reading and authentication.
func (a *App) readingNoteFacts(list *factList, row Account, now time.Time) {
	if row.Usage == nil || len(row.Usage.Windows) == 0 {
		return
	}
	c := list.c
	t := c.Theme()
	localFile := row.Usage.Source == "local"
	source := "sourceCache"
	observedAt := row.Usage.ObservedAt
	replayAt := row.Usage.claudeReplayReceivedAt()
	if replayAt.After(now) {
		replayAt = time.Time{}
	}
	if localFile {
		source = "sourceLocal"
	} else if o := row.Usage.Observation; o != nil && !o.AppServerReceivedAt.IsZero() {
		source = "sourceAppServer"
		observedAt = o.AppServerReceivedAt.Time
	} else if responseAt := row.quotaResponseAt(now); !responseAt.IsZero() {
		source = "sourceProvider"
		observedAt = responseAt
		if row.Usage.Source == "app_server" {
			source = "sourceAppServer"
		} else if row.LiveFileStatus == quotaLiveFileSampled {
			source = "quotaLiveFileSampled"
		}
	} else if !replayAt.IsZero() {
		observedAt = replayAt
	}
	moment, exact, age := a.readingTime(row, observedAt, replayAt, now)
	list.text(a.text("factTime"), moment, exact)
	stale := a.displayReadingStale(row, currentWindows(row, now), now)
	if age != "" || stale {
		list.add(a.text("age"), func() {
			ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).GapX(t.Space(1.5)).GapY(t.Space(.25)).Children(func() {
				if age != "" {
					ui.Text(c, age).FontSize(t.Rem(.8))
				}
				if stale {
					ui.Text(c, a.text("stale")).Bold().FontSize(t.Rem(.8)).TextColor(t.Warning)
				}
			})
		})
	}
	list.text(a.text("source"), a.text(source), "")
}

// readingTime names the reading's time in its short form, gives its exact
// form, and its age when it is known; an unknown time gives only that notice.
func (a *App) readingTime(row Account, observedAt, replayAt, now time.Time) (short, exact, age string) {
	switch {
	case observedAt.IsZero():
		return "", "", a.text("ageUnknown")
	case !row.Usage.recordedAt().IsZero():
		return a.quotaEvidenceTime(row.Usage, localShortDateTime), a.quotaRecordingTimeDetails(row.Usage), ""
	case row.Usage.Source == "local":
		return a.quotaEvidenceTime(row.Usage, localShortDateTime), a.quotaEvidenceTime(row.Usage, localDateTimeSeconds), a.text("ageUnknown")
	}
	exact = exactTime(observedAt)
	if !replayAt.IsZero() {
		exact = a.quotaEvidenceTime(row.Usage, localDateTimeSeconds)
	}
	return fmt.Sprintf(a.text("usageAsOf"), shortTime(observedAt)), exact, fmt.Sprintf(a.text("usageAgo"), duration(now.Sub(observedAt)))
}

func globalMarked(row Account) bool {
	return row.Active || row.GlobalMode == "isolated" && row.IsolatedAccount == row.Name
}
