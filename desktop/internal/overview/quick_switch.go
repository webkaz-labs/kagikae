package overview

import (
	"context"
	"fmt"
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

// quickSwitchActionLabel names what a row's switch action does: the direct
// switch when the tool's current selection is known, otherwise its review.
func (a *App) quickSwitchActionLabel(target switchTarget) string {
	if _, known := recordedSwitchSelection(a.Accounts, target.Tool); known {
		return a.joinParts(a.text("quickSwitchDirect"), target.Tool+" / "+target.Account)
	}
	return a.quickSwitchLabel(target)
}

// quickSwitchActionButton makes button a row's switch action: label names
// the switch, reason (when set) blocks it and is its help, note (when set)
// adds the conversations the switch may stop, and activation runs start. The
// Overview row and the account table share it.
func (a *App) quickSwitchActionButton(button ui.Element, label, reason, note string, focus *string, key string, start func()) ui.Element {
	button.Disabled(reason != "").FocusBind(focus, key).HandleInput(ignoreRepeatedActivation).OnClick(start)
	help := []string{reason, note}
	help = slices.DeleteFunc(help, func(part string) bool { return part == "" })
	if len(help) > 0 {
		return button.Description(a.joinParts(help...)).Tooltip(a.joinParts(append([]string{label}, help...)...))
	}
	return button.Tooltip(label)
}

// quickSwitchPendingStatus stands in a row's switch slot while its switch
// runs, holding the slot's key and focus.
func (a *App) quickSwitchPendingStatus(c *ui.Context, key string, focus *string) {
	ui.Box(c.Key(key)).Size(overviewSwitchBadgeSize, overviewSwitchBadgeSize).Center().Role(ui.RoleStatus).
		Label(a.text("quickSwitchRunning")).FocusBind(focus, key).
		Children(func() { ui.Spinner(c).Size(14, 14).AccessHidden(true) })
}

// showQuickSwitchReviewInOverview brings Overview forward on its open switch
// review.
func (a *App) showQuickSwitchReviewInOverview() {
	a.quickSwitchFromManagement = false
	if a.ReturnOverview == nil || a.quickSwitchTarget == nil || !a.quickSwitchOpen {
		return
	}
	a.ReturnOverview()
	a.focusTarget = quickSwitchBackKey
}

// switchPreviousRow reports the account a running switch leaves, which keeps
// its mark until the switch ends.
func (a *App) switchPreviousRow(row Account) bool {
	return a.switchApplying && a.quickSwitchPrevious.Tool == row.Tool && a.quickSwitchPrevious.Account == row.Name
}

// rowSelectionLabel is the label of a row's recorded global selection and
// whether the row shows one; during a switch the previous account keeps it.
func (a *App) rowSelectionLabel(row Account) (string, bool) {
	marked, _, _ := a.rowGlobalMark(row)
	if a.switchPreviousRow(row) {
		return a.text("quickSwitchPrevious"), marked
	}
	return a.activeLabel(row), marked
}

// rowGlobalMark is how a row shows the recorded global selection: whether it
// is marked, whether that selection is in effect, and its mode. During a
// switch the previous account keeps its mark.
func (a *App) rowGlobalMark(row Account) (marked, effective bool, mode string) {
	mode = row.GlobalMode
	marked = globalMarked(row)
	effective = marked && mode != "unknown" && (mode != "isolated" || row.IsolatedAccount == row.Name)
	if a.switchPreviousRow(row) {
		marked, effective = true, true
		mode = "shared"
		if a.quickSwitchPrevious.Mode == switchIsolated {
			mode = "isolated"
		}
	}
	return marked, effective, mode
}

// overviewSwitchOffer is the target of a row's switch action and whether the
// row offers it: an eligible target that is not the selection in effect. The
// Overview row and the Management account table share it.
func (a *App) overviewSwitchOffer(row Account) (switchTarget, bool) {
	target, eligible := a.switchTargetForAccount(row, false)
	marked, effective, mode := a.rowGlobalMark(row)
	return target, eligible && !(marked && effective && (mode == "shared" || mode == "isolated"))
}

func (a *App) startQuickSwitch(key string) bool {
	target, ok := a.switchAccountTarget(key, false)
	return ok && a.startSwitchReview(target)
}

// startSwitchReview opens target's review and reads its preview.
func (a *App) startSwitchReview(target switchTarget) bool {
	if a.closed || a.collectionBusy || a.mutationRunning() || a.Publish == nil {
		return false
	}
	a.invalidateSwitchPreview()
	a.cancelAccountDetailChecks()
	a.quickSwitchTarget = &target
	a.quickSwitchSource = target.Tool + "/" + target.Account
	a.quickSwitchReturnFocus = ""
	a.openQuickSwitchReview()
	a.previewSwitch()
	return true
}

func (a *App) startOverviewSwitch(key string) {
	target, ok := a.switchAccountTarget(key, false)
	if !ok || a.closed || a.switchPreviewing || a.quickSwitchDisabledReason() != "" || a.Publish == nil {
		return
	}
	selected, known := recordedSwitchSelection(a.Accounts, target.Tool)
	if !known {
		a.startQuickSwitch(key)
		return
	}
	if selected.Account == target.Account {
		return
	}
	target.Mode = selected.Mode
	if !target.eligible() {
		a.startQuickSwitch(key)
		return
	}
	if target.managedRestart() {
		target.Restart, target.KeepDesktop = true, true
	}
	a.invalidateSwitchPreview()
	a.cancelAccountDetailChecks()
	a.quickSwitchTarget = &target
	a.quickSwitchSource = key
	a.quickSwitchReturnFocus = ""
	a.quickSwitchOpen = false
	a.startSwitchPreview(true)
}

func (a *App) finishQuickSwitchPreview(target switchTarget, result switchOutcome) {
	a.quickSwitchAuto = false
	selection, known := recordedSwitchSelection(a.Accounts, target.Tool)
	desktopRunning := chatGPTQuitUnreviewed(target, result)
	// The CLI's plan does not report whether the current selection is shared or
	// isolated, so only a list known to be current confirms the mode.
	if result.Confirmed && known && selection.Mode == target.Mode && selection.Account != target.Account &&
		a.switchOlderList() == "" && !desktopRunning && !result.stopsConversations() && a.quickSwitchDisabledReason() == "" {
		a.quickSwitchFromManagement = false
		a.applySwitchPlan(true)
		return
	}
	a.openQuickSwitchReview()
	// Bringing Overview forward hides Management, which closes the work of a
	// page in progress; only the account page, where the switch started and
	// nothing else is open, gives way. Elsewhere the page shows the notice.
	if a.quickSwitchFromManagement && a.managementSection == managementAccount && !a.managementReloginGuide {
		a.showQuickSwitchReviewInOverview()
	}
	a.quickSwitchFromManagement = false
	a.reviewChatGPTQuit(target, result)
}

// chatGPTQuitUnreviewed reports a preview that found ChatGPT running although its
// target leaves the app alone. The plan names a restart that such a switch skips.
func chatGPTQuitUnreviewed(target switchTarget, result switchOutcome) bool {
	return target.KeepDesktop && switchPreviewHasChatGPT(result)
}

// reviewChatGPTQuit previews an open review again with the quit of a running
// ChatGPT, which the review then states before Apply.
func (a *App) reviewChatGPTQuit(target switchTarget, result switchOutcome) {
	if a.quickSwitchTarget != nil && chatGPTQuitUnreviewed(target, result) {
		a.quickSwitchTarget.KeepDesktop = false
		a.previewSwitch()
	}
}

func (a *App) openQuickSwitchReview() {
	a.quickSwitchOpen = true
	a.quickSwitchScroll = ui.ScrollState{}
	a.focusTarget = quickSwitchBackKey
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
		if returnFocus == "detail-switch-options" && !a.detailOpen {
			returnFocus = "account:" + a.quickSwitchSource
		}
		a.focusTarget = returnFocus
		return
	}
	for _, row := range a.visibleAccounts() {
		if row.key() == a.quickSwitchSource {
			a.focusTarget = "account:" + a.quickSwitchSource
			if _, ok := a.switchTargetForAccount(row, false); ok && !a.globalSwitchSelected(row) && a.quickSwitchDisabledReason() == "" {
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
	case a.accountInventory.watchConflict:
		reason, _ := a.switchConflictReason()
		return a.text(reason)
	case a.live && !a.switchListUsable():
		return a.text("quickSwitchBlockedDemo")
	default:
		return ""
	}
}

// switchOlderList says why the shown list may be older than the CLI's state: a
// read of it is in flight, the last one failed, or an account-only read ended with
// CLI warnings and left the previous rows in place. It is "" for a current list.
func (a *App) switchOlderList() string {
	read := &a.accountInventory
	switch {
	case a.loading || read.cancel != nil:
		return "quickSwitchRefreshingList"
	case a.failed || a.trayReadFailed:
		return "quickSwitchPreviousList"
	case read.status == "" || read.attemptedAt.Before(a.accountObservedAt):
		return ""
	case read.status == "partial":
		return "quickSwitchWarnedList"
	}
	return "quickSwitchPreviousList"
}

// switchConflictReason names the state of the read that settles a disagreement
// about the current selection, and whether that read ended without settling it.
func (a *App) switchConflictReason() (key string, failed bool) {
	if a.accountInventory.cancel == nil {
		switch a.accountInventory.status {
		case "unavailable":
			return "quickSwitchReadFailure", true
		case "partial":
			return "partial", true
		}
	}
	return "quickSwitchBlockedSelection", false
}

// switchStopText is the visible line for a stopped switch action, "" while
// switching is available or a switch shows its own progress.
func (a *App) switchStopText() string {
	reason := a.quickSwitchDisabledReason()
	if reason == "" || a.switchApplying {
		return ""
	}
	return fmt.Sprintf(a.text("quickSwitchStopped"), reason)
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
	if a.Reader == nil || !a.collectionActive() || a.Collector == nil || a.collectionState == "unavailable" {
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
	a.readClaudeAdoption()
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

func (a *App) globalSwitchSelected(row Account) bool {
	selected, ok := recordedSwitchSelection(a.Accounts, row.Tool)
	return ok && selected.Account == row.Name
}

func (a *App) overviewSwitchPending(key string) bool {
	if a.quickSwitchAuto && a.quickSwitchTarget != nil {
		target := a.quickSwitchTarget
		return key == target.Tool+"/"+target.Account
	}
	return a.switchApplying && key == a.switchRunningTarget.Tool+"/"+a.switchRunningTarget.Account
}

func switchPreviewHasChatGPT(result switchOutcome) bool {
	return slices.ContainsFunc(result.Residents, func(r switchResident) bool {
		return r.Kind == "desktop_app" && r.Observed == "running"
	})
}
