package overview

import (
	"fmt"
	"slices"

	"github.com/egoist/mygo/ui"
)

func (a *App) quickSwitchPreviewNotice(c *ui.Context) {
	// Keep the log across navigation so it can announce a preview that
	// completes before the very first review frame.
	ui.Column(c.Key("quick-switch-preview-notice")).Absolute().Size(0, 0).Role(ui.RoleLog).Children(func() {
		plan := a.switchPlan
		if !a.quickSwitchOpen || a.quickSwitchTarget == nil || plan == nil {
			return
		}
		target, ok := a.switchTarget()
		if !ok || plan.Target != target {
			return
		}
		notice := ui.Column(c.Key(plan)).Role(ui.RoleText)
		if c.WindowHidden() {
			return
		}
		key := "quickSwitchPreviewFailedNotice"
		if plan.Confirmed {
			key = "quickSwitchPreviewReadyNotice"
		}
		account := target.Tool + " / " + target.Account
		notice.Label(fmt.Sprintf(a.text(key), account, a.switchScope(target), a.quickSwitchPolicy(target)))
	})
}

func (a *App) quickSwitchView(c *ui.Context, background OverviewBackground) {
	t := c.Theme()
	fill, edge := overviewRaisedSurface(c, background)
	var intent switchTarget
	if a.quickSwitchTarget != nil {
		intent = *a.quickSwitchTarget
		intent.Restart = intent.Restart && intent.managedRestart()
	}
	target, ok := a.switchTarget()
	plan := a.switchPlan
	// reviewed is a confirmed plan for the target: the band, the resident table
	// and the details replace the explanations of the unreviewed form.
	reviewed := ok && plan != nil && plan.Confirmed && plan.Target == target && !a.switchApplying && !a.switchPreviewing
	restartFolded := false
	canRead := !a.switchApplying && (a.Reader != nil || a.LiveSource != nil) &&
		(a.quickSwitchTarget == nil && a.switchResult != nil || a.quickSwitchTarget != nil && (!ok || a.switchOlderList() != ""))
	ui.Row(c).FillWidth().AlignItems(ui.Center).Padding(t.Space(2)).Gap(t.Space(1.5)).Children(func() {
		back := managementIconAction(c.Key(quickSwitchBackKey), "back", a.text("quickSwitchBack")).
			Description(a.text("backToAccounts")).Tooltip(a.text("backToAccounts")).
			FocusBind(&a.focusTarget, quickSwitchBackKey).HandleInput(a.quickSwitchBackInput).OnClick(a.backFromQuickSwitch)
		if !back.Focused() || !c.KeyDown(ui.KeySpace) {
			a.quickSwitchBackSpaceDown = false
		}
		title := "quickSwitchTitle"
		if a.switchApplying {
			title = "quickSwitchRunning"
		} else if a.quickSwitchTarget == nil && a.switchResult != nil {
			title = "quickSwitchResultTitle"
		}
		ui.Text(c, a.text(title)).Grow(1).Bold().FontSize(t.Rem(1.05)).Role(ui.RoleHeading).Level(1)
		if a.accountInventory.watchConflict && a.quickSwitchTarget != nil {
			a.switchInventoryReadAction(c)
		} else if canRead {
			a.quickSwitchReadAction(c)
		}
	})
	ui.Scroll(c.Key("quick-switch-content")).TrackScroll(&a.quickSwitchScroll).Grow(1).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Padding(0, t.Space(3), t.Space(2)).Gap(t.Space(2)).Children(func() {
			if a.switchApplying || a.quickSwitchTarget == nil {
				a.switchOperation(c, a.Reader != nil || a.LiveSource != nil, nil)
				if canRead {
					a.quickSwitchReadFeedback(c)
				}
				return
			}
			ui.Column(c).FillWidth().Padding(t.Space(2)).Gap(t.Space(1.5)).Radius(t.Radius*2).Background(fill).Border(1, edge).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
					providerMark(c, intent.Tool, 24)
					ui.Column(c).Grow(1).MinWidth(0).Children(func() {
						ui.Text(c, intent.Tool+" / "+intent.Account).FillWidth().Bold()
						ui.Text(c, a.switchScope(intent)).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
					})
				})
				a.switchModeView(c.Key("quick-switch-mode"), intent, !ok || a.collectionBusy || a.mutationRunning()).FillEqually()
				a.switchImpactView(c, intent)
			})
			policy := a.switchPolicyControls(c, "quick-switch-restart", intent, !ok || a.collectionBusy || a.mutationRunning())
			// A reviewed plan states an allowed restart in the band and the table,
			// and leaves its long explanation to the plan details.
			if restartFolded = reviewed && policy == policyRestartClients; !restartFolded {
				a.switchPolicyNote(c, policy)
			}
			if !ok {
				if a.focusTarget == quickSwitchPreviewKey {
					a.focusTarget = quickSwitchBackKey
				}
				ui.Text(c, a.text("switchUnavailable")).FillWidth().TextColor(t.Warning).Role(ui.RoleStatus)
				if canRead {
					a.quickSwitchReadFeedback(c)
				}
				return
			}
			a.switchOlderListLine(c)
			// Keep the keyboard position when Preview becomes a status, then Plan details.
			if a.switchPreviewing {
				ui.Text(c.Key(quickSwitchPreviewKey), a.text("switchPreviewing")).FillWidth().Role(ui.RoleStatus).
					FocusBind(&a.focusTarget, quickSwitchPreviewKey)
				return
			}
			if plan == nil || !plan.Confirmed || plan.Target != target {
				if a.accountInventory.watchConflict {
					a.switchInventoryConfirmationStatus(c)
				} else if a.quickSwitchReviewStale {
					ui.Text(c, a.text("quickSwitchReviewStale")).FillWidth().FontSize(t.Rem(.8)).
						TextColor(t.TextMuted).Role(ui.RoleStatus)
				} else if plan != nil {
					ui.Text(c, a.text("switchPreviewFailed")).FillWidth().TextColor(t.Warning).Role(ui.RoleStatus)
					if plan.Target == target {
						a.switchReasonView(c, plan)
						a.switchNextStepView(c, switchReloginKey, plan, false)
					}
				}
				actionButton(c.Key(quickSwitchPreviewKey), "activity", a.text("switchPreview"), true).
					FocusBind(&a.focusTarget, quickSwitchPreviewKey).
					Disabled(a.collectionBusy || a.mutationRunning() || a.accountInventory.watchConflict).OnClick(a.previewSwitch)
				return
			}
			impacts := a.switchConversationNotices(plan)
			if target.Restart && !target.KeepDesktop {
				impacts = append(impacts, notice{text: a.text("quickSwitchDesktopWarning"), level: noticeWarning})
			}
			if target.Restart {
				impacts = append(impacts, notice{text: a.text("switchRestartTurns"), level: noticeWarning})
			}
			// The band is a status, so a screen reader announces the interruptions
			// when the plan arrives.
			ui.Column(c.Key("quick-switch-impacts")).FillWidth().Role(ui.RoleStatus).Children(func() { a.noticeBand(c, impacts) })
			a.switchConversationCommand(c, plan)
			a.switchResidentView(c, plan, true)
			disclosure := ui.ButtonBase(c.Key(quickSwitchPreviewKey)).Role(ui.RoleDisclosure).
				Label(a.text("quickSwitchDetails")).Expanded(a.quickSwitchDetails).
				FocusBind(&a.focusTarget, quickSwitchPreviewKey).
				Justify(ui.Start).FillWidth().Padding(t.Space(1.5), t.Space(1)).Radius(t.Radius).
				TextColor(t.TextMuted).OnClick(func() { a.quickSwitchDetails = !a.quickSwitchDetails })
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
				if restartFolded {
					a.switchPolicyNote(c, policyRestartClients)
				}
				ui.Text(c, a.text("switchAdvisory")).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
				if target.Mode == switchShared {
					ui.Text(c, a.text("switchResidents")).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
				}
				a.switchPlanActions(c, plan)
			}
		})
	})
	if a.quickSwitchTarget != nil && !a.switchApplying {
		plan := a.switchPlan
		ready := ok && plan != nil && plan.Confirmed && plan.Target == target && !a.switchPreviewing && !a.collectionBusy &&
			!a.mutationRunning() && !a.accountInventory.watchConflict
		label := intent.Tool + " / " + intent.Account
		policy := a.quickSwitchPolicy(intent)
		footer := policy
		apply := "switchApply"
		if intent.Mode == switchIsolated {
			apply = "switchIsolatedApply"
			footer = a.switchScope(intent)
		}
		ui.Column(c).FillWidth().Padding(t.Space(2), t.Space(3)).Gap(t.Space(1)).Children(func() {
			// The review's body already shows a selection being confirmed.
			if !a.accountInventory.watchConflict {
				a.switchStopLine(c)
			}
			ui.Row(c).FillWidth().Gap(t.Space(2)).Children(func() {
				ui.Text(c, label).Grow(1).MinWidth(0).SingleLine().Tooltip(label).Bold().FontSize(t.Rem(.8))
				ui.Text(c, footer).Shrink(0).FontSize(t.Rem(.72)).TextColor(t.TextMuted)
			})
			button := "quickSwitchApply"
			if ready && intent.Restart && !intent.KeepDesktop {
				button = "quickSwitchApplyDesktop"
			} else if ready && plan.stopsConversations() {
				button = "switchApplyAnyway"
			}
			ui.PrimaryButton(c.Key("quick-switch-apply"), a.text(button)).FillWidth().Disabled(!ready).Description(a.text(apply) + ": " + label + a.itemSlash() + a.switchScope(intent) + a.itemSlash() + policy).OnClick(a.applySwitch)
		})
	}
}

