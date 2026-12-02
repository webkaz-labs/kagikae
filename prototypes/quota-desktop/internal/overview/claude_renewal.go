package overview

import "github.com/egoist/mygo/ui"

func (a *App) claudeRenewalOverview(c *ui.Context) {
	r := &a.claudeRenewal
	if !a.automaticRenewalAvailable() || r.report.status == "" {
		return
	}
	t := c.Theme()
	if r.report.status == "pending" {
		ui.Column(c.Key("claude-renewal-consent")).FillWidth().Padding(t.Space(1), t.Space(2)).Gap(t.Space(1)).
			Background(t.Surface).Children(func() {
			ui.Text(c, a.text("claudeRenewal")).Bold()
			if r.failed {
				a.automaticRenewalFeedback(c, "automaticRenewalFailed")
				actionButton(c.Key("claude-renewal-retry"), "refresh", a.text("automaticRenewalRetry"), true).
					FocusBind(&a.focusTarget, "claude-renewal-retry").Disabled(r.request != nil || a.mutationRunning()).
					OnClick(func() { a.requestToolAutomaticRenewal(r, "status") })
				return
			}
			busy := r.request != nil || a.mutationRunning() || a.collectionBusy
			ui.Row(c).FillWidth().Wrap().Gap(t.Space(1)).Children(func() {
				actionButton(c.Key("claude-renewal-enable"), "key", a.text("claudeRenewalEnable"), true).
					FocusBind(&a.focusTarget, "claude-renewal-enable").Disabled(busy).
					Description(a.text("claudeRenewalConsent")).Tooltip(a.text("claudeRenewalConsent")).
					OnClick(func() { a.requestToolAutomaticRenewal(r, "enable") })
				actionButton(c.Key("claude-renewal-decline"), "close", a.text("claudeRenewalDecline"), true).
					FocusBind(&a.focusTarget, "claude-renewal-decline").Disabled(busy).
					OnClick(func() { a.requestToolAutomaticRenewal(r, "decline") })
			})
			if r.writing() {
				a.automaticRenewalFeedback(c, "automaticRenewalSaving")
			}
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
	case "enabled":
		if report.running {
			return "claudeRenewalScheduled"
		}
		return "automaticRenewalNotRunning"
	case "disabled":
		return "claudeRenewalOff"
	default:
		return "claudeRenewalUnavailable"
	}
}

func (a *App) claudeRenewalSettings(c *ui.Context, busy bool) {
	r := &a.claudeRenewal
	if !a.automaticRenewalAvailable() || (r.report.status == "" && r.request == nil && !r.failed) {
		return
	}
	ui.Divider(c)
	ui.Text(c, a.text("claudeRenewal")).Bold()
	switch {
	case r.writing():
		a.automaticRenewalFeedback(c, "automaticRenewalSaving")
	case r.request != nil:
		a.automaticRenewalFeedback(c, "automaticRenewalReading")
	case r.failed:
		a.automaticRenewalFeedback(c, "automaticRenewalFailed")
		actionButton(c.Key("settings-claude-renewal-retry"), "refresh", a.text("automaticRenewalRetry"), true).
			FocusBind(&a.managementFocusTarget, "settings-claude-renewal-retry").Disabled(busy).
			OnClick(func() { a.requestToolAutomaticRenewal(r, "status") })
	case r.report.status == "pending":
		a.automaticRenewalFeedback(c, "automaticRenewalPending")
	default:
		a.automaticRenewalFeedback(c, claudeRenewalStatus(r.report))
		switch r.report.status {
		case "enabled":
			a.claudeRenewalSettingsAction(c, r, busy, "disable", "automaticRenewalDisable")
			if !r.report.running {
				a.claudeRenewalSettingsAction(c, r, busy, "enable", "automaticRenewalStart")
			}
		case "disabled":
			a.claudeRenewalSettingsAction(c, r, busy, "enable", "automaticRenewalEnable")
		}
	}
}

func (a *App) claudeRenewalSettingsAction(c *ui.Context, r *automaticRenewal, busy bool, action, label string) {
	key := "settings-claude-renewal-" + action
	actionButton(c.Key(key), "key", a.text(label), true).FocusBind(&a.managementFocusTarget, key).Disabled(busy).
		OnClick(func() { a.requestToolAutomaticRenewal(r, action) })
}
