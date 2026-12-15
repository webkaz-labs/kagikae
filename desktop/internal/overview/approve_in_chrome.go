package overview

import (
	"fmt"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
)

const approveInChromeKeyPrefix = "approve-in-chrome:"

// claudeOneStepOffered reports a Claude account whose key, and Settings
// button, is the one-step approval (desktop/DESIGN.md): every Claude account
// with browser re-login and the sign-in guide, whether or not its renewal needs
// a person. A saved approval outcome withdraws the offer.
func (a *App) claudeOneStepOffered(row Account) bool {
	return row.Tool == "claude" && !a.localQuotaOnly() && a.reloginGuideAvailable(row) && a.canBrowserRelogin(row) &&
		a.browserApprovalOutcomes[row.key()] == nil
}

// claudeApprovalDue reports a Claude account offered the one-step approval
// whose automatic renewal needs a person: a pending browser approval or a last
// check in the attention table. It decides the row's "Approval needed" word and
// the key's warning color. After an Apply this app confirmed, only a check
// newer than it counts.
func (a *App) claudeApprovalDue(row Account) bool {
	renewal := &a.claudeRenewal
	if !a.claudeOneStepOffered(row) || renewal.failed {
		return false
	}
	pending := slices.Contains(renewal.report.pendingBrowserAccounts, row.Name)
	needsPerson := func(check automaticRenewalCheck) bool {
		_, attention := renewalAttentionKey(check)
		return check.Account == row.Name && (attention || pending)
	}
	approvedAt, approved := a.claudeApprovedAt[row.Name]
	if !approved {
		return pending || slices.ContainsFunc(renewal.report.lastChecks, needsPerson)
	}
	return slices.ContainsFunc(renewal.report.lastChecks, func(check automaticRenewalCheck) bool {
		return check.CheckedAt.After(approvedAt) && needsPerson(check)
	})
}

// noteClaudeApproved records a confirmed Apply, so the offer returns only with
// a check read after it.
func (a *App) noteClaudeApproved(row Account) {
	if a.claudeApprovedAt == nil {
		a.claudeApprovedAt = make(map[string]time.Time)
	}
	a.claudeApprovedAt[row.Name] = a.Now()
}

// approveInChrome runs the read-only review of the shared-config login and, when
// its result would offer Continue in Chrome, the Apply that follows it
// (continueOneStep). The panel or guide it opens shows every other result.
func (a *App) approveInChrome(row Account, inline bool, anchor ui.Rect) {
	if a.closed || !a.claudeOneStepOffered(row) {
		return
	}
	if inline {
		a.openInlineRelogin(row, anchor)
	} else {
		a.showReloginGuide(row.key(), reloginFromManagement)
		// Focus rests on a status, which a held key cannot activate.
		a.managementFocusTarget = browserPrimaryFocus
	}
	if running := a.browserRelogin; running != nil && running.cancel != nil {
		return
	}
	a.runBrowserReloginStep(row, "preview", browserSharedScope, false, inline, true)
	if inline && a.browserRelogin != nil && a.browserRelogin.key == row.key() && a.browserRelogin.cancel != nil {
		// The review's progress holds focus, not the copy action the panel may
		// prefer for an ordinary reminder.
		a.focusTarget = browserPrimaryFocus
	}
}

// continueOneStep starts the Apply after a one-step review while that review
// still offers Continue in Chrome and the panel or guide it started in is still
// showing. It reports whether the Apply started.
func (a *App) continueOneStep(row Account, review *browserRelogin) bool {
	if a.Switcher != review.switcher || a.reloginGuideGeneration != review.guide ||
		!a.browserReloginPresented(row.key(), review.inline) || a.browserReloginApplyMode(row, review.inline) != browserApplyClaude {
		return false
	}
	a.runBrowserRelogin(row, browserApplyClaude, review.reviewedScope(), false, review.inline)
	return a.browserRelogin != review
}

// approveInChromeDescription names, before the press, the account, the login
// store the update saves to and the browser profile. It makes no request.
func (a *App) approveInChromeDescription(row Account) string {
	scope := browserSharedScope
	text := fmt.Sprintf(a.text("reloginOneStepDestination"), row.Tool, row.Name, a.reloginScopeText(row.Tool, scope, "reloginInlineScope"))
	if notice := claudeSharedConfigNotice(row, scope); notice != "" {
		text += " " + a.text(notice)
	}
	return text
}

func (a *App) approveInChromeLabel(row Account) string {
	return a.joinParts(a.text("reloginOneStepApprove"), row.Tool+" / "+row.Name)
}

// approveInChromeKey is a Claude Overview row's key when it offers the
// one-step approval. It keeps the key's focus name, so the panel returns focus
// to it, and the row's credential evidence after the description. A press while
// another operation or a collection runs opens the panel without the review.
func (a *App) approveInChromeKey(c *ui.Context, row Account) {
	label, description := a.approveInChromeLabel(row), a.approveInChromeDescription(row)
	if evidence := a.credentialDescription(row); evidence != "" {
		description += "\n" + evidence
	}
	key := reloginGuidePrefix + row.key()
	control := reloginIconButton(c.Key(key), label, a.reloginRowWarns(row) || a.claudeApprovalDue(row)).
		Description(description).Tooltip(label+"\n"+description).FocusBind(&a.focusTarget, key).
		HandleInput(ignoreRepeatedActivation)
	control.OnClick(func() { a.approveInChrome(row, true, control.Bounds()) })
}

// approveInChromeButton is the Settings check line's button.
func (a *App) approveInChromeButton(c *ui.Context, row Account) {
	label, description := a.approveInChromeLabel(row), a.approveInChromeDescription(row)
	key := approveInChromeKeyPrefix + row.key()
	actionButton(c.Key(key), "check", a.text("reloginOneStepApprove"), true).Label(label).
		Description(description).Tooltip(description).FocusBind(&a.managementFocusTarget, key).
		HandleInput(ignoreRepeatedActivation).Disabled(a.collectionBusy || a.mutationRunning()).
		OnClick(func() { a.approveInChrome(row, false, ui.Rect{}) })
	t := c.Theme()
	ui.Text(c, description).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
}
