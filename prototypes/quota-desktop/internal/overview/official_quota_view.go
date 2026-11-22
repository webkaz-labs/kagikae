package overview

import (
	"context"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
)

const (
	officialQuotaActionKey = "official-codex-quota"
	officialQuotaCancelKey = "official-codex-quota-cancel"
)

type officialQuotaCheck struct {
	cancel context.CancelFunc
	status string
	result officialQuotaReading
}

// ConfigureOfficialCodexQuota enables the explicit provider action in a connected overview.
func (a *App) ConfigureOfficialCodexQuota(run runner.ReadRun, presented func() bool) {
	a.cancelOfficialQuotaCheck()
	a.officialQuotaRun, a.officialQuotaPresented = run, presented
}

func (a *App) officialQuotaAvailable(key string) bool {
	return a.cliIntent && a.live && !a.localQuotaOnly() && a.Reader != nil && a.Publish != nil && a.officialQuotaRun != nil && a.officialQuotaPresented != nil &&
		!a.closed && !a.forecastOpen && !a.quickSwitchOpen && a.detailOpen && a.selected == key &&
		strings.HasPrefix(key, "codex/")
}

func (a *App) cancelOfficialQuotaCheck() {
	if check := a.officialQuotaCheck; check != nil {
		check.cancel()
		a.officialQuotaCheck = nil
	}
}

func (a *App) cancelAccountDetailChecks() {
	a.cancelSavedAuthCheck()
	a.cancelOfficialQuotaCheck()
}

func (a *App) checkOfficialQuota(key string) {
	if !a.officialQuotaAvailable(key) || !a.officialQuotaPresented() || a.officialQuotaDone != nil || a.mutationRunning() || a.collectionBusy {
		return
	}
	previous := a.officialQuotaCheck
	ctx, cancel := context.WithCancel(context.Background())
	check := &officialQuotaCheck{cancel: cancel, status: "officialQuotaLoading"}
	if previous != nil {
		check.result = previous.result
	}
	done := make(chan struct{})
	a.officialQuotaCheck, a.officialQuotaDone = check, done
	if a.focusTarget == officialQuotaActionKey {
		a.focusTarget = officialQuotaCancelKey
	}
	reader, run, now, publish := a.Reader, a.officialQuotaRun, a.Now, a.Publish
	go func() {
		result, err := readOfficialQuota(ctx, reader.binary, run, now)
		close(done)
		publish(func() {
			defer cancel()
			if a.officialQuotaDone == done {
				a.officialQuotaDone = nil
			}
			if a.officialQuotaCheck != check || !a.officialQuotaAvailable(key) || a.Reader != reader {
				return
			}
			if !a.officialQuotaPresented() {
				a.cancelOfficialQuotaCheck()
				return
			}
			if a.focusTarget == officialQuotaCancelKey {
				a.focusTarget = officialQuotaActionKey
			}
			if ctx.Err() != nil {
				return
			}
			switch {
			case err != nil:
				check.status = "officialQuotaFailed"
			case "codex/"+result.Account != key:
				check.status = "officialQuotaMismatch"
				check.result = officialQuotaReading{}
			default:
				check.status, check.result = "", result
			}
		})
	}()
}

func (a *App) officialQuotaDetail(c *ui.Context, key string, now time.Time) {
	if !a.officialQuotaAvailable(key) {
		return
	}
	t := c.Theme()
	check := a.officialQuotaCheck
	buttonKey := officialQuotaActionKey
	label, help, icon := a.text("officialQuotaAction"), a.text("officialQuotaHelp"), "refresh"
	checking := check != nil && check.status == "officialQuotaLoading"
	if checking {
		buttonKey = officialQuotaCancelKey
		label, help, icon = a.text("officialQuotaCancel"), a.text("officialQuotaCancel"), "close"
	}
	ui.Row(c.Key("official-quota-action")).FillWidth().Wrap().Gap(t.Space(2)).Children(func() {
		actionButtonBase(c.Key(buttonKey), icon, label, true).
			FocusBind(&a.focusTarget, buttonKey).Tooltip(help).
			Disabled(!checking && (a.officialQuotaDone != nil || a.mutationRunning() || a.collectionBusy)).
			HandleInput(ignoreRepeatedActivation).
			OnClick(func() {
				if checking {
					if a.officialQuotaCheck == check && check.status == "officialQuotaLoading" {
						check.cancel()
						check.status = "officialQuotaCanceled"
						if a.focusTarget == officialQuotaCancelKey {
							a.focusTarget = officialQuotaActionKey
						}
					}
					return
				}
				a.checkOfficialQuota(key)
			})
		if check != nil && check.status != "" {
			ui.Text(c, a.text(check.status)).FontSize(t.Rem(.8)).TextColor(t.TextMuted).Role(ui.RoleStatus)
		}
	})
	if check == nil || len(check.result.Windows) == 0 {
		return
	}
	result := check.result
	freshUntil := result.ReceivedAt.Add(readingFreshness)
	ui.Column(c.Key("official-quota-result")).FillWidth().Gap(t.Space(.5)).Padding(t.Space(1.5)).
		Background(t.Background).Radius(t.Radius).Children(func() {
		ui.Text(c, a.text("officialQuotaResult")+" · "+a.localResetTime(result.ReceivedAt, true)).
			Role(ui.RoleStatus).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
		for _, window := range result.Windows {
			ui.Row(c).FillWidth().Wrap().Gap(t.Space(2)).Children(func() {
				expires := freshUntil
				if !window.ResetsAt.IsZero() && window.ResetsAt.Before(expires) {
					expires = window.ResetsAt
				}
				label := windowName(window) + " · " + usagePercent(window.Used)
				old := !expires.After(now)
				if old {
					label += " · " + a.text("staleCompact")
				} else if !c.WindowHidden() {
					c.After(expires.Sub(now))
				}
				ui.Text(c, label).Bold().FontSize(t.Rem(.85)).TextColor(meterColor(c, window, old))
				reset := a.text("resetUnknown")
				if !window.ResetsAt.IsZero() {
					reset = a.recordedResetLabel(window.ResetsAt)
					if !old {
						reset = a.text("reset") + " " + duration(window.ResetsAt.Sub(now)) + " · " + a.localResetTime(window.ResetsAt, true)
					}
				}
				ui.Text(c, reset).FontSize(t.Rem(.75)).TextColor(t.TextMuted)
			})
		}
	})
}
