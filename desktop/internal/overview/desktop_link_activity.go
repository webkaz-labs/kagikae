package overview

import (
	"context"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/currentactivity"
)

const desktopLinkInputKey = "desktop-chat-link"

type desktopLinkSelection struct {
	open       func(currentactivity.DesktopThread) (func(context.Context) currentactivity.Result, func())
	publish    func(func())
	link       string
	invalid    bool
	draftEpoch uint64
}

// ConfigureDesktopLinkActivity enables the explicit link entry without opening a source.
func (a *App) ConfigureDesktopLinkActivity(open func(currentactivity.DesktopThread) (func(context.Context) currentactivity.Result, func()), publish func(func())) {
	a.CloseDesktopLinkActivity()
	a.desktopLink.open, a.desktopLink.publish = open, publish
}

func (a *App) clearDesktopLinkDraft() {
	a.desktopLink.link, a.desktopLink.invalid = "", false
	a.desktopLink.draftEpoch++
}

// CloseDesktopLinkActivity also clears an unsubmitted link when Management hides.
func (a *App) CloseDesktopLinkActivity() {
	if a.sessionActivity != nil && a.sessionActivity.fromDesktopLink {
		a.CloseSessionActivity()
		return
	}
	a.clearDesktopLinkDraft()
}

func (a *App) desktopLinkEligible() bool {
	tool := a.sessionTool()
	if !a.managementIsCLI() {
		tool = a.managementFixtureTool()
	}
	return !a.closed && !a.mutationRunning() && !a.collectionBusy && !a.sessionLoading &&
		a.desktopLink.open != nil && a.desktopLink.publish != nil &&
		a.managementSection == managementSessions && tool == "codex" &&
		a.sessionDetail == (sessionIdentity{}) && a.managementWindowPresented()
}

func (a *App) openDesktopLinkActivity(renderedGeneration uint64) {
	if renderedGeneration != a.sessionActivityGeneration || a.sessionActivity != nil || !a.desktopLinkEligible() {
		return
	}
	thread, ok := currentactivity.ParseDesktopLink(a.desktopLink.link)
	a.clearDesktopLinkDraft()
	if !ok {
		a.desktopLink.invalid = true
		a.managementFocusTarget = desktopLinkInputKey
		return
	}

	a.sessionActivityGeneration++
	generation := a.sessionActivityGeneration
	valid := func() bool { return generation == a.sessionActivityGeneration && a.desktopLinkEligible() }
	if a.CloseActivity != nil {
		a.CloseActivity()
	}
	if !valid() {
		return
	}
	read, closeSource := a.desktopLink.open(thread)
	if read == nil || !valid() {
		if closeSource != nil {
			closeSource()
		}
		return
	}
	preview := NewCurrentActivityPreview(a.Japanese)
	preview.backToList, preview.noWorkName, preview.fromDesktopLink = true, true, true
	preview.Publish = a.desktopLink.publish
	preview.current.canRefresh = valid
	preview.returnToSession = func() {
		if a.sessionActivity == preview {
			a.CloseDesktopLinkActivity()
		}
	}
	preview.focusTarget = "activity-session"
	a.sessionActivity = preview
	preview.StartCurrent(read, closeSource)
}

func (a *App) desktopLinkControl(c *ui.Context) {
	if a.desktopLink.open == nil {
		return
	}
	t := c.Theme()
	generation := a.sessionActivityGeneration
	draftEpoch := a.desktopLink.draftEpoch
	submit := func() {
		if draftEpoch == a.desktopLink.draftEpoch {
			a.openDesktopLinkActivity(generation)
		}
	}
	label := a.text("desktopLinkField")
	ui.Column(c.Key("desktop-link")).FillWidth().Gap(t.Space(1)).Children(func() {
		ui.Field(c, label, func() {
			// A new editor key drops MyGo's undo history with the cleared link.
			ui.TextInput(c.Key(desktopLinkInputKey).Key(draftEpoch), &a.desktopLink.link).
				Placeholder(a.text("desktopLinkPlaceholder")).FillWidth().
				FocusBind(&a.managementFocusTarget, desktopLinkInputKey).
				OnChange(func() {
					if draftEpoch == a.desktopLink.draftEpoch {
						a.desktopLink.invalid = false
					}
				}).OnSubmit(submit)
		}).FillWidth()
		ui.Text(c, a.text("desktopLinkHelp")).FillWidth().TextColor(t.TextMuted).FontSize(t.Rem(.8))
		actionButton(c.Key("desktop-link-open"), "activity", a.text("desktopLinkOpen"), true).AlignSelf(ui.Start).
			Disabled(!a.desktopLinkEligible()).HandleInput(ignoreRepeatedActivation).OnClick(submit)
		if a.desktopLink.invalid {
			ui.Text(c, a.text("desktopLinkInvalid")).FillWidth().TextColor(t.Warning).Role(ui.RoleStatus)
		}
	})
}
