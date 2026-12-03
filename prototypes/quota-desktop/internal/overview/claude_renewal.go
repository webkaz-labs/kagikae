package overview

import "github.com/egoist/mygo/ui"

const (
	claudeRenewalProgressFocus = "claude-renewal-progress"
	claudeRenewalFirstEnable   = "enable-first-use"
)

func (a *App) claudeRenewalOverview(c *ui.Context) {
	r := &a.claudeRenewal
	if !a.automaticRenewalAvailable() || r.report.status == "" {
		return
	}
	t := c.Theme()
	if r.report.status == "pending" {
		if a.persistentKaeUnavailable() {
			return
		}
		ui.Column(c.Key("claude-renewal-consent")).FillWidth().Padding(t.Space(1), t.Space(2)).Gap(t.Space(1)).
			Background(t.Surface).Children(func() {
			ui.Text(c, a.text("claudeRenewal")).Bold()
			switch {
			case r.request != nil:
				a.claudeRenewalProgress(c, r, &a.focusTarget)
				return
			case r.failed:
				a.automaticRenewalFeedback(c, "automaticRenewalFailed")
				a.renewalButton(c.Key("claude-renewal-retry"), "refresh", "automaticRenewalRetry", "Claude").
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
		return
	}
	if status := claudeRenewalStatus(r.report); !r.failed && status != "claudeRenewalUnavailable" {
		ui.Text(c.Key("claude-renewal-status"), a.text("claudeRenewalOverview")+" · "+a.text(status)).
			Padding(0, t.Space(2), t.Space(1)).FontSize(t.Rem(.8)).TextColor(t.TextMuted).Role(ui.RoleStatus)
	}
}

func claudeRenewalStatus(report automaticRenewalReport) string {
	switch report.status {
	case "active":
		return "claudeRenewalScheduled"
	case "job_not_registered":
		return "claudeRenewalNotRegistered"
	case "config_missing":
		return "claudeRenewalSetupRequired"
	case "disabled":
		return "claudeRenewalOff"
	default:
		return "claudeRenewalUnavailable"
	}
}

func (a *App) claudeRenewalSettings(c *ui.Context, busy bool) {
	r := &a.claudeRenewal
	if r.report.status == "" && r.request == nil && !r.failed {
		return
	}
	t := c.Theme()
	ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(1)).Children(func() {
		ui.Text(c, "Claude").Bold().Role(ui.RoleHeading).Level(3)
		switch {
		case r.request != nil:
			a.claudeRenewalProgress(c, r, &a.managementFocusTarget)
		case r.failed:
			a.renewalSettingsStatus(c, "automaticRenewalFailed").Role(ui.RoleAlert).TextColor(t.Warning)
		case r.report.status == "pending" && !a.persistentKaeUnavailable():
			a.renewalSettingsStatus(c, "automaticRenewalPending")
		default:
			status := a.renewalSettingsStatus(c, claudeRenewalStatus(r.report))
			if r.report.status == "job_not_registered" || r.report.status == "config_missing" {
				status.Role(ui.RoleAlert).TextColor(t.Warning)
			}
			switch r.report.reason {
			case "job_cleanup_failed":
				a.automaticRenewalFeedback(c, "claudeRenewalCleanupPending").Role(ui.RoleAlert).TextColor(t.Warning)
			case "job_binding_missing", "job_unverified":
				a.automaticRenewalFeedback(c, "claudeRenewalBindingMissing").Role(ui.RoleAlert).TextColor(t.Warning)
			}
		}
		if action, label := claudeRenewalPrimaryAction(r); action != "" {
			a.claudeRenewalSettingsAction(c, busy, action, label)
		}
		if r.request == nil && !r.failed && r.report.status == "job_not_registered" {
			a.claudeRenewalSettingsAction(c, busy, "disable", "automaticRenewalDisable")
		}
	})
}

func claudeRenewalPrimaryAction(r *automaticRenewal) (action, label string) {
	switch {
	case r.request != nil:
		return "", ""
	case r.failed:
		return "status", "automaticRenewalRetry"
	case r.report.claudeCleanupPending():
		return "disable", "claudeRenewalRetryDisable"
	}
	switch r.report.status {
	case "active":
		return "disable", "automaticRenewalDisable"
	case "job_not_registered":
		return "enable", "claudeRenewalRegister"
	case "disabled":
		return "enable", "automaticRenewalEnable"
	default:
		return "", ""
	}
}

func (a *App) claudeRenewalSettingsAction(c *ui.Context, busy bool, action, label string) {
	key, icon := "settings-claude-renewal-"+action, "key"
	if action == "status" || label == "claudeRenewalRegister" {
		icon = "refresh"
	}
	button := a.renewalButton(c.Key(key), icon, label, "Claude").FocusBind(&a.managementFocusTarget, key).
		Disabled(busy || action != "status" && a.persistentKaeUnavailable()).HandleInput(ignoreRepeatedActivation).
		OnClick(func() { a.runClaudeRenewalAction(action, &a.managementFocusTarget, key) })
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
			a.managementFocusTarget = "managementApp"
		}
	}
}
