package overview

import (
	"cmp"
	"fmt"
	"slices"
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

// quotaDetail draws the attention band and the Current usage, Forecast and
// History sections of the account details.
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
	ui.Column(c.Key("usage-current")).FillWidth().Gap(t.Space(1)).Children(func() {
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).GapX(t.Space(2)).GapY(t.Space(.5)).Children(func() {
			sectionHeading(c, a.text("usageCurrentTitle"))
			a.readingNote(c, row, now)
		})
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
			if tableFits(c) {
				a.usageTable(c, views, showForecasts)
			} else {
				a.usageCards(c, views)
			}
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
	a.forecastSection(c, row, periods, now, showForecasts, unavailable)
	a.quotaPeriodCharts(c, row, current, now, savedEstimates)
	a.quotaHistoryDetails(c, row, now, current)
}

// periodView draws the parts of one period, shared by the table row and the card.
type periodView struct {
	period detailPeriod
	// identity draws the window name, which carries the period heading as its
	// accessible name.
	identity func()
	usage    func()
	reset    func()
	forecast func()
	status   func()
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
	description := a.quotaChartDescription(hint, guide)
	if p.folded {
		if description != "" {
			description += "\n"
		}
		description += p.reason
	}
	described := hint != "" || p.folded
	v := periodView{period: p}
	v.identity = func() {
		label := ui.Text(c, a.windowName(w)).Bold().Role(ui.RoleHeading).Level(4).FontSize(t.Rem(.85)).
			TextColor(meterColor(c, w, held)).Label(heading)
		if described {
			label.Description(description).Tooltip(description)
		}
		if p.selected {
			ui.Text(c, a.text("forecastSelected")).FontSize(t.Rem(.7)).TextColor(t.TextMuted).AccessHidden(true)
		}
	}
	bar := func() {
		// The cell's text gives the values; the list keeps the labelled meters.
		fill, track := meterColor(c, w, held), t.Border
		if c.Preferences().HighContrast {
			track = t.TextMuted
		}
		ui.Box(c).Grow(1).Basis(0).MinWidth(0).Height(t.Space(.5)).AccessHidden(true).IgnoreInput(true).
			Draw(func(p *ui.Painter, r ui.Rect) {
				p.Fill(r, track, r.H/2)
				if w.Used > 0 {
					p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W * float32(min(w.Used, 100)/100), H: r.H}, fill, r.H/2)
				}
			})
	}
	v.usage = func() {
		ui.Text(c, a.usageCellText(w, old, displayStale)).FillWidth().FontSize(t.Rem(.8)).TextColor(t.Text)
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(1)).Children(func() {
			bar()
			if hint != "" {
				quotaSparkline(c, trend, true, guide)
			}
		})
	}
	v.reset = func() {
		lines := []string{a.text("resetUnknown")}
		if !w.ResetsAt.IsZero() {
			if displayStale {
				lines = []string{a.text("recordedReset"), a.localResetTime(w.ResetsAt, true)}
			} else {
				lines = []string{fmt.Sprintf(a.text("usageResetIn"), duration(w.ResetsAt.Sub(now))), a.localResetTime(w.ResetsAt, true)}
			}
		}
		details := a.resetDescription(w, now, displayStale)
		emphasis := !displayStale && w.Used == 100 && !w.ResetsAt.IsZero()
		ui.Column(c).Gap(t.Space(.25)).Tooltip(details).Children(func() {
			for i, line := range lines {
				label := ui.Text(c, line).FontSize(t.Rem(.75)).TextColor(t.TextMuted)
				if i == 0 {
					label.Description(details)
				}
				if emphasis {
					label.Bold().FontSize(t.Rem(.85)).TextColor(t.Text)
				}
			}
		})
	}
	v.forecast = func() {
		if !showForecasts {
			return
		}
		if p.eta > 0 && !fromOutlook {
			event := forecastEventKey(accountKey, row.Usage, w)
			key := forecastEstimatePrefix + event
			hint := a.joinParts(a.text("forecastJumpToEstimate"), a.text("forecastOverview"), a.text("conditionalPace"))
			actionButtonBase(c.Key(key), "clock", p.reason, true).Padding(t.Space(.75), t.Space(1)).
				Label(p.reason+a.separator()+a.windowName(w)).Description(hint).Tooltip(hint).
				FocusBind(&a.focusTarget, key).OnClick(func() { a.openForecastEstimate(event) })
			return
		}
		if note := p.note; note.label != "" {
			label := ui.Text(c, note.label).FontSize(t.Rem(.8)).TextColor(t.TextMuted).Description(note.description).Tooltip(note.description)
			if note.refreshAfter > 0 {
				label.Bold().TextColor(t.Text)
				if !c.WindowHidden() {
					c.After(note.refreshAfter)
				}
			}
			return
		}
		// Without an estimate, the full reason is the tooltip, the accessible
		// description, the period's Forecast line and a line in the
		// forecast conditions disclosure.
		if p.attention != "" {
			ui.Text(c, p.attention).FontSize(t.Rem(.8)).TextColor(t.Warning).Description(p.reason).Tooltip(p.reason)
			return
		}
		if p.folded {
			// The saved estimate under the chart speaks for this period.
			return
		}
		if p.eta == 0 {
			if label := a.compactForecastLabel(a.currentForecastState(row, w, now, old)); label != "" {
				ui.Text(c, label).FontSize(t.Rem(.8)).TextColor(t.TextMuted).Description(p.reason).Tooltip(p.reason)
				return
			}
			ui.Icon(c, actionIcons["info"]).Size(14, 14).Role(ui.RoleImage).
				TextColor(t.TextMuted).Label(p.reason).Tooltip(p.reason)
			return
		}
		ui.Text(c, p.reason).FontSize(t.Rem(.8)).TextColor(t.Text).
			Description(a.text("conditionalPace")).Tooltip(a.text("conditionalPace"))
	}
	v.status = func() {
		// A stale reading, a failed read or a rejected authentication claims
		// no status; the band and the note report it. Normal is also left out
		// beside a refreshing, waiting or inactive reading.
		failed := row.RequestAuthentication == quotaRequestAuthRejected || p.attention == a.text("forecastAttentionReadFailed")
		if old || failed || p.tier == tierNormal && p.attention != "" {
			return
		}
		a.statusWord(c, p.tier)
	}
	return v
}

