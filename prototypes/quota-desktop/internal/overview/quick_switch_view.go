package overview

import "github.com/egoist/mygo/ui"

func (a *App) quickSwitchView(c *ui.Context) {
	t := c.Theme()
	ui.Row(c).FillWidth().Padding(t.Space(2)).Gap(t.Space(2)).Children(func() {
		actionButton(c.Key("quick-switch-back"), "back", a.text("quickSwitchBack"), true).FocusBind(&a.focusTarget, "quick-switch-back").OnClick(a.backFromQuickSwitch)
		ui.Text(c, a.text("quickSwitchTitle")).Grow(1).Bold()
	})
	ui.Scroll(c.Key("quick-switch-content")).TrackScroll(&a.quickSwitchScroll).Grow(1).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Padding(0, t.Space(3), t.Space(2)).Gap(t.Space(2)).Children(func() {
			if a.switchApplying || a.quickSwitchTarget == nil {
				a.switchOperationView(c)
				if !a.switchApplying && a.switchResult != nil {
					a.quickSwitchReadState(c)
				}
				return
			}
			target, ok := a.switchTarget()
			requested := a.quickSwitchTarget
			ui.Text(c, requested.Tool+" / "+requested.Account).FillWidth().Bold()
			ui.Text(c, a.text("quickSwitchScope")).FontSize(t.Rem(.85)).TextColor(t.TextMuted)
			ui.Text(c, a.text("switchImpact")).FillWidth().FontSize(t.Rem(.85))
			restart := requested.Restart
			ui.Checkbox(c.Key("quick-switch-restart"), &restart, a.text("quickSwitchRestart")).FillWidth().FontSize(t.Rem(.85)).Disabled(a.collectionBusy).Description(a.text("switchRestart")).OnChange(func() { a.setSwitchRestart(restart) })
			policy := "switchLeave"
			if requested.Restart {
				policy = "switchRestart"
			}
			ui.Text(c, a.text(policy)).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
			if !ok {
				ui.Text(c, a.text("switchUnavailable")).FillWidth().TextColor(t.Warning).Role(ui.RoleStatus)
				a.quickSwitchReadState(c)
				return
			}
			if a.switchPreviewing {
				ui.Text(c, a.text("switchPreviewing")).FillWidth().Role(ui.RoleStatus)
				return
			}
			plan := a.switchPlan
			if plan == nil || !plan.Confirmed || plan.Target != target {
				if plan != nil {
					ui.Text(c, a.text("switchPreviewFailed")).FillWidth().TextColor(t.Warning).Role(ui.RoleStatus)
				}
				ui.Button(c.Key("quick-switch-preview"), a.text("switchPreview")).Disabled(a.collectionBusy).OnClick(a.previewSwitch)
				return
			}
			ui.Text(c, a.text("quickSwitchAdvisory")).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
			if plan.Warning {
				ui.Text(c, a.text("switchWarnings")).FillWidth().FontSize(t.Rem(.8)).TextColor(t.Warning)
			}
			ui.Button(c.Key("quick-switch-details"), a.text("quickSwitchDetails")).Selected(a.quickSwitchDetails).OnClick(func() { a.quickSwitchDetails = !a.quickSwitchDetails })
			if a.quickSwitchDetails {
				ui.Text(c, a.text("switchAdvisory")).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
				a.switchPlanDetails(c, plan)
			}
		})
	})
	if a.quickSwitchTarget != nil && !a.switchApplying {
		target, ok := a.switchTarget()
		plan := a.switchPlan
		ready := ok && plan != nil && plan.Confirmed && plan.Target == target && !a.switchPreviewing && !a.collectionBusy
		ui.Column(c).FillWidth().Padding(t.Space(2), t.Space(3)).Children(func() {
			ui.PrimaryButton(c.Key("quick-switch-apply"), a.text("quickSwitchApply")).FillWidth().Disabled(!ready).Description(a.text("switchApply")).OnClick(a.applySwitch)
		})
	}
}

func (a *App) quickSwitchReadState(c *ui.Context) {
	if a.Reader == nil && a.LiveSource == nil {
		return
	}
	ui.Button(c.Key("quick-switch-read"), a.text("quickSwitchReadState")).Disabled(a.loading || a.switchApplying || a.collectionBusy).OnClick(func() { a.refresh(true) })
}

func (a *App) quickSwitchStatus(c *ui.Context) {
	var target switchTarget
	status, action := "", "quickSwitchViewResult"
	if a.switchApplying {
		target, status, action = a.switchRunningTarget, "quickSwitchRunning", "quickSwitchViewProgress"
	} else if result := a.switchResult; result != nil {
		target, status = result.Target, "quickSwitchUnconfirmed"
		if result.Confirmed && result.Applied {
			status = "quickSwitchApplied"
		}
	} else {
		return
	}
	t := c.Theme()
	ui.Row(c).FillWidth().Wrap().Padding(t.Space(1), t.Space(2)).Gap(t.Space(1)).Children(func() {
		ui.Text(c, target.Tool+" / "+target.Account+": "+a.text(status)).Grow(1).FontSize(t.Rem(.8)).Role(ui.RoleStatus)
		ui.Button(c.Key("quick-switch-operation"), a.text(action)).FontSize(t.Rem(.8)).FocusBind(&a.focusTarget, "quick-switch-operation").OnClick(a.showQuickSwitchOperation)
	})
}
