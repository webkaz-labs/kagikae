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
	a.overviewHidden = true
	a.renewalPresented = false
	a.clearOverviewTransientState()
}

func (a *App) clearOverviewTransientState() {
	a.palette.Open = false
	a.palette.Query = ""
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

func (a *App) savedAuthAction(c *ui.Context, key string, open *bool) {
	const focus = "check-saved-auth"
	help := a.text("savedAuthHelp")
	actionButtonBase(c.Key(focus), "refresh", a.text("savedAuthAction"), true).
		Shrink(0).Tooltip(help).FocusBind(&a.focusTarget, focus).
		Disabled(a.mutationRunning() || a.collectionBusy).OnClick(func() {
		*open = true
		a.checkSavedAuth(key)
	})
}

// credentialFacts adds the saved credential's rows to saved, and the shared
// login and session rows to signIn.
func (a *App) credentialFacts(saved, signIn *factList, row Account) {
	c := saved.c
	t := c.Theme()
	checkAvailable := a.savedAuthAvailable(row.key())
	statusLabel := a.text("factStatus")
	status := a.credentialSummary(row)
	// Body text uses the short form; the tooltip gives the exact one.
	deadline := func(form timeForm) string { return a.savedExpiryValue(row, form) }
	checked := func(form timeForm) string { return a.savedCheckedValue(row, form) }
	warn := false
	showingCheck := checkAvailable && a.savedAuth != nil && a.savedAuth.account == row.key()
	if showingCheck {
		check := a.savedAuth
		statusLabel = a.text("savedAuthResult")
		checkedRow := Account{Tool: row.Tool, Credential: check.credential, ReloginBy: check.reloginBy}
		status = a.credentialSummary(checkedRow)
		deadline = func(form timeForm) string {
			if check.status != "" {
				return ""
			}
			return a.savedExpiryValue(checkedRow, form)
		}
		if check.status != "" {
			status = a.text(check.status)
		}
		if check.credential == "expiring" || check.credential == "stale" {
			warn = true
		}
		checked = func(form timeForm) string {
			if check.checkedAt.IsZero() {
				return ""
			}
			return secondsTime(check.checkedAt, form)
		}
	}
	saved.add(statusLabel, func() {
		summary := factValue(c, status, "")
		if warn {
			summary.TextColor(t.Warning)
		}
		if showingCheck {
			// The announcement names what it reports, as the row's label does.
			summary.Role(ui.RoleStatus).Label(statusLabel + ": " + status)
		}
	})
	saved.timed(a.text("factExpiry"), deadline)
	saved.timed(a.text("factChecked"), checked)
	if row.RequestAuthentication == quotaRequestAuthRejected {
		saved.add(a.text("factQuotaRequest"), func() {
			rejection := factValue(c, a.text("factQuotaRequestRejected"), "").TextColor(t.Warning)
			if !row.QuotaObservedAt.IsZero() {
				stamp := a.joinParts(a.text("quotaAuthSnapshotTime"), exactTime(row.QuotaObservedAt))
				rejection.Description(stamp).Tooltip(stamp)
			}
		})
	}
	updated, sharedDeadline := a.sharedLoginFacts(row, shortForm)
	exactUpdated, exactDeadline := a.sharedLoginFacts(row, exactForm)
	signIn.text(a.text("factSharedUpdated"), updated, exactUpdated)
	signIn.text(a.text("factSharedExpiry"), sharedDeadline, exactDeadline)
	label, short := a.loginStatusFact(row, shortForm)
	_, exact := a.loginStatusFact(row, exactForm)
	signIn.text(label, short, exact)
}

// savedCheckedValue is credentialCheckedText as the value of the checked
// row: the time alone.
func (a *App) savedCheckedValue(row Account, form timeForm) string {
	at := retainedManagementTime(row.SavedAuthObservedAt, a.accountObservedAt)
	if !a.live || row.Credential == "" || at.IsZero() {
		return ""
	}
	return secondsTime(at, form)
}
