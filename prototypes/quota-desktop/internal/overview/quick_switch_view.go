package overview

import "github.com/egoist/mygo/ui"

func (a *App) quickSwitchView(c *ui.Context) {
	t := c.Theme()
	var intent switchTarget
	if a.quickSwitchTarget != nil {
		intent = *a.quickSwitchTarget
		intent.Restart = intent.Restart && intent.managedRestart()
	}
	ui.Row(c).FillWidth().Padding(t.Space(2)).Gap(t.Space(2)).Children(func() {
		actionButton(c.Key("quick-switch-back"), "back", a.text("quickSwitchBack"), true).FocusBind(&a.focusTarget, "quick-switch-back").OnClick(a.backFromQuickSwitch)
		title := "quickSwitchTitle"
		if a.switchApplying {
			title = "quickSwitchRunning"
		} else if a.quickSwitchTarget == nil && a.switchResult != nil {
			title = "quickSwitchResultTitle"
		}
		ui.Text(c, a.text(title)).Grow(1).Bold().Role(ui.RoleHeading).Level(1)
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
			ui.Column(c).FillWidth().Padding(t.Space(2)).Gap(t.Space(1.5)).Radius(t.Radius).Background(t.Surface).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
					providerMark(c, intent.Tool, 24)
					ui.Column(c).Grow(1).MinWidth(0).Children(func() {
						ui.Text(c, intent.Tool+" / "+intent.Account).FillWidth().Bold()
						ui.Text(c, a.text("quickSwitchScope")).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
					})
				})
				ui.Text(c, a.text("quickSwitchCredentialImpact")).FillWidth().FontSize(t.Rem(.85))
				ui.Text(c, a.text("quickSwitchSessionImpact")).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
			})
			policy := "switchLeave"
			if intent.managedRestart() {
				restart := intent.Restart
				ui.Checkbox(c.Key("quick-switch-restart"), &restart, a.text("quickSwitchRestart")).FillWidth().FontSize(t.Rem(.85)).Disabled(!ok || a.collectionBusy).Description(a.text("switchRestart")).OnChange(func() { a.setSwitchRestart(restart) })
				if intent.Restart {
					policy = "switchRestart"
				}
			} else if intent.Tool == "claude" {
				policy = "switchRestartUnavailable"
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
					if plan.Target == target {
						a.switchReasonView(c, plan.ErrorCode)
					}
				}
				ui.Button(c.Key("quick-switch-preview"), a.text("switchPreview")).Disabled(a.collectionBusy).OnClick(a.previewSwitch)
				return
			}
			ui.Text(c, a.text("quickSwitchAdvisory")).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
			a.switchResidentView(c, plan)
			disclosure := ui.ButtonBase(c.Key("quick-switch-details")).Label(a.text("quickSwitchDetails")).AccessSelected(a.quickSwitchDetails).Expanded(a.quickSwitchDetails).Justify(ui.Start).FillWidth().Padding(t.Space(1.5), t.Space(1)).Radius(t.Radius).TextColor(t.TextMuted).OnClick(func() { a.quickSwitchDetails = !a.quickSwitchDetails })
			if disclosure.Hovered() {
				disclosure.Background(t.SurfaceHover)
			}
			disclosure.Children(func() {
				ui.Row(c).Gap(t.Space(1.5)).Children(func() {
					angle := float32(180)
					if a.quickSwitchDetails {
						angle = -90
					}
					ui.Icon(c, actionIcons["back"]).Size(12, 12).Rotate(angle).AccessHidden(true)
					ui.Text(c, a.text("quickSwitchDetails")).FontSize(t.Rem(.85))
				})
			})
			if a.quickSwitchDetails {
				ui.Text(c, a.text("switchAdvisory")).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
				a.switchPlanActions(c, plan)
			}
		})
	})
	if a.quickSwitchTarget != nil && !a.switchApplying {
		target, ok := a.switchTarget()
		plan := a.switchPlan
		ready := ok && plan != nil && plan.Confirmed && plan.Target == target && !a.switchPreviewing && !a.collectionBusy
		label := intent.Tool + " / " + intent.Account
		policy := a.quickSwitchPolicy(intent)
		ui.Column(c).FillWidth().Padding(t.Space(2), t.Space(3)).Gap(t.Space(1)).Children(func() {
			ui.Row(c).FillWidth().Gap(t.Space(2)).Children(func() {
				ui.Text(c, label).Grow(1).MinWidth(0).SingleLine().Tooltip(label).Bold().FontSize(t.Rem(.8))
				ui.Text(c, policy).Shrink(0).FontSize(t.Rem(.72)).TextColor(t.TextMuted)
			})
			ui.PrimaryButton(c.Key("quick-switch-apply"), a.text("quickSwitchApply")).FillWidth().Disabled(!ready).Description(a.text("switchApply") + ": " + label + " / " + a.text("quickSwitchScope") + " / " + policy).OnClick(a.applySwitch)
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
	label := target.Tool + " / " + target.Account
	context := a.text("quickSwitchScope") + " · " + a.quickSwitchPolicy(target)
	outcome := a.text(status)
	color := t.TextMuted
	if status == "quickSwitchUnconfirmed" {
		color = t.Warning
		if c.Preferences().HighContrast {
			color = t.Text
		}
	}
	ui.Column(c).FillWidth().Padding(t.Space(1), t.Space(2)).Children(func() {
		ui.Column(c).FillWidth().Padding(t.Space(2)).Gap(t.Space(1)).Radius(t.Radius).Background(t.Surface).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
				ui.Text(c, label).Grow(1).MinWidth(0).SingleLine().Bold().Tooltip(label)
				ui.Button(c.Key("quick-switch-operation"), a.text(action)).FontSize(t.Rem(.8)).
					Description(label+" / "+context+" / "+outcome).
					FocusBind(&a.focusTarget, "quick-switch-operation").OnClick(a.showQuickSwitchOperation)
			})
			ui.Text(c, context).FillWidth().FontSize(t.Rem(.75)).TextColor(t.TextMuted)
			ui.Text(c.Key("quick-switch-status"), outcome).FillWidth().FontSize(t.Rem(.85)).TextColor(color).
				Role(ui.RoleStatus).Label(label + " / " + a.text("quickSwitchScope") + " / " + outcome)
			if !a.switchApplying && a.Manage != nil && a.Reader != nil && a.managementIsCLI() {
				destination := a.text("quickSwitchDirectoryList")
				if absolutePath(a.Project) {
					destination = a.text("quickSwitchProjectBinding")
				}
				actionButton(c.Key(switchBindingsKey), "folder", destination, true).
					FocusBind(&a.focusTarget, switchBindingsKey).OnClick(a.requestSwitchBindings)
			}
		})
	})
}

func (a *App) quickSwitchPolicy(target switchTarget) string {
	if target.Restart {
		return a.text("quickSwitchPolicyRestart")
	}
	if target.Tool == "claude" {
		return a.text("quickSwitchPolicyUnavailable")
	}
	return a.text("quickSwitchPolicyLeave")
}