func (a *App) quickSwitchBackInput(event ui.InputEvent) bool {
	if event.Key != ui.KeySpace || event.Mods != 0 {
		return ignoreRepeatedActivation(event)
	}
	// Keep focus here until release so a held Space cannot type into the search field.
	switch event.Kind {
	case ui.InputKeyDown:
		if !event.Repeat {
			a.quickSwitchBackSpaceDown = true
		}
		return true
	case ui.InputKeyUp:
		if a.quickSwitchBackSpaceDown {
			a.backFromQuickSwitch()
			return true
		}
	}
	return false
}

func (a *App) quickSwitchReadAction(c *ui.Context) {
	label := "quickSwitchReadState"
	if result := a.switchResult; a.quickSwitchTarget == nil && result != nil && result.Confirmed && result.Applied && result.Target.Mode == switchShared {
		label = "quickSwitchCheckSelection"
		if a.Collector != nil && (a.collectionActive() || a.localQuotaOnly() && a.watchOwnsRefresh()) {
			label = "quickSwitchCheckLocalSelection"
		}
	}
	managementIconAction(c.Key("quick-switch-read"), "refresh", a.text(label)).
		Disabled(a.loading || a.quickSwitchReadCancel != nil || a.mutationRunning() || a.collectionBusy).OnClick(a.readQuickSwitchResult)
}

