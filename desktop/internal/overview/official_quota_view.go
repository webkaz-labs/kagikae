package overview

import (
	"context"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

const (
	officialClaudeQuotaActionKey = "official-claude-quota"
	officialClaudeQuotaCancelKey = "official-claude-quota-cancel"
)

type officialQuotaCheck struct {
	cancel context.CancelFunc
	status string
	result officialQuotaReading
}

// ConfigureOfficialQuota enables the one-shot Claude default-login check in a connected overview.
func (a *App) ConfigureOfficialQuota(run runner.ReadRun, presented func() bool) {
	a.cancelOfficialQuotaCheck()
	a.officialQuotaRun, a.officialQuotaPresented = run, presented
}

func (a *App) officialClaudeQuotaAvailable() bool {
	if !a.cliIntent || !a.live || a.localQuotaOnly() || a.Reader == nil || a.Publish == nil ||
		a.officialQuotaRun == nil || a.officialQuotaPresented == nil || a.closed || a.forecastOpen || a.quickSwitchOpen {
		return false
	}
	return a.filter == "" || a.filter == "claude"
}

func (a *App) showOfficialClaudeQuota(now time.Time) bool {
	if !a.officialClaudeQuotaAvailable() {
		return false
	}
	if check := a.officialQuotaCheck; check != nil &&
		(a.officialQuotaDone != nil || len(check.result.Windows) != 0) {
		return true
	}
	selected, known := recordedSwitchSelection(a.Accounts, "claude")
	return !known || !slices.ContainsFunc(a.Accounts, func(row Account) bool {
		return row.Tool == "claude" && row.Name == selected.Account && !a.needsReadingRefresh(row, now)
	})
}

func (a *App) cancelOfficialQuotaCheck() {
	if check := a.officialQuotaCheck; check != nil {
		check.cancel()
		a.officialQuotaCheck = nil
		a.restoreOfficialQuotaFocus()
	}
}

func (a *App) restoreOfficialQuotaFocus() {
	if a.focusTarget == officialClaudeQuotaCancelKey {
		a.focusTarget = officialClaudeQuotaActionKey
	}
}

func (a *App) cancelAccountDetailChecks() {
	a.cancelSavedAuthCheck()
	a.cancelOfficialQuotaCheck()
	a.cancelQuotaPeriod()
}

func (a *App) checkOfficialClaudeQuota() {
	if a.officialQuotaDone != nil || a.mutationRunning() || a.collectionBusy ||
		!a.officialClaudeQuotaAvailable() || !a.officialQuotaPresented() {
		return
	}
	previous := a.officialQuotaCheck
	ctx, cancel := context.WithCancel(context.Background())
	check := &officialQuotaCheck{cancel: cancel, status: "officialClaudeQuotaLoading"}
	if previous != nil {
		check.result = previous.result
	}
	done := make(chan struct{})
	a.officialQuotaCheck, a.officialQuotaDone = check, done
	if a.focusTarget == officialClaudeQuotaActionKey {
		a.focusTarget = officialClaudeQuotaCancelKey
	}
	reader, run, now, publish := a.Reader, a.officialQuotaRun, a.Now, a.Publish
	go func() {
		result, err := readOfficialQuota(ctx, reader.binary, "claude", run, now)
		close(done)
		publish(func() {
			defer cancel()
			if a.officialQuotaDone == done {
				a.officialQuotaDone = nil
			}
			if a.officialQuotaCheck != check || a.Reader != reader {
				return
			}
			if !a.officialClaudeQuotaAvailable() || !a.officialQuotaPresented() {
				a.cancelOfficialQuotaCheck()
				return
			}
			a.restoreOfficialQuotaFocus()
			if ctx.Err() != nil {
				return
			}
			if failure, ok := err.(runner.OfficialQuotaFailure); ok {
				check.status = "officialClaudeQuota:" + string(failure)
			} else if err != nil {
				check.status = "officialClaudeQuotaFailed"
			} else {
				check.status, check.result = "", result
			}
		})
	}()
}

func (a *App) officialQuotaButton(c *ui.Context, check *officialQuotaCheck) {
	label, help, icon := a.text("officialClaudeQuotaAction"), a.text("officialClaudeQuotaHelp"), "refresh"
	checking := check != nil && a.officialQuotaDone != nil
	buttonKey := officialClaudeQuotaActionKey
	if checking {
		buttonKey = officialClaudeQuotaCancelKey
		label, help, icon = a.text("officialQuotaCancel"), a.text("officialQuotaCancel"), "close"
	}
	actionButtonBase(c.Key(buttonKey), icon, label, false).Size(24, 24).Padding(0).
		FocusBind(&a.focusTarget, buttonKey).Tooltip(help).
		Disabled(!checking && (a.officialQuotaDone != nil || a.mutationRunning() || a.collectionBusy)).
		HandleInput(ignoreRepeatedActivation).
		OnClick(func() {
			if checking {
				if a.officialQuotaCheck == check && a.officialQuotaDone != nil && a.officialClaudeQuotaAvailable() && check.status != "officialQuotaCanceled" {
					check.cancel()
					check.status = "officialQuotaCanceled"
				}
				return
			}
			a.checkOfficialClaudeQuota()
		})
}

func (a *App) officialQuotaStatus(c *ui.Context, check *officialQuotaCheck) {
	if check != nil && check.status != "" {
		t := c.Theme()
		ui.Text(c, a.text(check.status)).FontSize(t.Rem(.8)).TextColor(t.TextMuted).Role(ui.RoleStatus)
	}
}

func (a *App) officialQuotaResult(c *ui.Context, check *officialQuotaCheck, now time.Time) {
	if check == nil || len(check.result.Windows) == 0 {
		return
	}
	t := c.Theme()
	result := check.result
	freshUntil := result.ReceivedAt.Add(responseFreshness)
	expiresAt := func(window Window) time.Time {
		if !window.ResetsAt.IsZero() && window.ResetsAt.Before(freshUntil) {
			return window.ResetsAt
		}
		return freshUntil
	}
	groupStale := len(result.Windows) > 1
	for _, window := range result.Windows {
		if expiresAt(window).After(now) {
			groupStale = false
			break
		}
	}
	ui.Column(c.Key("official-quota-result")).FillWidth().Gap(t.Space(.5)).Padding(t.Space(1.5)).
		Background(t.Background).Radius(t.Radius).Children(func() {
		received := a.localResetTime(result.ReceivedAt, true)
		label := a.text("officialClaudeQuotaResult")
		if groupStale {
			label += a.separator() + a.text("staleCompact")
		}
		description := a.text("officialClaudeQuotaReceived") + " " + received
		ui.Text(c, label).Role(ui.RoleStatus).FontSize(t.Rem(.8)).TextColor(t.TextMuted).
			Description(description).Tooltip(description)
		for _, window := range result.Windows {
			if window.resetElapsed(now) {
				a.overviewResetMeter(c, window, a.nextWeeklyResetHint(Account{Tool: "claude"}, window, now))
				continue
			}
			ui.Row(c).FillWidth().Wrap().Gap(t.Space(2)).Children(func() {
				expires := expiresAt(window)
				label := a.windowName(window) + a.separator() + usagePercent(window.Used)
				old := !expires.After(now)
				if old && !groupStale {
					label += a.separator() + a.text("staleCompact")
				}
				nextChange := expires
				if old {
					nextChange = window.ResetsAt
				}
				if !c.WindowHidden() && nextChange.After(now) {
					c.After(nextChange.Sub(now))
				}
				ui.Text(c, label).Bold().FontSize(t.Rem(.85)).TextColor(meterColor(c, window, old))
				reset := a.text("resetUnknown")
				if !window.ResetsAt.IsZero() {
					reset = a.recordedResetLabel(window.ResetsAt)
					if !old {
						reset = a.text("reset") + " " + duration(window.ResetsAt.Sub(now)) + a.separator() + a.localResetTime(window.ResetsAt, true)
					}
				}
				ui.Text(c, reset).FontSize(t.Rem(.75)).TextColor(t.TextMuted)
			})
		}
	})
}
