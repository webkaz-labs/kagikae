package overview

import (
	"slices"

	"github.com/egoist/mygo/ui"
)

const (
	quickSwitchBackKey    = "quick-switch-back"
	quickSwitchPreviewKey = "quick-switch-preview"
)

func (a *App) quickSwitchLabel(target switchTarget) string {
	return a.text("quickSwitchLabel") + " " + target.Tool + " / " + target.Account + " (" + a.switchScope(target) + ")"
}

func (a *App) startQuickSwitch(key string) {
	target, ok := a.switchAccountTarget(key, false)
	if !ok || a.closed || a.collectionBusy || a.mutationRunning() || a.Publish == nil {
		return
	}
	a.invalidateSwitchPreview()
	a.cancelAccountDetailChecks()
	a.quickSwitchTarget = &target
	a.quickSwitchSource = key
	a.quickSwitchOpen = true
	a.quickSwitchScroll = ui.ScrollState{}
	a.focusTarget = quickSwitchBackKey
	a.previewSwitch()
}

func (a *App) backFromQuickSwitch() {
	a.quickSwitchReadStatus = ""
	if !a.switchApplying {
		a.invalidateSwitchPreview()
	}
	a.quickSwitchTarget = nil
	a.quickSwitchOpen = false
	if a.switchApplying || a.quickSwitchSource == "" {
		a.focusTarget = "quick-switch-operation"
		return
	}
	for _, row := range a.visibleAccounts() {
		if row.key() == a.quickSwitchSource {
			a.focusTarget = "account:" + a.quickSwitchSource
			if _, ok := a.switchTargetForAccount(row, false); ok && !a.collectionBusy && !a.mutationRunning() {
				a.focusTarget = "quick-switch:" + a.quickSwitchSource
			}
			return
		}
	}
	a.focusTarget = "account-search"
	if a.accountSearchOpen {
		a.focusTarget = "account-query"
	}
}

func (a *App) showQuickSwitchOperation() {
	if !a.switchApplying && a.switchResult == nil {
		return
	}
	a.invalidateSwitchPreview()
	a.quickSwitchTarget = nil
	a.cancelAccountDetailChecks()
	a.quickSwitchSource = ""
	a.quickSwitchOpen = true
	a.quickSwitchScroll = ui.ScrollState{}
	a.focusTarget = quickSwitchBackKey
}

func (a *App) completeQuickSwitchRead(rows []Account, partial bool, err error) {
	if a.quickSwitchReadStatus != "quickSwitchReading" {
		return
	}
	a.quickSwitchReadStatus = ""
	a.quickSwitchObservedSelection = switchTarget{}
	if err != nil {
		a.quickSwitchReadStatus = "quickSwitchReadFailure"
		return
	}
	result := a.switchResult
	if result == nil {
		return
	}
	selection, ok := recordedSwitchSelection(rows, result.Target.Tool)
	if partial || !ok {
		a.quickSwitchReadStatus = "quickSwitchSelectionUnknown"
		return
	}
	a.quickSwitchObservedSelection = selection
	a.quickSwitchReadStatus = "quickSwitchSelectionMatches"
	if selection.Account != result.Target.Account || selection.Mode != result.Target.Mode {
		a.quickSwitchReadStatus = "quickSwitchSelectionDiffers"
	}
}

func recordedSwitchSelection(rows []Account, tool string) (switchTarget, bool) {
	mode, shared, isolated := recordedGlobalSelection(rows, tool)
	switch mode {
	case "shared":
		return switchTarget{Tool: tool, Account: shared}, shared != ""
	case "isolated":
		return switchTarget{Tool: tool, Account: isolated, Mode: switchIsolated}, isolated != "" &&
			slices.ContainsFunc(rows, func(row Account) bool { return row.Tool == tool && row.Name == isolated })
	default:
		return switchTarget{}, false
	}
}
