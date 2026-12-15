package overview

import "github.com/egoist/mygo/ui"

func (a *App) canReadClaudeLive() bool {
	return !a.closed && !a.mutationRunning() && a.Reader != nil && a.Publish != nil && a.claudeLive.cancel == nil &&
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

// claudeReadBlockedReason is the catalog key that says why the Claude read
// action cannot run, or "" when the reason is not one to name here.
func (a *App) claudeReadBlockedReason() string {
	switch {
	case a.closed:
		return ""
	case a.Reader == nil || a.Publish == nil || !a.managementIsCLI():
		return "sessionsReadDisconnected"
	case a.mutationRunning():
		return "sessionsReadBusy"
	}
	return ""
}

// claudeLiveSessionsView is the connected Claude tab without a supplied list
// or parent: the read action, its progress or failure, and the last list.
func (a *App) claudeLiveSessionsView(c *ui.Context) {
	t := c.Theme()
	const key = "claude-sessions-read"
	if a.claudeLive.report == nil {
		ui.Text(c, a.text("sessionsTitle")).Bold().Role(ui.RoleHeading).Level(2)
		ui.Text(c, a.text("claudeSessionsReadHint")).FillWidth().FontSize(t.Rem(.82)).TextColor(t.TextMuted)
		a.sessionDisclosure(c, "claude-sessions-notes", a.text("claudeSessionsNotes"), &a.claudeSessionsNotesOpen)
		if a.claudeSessionsNotesOpen {
			ui.Text(c, a.text("claudeSessionsNotesBody")).FillWidth().FontSize(t.Rem(.82)).TextColor(t.TextMuted)
		}
	}
	ui.Row(c).FillWidth().Wrap().Gap(t.Space(2)).AlignItems(ui.Center).Children(func() {
		actionButton(c.Key(key), "refresh", a.text("claudeSessionsRead"), true).FocusBind(&a.managementFocusTarget, key).
			Disabled(!a.canReadClaudeLive()).OnClick(a.readClaudeLive)
		switch {
		case a.claudeLive.cancel != nil:
			ui.Text(c, a.text("claudeSessionsReading")).FontSize(t.Rem(.82)).TextColor(t.TextMuted).Role(ui.RoleStatus)
		case a.claudeLive.failed:
			ui.Text(c, a.text("claudeSessionsReadFailed")).FontSize(t.Rem(.82)).TextColor(t.Warning).Role(ui.RoleStatus)
		case !a.canReadClaudeLive():
			a.sessionReadBlockedNote(c, a.claudeReadBlockedReason())
		}
	})
	if a.claudeLive.report != nil {
		a.claudeSessionsView(c, claudeLiveObservation(*a.claudeLive.report))
	}
}