func (a *App) switchInventoryReadAction(c *ui.Context) {
	managementIconAction(c.Key("switch-inventory-read"), "refresh", a.text("quickSwitchReadState")).
		Disabled(a.loading || a.accountInventory.cancel != nil || a.mutationRunning() || a.collectionBusy).
		OnClick(func() { a.readAccountInventory(true) })
}

func (a *App) switchInventoryConfirmationStatus(c *ui.Context) {
	t := c.Theme()
	label, failed := a.switchConflictReason()
	color := t.TextMuted
	if failed {
		color = t.Warning
	}
	ui.Text(c, a.text(label)).FillWidth().TextColor(color).FontSize(t.Rem(.8)).Role(ui.RoleStatus)
}

// switchStopLine says in words why the switch actions beside it are disabled.
func (a *App) switchStopLine(c *ui.Context) {
	if text := a.switchStopText(); text != "" {
		ui.Text(c.Key("switch-stop-reason"), text).FillWidth().FontSize(c.Theme().Rem(.8)).
			TextColor(c.Theme().TextMuted).Role(ui.RoleStatus)
	}
}

// switchOlderListLine says in a review that its list may be older.
func (a *App) switchOlderListLine(c *ui.Context) {
	if key := a.switchOlderList(); key != "" {
		ui.Text(c, a.text(key)).FillWidth().FontSize(c.Theme().Rem(.8)).TextColor(c.Theme().TextMuted)
	}
}

