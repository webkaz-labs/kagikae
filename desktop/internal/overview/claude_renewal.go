package overview

import (
	"fmt"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	claudeRenewalProgressFocus = "claude-renewal-progress"
	claudeRenewalFirstEnable   = "enable-first-use"
	claudeRenewalResume        = "resume"
)

func (a *App) claudeRenewalOverview(c *ui.Context) {
	r := &a.claudeRenewal
	if !a.automaticRenewalAvailable() || r.report.status != "pending" || a.persistentKaeUnavailable() {
		return
	}
	t := c.Theme()
	ui.Column(c.Key("claude-renewal-consent")).FillWidth().Padding(t.Space(1), t.Space(2)).Gap(t.Space(1)).
		Background(t.Surface).Children(func() {
		ui.Text(c, a.text("claudeRenewal")).Bold()
		switch {
		case r.request != nil:
			a.claudeRenewalProgress(c, r, &a.focusTarget)
			return
		case r.failed:
			a.automaticRenewalFeedback(c, "automaticRenewalFailed")
			a.renewalButton(c.Key("claude-renewal-retry"), "refresh", "automaticRenewalRetry", "Claude").AlignSelf(ui.Start).
				FocusBind(&a.focusTarget, "claude-renewal-retry").Disabled(a.mutationRunning()).
				HandleInput(ignoreRepeatedActivation).
				OnClick(func() { a.runClaudeRenewalAction("status", &a.focusTarget, "claude-renewal-retry") })
			return
		}
		if a.automaticRenewal.report.status != "pending" {
			ui.Text(c, a.text("claudeRenewalConsent")).FillWidth().FontSize(t.Rem(.85))
		}
		busy := a.mutationRunning() || a.collectionBusy
		ui.Row(c).FillWidth().Wrap().Gap(t.Space(1)).Children(func() {
			actionButton(c.Key("claude-renewal-enable"), "key", a.text("claudeRenewalEnable"), true).
				FocusBind(&a.focusTarget, "claude-renewal-enable").Disabled(busy).
				Description(a.text("claudeRenewalConsent")).Tooltip(a.text("claudeRenewalConsent")).
				HandleInput(ignoreRepeatedActivation).
				OnClick(func() { a.runClaudeRenewalAction(claudeRenewalFirstEnable, &a.focusTarget, "claude-renewal-enable") })
			actionButton(c.Key("claude-renewal-decline"), "close", a.text("claudeRenewalDecline"), true).
				FocusBind(&a.focusTarget, "claude-renewal-decline").Disabled(busy).
				HandleInput(ignoreRepeatedActivation).
				OnClick(func() { a.runClaudeRenewalAction("decline", &a.focusTarget, "claude-renewal-decline") })
		})
	})
}

func (a *App) ordinaryClaudeStoreDeadline() time.Time {
	r := &a.claudeRenewal
	if r.failed || r.report.status != "active" || a.localQuotaOnly() {
		return time.Time{}
	}
	return r.report.ordinaryStore.deadline
}

func (a *App) ordinaryClaudeRowDeadline(row Account) time.Time {
	estimate := a.claudeRenewal.report.ordinaryStore
	if !a.live || a.failed || row.Tool != "claude" || row.Name == "" || row.Name != estimate.account ||
		row.QuotaGeneration.IsZero() || !row.QuotaGeneration.Equal(estimate.generation.Time) {
		return time.Time{}
	}
	mode, active, _ := recordedGlobalSelection(a.Accounts, "claude")
	if mode != "shared" || active != row.Name {
		return time.Time{}
	}
	if current := claudeRegistration(a.Accounts, row.Name); !sameAccountRegistration(row, current) {
		return time.Time{}
	}
	return a.ordinaryClaudeStoreDeadline()
}

func claudeRegistration(rows []Account, name string) Account {
	return accountRegistration(rows, "claude", name)
}

func accountRegistration(rows []Account, tool, name string) Account {
	i := slices.IndexFunc(rows, func(row Account) bool { return row.Tool == tool && row.Name == name })
	if i < 0 {
		return Account{}
	}
	return rows[i]
}

func (a *App) reconcileOrdinaryClaudeStore(rows []Account) {
	before, known := recordedSwitchSelection(a.Accounts, "claude")
	if !known {
		return
	}
	after, known := recordedSwitchSelection(rows, "claude")
	if known && before == after {
		prior := claudeRegistration(a.Accounts, before.Account)
		current := claudeRegistration(rows, after.Account)
		if prior.QuotaGeneration.IsZero() || sameAccountRegistration(prior, current) {
			return
		}
	}
	a.invalidateOrdinaryClaudeStore()
}

func (a *App) invalidateOrdinaryClaudeStore() {
	renewal := &a.claudeRenewal
	renewal.clearOrdinaryStore()
	if request := renewal.request; request != nil && request.action == "status" {
		request.cancel()
		renewal.request = nil
	}
}

func (a *App) ordinaryClaudeDeadlineLabel(at time.Time) string {
	return a.ordinaryClaudeDeadlineText(at, exactForm)
}

func (a *App) ordinaryClaudeDeadlineText(at time.Time, form timeForm) string {
	if at.IsZero() {
		return ""
	}
	return fmt.Sprintf(a.text("claudeOrdinaryStoreDeadline"), minuteTime(at, form))
}

func (a *App) claudeRenewalOverviewStatus() string {
	r := &a.claudeRenewal
	if !a.automaticRenewalAvailable() || r.report.status == "" || r.report.status == "pending" {
		return ""
	}
	status := claudeRenewalStatus(r.report)
	if r.failed {
		status = "automaticRenewalFailed"
	}
	label := a.joinParts(a.text("claudeRenewalOverview"), a.text(status))
	if deadline := a.ordinaryClaudeDeadlineLabel(a.ordinaryClaudeStoreDeadline()); deadline != "" {
		return a.joinParts(label+"\nClaude", deadline)
	}
	return label
}

