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
	if result == nil || !result.Confirmed || !result.Applied {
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
	var mode, account string
	for _, row := range rows {
		if row.Tool != tool {
			continue
		}
		if row.GlobalMode != "shared" && row.GlobalMode != "isolated" || mode != "" && mode != row.GlobalMode {
			return switchTarget{}, false
		}
		mode = row.GlobalMode
		if mode == "isolated" {
			if row.IsolatedAccount == "" || account != "" && account != row.IsolatedAccount {
				return switchTarget{}, false
			}
			account = row.IsolatedAccount
		} else if row.Active {
			if account != "" {
				return switchTarget{}, false
			}
			account = row.Name
		}
	}
	selection := switchTarget{Tool: tool, Account: account}
	if mode == "isolated" {
		selection.Mode = switchIsolated
		if !slices.ContainsFunc(rows, func(row Account) bool { return row.Tool == tool && row.Name == account }) {
			return switchTarget{}, false
		}
	}
	return selection, account != ""
}
