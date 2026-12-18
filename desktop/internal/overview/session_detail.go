package overview

import (
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/activity"
)

type sessionIdentity struct {
	threadID string
	herdrRef herdrSessionReference
}

func (id sessionIdentity) key() string {
	if id.threadID != "" {
		return "session-row:managed:" + id.threadID
	}
	ref := id.herdrRef
	return "session-row:" + ref.Source + "/" + ref.Agent + "/" + ref.Kind + "/" + ref.Value
}

type observedSession struct {
	id             sessionIdentity
	parentThreadID string
	status         string
	flags          []string
	treeID         *string
	cwd            *string
	stale          bool
	observed       time.Time
}

func managedSession(row sessionRow, at time.Time, stale bool) observedSession {
	return observedSession{
		id: sessionIdentity{threadID: row.ThreadID}, parentThreadID: row.ParentThreadID,
		status: row.Status, flags: row.ActiveFlags, treeID: row.SessionID, cwd: row.CWD, stale: stale, observed: at,
	}
}

func herdrSession(row herdrSessionRow, at time.Time, stale bool) observedSession {
	return observedSession{id: sessionIdentity{herdrRef: row.SessionRef}, status: row.HerdrStatus, cwd: row.CWD, stale: stale, observed: at}
}

const sessionDetailBackKey = "session-detail-back"

func (a *App) selectedSession() (observedSession, bool) {
	return a.observedSessionByID(a.sessionDetail)
}

func (a *App) observedSessionByID(id sessionIdentity) (observedSession, bool) {
	if id == (sessionIdentity{}) || a.closed || a.managementSection != managementSessions || !a.managementIsCLI() || a.sessionTool() != "codex" {
		return observedSession{}, false
	}
	if a.sessionSource == sessionSourceManaged && a.sessions != nil && id.threadID != "" {
		for _, row := range a.sessions.Sessions {
			if row.ThreadID == id.threadID {
				return managedSession(row, a.sessions.ObservedAt, a.managedSessionsStale(a.sessions)), true
			}
		}
	}
	if a.sessionSource == sessionSourceHerdr && a.herdrSessions != nil && id.herdrRef != (herdrSessionReference{}) {
		for _, row := range a.herdrSessions.Sessions {
			if row.SessionRef == id.herdrRef {
				return herdrSession(row, a.herdrSessions.ObservedAt, a.herdrStatusStale(a.herdrSessions)), true
			}
		}
	}
	return observedSession{}, false
}

func (a *App) openSessionDetail(id sessionIdentity) {
	a.showSessionDetail(id, false)
}

func (a *App) showSessionDetail(id sessionIdentity, keepListOrigin bool) {
	if a.closed || a.mutationRunning() || a.collectionBusy {
		return
	}
	a.CloseSessionActivity()
	a.sessionDetail = id
	if !keepListOrigin {
		a.sessionDetailOrigin = id
		a.revealSessionKey = ""
	}
	a.sessionDetailScroll = ui.ScrollState{}
	a.sessionChildrenOpen = false
	a.sessionIdentifiersOpen = false
	a.managementFocusTarget = sessionDetailBackKey
}

func (a *App) closeSessionDetail() {
	if a.sessionDetail == (sessionIdentity{}) && a.sessionActivity == nil {
		return
	}
	a.CloseSessionActivity()
	a.sessionDetail = sessionIdentity{}
	a.sessionDetailOrigin = sessionIdentity{}
	a.revealSessionKey = ""
	a.sessionDetailScroll = ui.ScrollState{}
	a.sessionChildrenOpen = false
	a.sessionIdentifiersOpen = false
	a.managementFocusTarget = "managementSessions"
}

func (a *App) returnFromSessionDetail() {
	row, found := a.observedSessionByID(a.sessionDetailOrigin)
	reveal := a.revealSessionKey
	a.closeSessionDetail()
	if found {
		if row.id.threadID != "" && !matchesSessionFilter(row.id.threadID, row.cwd, strings.ToLower(strings.TrimSpace(a.sessionFilter))) {
			a.sessionFilter = ""
		}
		a.revealSessionKey = reveal
		a.managementFocusTarget = row.id.key()
	}
}

func (a *App) sessionLocation(cwd *string) string {
	if cwd == nil {
		return a.text("sessionCWDUnknown")
	}
	return filepath.Base(*cwd)
}

