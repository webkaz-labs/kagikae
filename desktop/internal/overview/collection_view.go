package overview

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
)

func (a *App) collectionStatus() string {
	text := a.text("collection_" + a.collectionState)
	if a.collectionWarning {
		text += " · " + a.text("collectionWarning")
	}
	return text
}

func (a *App) quotaDetail(c *ui.Context, row Account, now time.Time, compact bool) {
	t := c.Theme()
	old := a.readingStale(row, now)
	reachedObservation := row.QuotaState == "sampled" || a.currentQuotaResponse(row, now)
	type period struct {
		window    Window
		eta, rank time.Duration
		selected  bool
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
	current := currentWindows(row, now)
	periods := make([]period, 0, len(current))
	accountKey := row.key()
	fromOutlook := a.forecastDetail.account == accountKey && a.forecastDetail.event != ""
	showForecasts := row.QuotaState != "" && !a.localQuotaOnly()
	savedEstimates := a.chartedSavedEstimates(row, current, now)
	for _, w := range current {
		eta := a.remainingForecast(row, w, now)
		selected := fromOutlook && a.forecastDetail.event == forecastEventKey(accountKey, row.Usage, w)
		rank := time.Duration(math.MaxInt64)
		if selected {
			rank = -1
		} else if !old && w.Used >= 100 {
			rank = 0
		} else if eta > 0 {
			rank = eta
		}
		p := period{window: w, eta: eta, rank: rank, selected: selected}
		if showForecasts {
			p.reason, p.attention, p.note = a.periodForecastText(row, w, eta, now, old, reachedObservation)
			p.noEstimate = eta == 0 && p.note.label == ""
			_, saved := savedEstimates[windowKey(w.ID, w.Minutes)]
			p.folded = p.noEstimate && p.attention == "" && saved
		}
		periods = append(periods, p)
	}
	slices.SortStableFunc(periods, func(x, y period) int { return cmp.Compare(x.rank, y.rank) })
	var unavailable []string
	for _, p := range periods {
		if p.noEstimate {
			unavailable = append(unavailable, windowName(p.window)+": "+p.reason)
		}
	}
	if fromOutlook && !isSavedForecastEvent(a.forecastDetail.event) && (len(periods) == 0 || !periods[0].selected) {
		ui.Text(c, a.forecastDetail.windowLabel+" · "+a.text("forecastSelectionLost")).
			FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted).Role(ui.RoleStatus)
	}
	cards := ui.Column(c.Key("quota-periods")).FillWidth().Gap(t.Space(1.5))
	width, _ := c.Size()
	sideBySide := compact && len(periods) == 2 && width >= 440 && c.Preferences().TextScale <= 1
	if sideBySide {
		cards.Grid().Columns(2).AlignItems(ui.Stretch)
	}
	cards.Children(func() {
		for _, p := range periods {
			w := p.window
			card := ui.Column(c.Key(windowKey(w.ID, w.Minutes))).FillWidth().MinWidth(0).Gap(t.Space(1)).Padding(t.Space(1.5)).Background(t.Background).Radius(t.Radius)
			if p.selected {
				outline := t.Accent
				if c.Preferences().HighContrast {
					outline = t.Text
				}
				card.Border(1, outline)
			}
			card.Children(func() {
				displayStale := a.displayWindowStale(row, w, now)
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
						hint = a.text("forecastHistoryOne") + " · " + a.fullResetTime(at)
						if verified {
							guide = verifiedQuotaChartPeriod(w, trend)
						}
					}
				}
				chartDescription := a.quotaChartDescription(hint, guide)
				identity := func() {
					heading := windowName(w) + " · " + reading
					if p.selected {
						heading += " · " + a.text("forecastSelected")
					}
					description := chartDescription
					if p.folded {
						if description != "" {
							description += "\n"
						}
						description += p.reason
					}
					described := hint != "" || p.folded
					group := ui.Row(c).MaxWidthPercent(100).Wrap().AlignItems(ui.Center).Gap(t.Space(1))
					if sideBySide {
						group.FillWidth()
					}
					if described {
						group.Tooltip(description)
					}
					group.Children(func() {
						label := ui.Text(c, heading).Bold().Role(ui.RoleHeading).Level(3).FontSize(t.Rem(.85)).TextColor(meterColor(c, w, a.quotaReadingHeld(row)))
						if described {
							label.Description(description)
						}
						if hint != "" {
							quotaSparkline(c, trend, true, guide)
						}
					})
				}
				forecast := func() {
					if p.eta > 0 && !fromOutlook {
						event := forecastEventKey(accountKey, row.Usage, w)
						key := forecastEstimatePrefix + event
						hint := a.text("forecastJumpToEstimate") + " · " + a.text("forecastOverview") + " · " + a.text("conditionalPace")
						actionButtonBase(c.Key(key), "clock", p.reason, true).Padding(t.Space(.75), t.Space(1)).
							Label(p.reason+" · "+windowName(w)).Description(hint).Tooltip(hint).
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
					// description and a line in the estimate-and-response disclosure.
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
				reset := func() {
					text := a.text("resetUnknown")
					if !w.ResetsAt.IsZero() {
						if displayStale {
							text = a.recordedResetLabel(w.ResetsAt)
						} else {
							text = a.text("reset") + " " + duration(w.ResetsAt.Sub(now)) + " · " + a.localResetTime(w.ResetsAt, true)
						}
					}
					resetDetails := a.resetDescription(w, now, displayStale)
					label := ui.Text(c, text).FillWidth().FontSize(t.Rem(.75)).TextColor(t.TextMuted).Description(resetDetails).Tooltip(resetDetails)
					if !displayStale && w.Used == 100 && !w.ResetsAt.IsZero() {
						label.Bold().FontSize(t.Rem(.85)).TextColor(t.Text)
					}
				}
				ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).GapX(t.Space(2)).GapY(t.Space(1)).Children(func() {
					identity()
					if sideBySide {
						reset()
					}
					if showForecasts {
						forecast()
					}
					if !sideBySide {
						reset()
					}
				})
			})
		}
	})
	if row.Usage != nil {
		if f := row.openStatuslinePeriod(now); f != nil {
			ui.Text(c, a.statuslinePeriodDescription(f)+" · "+a.recordedResetDescription(f.Window.ResetsAt)).
				FontSize(t.Rem(.85)).TextColor(t.TextMuted)
		}
		for _, conflict := range row.Usage.WindowConflicts {
			if conflict.ResetsAt.After(now) {
				a.overviewMeter(c, row, Window{ID: conflict.ID}, false, false, now)
			}
		}
	}
	a.quotaPeriodCharts(c, row, current, now, savedEstimates)
	a.quotaHistoryDetails(c, row, now, current)
	if row.QuotaState == "" {
		return
	}
	if !a.localQuotaOnly() {
		if len(periods) > 0 && row.Tool == "codex" && a.currentQuotaResponse(row, now) {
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
		a.quotaObservationDetails(c.Key("quota-observation:"+row.key()), len(periods) > 0, row, now, unavailable)
	}
	if row.GlobalMode == "unknown" {
		ui.Text(c, a.text("selectionUnknown")).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
	}
	if row.GlobalMode == "isolated" {
		ui.Text(c, a.text("isolatedGlobal")+": "+row.IsolatedAccount).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
	}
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
		return a.text("previous") + usagePercent(w.Used)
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

// quotaObservationDetails holds the estimate's condition, the response time or
// the notice that it is unknown, and each period's unavailable reason. The
// collapsed trigger carries the unknown-time notice as its description.
func (a *App) quotaObservationDetails(c *ui.Context, hasPeriods bool, row Account, now time.Time, unavailable []string) {
	t := c.Theme()
	stamp, unknown := "", ""
	if responseAt := row.quotaResponseAt(now); !responseAt.IsZero() {
		stamp = a.text("clientResponseTime") + ": " + responseAt.Local().Format(localDateTimeSeconds)
	} else if receiptAt := row.Usage.claudeReplayReceivedAt(); !receiptAt.IsZero() && !receiptAt.After(now) {
		stamp = a.quotaEvidenceTime(row.Usage, localDateTimeSeconds)
	} else if row.Usage != nil && row.Usage.Observation != nil {
		unknown = a.text("responseTimeUnknown")
	}
	if !hasPeriods && stamp == "" && unknown == "" {
		return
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
			if hasPeriods {
				ui.Text(c, a.text("conditionalPace")).FillWidth().FontSize(t.Rem(.75)).TextColor(t.TextMuted)
			}
			lines := slices.DeleteFunc([]string{stamp, unknown}, func(s string) bool { return s == "" })
			for _, line := range append(lines, unavailable...) {
				ui.Text(c, line).FillWidth().FontSize(t.Rem(.75)).TextColor(t.TextMuted)
			}
		}).FillWidth().Gap(t.Space(1))
	})
}

func globalMarked(row Account) bool {
	return row.Active || row.GlobalMode == "isolated" && row.IsolatedAccount == row.Name
}