// usageCellText gives the remaining capacity with the usage, or the old reading.
func (a *App) usageCellText(w Window, old, displayStale bool) string {
	if old {
		if !displayStale {
			return usagePercent(w.Used) + " " + a.text("used")
		}
		return a.previousValue(usagePercent(w.Used))
	}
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

// usageForecastColumn is the forecast column's index and the key of its cell.
const usageForecastColumn = 3

// usageTable gives one row per period at standard text size.
func (a *App) usageTable(c *ui.Context, views []periodView, showForecasts bool) {
	t := c.Theme()
	last := a.text("usageColumnStatus")
	if showForecasts {
		last = a.text("usageColumnForecast")
	}
	columns := []tableColumn{
		{a.text("usageColumnWindow"), .55},
		{a.text("usageColumnRemaining"), 1.15},
		{a.text("usageColumnReset"), 1},
		{last, 1.3},
	}
	// The table, its rows and the forecast cell share their keys with the
	// cards, so focus on an estimate survives a change of layout.
	readOnlyTable(c.Key("quota-periods"), a.text("usageCurrentTitle"), columns, tableRows{
		count: len(views),
		key:   func(i int) string { return windowKey(views[i].period.window.ID, views[i].period.window.Minutes) },
		style: func(i int, row ui.Element) {
			if views[i].period.selected {
				row.Border(1, a.periodOutline(c))
			}
		},
		cell: func(i, column int) {
			v := views[i]
			switch column {
			case 0:
				v.identity()
			case 1:
				v.usage()
			case 2:
				v.reset()
			default:
				v.forecast()
				v.status()
			}
		},
	}).Padding(t.Space(1), 0).Background(t.Background).Radius(t.Radius)
}

// usageCards stacks one card per period at larger text sizes or narrow widths.
func (a *App) usageCards(c *ui.Context, views []periodView) {
	t := c.Theme()
	ui.Column(c.Key("quota-periods")).FillWidth().Gap(t.Space(1.5)).Children(func() {
		for _, v := range views {
			w := v.period.window
			card := ui.Column(c.Key(windowKey(w.ID, w.Minutes))).FillWidth().MinWidth(0).Gap(t.Space(1)).Padding(t.Space(1.5)).Background(t.Background).Radius(t.Radius)
			if v.period.selected {
				card.Border(1, a.periodOutline(c))
			}
			card.Children(func() {
				v.identity()
				v.usage()
				v.reset()
				ui.Column(c.Key(usageForecastColumn)).FillWidth().Gap(t.Space(.5)).AlignItems(ui.Start).Children(func() {
					v.forecast()
					v.status()
				})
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
	if responseAt := row.quotaResponseAt(now); !responseAt.IsZero() {
		return a.text("clientResponseTime") + ": " + shortTime(responseAt), exactTime(responseAt)
	}
	if receiptAt := row.Usage.claudeReplayReceivedAt(); !receiptAt.IsZero() && !receiptAt.After(now) {
		return a.quotaEvidenceTime(row.Usage, localShortDateTime), a.quotaEvidenceTime(row.Usage, localDateTimeSeconds)
	}
	return "", ""
}

// responseTimeLine states the client response time or that it is unknown.
func (a *App) responseTimeLine(c *ui.Context, row Account, now time.Time) {
	if row.QuotaState == "" || a.localQuotaOnly() {
		return
	}
	t := c.Theme()
	if short, exact := a.responseTime(row, now); short != "" {
		timedText(c, short, exact).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
	} else if row.Usage != nil && row.Usage.Observation != nil {
		ui.Text(c, a.text("responseTimeUnknown")).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
	}
}

// readingNote gives the reading's time, source, age and stale label once,
// beside the Current usage heading.
func (a *App) readingNote(c *ui.Context, row Account, now time.Time) {
	if row.Usage == nil || len(row.Usage.Windows) == 0 {
		return
	}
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
	ui.Row(c).Wrap().AlignItems(ui.Center).GapX(t.Space(1.5)).GapY(t.Space(.25)).Children(func() {
		if moment != "" {
			timedText(c, moment, exact).FontSize(t.Rem(.75)).TextColor(t.TextMuted)
		}
		ui.Text(c, a.text(source)).FontSize(t.Rem(.75)).TextColor(t.TextMuted)
		if age != "" {
			ui.Text(c, age).FontSize(t.Rem(.75)).TextColor(t.TextMuted)
		}
		if a.displayReadingStale(row, currentWindows(row, now), now) {
			ui.Text(c, a.text("stale")).Bold().FontSize(t.Rem(.75)).TextColor(t.Warning)
		}
	})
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