func claudeRenewalStatus(report automaticRenewalReport) string {
	switch report.status {
	case "active":
		return "claudeRenewalScheduled"
	case "job_not_registered":
		return "claudeRenewalNotRegistered"
	case claudeRenewalBindingStaleStatus:
		return "claudeRenewalStopped"
	case "config_missing":
		return "claudeRenewalSetupRequired"
	case "disabled":
		return "claudeRenewalOff"
	default:
		return "claudeRenewalUnavailable"
	}
}

func (a *App) claudeRenewalShown() bool {
	r := &a.claudeRenewal
	return r.report.status != "" || r.request != nil || r.failed
}

func (a *App) claudeRenewalSettings(c *ui.Context, busy bool) {
	r := &a.claudeRenewal
	if !a.claudeRenewalShown() {
		return
	}
	settled := r.request == nil && !r.failed && !(r.report.status == "pending" && !a.persistentKaeUnavailable())
	renewalProviderRow(c.Key("settings-renewal-claude-row"), "Claude", func() {
		switch {
		case r.request != nil:
			a.claudeRenewalProgress(c, r, &a.managementFocusTarget)
		case r.failed:
			a.renewalStatusIn(c, false, "automaticRenewalFailed")
		case !settled:
			a.renewalStatusIn(c, false, "automaticRenewalPending")
		default:
			a.renewalStatusIn(c, false, claudeRenewalStatus(r.report))
		}
	}, func() {
		if action, label := claudeRenewalPrimaryAction(r); action != "" {
			a.claudeRenewalSettingsAction(c, busy, action, label)
		}
		if r.request == nil && !r.failed && (r.report.status == "job_not_registered" || r.report.status == claudeRenewalBindingStaleStatus) {
			a.claudeRenewalSettingsAction(c, busy, "disable", "automaticRenewalDisable")
		}
	})
	if !settled {
		return
	}
	if r.resumeFailed {
		a.renewalSettingsStatus(c, "claudeRenewalResumeFailed")
	}
	switch r.report.reason {
	case "job_cleanup_failed":
		a.renewalSettingsStatus(c, "claudeRenewalCleanupPending")
	case "job_binding_missing", "job_unverified":
		a.renewalSettingsStatus(c, "claudeRenewalBindingMissing")
	}
	a.renewalDetails(c, r, "claude")
}

func claudeRenewalPrimaryAction(r *automaticRenewal) (action, label string) {
	switch {
	case r.failed:
		return "status", "automaticRenewalRetry"
	case r.request != nil:
		return "", ""
	case r.report.claudeCleanupPending():
		return "disable", "claudeRenewalRetryDisable"
	}
	switch r.report.status {
	case "active":
		return "disable", "automaticRenewalDisable"
	case claudeRenewalBindingStaleStatus:
		return claudeRenewalResume, "claudeRenewalResumeAction"
	case "job_not_registered":
		return "enable", "claudeRenewalRegister"
	case "disabled":
		return "enable", "automaticRenewalEnable"
	default:
		return "", ""
	}
}

func (a *App) claudeRenewalSettingsAction(c *ui.Context, busy bool, action, label string) {
	key := "settings-claude-renewal-" + action
	run := func() { a.runClaudeRenewalAction(action, &a.managementFocusTarget, key) }
	if action == "status" {
		a.renewalSettingsRetry(c, key, "Claude").Disabled(busy || a.claudeRenewal.request != nil).OnClick(run)
		return
	}
	icon := "key"
	switch {
	case label == "claudeRenewalRegister", action == claudeRenewalResume:
		icon = "refresh"
	case action == "disable":
		icon = "close"
	}
	button := a.renewalButton(c.Key(key), icon, label, "Claude").FocusBind(&a.managementFocusTarget, key).
		Disabled(busy || a.persistentKaeUnavailable()).HandleInput(ignoreRepeatedActivation).OnClick(run)
	if action == "enable" {
		button.Description(a.text("claudeRenewalConsent")).Tooltip(a.text("claudeRenewalConsent"))
	}
}

func (a *App) runClaudeRenewalAction(action string, focus *string, key string) {
	r := &a.claudeRenewal
	if r.request != nil {
		return
	}
	a.requestToolAutomaticRenewal(r, action)
	if r.request != nil && *focus == key {
		*focus = claudeRenewalProgressFocus
	}
}

func (a *App) claudeRenewalProgress(c *ui.Context, r *automaticRenewal, focus *string) {
	label := "automaticRenewalReading"
	if r.writing() {
		label = "automaticRenewalSaving"
	}
	text := a.automaticRenewalFeedback(c.Key(claudeRenewalProgressFocus), label)
	if *focus == claudeRenewalProgressFocus {
		text.FocusBind(focus, claudeRenewalProgressFocus)
	}
}

func (a *App) restoreClaudeRenewalFocus(r *automaticRenewal) {
	if a.focusTarget == claudeRenewalProgressFocus {
		switch {
		case r.report.status != "pending" || a.persistentKaeUnavailable():
			a.focusTarget = "settings"
		case r.failed:
			a.focusTarget = "claude-renewal-retry"
		default:
			a.focusTarget = "claude-renewal-enable"
		}
	}
	if a.managementFocusTarget == claudeRenewalProgressFocus {
		if action, _ := claudeRenewalPrimaryAction(r); action != "" {
			a.managementFocusTarget = "settings-claude-renewal-" + action
		} else {
			a.managementFocusTarget = "managementSettings"
		}
	}
}
