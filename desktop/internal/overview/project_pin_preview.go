package overview

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
)

const (
	pinApplyFocus   = "pin-apply"
	pinPreviewFocus = "pin-preview"
	pinCloseFocus   = "pin-preview-close"
)

type projectPinPreview struct {
	target   pinPreviewTarget
	accounts map[string]string
	cancel   context.CancelFunc
	result   pinPreview
	failed   bool
}

func (a *App) projectPinPlanActionFocused() bool {
	return a.pinPreview != nil && a.managementSection == managementProject &&
		(a.managementFocusTarget == pinApplyFocus || a.managementFocusTarget == pinCloseFocus)
}

func (a *App) focusProjectRead() {
	a.managementFocusTarget = projectReadFocus
	if a.managementLoading || a.mutationRunning() || a.collectionBusy {
		a.managementFocusTarget = "project"
	}
}

func (a *App) DismissProjectPinPreview() bool {
	// The same events make a first binding's plan stale.
	a.invalidatePinCreatePlan()
	hadReadFocusRing := a.pinReadFocusRing
	a.pinReadFocusRing = false
	if a.pinPreview == nil {
		return hadReadFocusRing
	}
	if a.pinPreview.cancel != nil {
		a.pinPreview.cancel()
	}
	if a.managementFocusTarget == pinApplyFocus || a.managementFocusTarget == pinCloseFocus {
		a.managementFocusTarget = ""
	}
	a.pinPreview = nil
	return true
}

func (a *App) closeProjectPinPreview() {
	if a.pinPreview != nil {
		a.DismissProjectPinPreview()
		a.managementFocusTarget = pinPreviewFocus
	}
}

func (a *App) selectPinAccount(account string) {
	if a.pinAccount != account {
		a.DismissProjectPinPreview()
		a.pinAccount = account
	}
}

func (result *managementResult) exactBinding(directory string) *binding {
	var current *binding
	for i := range result.Pins {
		pin := &result.Pins[i]
		if pin.Directory == directory {
			if current != nil {
				return nil
			}
			current = pin
		}
	}
	return current
}

func (a *App) pinTargets() ([]pinPreviewTarget, *binding) {
	if !a.live || a.management == nil || !absolutePath(a.Project) || a.currentProjectPinOperation() != nil ||
		(a.management.PinsState != "available" && a.management.PinsState != "partial") {
		return nil, nil
	}
	current := a.management.exactBinding(a.Project)
	if current == nil {
		return nil, nil
	}
	var targets []pinPreviewTarget
	for _, row := range a.Accounts {
		target := pinPreviewTarget{
			directory: a.Project, tool: row.Tool, account: row.Name, beforeAccount: current.Accounts[row.Tool],
			mode: current.Mode, beforeProfile: current.Profile,
		}
		if target.account != target.beforeAccount && target.eligible() {
			targets = append(targets, target)
		}
	}
	return targets, current
}

func pinTargetKey(target pinPreviewTarget) string { return target.tool + " / " + target.account }

func (a *App) selectedPinTarget() (pinPreviewTarget, *binding) {
	targets, current := a.pinTargets()
	for _, target := range targets {
		if pinTargetKey(target) == a.pinAccount {
			return target, current
		}
	}
	return pinPreviewTarget{}, nil
}

func (a *App) readPinPreview() {
	target, binding := a.selectedPinTarget()
	if binding == nil || a.closed || a.managementSection != managementProject || a.Reader == nil || a.Publish == nil ||
		a.managementLoading || a.mutationRunning() || a.collectionBusy || a.pinPreview != nil && a.pinPreview.cancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	request := &projectPinPreview{target: target, accounts: maps.Clone(binding.Accounts), cancel: cancel}
	a.pinPreview = request
	reader, publish, inventory := a.Reader, a.Publish, a.management
	go func() {
		result, err := reader.previewPin(ctx, target, request.accounts)
		publish(func() {
			defer cancel()
			if a.pinPreview != request {
				return
			}
			current, binding := a.selectedPinTarget()
			if binding == nil || current != target || !maps.Equal(binding.Accounts, request.accounts) ||
				a.management != inventory || a.Reader != reader {
				a.DismissProjectPinPreview()
				return
			}
			request.cancel = nil
			request.result = result
			request.failed = err != nil
		})
	}()
}

// The CLI overlays the directory bindings on its global active accounts
// when selecting the resulting profile and companion variables.
func pinActiveUnboundAccounts(rows []Account, bound map[string]string) []string {
	var keys []string
	for _, row := range rows {
		if row.Active && bound[row.Tool] == "" {
			keys = append(keys, row.key())
		}
	}
	slices.Sort(keys)
	return keys
}

