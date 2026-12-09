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
	}
	current := currentWindows(row, now)
	periods := make([]period, 0, len(current))
	accountKey := row.key()
	fromOutlook := a.forecastDetail.account == accountKey && a.forecastDetail.event != ""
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
		periods = append(periods, period{window: w, eta: eta, rank: rank, selected: selected})
	}
	slices.SortStableFunc(periods, func(x, y period) int { return cmp.Compare(x.rank, y.rank) })
	if fromOutlook && (len(periods) == 0 || !periods[0].selected) {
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
					group := ui.Row(c).MaxWidthPercent(100).Wrap().AlignItems(ui.Center).Gap(t.Space(1))
					if sideBySide {
						group.FillWidth()
					}
					if hint != "" {
						group.Tooltip(chartDescription)
					}
					group.Children(func() {
						label := ui.Text(c, heading).Bold().Role(ui.RoleHeading).Level(3).FontSize(t.Rem(.85)).TextColor(meterColor(c, w, a.quotaReadingHeld(row)))
						if hint != "" {
							label.Description(chartDescription)
							quotaSparkline(c, trend, true, guide)
						}
					})
				}
				forecast := func() {
					reason := a.forecastEstimateLabel(p.eta)
					if p.eta > 0 && !fromOutlook {
						event := forecastEventKey(accountKey, row.Usage, w)
						key := forecastEstimatePrefix + event
						hint := a.text("forecastJumpToEstimate") + " · " + a.text("forecastOverview") + " · " + a.text("conditionalPace")
						actionButtonBase(c.Key(key), "clock", reason, true).Padding(t.Space(.75), t.Space(1)).
							Label(reason+" · "+windowName(w)).Description(hint).Tooltip(hint).
							FocusBind(&a.focusTarget, key).OnClick(func() { a.openForecastEstimate(event) })
						return
					}
					if !old && reason == "" {
						rough, ttl := a.roughQuotaOutlook(liveTrend, windowForecast(row, w), now)
						if rough != "" {
							if ttl > 0 && !c.WindowHidden() {
								c.After(ttl)
							}
							help := a.text("forecastRoughBasis") + "\n" + hint
							ui.Text(c, rough).Bold().FontSize(t.Rem(.8)).TextColor(t.Text).Description(help).Tooltip(help)
							return
						}
					}
					if reason == "" {
						if w.Used >= 100 && reachedObservation {
							reason = a.text("forecast_reached")
						} else if row.RequestAuthentication == quotaRequestAuthRejected {
							reason = a.text("forecast_read_failed")
						} else {
							reason = a.forecastUnavailableReason(row, w, now)
						}
					}
					if compact && p.eta == 0 {
						if state := a.currentForecastState(row, w, now, old); state != "" {
							label := a.compactForecastLabel(state)
							if state == "insufficient_history" && len(liveTrend) > 0 && liveTrend[0].used == liveTrend[len(liveTrend)-1].used {
								label = a.text("forecastFlatCompact")
								reason = hint
							}
							if label != "" {
								ui.Text(c, label).FontSize(t.Rem(.8)).TextColor(t.TextMuted).Description(reason).Tooltip(reason)
								return
							}
						}
						statusIcon, tone := "info", t.TextMuted
						if row.RequestAuthentication == quotaRequestAuthRejected {
							statusIcon, tone = "warning", t.Warning
						}
						ui.Icon(c, actionIcons[statusIcon]).Size(14, 14).Role(ui.RoleImage).
							TextColor(tone).Label(reason).Tooltip(reason)
						return
					}
					label := ui.Text(c, reason).FontSize(t.Rem(.8)).TextColor(t.Text)
					if p.eta > 0 {
						label.Description(a.text("conditionalPace")).Tooltip(a.text("conditionalPace"))
					}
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
					if row.QuotaState != "" && !a.localQuotaOnly() {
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
		a.quotaObservationDetails(c.Key("quota-observation:"+row.key()), len(periods) > 0, row, now)
	}
	if row.GlobalMode == "unknown" {
		ui.Text(c, a.text("selectionUnknown")).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
	}
	if row.GlobalMode == "isolated" {
		ui.Text(c, a.text("isolatedGlobal")+": "+row.IsolatedAccount).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
	}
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

func (a *App) quotaObservationDetails(c *ui.Context, hasPeriods bool, row Account, now time.Time) {
	t := c.Theme()
	stamp := ""
	if responseAt := row.quotaResponseAt(now); !responseAt.IsZero() {
		stamp = a.text("clientResponseTime") + ": " + responseAt.Local().Format(localDateTimeSeconds)
	} else if receiptAt := row.Usage.claudeReplayReceivedAt(); !receiptAt.IsZero() && !receiptAt.After(now) {
		stamp = a.quotaEvidenceTime(row.Usage, localDateTimeSeconds)
	} else if row.Usage != nil && row.Usage.Observation != nil {
		ui.Text(c, a.text("responseTimeUnknown")).FillWidth().FontSize(t.Rem(.75)).TextColor(t.TextMuted)
	}
	if !hasPeriods && stamp == "" {
		return
	}
	group := ui.Column(c).FillWidth().Gap(t.Space(1))
	open := ui.Local(group, "expanded", func() bool { return false })
	group.Children(func() {
		disclosure := ui.CollapsibleBase(c, open)
		trigger := disclosure.Trigger.Label(a.text("quotaObservationDetails")).FillWidth().AlignItems(ui.Center).Gap(t.Space(1)).Radius(t.Radius)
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
			if stamp != "" {
				ui.Text(c, stamp).FillWidth().FontSize(t.Rem(.75)).TextColor(t.TextMuted)
			}
		}).FillWidth().Gap(t.Space(1))
	})
}

func globalMarked(row Account) bool {
	return row.Active || row.GlobalMode == "isolated" && row.IsolatedAccount == row.Name
}
