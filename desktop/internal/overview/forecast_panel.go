package overview

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

type forecastDetailRoute struct {
	account     string
	event       string
	windowLabel string
}

type limitEvent struct {
	account  string
	window   Window
	eta      time.Duration
	key      string
	recorded bool
	// rough marks the CLI's rough estimate for an uneven pace.
	rough bool
	trend forecastTrend
}

const (
	forecastEventPrefix    = "forecast-event:"
	forecastEstimatePrefix = "forecast-estimate:"
	forecastSavedPrefix    = "forecast-saved:"
)

func forecastEventKey(account string, reading *Reading, w Window) string {
	key := forecastEventPrefix + account + "/" + windowKey(w.ID, w.Minutes) + "/"
	if !w.ResetsAt.IsZero() {
		return key + w.ResetsAt.UTC().Format(time.RFC3339Nano)
	}
	if reading == nil || reading.Observation == nil {
		return ""
	}
	// Without a reset deadline, only the original response can identify this reading.
	o := reading.Observation
	if o.Delivery != "remote_response" || o.TimeBasis != "client_response" || o.At.IsZero() {
		return ""
	}
	return key + "response/" + o.At.UTC().Format(time.RFC3339Nano)
}

func (a *App) limitEvents(now time.Time) []limitEvent {
	var events []limitEvent
	localOnly := a.localQuotaOnly()
	for _, row := range a.visibleAccounts() {
		response := !localOnly && a.currentQuotaResponse(row, now)
		recorded := a.live && a.hasRecordedQuota(row.Usage)
		if !response && !recorded {
			continue
		}
		currentUsage := a.currentOutlookUsage(row, now)
		for _, w := range currentWindows(row, now) {
			var eta time.Duration
			rough := false
			if response {
				eta = a.remainingForecast(row, w, now)
				if eta == 0 {
					eta = max(0, a.roughForecastExpectedAt(row, w, now).Sub(now))
					rough = eta > 0
				}
			}
			reached := currentUsage && w.Used == 100 && (response || !w.ResetsAt.IsZero())
			if reached || eta > 0 {
				account := row.key()
				event := limitEvent{account: account, window: w, eta: eta, key: forecastEventKey(account, row.Usage, w), recorded: recorded, rough: rough}
				if eta > 0 {
					event.trend = a.currentQuotaTrend(row, w, now)
				}
				events = append(events, event)
			}
		}
	}
	slices.SortFunc(events, func(x, y limitEvent) int {
		if order := cmp.Compare(x.eta, y.eta); order != 0 {
			return order
		}
		if x.eta == 0 {
			// Unscheduled resets follow the known reset times.
			if x.window.ResetsAt.IsZero() && !y.window.ResetsAt.IsZero() {
				return 1
			}
			if y.window.ResetsAt.IsZero() && !x.window.ResetsAt.IsZero() {
				return -1
			}
			if order := x.window.ResetsAt.Compare(y.window.ResetsAt); order != 0 {
				return order
			}
		}
		return cmp.Or(cmp.Compare(x.account, y.account), cmp.Compare(x.window.Minutes, y.window.Minutes), cmp.Compare(x.window.ID, y.window.ID))
	})
	return events
}

func (a *App) currentOutlookUsage(row Account, now time.Time) bool {
	return row.Usage != nil && !row.Usage.ObservedAt.IsZero() &&
		!row.Usage.ObservedAt.After(now) && !a.readingStale(row, now)
}

func (a *App) sharedClaudeOutlook(now time.Time) *Reading {
	reading := a.visibleSharedClaudeQuota(now)
	row := Account{Tool: "claude", Usage: reading}
	if !a.currentOutlookUsage(row, now) {
		return nil
	}
	reached := *reading
	reached.Windows = nil
	for _, w := range currentWindows(row, now) {
		if w.Used == 100 && !w.ResetsAt.IsZero() {
			reached.Windows = append(reached.Windows, w)
		}
	}
	if len(reached.Windows) == 0 {
		return nil
	}
	return &reached
}

