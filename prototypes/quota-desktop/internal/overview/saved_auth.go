package overview

import (
	"context"
	"time"

	"github.com/egoist/mygo/ui"
)

type savedAuthCheck struct {
	cancel     context.CancelFunc
	account    string
	status     string
	credential string
	reloginBy  time.Time
	checkedAt  time.Time
}

func (a *App) savedAuthAvailable(key string) bool {
	return a.live && a.localQuotaOnly() && a.Reader != nil && a.Publish != nil &&
		!a.closed && !a.forecastOpen && !a.quickSwitchOpen && a.detailOpen && a.selected == key
}

func (a *App) cancelSavedAuthCheck() {
	if a.savedAuth != nil {
		a.savedAuth.cancel()
		a.savedAuth = nil
	}
}

// HideOverview clears transient state when a resident window is hidden.
func (a *App) HideOverview() {
	a.renewalPresented = false
	a.clearOverviewTransientState()
}

func (a *App) clearOverviewTransientState() {
	a.sessionWaitShortcutFocus = false
	a.BlurOverview()
	a.cancelAccountDetailChecks()
}

func (a *App) checkSavedAuth(key string) {
	if !a.savedAuthAvailable(key) || a.mutationRunning() || a.collectionBusy {
		return
	}
	a.cancelSavedAuthCheck()
	ctx, cancel := context.WithCancel(context.Background())
	check := &savedAuthCheck{cancel: cancel, account: key, status: "savedAuthChecking"}
	a.savedAuth = check
	reader, publish, now := a.Reader, a.Publish, a.Now
	go func() {
		result, err := reader.cachedAccounts(ctx)
		observation := savedAuthCheck{cancel: cancel, account: key, status: "savedAuthFailed"}
		if err == nil {
			observation.status = "savedAuthAccountUnavailable"
			observation.checkedAt = now()
			for _, row := range result.accounts {
				if row.key() == key {
					observation.status = ""
					observation.credential = row.Credential
					observation.reloginBy = row.ReloginBy
					break
				}
			}
		}
		publish(func() {
			defer cancel()
			if a.savedAuth == check && ctx.Err() == nil && a.savedAuthAvailable(key) && a.Reader == reader {
				*check = observation
			}
		})
	}()
}

func (a *App) savedAuthAction(c *ui.Context, key string) {
	const focus = "check-saved-auth"
	help := a.text("savedAuthHelp")
	actionButtonBase(c.Key(focus), "refresh", a.text("savedAuthAction"), true).
		Shrink(0).Tooltip(help).FocusBind(&a.focusTarget, focus).
		Disabled(a.mutationRunning() || a.collectionBusy).OnClick(func() { a.checkSavedAuth(key) })
}

func (a *App) credentialDetail(c *ui.Context, row Account) {
	t := c.Theme()
	checkAvailable := a.savedAuthAvailable(row.key())
	heading := a.text("authSnapshot")
	status := a.credentialSummary(row)
	deadline := a.reloginDeadlineLabel(row)
	checked := a.credentialCheckedLabel(row)
	color := t.TextMuted
	showingCheck := checkAvailable && a.savedAuth != nil && a.savedAuth.account == row.key()
	if showingCheck {
		check := a.savedAuth
		heading = a.text("savedAuthResult")
		checkedRow := Account{Tool: row.Tool, Credential: check.credential, ReloginBy: check.reloginBy}
		status = a.credentialSummary(checkedRow)
		if check.status != "" {
			status = a.text(check.status)
		}
		if check.credential == "expiring" || check.credential == "stale" {
			color = t.Warning
		}
		deadline = a.reloginDeadlineLabel(checkedRow)
		checked = ""
		if !check.checkedAt.IsZero() {
			checked = a.savedCredentialCheckedLabel(check.checkedAt)
		}
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(1)).Children(func() {
		summary := ui.Text(c, heading+": "+status).FontSize(t.Rem(.8)).TextColor(color)
		if showingCheck {
			summary.Role(ui.RoleStatus)
		}
		if checkAvailable {
			summary.Grow(1).Shrink(1).MinWidth(0)
			a.savedAuthAction(c, row.key())
		}
	})
	if deadline != "" {
		ui.Text(c, deadline).FontSize(t.Rem(.8))
	}
	if checked != "" {
		ui.Text(c, checked).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
	}
	if row.RequestAuthentication == quotaRequestAuthRejected {
		rejection := ui.Text(c, a.text("quotaRowAuthRejected")).FillWidth().FontSize(t.Rem(.8)).TextColor(t.Warning)
		if !row.QuotaObservedAt.IsZero() {
			stamp := a.text("quotaAuthSnapshotTime") + " · " + row.QuotaObservedAt.Local().Format("2006-01-02 15:04:05 -07:00")
			rejection.Description(stamp).Tooltip(stamp)
		}
	}
	ui.Text(c, a.loginStatusDescription(row)).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
}