// overviewSwitchStop is the stop line below the account list, where it leaves
// the rows in place. The open account card has its own.
func (a *App) overviewSwitchStop(c *ui.Context) {
	if a.detailOpen || a.switchStopText() == "" || !slices.ContainsFunc(a.visibleAccounts(), func(row Account) bool {
		_, offered := a.overviewSwitchOffer(row)
		return offered
	}) {
		return
	}
	t := c.Theme()
	ui.Row(c.Key("overview-switch-stop")).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(t.Space(1)).Padding(t.Space(1), t.Space(3)).Children(func() {
		ui.Box(c).Grow(1).MinWidth(0).Children(func() { a.switchStopLine(c) })
		if a.accountInventory.watchConflict {
			a.switchInventoryReadAction(c)
		}
	})
}

func (a *App) quickSwitchReadFeedback(c *ui.Context) {
	if a.quickSwitchReadStatus != "" {
		status := a.text(a.quickSwitchReadStatus)
		impact := ""
		if a.quickSwitchReadStatus == "quickSwitchSelectionMatches" || a.quickSwitchReadStatus == "quickSwitchSelectionDiffers" {
			observed := a.quickSwitchObservedSelection
			_, impact = a.switchImpactTexts(observed)
			status = fmt.Sprintf(status, observed.Tool+" / "+observed.Account, a.switchScope(observed))
		}
		ui.Text(c, status).FillWidth().Role(ui.RoleStatus)
		if impact != "" {
			ui.Text(c, impact).FillWidth().FontSize(c.Theme().Rem(.8)).TextColor(c.Theme().TextMuted)
		}
	}
}

