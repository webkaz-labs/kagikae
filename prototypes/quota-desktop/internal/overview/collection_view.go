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
	for _, p := range periods {
		w := p.window
		card := ui.Column(c).FillWidth().Gap(t.Space(.5)).Padding(t.Space(1.5)).Background(t.Background).Radius(t.Radius)
		if p.selected {
			outline := t.Accent
			if c.Preferences().HighContrast {
				outline = t.Text
			}
			card.Border(1, outline)
		}
		card.Children(func() {
			used := usagePercent(w.Used)
			if old {
				used = a.text("previous") + used
			}
			ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
				heading := windowName(w) + " · " + used
				if p.selected {
					heading += " · " + a.text("forecastSelected")
				}
				trend := a.currentQuotaTrend(row, w, now)
				hint := a.quotaTrendHint(trend)
				group := ui.Row(c).AlignItems(ui.Center).Gap(t.Space(1))
				if hint != "" {
					group.Tooltip(hint)
				}
				group.Children(func() {
					label := ui.Text(c, heading).Bold().Role(ui.RoleHeading).Level(3).FontSize(t.Rem(.85)).TextColor(meterColor(c, w, old))
					if hint != "" {
						label.Description(hint)
						quotaSparkline(c, trend)
					}
				})
				if row.QuotaState == "" || a.localQuotaOnly() {
					return
				}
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
			})
			reset := a.text("resetUnknown")
			if !w.ResetsAt.IsZero() {
				if old {
					reset = a.recordedResetLabel(w.ResetsAt)
				} else {
					reset = a.text("reset") + " " + duration(w.ResetsAt.Sub(now)) + " · " + a.localResetTime(w.ResetsAt, true)
				}
			}
			resetDetails := a.resetDescription(w, now, old)
			label := ui.Text(c, reset).FontSize(t.Rem(.75)).TextColor(t.TextMuted).Description(resetDetails).Tooltip(resetDetails)
			if !old && w.Used == 100 && !w.ResetsAt.IsZero() {
				label.Bold().FontSize(t.Rem(.85)).TextColor(t.Text)
			}
		})
	}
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

func (row Account) quotaResponseAt(now time.Time) time.Time {
	if row.Usage != nil {
		if observed := row.Usage.Observation; observed.hasResponseBy(row.QuotaObservedAt) && !observed.At.After(now) {
			return observed.At
		}
	}
	return time.Time{}
}

func (a *App) quotaObservationDetails(c *ui.Context, hasPeriods bool, row Account, now time.Time) {
	t := c.Theme()
	stamp := ""
	if responseAt := row.quotaResponseAt(now); !responseAt.IsZero() {
		stamp = a.text("clientResponseTime") + ": " + responseAt.Local().Format("2006-01-02 15:04:05 MST (UTC-07:00)")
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
