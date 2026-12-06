package overview

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
)

const (
	officialQuotaActionKey       = "official-codex-quota"
	officialQuotaCancelKey       = "official-codex-quota-cancel"
	officialClaudeQuotaKey       = "claude"
	officialClaudeQuotaActionKey = "official-claude-quota"
	officialClaudeQuotaCancelKey = "official-claude-quota-cancel"
)

type officialQuotaCheck struct {
	key    string
	cancel context.CancelFunc
	status string
	result officialQuotaReading
}

// ConfigureOfficialQuota enables the explicit provider action in a connected overview.
func (a *App) ConfigureOfficialQuota(run runner.ReadRun, presented func() bool) {
	a.cancelOfficialQuotaCheck()
	a.officialQuotaRun, a.officialQuotaPresented = run, presented
}

func (a *App) officialQuotaAvailable(key string) bool {
	if !a.cliIntent || !a.live || a.localQuotaOnly() || a.Reader == nil || a.Publish == nil ||
		a.officialQuotaRun == nil || a.officialQuotaPresented == nil || a.closed || a.forecastOpen || a.quickSwitchOpen {
		return false
	}
	if key == officialClaudeQuotaKey {
		return a.filter == "" || a.filter == "claude"
	}
	if !a.detailOpen || a.selected != key || !strings.HasPrefix(key, "codex/") || a.accountInventory.watchConflict {
		return false
	}
	selected, known := recordedSwitchSelection(a.Accounts, "codex")
	return known && key == "codex/"+selected.Account
}

func (a *App) showOfficialCodexQuota(key string, now time.Time) bool {
	return a.officialQuotaAvailable(key) && (a.officialQuotaFor(key) != nil ||
		!slices.ContainsFunc(a.Accounts, func(row Account) bool {
			if row.key() != key {
				return false
			}
			observedAt := row.Usage.displayObservationTime()
			return !observedAt.IsZero() && !observedAt.After(now) && !readingTooOld(observedAt, now) &&
				slices.ContainsFunc(currentWindows(row, now), func(w Window) bool {
					return !a.displayWindowStale(row, w, now)
				})
		}))
}

func (a *App) showOfficialClaudeQuota(now time.Time) bool {
	if !a.officialQuotaAvailable(officialClaudeQuotaKey) {
		return false
	}
	if check := a.officialQuotaFor(officialClaudeQuotaKey); check != nil &&
		(a.officialQuotaDone != nil || len(check.result.Windows) != 0) {
		return true
	}
	selected, known := recordedSwitchSelection(a.Accounts, "claude")
	return !known || !slices.ContainsFunc(a.Accounts, func(row Account) bool {
		return row.Tool == "claude" && row.Name == selected.Account && len(currentWindows(row, now)) != 0
	})
}

func officialQuotaFocusKeys(key string) (action, cancel string) {
	if key == officialClaudeQuotaKey {
		return officialClaudeQuotaActionKey, officialClaudeQuotaCancelKey
	}
	return officialQuotaActionKey, officialQuotaCancelKey
}

func (a *App) cancelOfficialQuotaCheck() {
	if check := a.officialQuotaCheck; check != nil {
		check.cancel()
		a.officialQuotaCheck = nil
		a.restoreOfficialQuotaFocus(check.key)
	}
}

func (a *App) restoreOfficialQuotaFocus(key string) {
	action, cancel := officialQuotaFocusKeys(key)
	if a.focusTarget == cancel {
		a.focusTarget = action
	}
}

func (a *App) cancelAccountDetailChecks() {
	a.cancelSavedAuthCheck()
	a.cancelOfficialQuotaCheck()
}

func (a *App) cancelAccountSelectionChecks() {
	a.cancelSavedAuthCheck()
	if a.officialQuotaFor(officialClaudeQuotaKey) == nil {
		a.cancelOfficialQuotaCheck()
	}
}

