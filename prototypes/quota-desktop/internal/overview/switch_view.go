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
		ui.Text(c, a.text("switchImpact")).FillWidth().FontSize(t.Rem(.85))
		a.switchPolicyView(c, "switch-restart", "switchRestartClients", target, a.collectionBusy)
		if a.switchPlan == nil || a.switchPlan.Target != target || !a.switchPlan.Confirmed {
			a.switchPreviewButton(c)
		}
	}
	if a.switchPreviewing {
		ui.Text(c, a.text("switchPreviewing")).Role(ui.RoleStatus)
	}
	if plan := a.switchPlan; plan != nil && ok && plan.Target == target {
		if !plan.Confirmed {
			ui.Text(c, a.text("switchPreviewFailed")).TextColor(t.Warning)
			a.switchReasonView(c, plan.ErrorCode)
		} else {
			ui.Text(c, a.text("quickSwitchAdvisory")).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
			a.switchResidentView(c, plan)
			a.sessionDisclosure(c, "switch-plan-details", a.text("quickSwitchDetails"), &a.managementPlanDetails)
			if a.managementPlanDetails {
				ui.Text(c, a.text("switchAdvisory")).FillWidth().FontSize(t.Rem(.8))
				a.switchPlanActions(c, plan)
				a.switchPreviewButton(c)
			}
			context := target.Tool + " / " + target.Account + " · " + a.text("quickSwitchScope") + " · " + a.quickSwitchPolicy(target)
			ui.Text(c, context).FillWidth().Bold().FontSize(t.Rem(.8))
			ui.PrimaryButton(c.Key("switch-apply"), a.text("switchConfirm")).FillWidth().Description(context).Disabled(a.switchApplying || a.collectionBusy).OnClick(a.applySwitch)
		}
	}
	a.switchOperationView(c)
}

func (a *App) switchPreviewButton(c *ui.Context) {
	actionButton(c.Key("switch-preview"), "activity", a.text("switchPreview"), true).Disabled(a.collectionBusy || a.switchPreviewing).OnClick(a.previewSwitch)
}

func (a *App) switchPolicyView(c *ui.Context, key, restartLabel string, target switchTarget, disabled bool) {
	t := c.Theme()
	policy := "switchLeave"
	if target.managedRestart() {
		restart := target.Restart
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
			choice := ui.Checkbox(c.Key(key), &restart, "").Shrink(0).Disabled(disabled).
				Description(a.text("switchRestart")).OnChange(func() { a.setSwitchRestart(restart) })
			label := ui.Text(c, a.text("quickSwitchRestart")).Grow(1).MinWidth(0).FontSize(t.Rem(.85))
			choice.LabelledBy(label)
		})
		if restart {
			policy = restartLabel
		}
	} else if target.Tool == "claude" {
		policy = "switchRestartUnavailable"
	}
	ui.Text(c, a.text(policy)).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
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
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(1.5)).Children(func() {
			providerMark(c, operation.Tool, 20)
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				heading := operation.Tool + " / " + operation.Account
				if !a.switchApplying {
					heading = a.text("switchLast") + " · " + heading
				}
				ui.Text(c, heading).FillWidth().Bold()
				context := a.text("quickSwitchScope") + " · " + a.quickSwitchPolicy(*operation)
				ui.Text(c, context).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
			})
		})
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
		line := ui.Text(c, kind+": "+outcome).FillWidth().FontSize(c.Theme().Rem(.85))
		if result.Applied {
			if result.Target.Restart && resident.Kind == "daemon" {
				observed = a.text("residentInitialDaemonCheck") + " · " + observed
			}
			ui.Text(c, observed).FillWidth().FontSize(c.Theme().Rem(.8)).TextColor(c.Theme().TextMuted)
		} else {
			line.Description(observed)
		}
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