func (a *App) quickSwitchStatus(c *ui.Context) {
	var target switchTarget
	status, action := "", "quickSwitchViewResult"
	reported := "" // the CLI's reason for an unconfirmed result
	var completed *switchOutcome
	if a.switchApplying {
		target, status, action = a.switchRunningTarget, a.switchStageLabel("quickSwitchRunning"), "quickSwitchViewProgress"
	} else if result := a.switchResult; result != nil {
		completed = result
		target, status = result.Target, "quickSwitchUnconfirmed"
		if reason := switchRefusalLabel(result.ErrorCode); reason != "" {
			status = reason
		} else if !result.Confirmed {
			reported = a.switchReasonText(result, false)
		}
		if result.Confirmed && result.Applied {
			status = "quickSwitchApplied"
			if target.Mode == switchIsolated {
				status = "switchIsolatedAppliedCompact"
			}
		}
	} else {
		return
	}
	t := c.Theme()
	label := target.Tool + " / " + target.Account
	if completed != nil {
		label = fmt.Sprintf(a.text("quickSwitchLast"), label)
	}
	outcome := a.switchStatusText(c, status, false)
	if reported != "" {
		outcome = a.joinParts(outcome, a.text("switchReasonReport")+reported)
	}
	visibleOutcome := outcome
	if status == "quickSwitchApplied" {
		visibleOutcome = a.text("quickSwitchAppliedShort")
	}
	warningColor := t.Warning
	if c.Preferences().HighContrast {
		warningColor = t.Text
	}
	color := t.TextMuted
	if completed != nil && !completed.Confirmed {
		color = warningColor
	}
	spans := []ui.Span{{Text: visibleOutcome, Color: color}}
	addNotice := func(key string, warning bool) {
		noticeColor := t.TextMuted
		if warning {
			noticeColor = warningColor
		}
		notice := a.separator() + a.text(key)
		spans = append(spans, ui.Span{Text: notice, Color: noticeColor})
		outcome += notice
	}
	if status == "quickSwitchApplied" && target.managedRestart() {
		sessionNotice := false
		for _, resident := range completed.Residents {
			if resident.Kind == "session" && resident.Outcome == "warned" {
				sessionNotice = true
			}
			key, warning := quickSwitchResidentNotice(resident)
			if key != "" {
				addNotice(key, warning)
			}
		}
		if len(spans) == 1 {
			addNotice("quickSwitchNoRestart", false)
		}
		if sessionNotice {
			addNotice("quickSwitchSessionNotice", false)
		}
	}
	summary := a.joinSlashed(label, outcome, a.switchScope(target))
	ui.Column(c).FillWidth().Padding(t.Space(1), t.Space(2)).Children(func() {
		ui.Column(c).FillWidth().Padding(t.Space(1), t.Space(1), t.Space(1.5)).Gap(t.Space(.5)).
			Radius(t.Radius).Background(t.Surface).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(1)).Children(func() {
				button := ui.ButtonBase(c.Key("quick-switch-operation")).Grow(1).MinWidth(0).MinHeight(36).
					Padding(t.Space(.5), t.Space(1)).Radius(t.Radius).Label(a.text(action)).
					Description(summary).Tooltip(a.text(action)+a.separator()+label).
					FocusBind(&a.focusTarget, "quick-switch-operation").HandleInput(ignoreRepeatedActivation).OnClick(a.showQuickSwitchOperation)
				if button.Hovered() {
					button.Background(t.SurfaceHover)
				}
				button.Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(1)).Children(func() {
						ui.Text(c, label).Grow(1).MinWidth(0).SingleLine().Bold().FontSize(t.Rem(.9))
						ui.Icon(c, actionIcons["back"]).Size(14, 14).Rotate(180).Shrink(0).AccessHidden(true)
					})
				})
				if !a.switchApplying && a.Manage != nil && a.Reader != nil && a.managementIsCLI() {
					destination := a.text("quickSwitchDirectoryList")
					if absolutePath(a.Project) {
						destination = a.text("quickSwitchProjectBinding")
					}
					actionButton(c.Key(switchBindingsKey), "folder", destination, false).
						Size(36, 36).Padding(0).Shrink(0).
						FocusBind(&a.focusTarget, switchBindingsKey).OnClick(a.requestSwitchBindings)
				}
			})
			ui.RichText(c.Key("quick-switch-status"), spans...).FillWidth().Padding(0, t.Space(1)).FontSize(t.Rem(.8)).Role(ui.RoleStatus).
				Label(summary)
		})
	})
}

func quickSwitchResidentNotice(resident switchResident) (key string, warning bool) {
	switch resident.Kind {
	case "daemon":
		switch resident.Outcome {
		case "restarted":
			return "quickSwitchDaemon:restarted", false
		case "restart_failed", "restart_pending", "restart_unverified":
			return "quickSwitchDaemon:" + resident.Outcome, true
		case "warned":
			if resident.Observed == "unknown" {
				return "quickSwitchDaemon:unknown", true
			}
		}
	case "desktop_app":
		switch resident.Outcome {
		case "relaunched", "declined":
			return "quickSwitchDesktop:" + resident.Outcome, false
		case "none":
			if resident.Observed == "running" {
				return "quickSwitchDesktop:closed", false
			}
		case "relaunch_failed", "quit_timeout", "quit_denied", "quit_failed":
			return "quickSwitchDesktop:" + resident.Outcome, true
		case "warned":
			if resident.Observed == "unknown" {
				return "quickSwitchDesktop:unknown", true
			}
			if resident.Observed == "running" {
				return "quickSwitchDesktop:skipped", false
			}
		}
	}
	return "", false
}

func (a *App) quickSwitchPolicy(target switchTarget) string {
	if target.Mode == switchIsolated {
		return a.text("switchIsolatedPolicy")
	}
	if target.KeepDesktop {
		return a.text("quickSwitchFollowTerminals")
	}
	if target.Restart {
		return a.text("quickSwitchPolicyRestart")
	}
	if target.Tool == "claude" {
		return a.text("quickSwitchPolicyUnavailable")
	}
	return a.text("quickSwitchPolicyLeave")
}
