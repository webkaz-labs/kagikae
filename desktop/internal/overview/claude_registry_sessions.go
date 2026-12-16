package overview

import "github.com/egoist/mygo/ui"

// claudeReadBlockedReason is the catalog key of the reason the Claude read
// action cannot run now, or "" when nothing in the way is one to tell the
// person. It is the one place that decides it.
func (a *App) claudeReadBlockedReason() string {
	if a.mutationRunning() {
		return "sessionsReadBusy"
	}
	return ""
}

func (a *App) canReadClaudeLive() bool {
	return !a.closed && a.claudeReadBlockedReason() == "" && a.Reader != nil && a.Publish != nil && a.claudeLive.cancel == nil &&
		a.managementIsCLI() && a.managementTool() == "claude"
}

// readClaudeLive is the connected Claude tab's explicit read
// (desktop/DESIGN.md, the Claude tab of the connected app). It runs only on
// the read action; navigation does not read. A failed read keeps the last list.
func (a *App) readClaudeLive() {
	if !a.canReadClaudeLive() {
		return
	}
	a.readClaudeSessions(&a.claudeLive, func() bool { return true }, func(claudeSessionsReport) bool { return true })
}

// claudeLiveObservation is the list a reading shows: the registry's running
// sessions only. A CLI without a registry reading shows as unavailable.
func claudeLiveObservation(report claudeSessionsReport) claudeSessionObservation {
	state := report.RegistryState
	if state != "available" {
		state = "unavailable"
	}
	observation := claudeSessionObservation{live: true, State: state, ObservedAt: report.ObservedAt, Truncated: report.RegistryTruncated}
	if state != "available" {
		return observation
	}
	for _, row := range report.Running {
		observation.Rows = append(observation.Rows, claudeSessionDisplayRow{ID: row.ID, Status: row.Status, CWD: row.CWD})
	}
	return observation
}

// claudeLiveSessionsView is the connected Claude tab without a supplied list
// or parent: the read action, its progress or failure, and the last list.
func (a *App) claudeLiveSessionsView(c *ui.Context) {
	t := c.Theme()
	if a.claudeLive.report == nil {
		// Before a read the heading, the notes and the action are one panel;
		// after it the list is that panel, with the action first under its heading.
		a.managementPanelOf(c, managementPanelHead{key: claudeSessionsPanelKey, icon: "sessions", title: a.text("sessionsTitle"), tint: t.TextMuted}, func() {
			ui.Text(c, a.text("claudeSessionsReadHint")).FillWidth().FontSize(t.Rem(.82)).TextColor(t.TextMuted)
			a.sessionDisclosure(c, "claude-sessions-notes", a.text("claudeSessionsNotes"), &a.claudeSessionsNotesOpen)
			if a.claudeSessionsNotesOpen {
				ui.Text(c, a.text("claudeSessionsNotesBody")).FillWidth().FontSize(t.Rem(.82)).TextColor(t.TextMuted)
			}
			a.claudeLiveReadRow(c)
		})
		return
	}
	a.claudeSessionsViewLed(c, claudeLiveObservation(*a.claudeLive.report), func() { a.claudeLiveReadRow(c) })
}

// claudeLiveReadRow is the read action of the Claude session list with its
// progress, failure and blocked reason beside it.
func (a *App) claudeLiveReadRow(c *ui.Context) {
	t := c.Theme()
	const key = "claude-sessions-read"
	// The row's key keeps the action's identity when the panel's other lines change.
	ui.Row(c.Key(key + "-row")).FillWidth().Wrap().Gap(t.Space(2)).AlignItems(ui.Center).Children(func() {
		reason := a.claudeReadBlockedReason()
		button := actionButton(c.Key(key), "refresh", a.text("claudeSessionsRead"), true).FocusBind(&a.managementFocusTarget, key).
			Disabled(!a.canReadClaudeLive()).OnClick(a.readClaudeLive)
		if reason != "" {
			button.Description(a.text(reason))
		}
		switch {
		case a.claudeLive.cancel != nil:
			ui.Text(c, a.text("claudeSessionsReading")).FontSize(t.Rem(.82)).TextColor(t.TextMuted).Role(ui.RoleStatus)
		case a.claudeLive.failed:
			ui.Text(c, a.text("claudeSessionsReadFailed")).FontSize(t.Rem(.82)).TextColor(t.Warning).Role(ui.RoleStatus)
		}
		// The reason stands beside the action after a failed read too.
		a.sessionReadBlockedNote(c, reason)
	})
}
