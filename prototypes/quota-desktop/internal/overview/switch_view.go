package overview

import "github.com/egoist/mygo/ui"

func (a *App) switchView(c *ui.Context) {
	t := c.Theme()
	ui.Divider(c)
	ui.Text(c, a.text("switchTitle")).Bold()
	if a.quickSwitchTarget != nil && !a.switchApplying {
		ui.Text(c, a.text("quickSwitchInOverview")).FontSize(t.Rem(.85)).TextColor(t.TextMuted)
		a.switchOperationView(c)
		return
	}
	target, ok := a.switchTarget()
	if !ok && !a.switchApplying {
		reason := "switchUnavailable"
		if target.Tool == "claude" || target.Tool == "codex" {
			reason = "switchNameUnsupported"
		}
		ui.Text(c, a.text(reason)).FontSize(t.Rem(.85)).TextColor(t.TextMuted)
	}
	if ok && !a.switchApplying {
		ui.Text(c, target.Tool+" / "+target.Account).Bold()
		ui.Text(c, a.text("switchImpact")).FontSize(t.Rem(.85))
		if target.managedRestart() {
			ui.Column(c).FillWidth().Gap(t.Space(1)).Children(func() {
				ui.Button(c.Key("switch-leave"), a.text("switchLeave")).Selected(!target.Restart).Disabled(a.switchApplying || a.collectionBusy).OnClick(func() { a.setSwitchRestart(false) })
				ui.Button(c.Key("switch-restart"), a.text("switchRestart")).Selected(target.Restart).Disabled(a.switchApplying || a.collectionBusy).OnClick(func() { a.setSwitchRestart(true) })
			})
		} else {
			ui.Text(c, a.text("switchRestartUnavailable")).FillWidth().FontSize(t.Rem(.85)).TextColor(t.TextMuted)
		}
		ui.Button(c.Key("switch-preview"), a.text("switchPreview")).Disabled(a.switchApplying || a.collectionBusy || a.switchPreviewing).OnClick(a.previewSwitch)
	}
	if a.switchPreviewing {
		ui.Text(c, a.text("switchPreviewing")).Role(ui.RoleStatus)
	}
	if plan := a.switchPlan; plan != nil && ok && plan.Target == target {
		if !plan.Confirmed {
			ui.Text(c, a.text("switchPreviewFailed")).TextColor(t.Warning)
			a.switchReasonView(c, plan.ErrorCode)
		} else {
			ui.Text(c, a.text("switchAdvisory")).FontSize(t.Rem(.85))
			a.switchPlanDetails(c, plan)
			ui.Button(c.Key("switch-apply"), a.text("switchApply")).Disabled(a.switchApplying || a.collectionBusy).OnClick(a.applySwitch)
		}
	}
	a.switchOperationView(c)
}

func (a *App) switchPlanDetails(c *ui.Context, plan *switchOutcome) {
	a.switchPlanActions(c, plan)
	a.switchResidentView(c, plan)
}

func (a *App) switchPlanActions(c *ui.Context, plan *switchOutcome) {
	ui.Text(c, a.text("switchActions")).Bold()
	for _, action := range plan.Actions {
		label := a.text("switchAction:" + action.Kind)
		if label == "" {
			label = a.text("unavailable")
		}
		ui.Text(c, label+": "+action.Target+action.Pointer).FillWidth().FontSize(c.Theme().Rem(.85))
	}
}

func (a *App) switchOperationView(c *ui.Context) {
	t := c.Theme()
	if a.switchApplying {
		ui.Text(c, a.text("switchApplying")).Bold().Role(ui.RoleStatus)
	}
	var operation *switchTarget
	if a.switchApplying {
		operation = &a.switchRunningTarget
	} else if a.switchResult != nil {
		operation = &a.switchResult.Target
	}
	if operation != nil {
		heading := operation.Tool + " / " + operation.Account + " (global / shared)"
		if !a.switchApplying {
			heading = a.text("switchLast") + ": " + heading
		}
		ui.Text(c, heading).Bold()
		policy := "switchLeave"
		if operation.Restart {
			policy = "switchRestart"
		}
		ui.Text(c, a.text(policy)).FontSize(t.Rem(.85))
	}
	if result := a.switchResult; result != nil {
		status := "switchUnknown"
		if result.Confirmed && result.Applied {
			status = "switchApplied"
		}
		ui.Text(c, a.text(status)).Role(ui.RoleStatus)
		if !result.Confirmed {
			a.switchReasonView(c, result.ErrorCode)
		}
		if result.Confirmed {
			a.switchResidentView(c, result)
		}
	}
}

func (a *App) switchResidentView(c *ui.Context, result *switchOutcome) {
	ui.Text(c, a.text("switchResidents")).FillWidth().Bold().FontSize(c.Theme().Rem(.85))
	if len(result.Residents) == 0 {
		ui.Text(c, a.text("switchNoResidents")).FillWidth().FontSize(c.Theme().Rem(.85))
	}
	for _, resident := range result.Residents {
		kind, outcome, observed := a.text("residentKind:"+resident.Kind), a.text("residentOutcome:"+resident.Outcome), a.text("residentObserved:"+resident.Observed)
		if kind == "" || outcome == "" || observed == "" {
			ui.Text(c, a.text("unavailable")).FillWidth().FontSize(c.Theme().Rem(.85))
			continue
		}
		ui.Text(c, kind+": "+outcome).FillWidth().Description(observed).FontSize(c.Theme().Rem(.85))
	}
	if result.Warning {
		ui.Text(c, a.text("switchWarnings")).FillWidth().TextColor(c.Theme().Warning).FontSize(c.Theme().Rem(.85))
	}
}

func (a *App) switchReasonView(c *ui.Context, code string) {
	reason := a.text("switchReason:" + code)
	if reason == "" {
		reason = a.text("switchReasonUnknown")
	} else {
		reason = a.text("switchReasonReport") + reason
	}
	ui.Text(c, reason).FillWidth().FontSize(c.Theme().Rem(.85))
}