func (a *App) toggleForecast() {
	if a.forecastDetail.event != "" {
		a.returnToForecast()
		return
	}
	a.cancelAccountDetailChecks()
	a.forecastOpen = !a.forecastOpen
	a.forecastRevealKey = ""
	a.focusTarget = "forecast"
	a.forecastList = ui.ListState{}
	if a.forecastOpen && a.overviewStarted {
		a.readOverview(false, overviewReadDetail)
	}
	if !a.forecastOpen && a.forecastReturnEvent != "" {
		if a.detailOpen {
			a.focusTarget = accountDrawerHeadingKey
			if slices.ContainsFunc(a.limitEvents(a.Now()), func(event limitEvent) bool {
				return event.account == a.selected && event.key == a.forecastReturnEvent && event.eta > 0
			}) {
				a.focusTarget = forecastEstimatePrefix + a.forecastReturnEvent
			}
		}
		a.forecastReturnEvent = ""
	}
}

func (a *App) openForecastEstimate(event string) {
	a.toggleForecast()
	a.forecastRevealKey = event
	a.forecastReturnEvent = event
}

func (a *App) openForecastDetail(route forecastDetailRoute) {
	a.forecastDetail = route
	a.focusTarget = "back"
}

func (a *App) returnToForecast() {
	a.cancelAccountDetailChecks()
	a.forecastRevealKey = a.forecastDetail.event
	a.forecastDetail = forecastDetailRoute{}
}

func (a *App) revealForecastEvent(events []limitEvent) {
	event := a.forecastRevealKey
	if event == "" {
		if strings.HasPrefix(a.focusTarget, forecastEventPrefix) && !slices.ContainsFunc(events, func(candidate limitEvent) bool {
			return candidate.key == a.focusTarget
		}) || isSavedForecastEvent(a.focusTarget) && !a.savedOutlookCardShown(a.focusTarget, events) {
			a.focusTarget = "forecast"
		}
		return
	}
	a.forecastRevealKey = ""
	a.focusTarget = "forecast"
	if isSavedForecastEvent(event) {
		if a.savedOutlookCardShown(event, events) {
			a.focusTarget = event
		}
		return
	}
	for i, candidate := range events {
		if candidate.key == event {
			a.forecastList.ScrollIntoView(i)
			a.focusTarget = event
			return
		}
	}
}

const forecastNextKey = "forecast-next"

