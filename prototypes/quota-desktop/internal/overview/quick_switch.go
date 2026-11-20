package overview

import "github.com/egoist/mygo/ui"

func (a *App) quickSwitchLabel(target switchTarget) string {
	return a.text("quickSwitchLabel") + " " + target.Tool + " / " + target.Account + " (" + a.text("quickSwitchScope") + ")"
}

func (a *App) startQuickSwitch(key string) {
	target, ok := a.switchAccountTarget(key, false)
	if !ok || a.closed || a.collectionBusy || a.switchApplying || a.Publish == nil {
		return
	}
	a.invalidateSwitchPreview()
	a.cancelSavedAuthCheck()
	a.quickSwitchTarget = &target
	a.quickSwitchSource = key
	a.quickSwitchOpen = true
	a.quickSwitchDetails = false
	a.quickSwitchScroll = ui.ScrollState{}
	a.focusTarget = "quick-switch-back"
	a.previewSwitch()
}

func (a *App) backFromQuickSwitch() {
	a.quickSwitchReadStatus = ""
	if !a.switchApplying {
		a.invalidateSwitchPreview()
	}
	a.quickSwitchTarget = nil
	a.quickSwitchOpen = false
	a.focusTarget = "account:" + a.selected
	if a.switchApplying || a.quickSwitchSource == "" {
		a.focusTarget = "quick-switch-operation"
	} else if _, ok := a.switchAccountTarget(a.quickSwitchSource, false); ok {
		for _, row := range a.visibleAccounts() {
			if row.key() == a.quickSwitchSource {
				a.focusTarget = "quick-switch:" + a.quickSwitchSource
				break
			}
		}
	}
}

func (a *App) showQuickSwitchOperation() {
	if !a.switchApplying && a.switchResult == nil {
		return
	}
	a.invalidateSwitchPreview()
	a.quickSwitchTarget = nil
	a.cancelSavedAuthCheck()
	a.quickSwitchSource = ""
	a.quickSwitchOpen = true
	a.quickSwitchDetails = false
	a.quickSwitchScroll = ui.ScrollState{}
	a.focusTarget = "quick-switch-back"
}
