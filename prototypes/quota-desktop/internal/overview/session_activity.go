package overview

import (
	"context"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/currentactivity"
)

const (
	sessionActivityOpenKey = "session-activity-open"
	callerActivityListKey  = "sessions-current-records"
)

func (a *App) openCallerActivityFromList(id sessionIdentity, report *herdrSessionReport, generation uint64) {
	if a.sessionDetail != (sessionIdentity{}) || generation != a.sessionActivityGeneration || !a.callerActivityAvailable(id, report) {
		return
	}
	a.openSessionDetail(id)
	a.openSessionActivity(id, report, a.sessionActivityGeneration)
}

// ConfigureCallerActivity binds the launch configuration without opening its source.
func (a *App) ConfigureCallerActivity(expectedID string, open func(*ActivityPreview) (func(context.Context) currentactivity.Result, func()), publish func(func())) {
	a.CloseSessionActivity()
	a.callerActivityID, a.openCallerActivity, a.publishCallerActivity = expectedID, open, publish
}

func (a *App) sessionActivityEligible(id sessionIdentity, report *herdrSessionReport) bool {
	return id == a.sessionDetail && a.callerActivityAvailable(id, report)
}

func (a *App) callerActivityAvailable(id sessionIdentity, report *herdrSessionReport) bool {
	return !a.closed && !a.mutationRunning() && !a.collectionBusy && !a.sessionLoading && a.publishCallerActivity != nil &&
		a.openCallerActivity != nil && a.herdrCallerPresent && a.callerActivityID == a.herdrExpectedSessionID &&
		a.sessionSource == sessionSourceHerdr && a.managementSection == managementTool && a.managementIsCLI() && a.managementTool() == "codex" &&
		id.threadID == "" && id.herdrRef.matchesCaller(a.callerActivityID) &&
		report != nil && report == a.herdrSessions && report.validEnvelope() && !a.sessionStale &&
		(report.State == "available" || report.State == "partial") && len(report.Sessions) == 1 && report.Sessions[0].SessionRef == id.herdrRef
}

func (a *App) canOpenCallerActivityAfterManagedFailure() bool {
	return a.callerActivityID != "" && a.openCallerActivity != nil && a.publishCallerActivity != nil &&
		a.managementSection == managementTool && a.sessionDetail == (sessionIdentity{}) && a.sessionSource == sessionSourceManaged &&
		(a.sessionState == "unavailable" || a.sessionState == "unsupported") && a.canReadSessions()
}

func (a *App) openCallerActivityAfterManagedFailure(generation, activityGeneration uint64) {
	if generation != a.sessionGeneration || activityGeneration != a.sessionActivityGeneration || !a.canOpenCallerActivityAfterManagedFailure() {
		return
	}
	a.startSessionActivity(true, func() bool {
		return generation == a.sessionGeneration && a.canOpenCallerActivityAfterManagedFailure()
	})
}

func (a *App) openSessionActivity(id sessionIdentity, report *herdrSessionReport, renderedGeneration uint64) {
	if renderedGeneration != a.sessionActivityGeneration || !a.sessionActivityEligible(id, report) {
		return
	}
	a.startSessionActivity(false, func() bool { return a.sessionActivityEligible(id, report) })
}

func (a *App) startSessionActivity(backToList bool, eligible func() bool) {
	if a.sessionActivity != nil {
		return
	}
	a.sessionActivityGeneration++
	generation := a.sessionActivityGeneration
	valid := func() bool {
		return generation == a.sessionActivityGeneration && eligible()
	}
	if a.CloseActivity != nil {
		a.CloseActivity()
	}
	if !valid() {
		return
	}
	preview := NewCurrentActivityPreview(a.Japanese)
	preview.backToList = backToList
	read, closeSource := a.openCallerActivity(preview)
	if !valid() {
		preview.Close()
		if closeSource != nil {
			closeSource()
		}
		return
	}
	preview.Publish = a.publishCallerActivity
	preview.current.canRefresh = valid
	preview.returnToSession = func() {
		if a.sessionActivity == preview {
			a.CloseSessionActivity()
		}
	}
	preview.focusTarget = "activity-session"
	a.sessionActivity = preview
	preview.StartCurrent(read, closeSource)
}

// CloseSessionActivity disposes of the inline source, including on native app hide.
func (a *App) CloseSessionActivity() {
	a.sessionActivityGeneration++
	if preview := a.sessionActivity; preview != nil {
		a.sessionActivity = nil
		preview.Close()
		if preview.backToList {
			a.managementFocusTarget = "sessions-read"
			if a.canOpenCallerActivityAfterManagedFailure() {
				a.managementFocusTarget = callerActivityListKey
			}
			return
		}
		a.managementFocusTarget = sessionDetailBackKey
		if a.sessionActivityEligible(a.sessionDetail, a.herdrSessions) {
			a.managementFocusTarget = sessionActivityOpenKey
		}
	}
}
