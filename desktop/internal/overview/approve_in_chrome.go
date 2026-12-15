package overview

import (
	"fmt"
	"slices"

	"github.com/egoist/mygo/ui"
)

const approveInChromeKeyPrefix = "approve-in-chrome:"

// claudeApprovalDue reports a Claude account whose automatic renewal needs a
// person: a pending browser approval or a last check in the attention table.
// Its row offers the one-step approval (desktop/DESIGN.md).
func (a *App) claudeApprovalDue(row Account) bool {
	renewal := &a.claudeRenewal
	if row.Tool != "claude" || a.localQuotaOnly() || !a.reloginGuideAvailable(row) || !a.canBrowserRelogin(row) || renewal.failed {
		return false
	}
	if slices.Contains(renewal.report.pendingBrowserAccounts, row.Name) {
		return true
	}
	return slices.ContainsFunc(renewal.report.lastChecks, func(check automaticRenewalCheck) bool {
		_, attention := renewalAttentionTokens[check.Result]
		_, rejected := renewalAttentionTokens[check.Reason]
		return check.Account == row.Name && (attention || rejected)
	})
}

// approveInChrome runs the read-only review and, when its result would offer
// Continue in Chrome, the Apply that follows it (the chain is in
// runBrowserRelogin). The panel or guide it opens shows every other result.
func (a *App) approveInChrome(row Account, inline bool, anchor ui.Rect) {
	if a.closed || !a.claudeApprovalDue(row) {
		return
	}
	if inline {
		a.openInlineRelogin(row, anchor)
	} else {
		a.showReloginGuide(row.key(), reloginFromManagement)
	}
	if running := a.browserRelogin; running != nil && running.cancel != nil {
		return
	}
	before := a.browserRelogin
	a.runBrowserRelogin(row, "preview", a.browserReloginScope(row, inline), false, inline)
	if started := a.browserRelogin; started != before && started != nil && started.mode == "preview" && started.key == row.key() {
		started.oneStep = true
	}
}

// approveInChromeDescription names, before the press, the account, the login
// store the update saves to and the browser profile. It makes no request.
func (a *App) approveInChromeDescription(row Account, inline bool) string {
	scope := a.browserReloginScope(row, inline)
	text := fmt.Sprintf(a.text("reloginOneStepDestination"), row.Tool, row.Name, a.reloginScopeText(row.Tool, scope, "reloginInlineScope"))
	if notice := claudeSharedConfigNotice(row, scope); notice != "" {
		text += " " + a.text(notice)
	}
	return text
}

func (a *App) approveInChromeLabel(row Account) string {
	return a.text("reloginOneStepApprove") + " · " + row.Tool + " / " + row.Name
}

// approveInChromeIcon is the Overview row's button.
func (a *App) approveInChromeIcon(c *ui.Context, row Account) {
	label, description := a.approveInChromeLabel(row), a.approveInChromeDescription(row, true)
	key := approveInChromeKeyPrefix + row.key()
	control := managementIconAction(c.Key(key), "check", label).TextColor(c.Theme().Warning).
		Description(description).Tooltip(label+"\n"+description).FocusBind(&a.focusTarget, key).
		HandleInput(ignoreRepeatedActivation).Disabled(a.collectionBusy || a.mutationRunning())
	control.OnClick(func() { a.approveInChrome(row, true, control.Bounds()) })
}

// approveInChromeButton is the Settings check line's button.
func (a *App) approveInChromeButton(c *ui.Context, row Account) {
	label, description := a.approveInChromeLabel(row), a.approveInChromeDescription(row, false)
	key := approveInChromeKeyPrefix + row.key()
	actionButton(c.Key(key), "check", a.text("reloginOneStepApprove"), true).Label(label).
		Description(description).Tooltip(description).FocusBind(&a.managementFocusTarget, key).
		HandleInput(ignoreRepeatedActivation).Disabled(a.collectionBusy || a.mutationRunning()).
		OnClick(func() { a.approveInChrome(row, false, ui.Rect{}) })
}
