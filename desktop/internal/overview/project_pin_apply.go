package overview

import (
	"context"
	"maps"
	"slices"

	"github.com/egoist/mygo/ui"
)

type projectPinOperation struct {
	target  pinPreviewTarget
	running bool
	outcome pinApplyOutcome
}

func (a *App) mutationRunning() bool {
	return a.switchApplying || a.pinOperation != nil || a.automaticRenewal.writing() || a.claudeRenewal.writing() || a.chromeMappingSaving() || a.profileApplyRunning() ||
		(a.browserRelogin != nil && a.browserRelogin.cancel != nil)
}

func (a *App) currentProjectPinOperation() *projectPinOperation {
	if a.pinOperation != nil && a.pinOperation.target.directory == a.Project {
		return a.pinOperation
	}
	return a.pinResults[a.Project]
}

func (a *App) recordPinReadback(result *managementResult) {
	directory := result.Scope.Project
	operation := a.pinResults[directory]
	if operation == nil {
		return
	}
	current := result.exactBinding(directory)
	if result.PinsState != "available" && (result.PinsState != "partial" || current == nil) {
		return
	}
	if current == nil && slices.ContainsFunc(result.Pins, func(row binding) bool { return row.Directory == directory }) {
		return
	}
	if operation.outcome.State == pinApplied || operation.outcome.State == pinIndeterminate {
		target := operation.target
		matches := current != nil && current.Mode == target.mode && current.Accounts[target.tool] == target.account
		switch {
		case operation.outcome.State == pinIndeterminate && matches:
			result.pinReadback = "pinRereadRequestedMatches"
		case operation.outcome.State == pinIndeterminate:
			result.pinReadback = "pinRereadRequestedDiffers"
		case matches:
			result.pinReadback = "pinRereadMatches"
		default:
			result.pinReadback = "pinRereadDiffers"
		}
	}
	delete(a.pinResults, directory)
}

func (a *App) canApplyProjectPin() bool {
	preview := a.pinPreview
	if preview == nil || preview.cancel != nil || preview.failed || preview.result.ReviewDigest == "" ||
		a.closed || a.mutationRunning() || a.loading || a.failed || a.collectionBusy || a.managementLoading ||
		a.managementSection != managementProject || !a.managementIsCLI() || a.Switcher == nil || a.Publish == nil {
		return false
	}
	target, binding := a.selectedPinTarget()
	return binding != nil && target == preview.target && maps.Equal(binding.Accounts, preview.accounts)
}

func (a *App) applyProjectPin() bool {
	if !a.canApplyProjectPin() {
		return false
	}
	preview := a.pinPreview
	operation := &projectPinOperation{target: preview.target, running: true}
	a.pinOperation = operation
	a.invalidateSwitchPreview()
	if a.CloseActivity != nil {
		a.CloseActivity()
	}
	a.CloseOverview()
	a.CloseManagement()
	a.discardManagementReadings()
	a.pinAccount = ""
	previousCollectionState := a.collectionState
	a.suspendCollection("switchPaused")
	switcher, collector, sessionDone, publish := a.Switcher, a.Collector, a.sessionDone, a.Publish
	go func() {
		if sessionDone != nil {
			<-sessionDone
		}
		if collector != nil {
			collector.WaitStopped()
		}
		outcome := switcher.applyPin(context.Background(), operation.target, preview.result)
		publish(func() {
			if a.closed {
				return
			}
			operation.running = false
			operation.outcome = outcome
			a.pinOperation = nil
			if a.pinResults == nil {
				a.pinResults = make(map[string]*projectPinOperation)
			}
			a.pinResults[operation.target.directory] = operation
			if a.collectionEnabled && a.collectionState != "demo" {
				a.StartCollection()
			} else if a.collectionState == "switchPaused" {
				a.collectionState = previousCollectionState
			}
		})
	}()
	return true
}

func projectPinActivationKey(event ui.InputEvent) bool {
	return event.Kind == ui.InputKeyDown && event.Mods == 0 && (event.Key == ui.KeyEnter || event.Key == ui.KeySpace)
}

func (a *App) projectPinOutcomeView(c *ui.Context, read ui.Element) {
	if !absolutePath(a.Project) {
		return
	}
	status := ui.Column(c.Key("pin-outcome:" + a.Project)).Role(ui.RoleStatus)
	operation := a.currentProjectPinOperation()
	if operation == nil {
		if result := a.management; result != nil && result.Scope == a.managementScope() && result.pinReadback != "" {
			status.FillWidth().Children(func() {
				text := ui.Text(c, a.text(result.pinReadback)).FillWidth()
				if result.pinReadback == "pinRereadDiffers" || result.pinReadback == "pinRereadRequestedDiffers" {
					text.TextColor(c.Theme().Warning)
				}
				read.DescribedBy(text)
			})
			return
		}
		// Keep the live region mounted if Apply finishes between frames.
		status.Absolute().Width(0).Height(0)
		return
	}
	t := c.Theme()
	var label string
	color := t.Text
	switch {
	case operation.running:
		label = "pinApplying"
	case operation.outcome.State == pinApplied:
		label = "pinApplied"
	case operation.outcome.State == pinRefused:
		label = "pinRefused"
		color = t.Warning
	default:
		label = "pinIndeterminate"
		color = t.Warning
	}
	status.FillWidth().Gap(t.Space(1)).Padding(t.Space(2)).Radius(t.Radius).Background(t.Surface).Children(func() {
		notice := ui.Text(c, a.text(label)).FillWidth().Bold().TextColor(color)
		if label == "pinRefused" || label == "pinIndeterminate" {
			read.DescribedBy(notice)
		}
		target := operation.target
		ui.Row(c).Gap(t.Space(1.5)).AlignItems(ui.Center).Children(func() {
			providerMark(c, target.tool, 14)
			ui.Text(c, target.tool+" / "+target.account+a.separator()+a.text("bindingMode:"+target.mode))
		})
		if operation.outcome.Warning {
			ui.Text(c, a.text("pinPreviewWarning")).TextColor(t.Warning)
		}
	})
}
