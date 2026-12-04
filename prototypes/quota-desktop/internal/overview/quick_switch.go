package overview

import (
	"context"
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

func (a *App) startQuickSwitch(key string) bool {
	target, ok := a.switchAccountTarget(key, false)
	if !ok || a.closed || a.collectionBusy || a.mutationRunning() || a.Publish == nil {
		return false
	}
	a.invalidateSwitchPreview()
	a.cancelAccountDetailChecks()
	a.quickSwitchTarget = &target
	a.quickSwitchSource = key
	a.quickSwitchReturnFocus = ""
	a.quickSwitchOpen = true
	a.quickSwitchScroll = ui.ScrollState{}
	a.focusTarget = quickSwitchBackKey
	a.previewSwitch()
	return true
}

// BlurOverview cancels a pending keyboard activation before the next frame.
func (a *App) BlurOverview() {
	a.quickSwitchBackSpaceDown = false
}

func (a *App) backFromQuickSwitch() {
	a.quickSwitchBackSpaceDown = false
	returnFocus := a.quickSwitchReturnFocus
	a.quickSwitchReturnFocus = ""
	a.cancelQuickSwitchRead()
	if !a.switchApplying {
		a.invalidateSwitchPreview()
	}
	a.quickSwitchTarget = nil
	a.quickSwitchOpen = false
	if a.switchApplying || a.quickSwitchSource == "" {
		a.focusTarget = "quick-switch-operation"
		return
	}
	if returnFocus != "" {
		a.focusTarget = returnFocus
		return
	}
	for _, row := range a.visibleAccounts() {
		if row.key() == a.quickSwitchSource {
			a.focusTarget = "account:" + a.quickSwitchSource
			if _, ok := a.switchTargetForAccount(row, false); ok && a.quickSwitchDisabledReason() == "" {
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

func (a *App) quickSwitchDisabledReason() string {
	switch {
	case a.mutationRunning():
		return a.text("quickSwitchBlockedOperation")
	case a.collectionBusy:
		return a.text("quickSwitchBlockedCollection")
	case a.loading:
		return a.text("quickSwitchBlockedRefresh")
	case a.failed:
		return a.text("quickSwitchBlockedRefreshFailed")
	default:
		return ""
	}
}

func (a *App) cancelQuickSwitchRead() {
	if a.quickSwitchReadCancel != nil {
		a.quickSwitchReadCancel()
		a.quickSwitchReadCancel = nil
	}
	a.quickSwitchReadStatus = ""
	a.quickSwitchObservedSelection = switchTarget{}
}

func (a *App) readQuickSwitchResult() {
	if a.closed || a.loading || a.quickSwitchReadCancel != nil || a.collectionBusy || a.mutationRunning() {
		return
	}
	if a.quickSwitchTarget != nil || a.switchResult == nil {
		a.refreshOverview(true, true)
		return
	}
	if a.Reader == nil || !a.collectionActive() || a.Collector == nil {
		a.refreshOverview(true, true)
		if a.loading {
			a.quickSwitchReadStatus = "quickSwitchReading"
		} else if a.failed {
			a.quickSwitchReadStatus = "quickSwitchReadFailure"
		}
		return
	}
	if a.Publish == nil {
		return
	}
	// Watch snapshots cannot be matched to a specific refresh request. Read the
	// result separately so scheduled quota updates keep their own lifecycle.
	ctx, cancel := context.WithCancel(context.Background())
	a.quickSwitchReadCancel = cancel
	a.quickSwitchReadStatus = "quickSwitchReading"
	reader, publish := a.Reader, a.Publish
	go func() {
		result, err := reader.cachedAccounts(ctx)
		publish(func() {
			if ctx.Err() != nil {
				return
			}
			cancel()
			a.quickSwitchReadCancel = nil
			a.completeQuickSwitchRead(result.accounts, result.partial, err)
		})
	}()
}

func (a *App) showQuickSwitchOperation() {
	if !a.switchApplying && a.switchResult == nil {
		return
	}
	a.invalidateSwitchPreview()
	a.quickSwitchTarget = nil
	a.cancelAccountDetailChecks()
	a.quickSwitchSource = ""
	a.quickSwitchReturnFocus = ""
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
