package overview

import (
	"path/filepath"
	"time"

	"github.com/egoist/mygo/ui"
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
	id       sessionIdentity
	status   string
	flags    []string
	treeID   *string
	cwd      *string
	stale    bool
	observed time.Time
}

func managedSession(row sessionRow, at time.Time, stale bool) observedSession {
	return observedSession{id: sessionIdentity{threadID: row.ThreadID}, status: row.Status, flags: row.ActiveFlags, treeID: row.SessionID, cwd: row.CWD, stale: stale, observed: at}
}

func herdrSession(row herdrSessionRow, at time.Time, stale bool) observedSession {
	return observedSession{id: sessionIdentity{herdrRef: row.SessionRef}, status: row.HerdrStatus, cwd: row.CWD, stale: stale, observed: at}
}

const sessionDetailBackKey = "session-detail-back"

func (a *App) selectedSession() (observedSession, bool) {
	id := a.sessionDetail
	if id == (sessionIdentity{}) || a.closed || a.managementSection != managementTool || !a.managementIsCLI() || a.managementTool() != "codex" {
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
				return herdrSession(row, a.herdrSessions.ObservedAt, a.sessionStale), true
			}
		}
	}
	return observedSession{}, false
}

func (a *App) openSessionDetail(id sessionIdentity) {
	if a.closed || a.switchApplying || a.collectionBusy {
		return
	}
	a.sessionDetail = id
	a.sessionDetailScroll = ui.ScrollState{}
	a.managementFocusTarget = sessionDetailBackKey
}

func (a *App) closeSessionDetail() {
	if a.sessionDetail == (sessionIdentity{}) {
		return
	}
	a.sessionDetail = sessionIdentity{}
	a.sessionDetailScroll = ui.ScrollState{}
	a.managementFocusTarget = "managementTool"
}

func (a *App) returnFromSessionDetail() {
	row, found := a.selectedSession()
	a.closeSessionDetail()
	if found {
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
	ui.Row(c).FillWidth().Padding(t.Space(2), t.Space(4)).Children(func() {
		actionButton(c.Key(sessionDetailBackKey), "back", a.text("sessionDetailBack"), true).
			FocusBind(&a.managementFocusTarget, sessionDetailBackKey).OnClick(a.returnFromSessionDetail)
	})
	ui.Scroll(c.Key("session-detail")).Grow(1).FillWidth().TrackScroll(&a.sessionDetailScroll).Children(func() {
		ui.Column(c).FillWidth().Padding(0, t.Space(4), t.Space(4)).Gap(t.Space(2)).Children(func() {
			ui.Text(c, a.sessionLocation(row.cwd)).FillWidth().Bold().FontSize(t.Rem(1.3))
			source := sessionSourceManaged
			if row.id.threadID == "" {
				source = sessionSourceHerdr
			}
			ui.Text(c, a.text("sessionsSource:"+source)).FillWidth().TextColor(t.TextMuted)
			a.sessionStatusView(c, row)
			a.sessionObservedView(c, row.observed, row.stale)
			if row.id.threadID != "" {
				ui.Text(c, a.text("threadID")+": "+row.id.threadID).FillWidth().FontSize(t.Rem(.85))
				if row.treeID != nil {
					ui.Text(c, a.text("sessionTreeID")+": "+*row.treeID).FillWidth().FontSize(t.Rem(.85))
				}
			} else {
				ref := row.id.herdrRef
				ui.Text(c, a.text("herdrSessionRef")+": "+ref.Source+" / "+ref.Agent+" / "+ref.Kind+" / "+ref.Value).FillWidth().FontSize(t.Rem(.85))
			}
			if row.cwd != nil {
				ui.Text(c, a.text("sessionCWD")+": "+*row.cwd).FillWidth().FontSize(t.Rem(.85)).TextColor(t.TextMuted)
			}
			ui.Text(c, a.text("sessionsAuth")).FillWidth().FontSize(t.Rem(.85)).TextColor(t.TextMuted)
			ui.Divider(c)
			ui.Text(c, a.text("sessionActivityUnavailable")).FillWidth().TextColor(t.TextMuted)
			ui.Text(c, a.text("sessionThemeUnavailable")).FillWidth().TextColor(t.TextMuted)
		})
	})
}