func (a *App) forecastPanel(c *ui.Context, now time.Time, events []limitEvent) {
	t := c.Theme()

	// Reset rows sort first. A positive index means the estimates follow them.
	earliest := slices.IndexFunc(events, func(event limitEvent) bool { return event.eta > 0 })
	if earliest <= 0 && a.focusTarget == forecastNextKey {
		a.focusTarget = "forecast"
	}
	ui.Column(c.Key("forecast-panel")).FillWidth().Grow(1).Padding(t.Space(1), t.Space(2)).Gap(t.Space(1)).Children(func() {
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(1)).Children(func() {
			ui.Text(c, a.text("forecastOverview")).Grow(1).MinWidth(t.Rem(6)).Role(ui.RoleHeading).Level(2).Bold().FontSize(t.Rem(.88))
			if earliest > 0 {
				a.forecastNextAction(c.Key(forecastNextKey), events[earliest])
			}
		})
		shared := a.sharedClaudeOutlook(now)
		a.sharedClaudeQuota(c, shared, now, false, false)
		if len(events) == 0 {
			a.forecastList = ui.ListState{}
			if !a.loading && !a.failed && !a.overviewPending {
				if message := a.forecastEmptyState(now, shared != nil); message != "" {
					ui.Text(c, a.text(message)).FontSize(t.Rem(.8)).TextColor(t.TextMuted).Role(ui.RoleStatus)
				}
			}
			a.savedQuotaOutlook(c)
			return
		}
		a.forecastList.Key = func(i int) any {
			return events[i].key
		}
		// The same-pace condition applies to the numeric estimates only; a rough row
		// states its own basis.
		listNote := ""
		if slices.ContainsFunc(events, func(e limitEvent) bool { return e.eta > 0 && !e.rough }) {
			listNote = a.text("conditionalPace")
		}
		ui.List(c.Key("events"), &a.forecastList, len(events), func(i int) {
			e := events[i]
			tool, _, _ := strings.Cut(e.account, "/")
			windowLabel := a.windowName(e.window)
			name := a.joinParts(strings.Replace(e.account, "/", " / ", 1), windowLabel)
			value, hint, color := a.forecastEstimateLabel(e.eta), a.text("conditionalPace"), t.Text
			if e.rough {
				value, _ = a.roughQuotaLimitLabel(e.eta, e.window.ResetsAt.Sub(now))
				hint = a.text("forecastRoughBasis")
			}
			usage := usagePercent(e.window.Used)
			resetLine := a.outlookResetLine(e, now)
			// limitEvents lists only estimates that fall before the reset.
			beforeReset := e.eta > 0
			usageColor := t.TextMuted
			if e.eta == 0 {
				reached := "100%"
				if e.recorded {
					reached = a.text("forecastLocalReached")
				}
				value, hint = reached, a.resetDescription(e.window, now, false)
				color = meterColor(c, e.window, false)
			} else {
				hint = a.joinParts(usage+" "+a.text("used"), hint)
				if beforeReset {
					color = t.Warning
				}
				if e.window.Used >= nearLimitPercent {
					usageColor = t.Warning
				}
				if c.Preferences().HighContrast {
					color, usageColor = t.Text, t.Text
				}
			}
			// The same-pace condition is stated once, on the list.
			spoken := value
			if e.eta > 0 {
				spoken = a.joinParts(spoken, usage+" "+a.text("used"))
				if e.rough {
					spoken = a.joinParts(spoken, a.text("forecastRoughBasis"))
				}
			}
			if resetLine != "" {
				spoken = a.joinParts(spoken, resetLine)
			}
			if beforeReset {
				spoken = a.joinParts(spoken, a.text("usageStateBeforeReset"))
			}
			trendHint := a.quotaTrendHint(e.trend)
			if trendHint != "" {
				spoken = a.joinParts(spoken, trendHint)
			}
			tooltip := hint
			if trendHint != "" {
				tooltip += "\n" + trendHint
			}
			key := e.key
			open := func() {
				a.openForecastDetail(forecastDetailRoute{account: e.account, event: key, windowLabel: windowLabel})
			}
			button := ui.ButtonBase(c.Key(key)).FillWidth().Radius(t.Radius).Label(name).Description(spoken+a.separator()+a.text("forecastOpenAccount")).
				FocusBind(&a.focusTarget, key).OnClick(open)
			if button.Hovered() {
				button.Background(t.SurfaceHover)
			}
			button.Children(func() {
				content := ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(1))
				if trendHint != "" {
					content.Tooltip(tooltip)
				}
				content.Children(func() {
					providerMark(c, tool, 16)
					ui.Column(c).Grow(1).MinWidth(0).Children(func() {
						ui.Text(c, name).FillWidth().FontSize(t.Rem(.78)).TextColor(t.TextMuted)
						label := ui.Text(c, value).FillWidth().FontSize(t.Rem(.85)).Bold().TextColor(color)
						if trendHint == "" {
							label.Tooltip(tooltip)
						}
						if resetLine != "" || beforeReset {
							ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(1)).Children(func() {
								if resetLine != "" {
									ui.Text(c, resetLine).FontSize(t.Rem(.75)).TextColor(t.TextMuted).AccessHidden(true)
								}
								if beforeReset {
									a.statusWord(c, tierBeforeReset)
								}
							})
						}
					})
					if e.eta > 0 {
						quotaSparkline(c, e.trend, false, quotaChartSpan{})
						percent := ui.Text(c, usage).Shrink(0).FontSize(t.Rem(.8)).TextColor(usageColor).AccessHidden(true)
						if e.window.Used >= nearLimitPercent {
							percent.Bold()
						}
					}
					ui.Icon(c, actionIcons["back"]).Size(14, 14).Rotate(180).TextColor(t.TextMuted).AccessHidden(true)
				})
			})
		}).FillWidth().Grow(1).Gap(t.Space(1)).Focusable().Label(a.text("forecastEvents")).Description(listNote)
	})
}

// outlookResetLine gives a row's reset line, which the row also speaks, with
// dates in the screen's short form. It is empty when the reset time is unknown
// for an estimate.
func (a *App) outlookResetLine(e limitEvent, now time.Time) string {
	if e.window.ResetsAt.IsZero() {
		if e.eta == 0 {
			return a.text("resetUnknown")
		}
		return ""
	}
	line := a.text("reset") + " " + compactDuration(e.window.ResetsAt.Sub(now))
	if e.eta == 0 {
		line = a.joinParts(line, a.localResetTime(e.window.ResetsAt, true))
	}
	return line
}