func (a *App) sessionDetailView(c *ui.Context, row observedSession) {
	t := c.Theme()
	generation := a.sessionActivityGeneration
	var openActivity func()
	if report := a.herdrSessions; a.sessionActivityEligible(row.id, report) {
		openActivity = func() { a.openSessionActivity(row.id, report, generation) }
	} else if report := a.sessions; a.managedSessionActivityEligible(row.id, report) {
		openActivity = func() { a.openManagedSessionActivity(row.id, report, generation) }
	}
	ui.Row(c).FillWidth().Wrap().Gap(t.Space(2)).Padding(t.Space(2), t.Space(4)).Children(func() {
		actionButton(c.Key(sessionDetailBackKey), "back", a.text("sessionDetailBack"), true).
			FocusBind(&a.managementFocusTarget, sessionDetailBackKey).HandleInput(ignoreRepeatedActivation).OnClick(a.returnFromSessionDetail)
		a.sessionParentAction(c, row)
	})
	ui.Scroll(c.Key("session-detail")).Grow(1).FillWidth().TrackScroll(&a.sessionDetailScroll).Children(func() {
		ui.Column(c).FillWidth().Padding(0, t.Space(4), t.Space(4)).Gap(t.Space(2)).Children(func() {
			ui.Column(c).FillWidth().Padding(t.Space(3)).Gap(t.Space(2)).Radius(t.Radius).Background(t.Surface).Children(func() {
				location := a.sessionLocation(row.cwd)
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
					ui.Box(c).Size(30, 30).Shrink(0).Center().Radius(t.Radius).Background(t.SurfaceHover).AccessHidden(true).Children(func() {
						providerMark(c, "codex", 19)
					})
					ui.Column(c).Grow(1).MinWidth(0).Gap(t.Space(.5)).Children(func() {
						ui.Text(c, location).FillWidth().Tooltip(location).Bold().FontSize(t.Rem(1.3)).Role(ui.RoleHeading).Level(2)
						if row.parentThreadID != "" {
							ui.Text(c, a.text("sessionSubagentRole")).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
						}
					})
				})
				ui.Text(c, a.text("sessionThemeUnavailable")).FillWidth().FontSize(t.Rem(.85)).TextColor(t.TextMuted)
				a.sessionObservationView(c, row)
				if openActivity != nil {
					actionButton(c.Key(sessionActivityOpenKey), "activity", a.text("sessionActivityOpen"), true).AlignSelf(ui.Start).
						FocusBind(&a.managementFocusTarget, sessionActivityOpenKey).
						HandleInput(ignoreRepeatedActivation).
						OnShortcut(0, ui.KeyEscape, func() {
							if !c.ShortcutRepeated() {
								a.returnFromSessionDetail()
							}
						}).OnClick(openActivity)
				} else {
					ui.Text(c, a.text("sessionActivityUnavailable")).FillWidth().FontSize(t.Rem(.85)).TextColor(t.TextMuted)
				}
			})
			if row.id.threadID != "" {
				a.sessionRelationshipsView(c, row)
			}
			ui.Text(c, a.text("sessionLoginUnknown")).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted).
				Tooltip(a.sessionLoginNote())
			a.sessionDisclosure(c, "session-identifiers", a.text("sessionIdentifiers"), &a.sessionIdentifiersOpen)
			if !a.sessionIdentifiersOpen {
				return
			}
			if row.id.threadID != "" {
				ui.Text(c, a.text("threadID")+": "+row.id.threadID).FillWidth().FontSize(t.Rem(.85))
				if row.treeID != nil {
					ui.Text(c, a.text("sessionTreeID")+": "+*row.treeID).FillWidth().FontSize(t.Rem(.85))
				}
			} else {
				ref := row.id.herdrRef
				ui.Text(c, a.text("herdrSessionRef")+": "+ref.Source+" / "+ref.Agent+" / "+ref.Kind+" / "+ref.Value).FillWidth().FontSize(t.Rem(.85))
			}
			a.sessionWorkingDirectoryView(c, row.cwd)
		})
	})
}

func (a *App) sessionActivityView(c *ui.Context, row observedSession, preview *ActivityPreview) {
	t := c.Theme()
	ui.Row(c).FillWidth().Wrap().Gap(t.Space(2)).Padding(t.Space(2), t.Space(4)).Children(func() {
		ui.Text(c, a.sessionStatusLabel(row)).Bold().FontSize(t.Rem(.85))
		locationLabel := "herdrSessionCWD"
		if row.id.threadID != "" {
			locationLabel = "sessionCWD"
			ui.Text(c, a.text("sessionsSource:"+sessionSourceManaged)).FontSize(t.Rem(.78)).TextColor(t.TextMuted)
			if !row.stale {
				for _, flag := range row.flags {
					ui.Text(c, a.text("sessionFlag:"+flag)).FontSize(t.Rem(.78)).TextColor(t.Warning)
				}
			}
		}
		a.sessionObservedView(c, row.observed, row.stale)
		if len(preview.projections) > 0 && preview.projections[0].Availability != activity.Unavailable {
			observationTimeView(c, preview.text("Saved records read", "保存記録の取得"), preview.projections[0].ObservedAt)
		}
		if row.cwd != nil && *row.cwd != preview.current.workingDirectory {
			location := a.text(locationLabel) + ": "
			fullPath := location + *row.cwd
			ui.Text(c, location+a.sessionLocation(row.cwd)).MaxWidth(280).MinWidth(0).SingleLine().FontSize(t.Rem(.78)).TextColor(t.TextMuted).
				Tooltip(fullPath)
			if preview.current.workingDirectory != "" {
				ui.Text(c, a.text("recordedLocationDiffers")).FontSize(t.Rem(.78)).TextColor(t.Warning)
			}
		}
	})
	ui.Divider(c)
	ui.Box(c).FillWidth().Grow(1).Children(func() { preview.contentView(c, ui.Transparent) })
}

func (a *App) sessionObservationView(c *ui.Context, row observedSession) {
	source := sessionSourceManaged
	if row.id.threadID == "" {
		source = sessionSourceHerdr
	}
	a.sessionStatusView(c, row, "", false)
	ui.Text(c, a.text("sessionsSource:"+source)).FillWidth().FontSize(c.Theme().Rem(.85)).TextColor(c.Theme().TextMuted)
	a.sessionObservedView(c, row.observed, row.stale)
}

func (a *App) sessionWorkingDirectoryView(c *ui.Context, cwd *string) {
	if cwd != nil {
		t := c.Theme()
		ui.Text(c, a.text("sessionCWD")+": "+*cwd).FillWidth().FontSize(t.Rem(.85)).TextColor(t.TextMuted)
	}
}