func (a *App) projectPinPreviewView(c *ui.Context) {
	targets, _ := a.pinTargets()
	if len(targets) == 0 {
		return
	}
	t := c.Theme()
	options := make([]string, 0, len(targets))
	for _, target := range targets {
		options = append(options, pinTargetKey(target))
	}
	slices.Sort(options)
	selected := a.pinAccount
	if !slices.Contains(options, selected) {
		selected = a.text("pinPreviewTarget")
	}
	ui.Select(c.Key("pin-account"), &selected, options).AlignSelf(ui.Start).MaxWidthPercent(100).Label(a.text("pinPreviewTarget")).OnChange(func() {
		a.selectPinAccount(selected)
	})
	preview := a.pinPreview
	ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(1)).Children(func() {
		if preview != nil && preview.cancel != nil {
			// Preserve the keyboard position while the Preview action is unavailable.
			ui.Text(c.Key(pinPreviewFocus), a.text("switchPreviewing")).Padding(t.Space(1.5)).
				FontSize(t.Rem(.8)).Role(ui.RoleStatus).Focusable().FocusBind(&a.managementFocusTarget, pinPreviewFocus)
		} else {
			action := actionButton(c.Key(pinPreviewFocus), "refresh", a.text("pinPreviewAction"), true).
				FocusBind(&a.managementFocusTarget, pinPreviewFocus).
				Disabled(!slices.Contains(options, a.pinAccount) || a.Publish == nil || a.managementLoading || a.mutationRunning() || a.collectionBusy).
				HandleInput(ignoreRepeatedActivation).
				OnClick(a.readPinPreview)
			if preview != nil {
				action.OnShortcut(0, ui.KeyEscape, a.closeProjectPinPreview)
			}
		}
		if preview != nil {
			label := a.text("pinPreviewClose")
			help := fmt.Sprintf(a.text("pinPreviewCloseHelp"), a.text("pinPreviewAction"))
			actionButton(c.Key(pinCloseFocus), "close", label, false).Description(help).Tooltip(label).
				FocusBind(&a.managementFocusTarget, pinCloseFocus).
				OnShortcut(0, ui.KeyEscape, a.closeProjectPinPreview).
				HandleInput(ignoreRepeatedActivation).OnClick(a.closeProjectPinPreview)
		}
	})
	a.pinPreviewResultView(c, preview)
}

func (a *App) pinPreviewResultView(c *ui.Context, preview *projectPinPreview) {
	t := c.Theme()
	complete := preview != nil && preview.cancel == nil
	panel := ui.Column(c.Key([3]string{"pin-preview-result", a.Project, a.pinAccount})).FillWidth()
	if !complete {
		// Retain the live log before a result, even when no pending frame is drawn.
		panel.Absolute().Width(0).Height(0)
	} else if !preview.failed {
		panel.Gap(t.Space(1)).Padding(t.Space(2)).Radius(t.Radius).Background(t.Surface)
	}
	panel.Children(func() {
		// Key the notice by request so a completed retry with identical text is news.
		notice := ui.Column(c.Key("pin-preview-notice")).Role(ui.RoleLog)
		if !complete {
			return
		}
		if preview.failed {
			notice.Children(func() { ui.Text(c.Key(preview), a.text("pinPreviewFailed")).TextColor(t.Warning) })
			return
		}
		target, plan := preview.target, preview.result
		label := fmt.Sprintf(a.text("pinPreviewAccountChange"), target.tool, target.beforeAccount, target.account)
		notice.Children(func() {
			ui.Text(c.Key(preview), a.text("pinPreviewReady")).FontSize(t.Rem(.8)).TextColor(t.TextMuted).
				Label(fmt.Sprintf(a.text("pinPreviewAnnounce"), label))
		})
		profile := func(name string) string {
			if name == "" {
				return a.text("pinPreviewAdHoc")
			}
			return name
		}
		ui.Text(c, target.directory).Selectable()
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(1.5)).Children(func() {
			providerMark(c, target.tool, 20)
			ui.Row(c).Grow(1).MinWidth(0).Wrap().AlignItems(ui.Center).Gap(t.Space(1)).Children(func() {
				change := fmt.Sprintf(a.text("pinPreviewChange"), target.tool, target.beforeAccount, target.account)
				ui.Text(c, change).MinWidth(0).MaxWidthPercent(100).Bold().Label(label)
				ui.Text(c, a.text("bindingMode:"+target.mode)).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
			})
		})
		ui.Text(c, fmt.Sprintf(a.text("pinPreviewProfiles"), profile(plan.BeforeProfile), profile(plan.AfterProfile))).FontSize(t.Rem(.85))
		accounts := make([]string, 0, len(plan.AfterAccounts))
		for _, tool := range slices.Sorted(maps.Keys(plan.AfterAccounts)) {
			accounts = append(accounts, tool+" / "+plan.AfterAccounts[tool])
		}
		ui.Text(c, fmt.Sprintf(a.text("pinPreviewAccounts"), strings.Join(accounts, a.listComma()))).FontSize(t.Rem(.85))
		if len(plan.CompanionEnv) > 0 {
			ui.Text(c, fmt.Sprintf(a.text("pinPreviewCompanions"), strings.Join(plan.CompanionEnv, a.listComma()))).FontSize(t.Rem(.85))
		} else {
			ui.Text(c, a.text("pinPreviewNoCompanions")).FontSize(t.Rem(.85))
		}
		if plan.Warning {
			ui.Text(c, a.text("pinPreviewWarning")).TextColor(t.Warning)
		}
		if plan.ReviewDigest != "" && a.Switcher != nil {
			description := a.joinParts(target.directory, label+" "+a.text("bindingMode:"+target.mode))
			actionButtonBase(c.Key(pinApplyFocus), "check", a.text("pinApplyAction"), true).AlignSelf(ui.Start).
				Description(description).Tooltip(description).
				Background(t.Accent.Alpha(.14)).TextColor(t.Accent).
				Bind(&a.pinApplyControl).
				FocusBind(&a.managementFocusTarget, pinApplyFocus).
				OnShortcut(0, ui.KeyEscape, a.closeProjectPinPreview).
				Disabled(!a.canApplyProjectPin()).
				OnClick(func() { a.applyProjectPin() }).
				HandleInput(func(event ui.InputEvent) bool {
					if !projectPinActivationKey(event) {
						return false
					}
					if !event.Repeat {
						focused := a.pinApplyControl.Focused(c)
						if a.applyProjectPin() && focused {
							a.managementFocusTarget = projectReadFocus
							a.pinReadFocusRing = true
						}
					}
					return true
				})
		}
	})
}