func (a *App) forecastNextAction(c *ui.Context, event limitEvent) {
	t := c.Theme()
	window := a.windowName(event.window)
	eta, basis := forecastETALabel(event.eta), a.text("forecastAtCurrentPace")
	if event.rough {
		eta, _ = a.roughQuotaLimitLabel(event.eta, event.window.ResetsAt.Sub(a.Now()))
		basis = a.text("forecastRoughBasis")
	}
	// The button reads in two lines: the estimate, then its window and account.
	estimate := a.text("forecastNext") + " " + eta
	account := strings.Replace(event.account, "/", " / ", 1)
	target := a.joinParts(window, account)
	label := a.joinParts(estimate, target)
	hint := a.joinParts(a.text("forecastJumpToEstimate"), basis)
	ui.ButtonBase(c).MaxWidthPercent(100).MinWidth(0).Radius(t.Radius).Padding(t.Space(1)).Background(t.SurfaceHover).
		Label(label).Description(hint).Tooltip(label+"\n"+basis).
		FocusBind(&a.focusTarget, forecastNextKey).OnClick(func() {
		a.forecastRevealKey = event.key
	}).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(t.Space(1)).Children(func() {
			ui.Column(c).Shrink(1).Gap(t.Space(.25)).Children(func() {
				ui.Text(c, estimate).Shrink(0).FontSize(t.Rem(.8)).Bold().TextColor(t.Text).AccessHidden(true)
				ui.Text(c, target).MinWidth(t.Rem(5.5)).MaxWidthPercent(100).SingleLine().FontSize(t.Rem(.8)).TextColor(t.TextMuted).AccessHidden(true)
			})
			ui.Icon(c, actionIcons["back"]).Size(14, 14).Shrink(0).Rotate(-90).TextColor(t.TextMuted).AccessHidden(true)
		})
	})
}

func (a *App) forecastEmptyState(now time.Time, hasSharedLimit bool) string {
	rows := a.visibleAccounts()
	hasSharedReading := a.localQuotaOnly() &&
		a.currentOutlookUsage(Account{Tool: "claude", Usage: a.visibleSharedClaudeQuota(now)}, now)
	if len(rows) == 0 {
		if a.accountQuery != "" && len(a.Accounts) > 0 {
			return "accountSearchEmpty"
		}
		if !hasSharedReading {
			return "empty"
		}
	}
	if a.collectionState == "starting" {
		return ""
	}
	if !a.live {
		return "forecastDemoEmpty"
	}
	if hasSharedLimit {
		return "forecastNoAccountLimits"
	}
	if a.localQuotaOnly() {
		if hasSharedReading {
			return "forecastLocalEmpty"
		}
		for _, row := range rows {
			if row.Usage.hasLocalQuotaProvenance() && a.currentOutlookUsage(row, now) && len(currentWindows(row, now)) > 0 {
				return "forecastLocalEmpty"
			}
		}
		return "forecastLocalNoCurrent"
	}
	var currentWindowsCount int
	var commonState string
	warmingUp, elapsed := false, false
	for _, row := range rows {
		if !a.currentQuotaResponse(row, now) {
			continue
		}
		old := a.readingStale(row, now)
		for _, window := range currentWindows(row, now) {
			if a.forecastElapsed(row, window, now) {
				elapsed = true
			}
			state := a.currentForecastState(row, window, now, old)
			switch state {
			case "reset_continuity_unknown":
				return "forecast_reset_continuity_unknown"
			case "insufficient_history":
				warmingUp = true
			}
			if currentWindowsCount == 0 {
				commonState = state
			} else if commonState != state {
				commonState = ""
			}
			currentWindowsCount++
		}
	}
	if elapsed {
		return "forecastEstimateElapsed"
	}
	if warmingUp {
		return "forecastOutlookWarmup"
	}
	switch commonState {
	case "flat", "unstable", "reset_first", "missing_reset":
		return "forecast_" + commonState
	}
	if currentWindowsCount > 0 {
		return "forecastEmpty"
	}
	if slices.ContainsFunc(rows, a.awaitingSharedForecast) {
		return "forecastAwaitingShared"
	}
	return "forecastNeedsCollection"
}