func (a *App) checkOfficialQuota(key string) {
	if a.officialQuotaDone != nil || a.mutationRunning() || a.collectionBusy {
		return
	}
	if key == officialClaudeQuotaKey {
		if !a.officialQuotaAvailable(key) {
			return
		}
	} else if !a.showOfficialCodexQuota(key, a.Now()) {
		return
	}
	if !a.officialQuotaPresented() {
		return
	}
	previous := a.officialQuotaFor(key)
	ctx, cancel := context.WithCancel(context.Background())
	tool, status := "codex", "officialQuotaLoading"
	if key == officialClaudeQuotaKey {
		tool, status = "claude", "officialClaudeQuotaLoading"
	}
	check := &officialQuotaCheck{key: key, cancel: cancel, status: status}
	if previous != nil {
		check.result = previous.result
	}
	done := make(chan struct{})
	a.officialQuotaCheck, a.officialQuotaDone = check, done
	actionKey, cancelKey := officialQuotaFocusKeys(key)
	if a.focusTarget == actionKey {
		a.focusTarget = cancelKey
	}
	reader, run, now, publish := a.Reader, a.officialQuotaRun, a.Now, a.Publish
	go func() {
		result, err := readOfficialQuota(ctx, reader.binary, tool, run, now)
		close(done)
		publish(func() {
			defer cancel()
			if a.officialQuotaDone == done {
				a.officialQuotaDone = nil
			}
			if a.officialQuotaCheck != check || a.Reader != reader {
				return
			}
			if !a.officialQuotaAvailable(key) || !a.officialQuotaPresented() {
				a.cancelOfficialQuotaCheck()
				return
			}
			a.restoreOfficialQuotaFocus(check.key)
			if ctx.Err() != nil {
				return
			}
			switch {
			case err != nil:
				check.status = "officialQuotaFailed"
				if tool == "claude" {
					check.status = "officialClaudeQuotaFailed"
				}
			case tool == "codex" && "codex/"+result.Account != key:
				check.status = "officialQuotaMismatch"
				check.result = officialQuotaReading{}
			default:
				check.status, check.result = "", result
			}
		})
	}()
}

func (a *App) officialQuotaFor(key string) *officialQuotaCheck {
	if check := a.officialQuotaCheck; check != nil && check.key == key {
		return check
	}
	return nil
}

func (a *App) officialQuotaDetail(c *ui.Context, key string, now time.Time) {
	if !a.showOfficialCodexQuota(key, now) {
		return
	}
	check := a.officialQuotaFor(key)
	ui.Row(c.Key("official-quota-action")).FillWidth().Wrap().Gap(c.Theme().Space(2)).Children(func() {
		a.officialQuotaButton(c, key, check)
		a.officialQuotaStatus(c, check)
	})
	a.officialQuotaResult(c, key, check, now)
}

func (a *App) officialQuotaButton(c *ui.Context, key string, check *officialQuotaCheck) {
	actionKey, cancelKey := officialQuotaFocusKeys(key)
	label, help, icon := a.text("officialQuotaAction"), a.text("officialQuotaHelp"), "refresh"
	showText := key != officialClaudeQuotaKey
	if !showText {
		label, help = a.text("officialClaudeQuotaAction"), a.text("officialClaudeQuotaHelp")
	}
	checking := check != nil && a.officialQuotaDone != nil
	buttonKey := actionKey
	if checking {
		buttonKey = cancelKey
		label, help, icon = a.text("officialQuotaCancel"), a.text("officialQuotaCancel"), "close"
	}
	button := actionButtonBase(c.Key(buttonKey), icon, label, showText).
		FocusBind(&a.focusTarget, buttonKey).Tooltip(help).
		Disabled(!checking && (a.officialQuotaDone != nil || a.mutationRunning() || a.collectionBusy)).
		HandleInput(ignoreRepeatedActivation).
		OnClick(func() {
			if checking {
				if a.officialQuotaCheck == check && a.officialQuotaDone != nil && a.officialQuotaAvailable(key) && check.status != "officialQuotaCanceled" {
					check.cancel()
					check.status = "officialQuotaCanceled"
				}
				return
			}
			a.checkOfficialQuota(key)
		})
	if !showText {
		button.Size(24, 24).Padding(0)
	}
}

func (a *App) officialQuotaStatus(c *ui.Context, check *officialQuotaCheck) {
	if check != nil && check.status != "" {
		t := c.Theme()
		ui.Text(c, a.text(check.status)).FontSize(t.Rem(.8)).TextColor(t.TextMuted).Role(ui.RoleStatus)
	}
}

func (a *App) officialQuotaResult(c *ui.Context, key string, check *officialQuotaCheck, now time.Time) {
	if check == nil || len(check.result.Windows) == 0 {
		return
	}
	t := c.Theme()
	result := check.result
	freshUntil := result.ReceivedAt.Add(readingFreshness)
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
		label := a.text("officialQuotaResult") + " · " + received
		if key == officialClaudeQuotaKey {
			label = a.text("officialClaudeQuotaResult")
		}
		if groupStale {
			label += " · " + a.text("staleCompact")
		}
		caption := ui.Text(c, label).
			Role(ui.RoleStatus).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
		if key == officialClaudeQuotaKey {
			description := a.text("officialClaudeQuotaReceived") + " " + received
			caption.Description(description).Tooltip(description)
		}
		for _, window := range result.Windows {
			ui.Row(c).FillWidth().Wrap().Gap(t.Space(2)).Children(func() {
				expires := expiresAt(window)
				label := windowName(window) + " · " + usagePercent(window.Used)
				old := !expires.After(now)
				if old && !groupStale {
					label += " · " + a.text("staleCompact")
				} else if !old && !c.WindowHidden() {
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
