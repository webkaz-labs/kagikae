package overview

import (
	"fmt"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
)

func (r *sessionReport) managedSessionLinks(threadID string) (string, []sessionRow) {
	var parent string
	var children []sessionRow
	for _, row := range r.Sessions {
		if row.ThreadID == threadID {
			parent = row.ParentThreadID
		}
		if row.ParentThreadID == threadID {
			children = append(children, row)
		}
	}
	return parent, children
}

func (r *sessionReport) normalizeManagedSessionLinks() {
	rows := make(map[string]sessionRow, len(r.Sessions))
	for _, row := range r.Sessions {
		rows[row.ThreadID] = row
	}
	for i := range r.Sessions {
		row := &r.Sessions[i]
		row.ParentThreadID = managedParentThreadID(*row, rows)
	}
}

// Verify the relationships in the supplied CLI report before making them navigable.
func managedParentThreadID(row sessionRow, rows map[string]sessionRow) string {
	parent := row.ParentThreadID
	if _, present := rows[parent]; !present {
		return ""
	}
	for next, hops := parent, 0; next != ""; next, hops = rows[next].ParentThreadID, hops+1 {
		if hops == len(rows) {
			return ""
		}
	}
	return parent
}

func (a *App) openRelatedManagedSession(source sessionIdentity, destination string, report *sessionReport, generation uint64) {
	if report == nil || report != a.sessions || generation != a.sessionGeneration || a.sessionLoading || a.mutationRunning() || a.collectionBusy ||
		a.sessionSource != sessionSourceManaged || a.sessionDetail != source ||
		a.managedSessionsStale(report) {
		return
	}
	if _, found := a.selectedSession(); !found {
		return
	}
	parent, children := report.managedSessionLinks(source.threadID)
	switch {
	case destination == "":
		return
	case parent == destination:
		a.showSessionDetail(sessionIdentity{threadID: destination}, true)
		a.sessionChildrenOpen = true
		a.managementFocusTarget = sessionChildKey(source.threadID)
	case slices.ContainsFunc(children, func(row sessionRow) bool { return row.ThreadID == destination }):
		a.showSessionDetail(sessionIdentity{threadID: destination}, true)
	}
}

func sessionChildKey(threadID string) string { return "session-child:" + threadID }

func (a *App) sessionRelationshipsView(c *ui.Context, row observedSession) {
	report, generation := a.sessions, a.sessionGeneration
	_, children := report.managedSessionLinks(row.id.threadID)
	if len(children) == 0 {
		return
	}
	section := fmt.Sprintf(a.text("sessionSubagents"), len(children))
	if !row.stale && !a.sessionLoading {
		waiting := 0
		for _, child := range children {
			if sessionRowWaiting(child) {
				waiting++
			}
		}
		if waiting > 0 {
			section += " · " + fmt.Sprintf(a.text("sessionSubagentsWaiting"), waiting)
		}
	}
	a.sessionDisclosure(c, "session-subagents", section, &a.sessionChildrenOpen)
	if !a.sessionChildrenOpen {
		return
	}
	t := c.Theme()
	disabled := a.sessionRelationshipDisabled(row)
	for _, child := range children {
		observation := managedSession(child, report.ObservedAt, row.stale)
		key := sessionChildKey(child.ThreadID)
		label := fmt.Sprintf(a.text("sessionChild"), child.ThreadID)
		description := a.sessionStatusLabel(observation) + " · " + a.sessionObservationLabel(observation.observed, time.RFC3339Nano)
		shortID := report.threadIDLabel(child.ThreadID)
		title, tooltip := shortID, child.ThreadID
		if observation.cwd != nil {
			title = a.sessionLocation(observation.cwd)
			tooltip = title
			description += " · " + *observation.cwd
		}
		if observation.stale {
			description += " · " + a.text("sessionsStale")
		} else if !a.sessionLoading {
			for _, flag := range observation.flags {
				description += " · " + a.text("sessionFlag:"+flag)
			}
		}
		ui.ButtonBase(c.Key(key)).FillWidth().Padding(t.Space(2)).Radius(t.Radius).Background(t.Surface).Label(label).
			Description(description).
			FocusBind(&a.managementFocusTarget, key).HandleInput(ignoreRepeatedActivation).Disabled(disabled).
			OnClick(func() { a.openRelatedManagedSession(row.id, child.ThreadID, report, generation) }).Children(func() {
			ui.Column(c).FillWidth().Gap(t.Space(1)).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(1)).Children(func() {
					ui.Text(c, title).Grow(1).MinWidth(0).SingleLine().Bold().Tooltip(tooltip)
					if observation.cwd != nil {
						ui.Text(c, shortID).Shrink(0).MaxWidthPercent(sessionIDMaxWidthPercent).SingleLine().FontSize(t.Rem(.75)).
							TextColor(t.TextMuted).Tooltip(child.ThreadID)
					}
					ui.Icon(c, actionIcons["back"]).Size(12, 12).Rotate(180).AccessHidden(true)
				})
				ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
					ui.Box(c).Children(func() { a.sessionStatusView(c, observation, "") })
					a.sessionObservedTime(c, observation.observed)
				})
			})
		})
	}
}

func (a *App) sessionParentAction(c *ui.Context, row observedSession) {
	report, generation := a.sessions, a.sessionGeneration
	parent := row.parentThreadID
	if parent == "" || report == nil {
		return
	}
	destination, found := a.observedSessionByID(sessionIdentity{threadID: parent})
	if !found {
		return
	}
	description := a.text("threadID") + ": " + parent
	if destination.cwd != nil {
		description = a.sessionLocation(destination.cwd) + " · " + description
	}
	key := "session-parent:" + parent
	actionButtonBase(c.Key(key), "parent", a.text("sessionParent"), true).Description(description).Tooltip(description).
		FocusBind(&a.managementFocusTarget, key).HandleInput(ignoreRepeatedActivation).Disabled(a.sessionRelationshipDisabled(row)).
		OnClick(func() { a.openRelatedManagedSession(row.id, parent, report, generation) })
}

func (a *App) sessionRelationshipDisabled(row observedSession) bool {
	return row.stale || a.sessionLoading || a.mutationRunning() || a.collectionBusy
}
