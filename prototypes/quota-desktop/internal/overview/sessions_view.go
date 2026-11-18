package overview

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

func (a *App) sessionWaitSummary(c *ui.Context, now time.Time) {
	count := a.freshSessionWaitCount(now)
	if count == 0 || a.Manage == nil {
		return
	}
	t := c.Theme()
	var labels, details []string
	for _, row := range a.sessions.Sessions {
		if !sessionRowWaiting(row) {
			continue
		}
		label := row.ThreadID[max(0, len(row.ThreadID)-12):]
		if row.CWD != nil {
			label = filepath.Base(*row.CWD) + " " + label
		}
		labels = append(labels, label)
		details = append(details, row.ThreadID)
		if len(labels) == 3 {
			break
		}
	}
	ui.Row(c).FillWidth().Wrap().Padding(0, t.Space(2), t.Space(1)).Gap(t.Space(1)).Children(func() {
		ui.Button(c.Key("session-waits"), fmt.Sprintf(a.text("sessionWaitSummary"), count)).FontSize(t.Rem(.85)).OnClick(func() {
			if a.freshSessionWaitCount(a.Now()) > 0 {
				a.setManagementSection(managementTool)
				a.managementFocusTarget = "sessions-read"
				a.Manage()
			}
		})
		ui.Text(c, a.text("observed")+" "+a.sessions.ObservedAt.Local().Format(time.RFC3339)).FontSize(t.Rem(.75)).TextColor(t.TextMuted)
	})
	ui.Text(c, strings.Join(labels, " · ")).FillWidth().MinWidth(0).SingleLine().
		Padding(0, t.Space(2), t.Space(1)).FontSize(t.Rem(.75)).TextColor(t.TextMuted).
		Tooltip(strings.Join(details, " · "))
}

func (a *App) sessionsView(c *ui.Context) {
	t := c.Theme()
	ui.Divider(c)
	ui.Row(c).FillWidth().Wrap().Gap(t.Space(2)).Children(func() {
		toolIdentity(c, "codex")
		ui.Text(c, a.text("sessionsTitle")).Bold()
	})
	ui.Text(c, a.text("sessionsSource")).FontSize(t.Rem(.85)).TextColor(t.TextMuted)
	ui.Row(c).FillWidth().Wrap().Gap(t.Space(2)).Children(func() {
		for _, source := range []string{sessionSourceManaged, sessionSourceHerdr} {
			ui.Button(c.Key("sessions-source:"+source), a.text("sessionsSource:"+source)).Selected(a.sessionSource == source).Disabled(a.switchApplying || a.collectionBusy).OnClick(func() { a.setSessionSource(source) })
		}
	})
	scope, connection := "sessionsScope", "sessionsConnection"
	if a.sessionSource == sessionSourceHerdr {
		scope, connection = "herdrSessionsScope", "herdrSessionsConnection"
	}
	ui.Text(c, a.text(scope)).FillWidth().FontSize(t.Rem(.85)).TextColor(t.TextMuted)
	ui.Text(c, a.text("sessionsAuth")).FillWidth().FontSize(t.Rem(.85)).TextColor(t.TextMuted)
	ui.Text(c, a.text(connection)).FillWidth().FontSize(t.Rem(.85)).TextColor(t.TextMuted)
	if a.sessionSource == sessionSourceHerdr && !a.herdrCallerPresent {
		ui.Text(c, a.text("herdrCallerMissing")).FillWidth().TextColor(t.Warning).Role(ui.RoleStatus)
	}
	actionButton(c.Key("sessions-read"), "refresh", a.text("sessionsRead"), true).FocusBind(&a.managementFocusTarget, "sessions-read").Disabled(a.sessionLoading || a.sessionRequestBusy() || a.switchApplying || a.collectionBusy).OnClick(a.readSessions)
	if a.sessionLoading {
		ui.Text(c, a.text("sessionsLoading")).FillWidth().Role(ui.RoleStatus)
	} else if a.sessionState != "" {
		color := t.TextMuted
		if a.sessionState != "available" {
			color = t.Warning
		}
		ui.Text(c, a.text("sessions:"+a.sessionState)).FillWidth().TextColor(color).Role(ui.RoleStatus)
	} else {
		ui.Text(c, a.text("notRead")).FillWidth().TextColor(t.TextMuted)
	}
	if a.sessionSource == sessionSourceHerdr {
		a.herdrSessionsView(c)
		return
	}
	result := a.sessions
	if result == nil {
		return
	}
	usable := result.State == "available" || result.State == "partial"
	stale := a.sessionStale || usable && sessionFreshnessRemaining(result.ObservedAt, a.Now()) == 0
	a.sessionObservedView(c, result.ObservedAt, stale)
	if *result.Truncated {
		ui.Text(c, a.text("sessionsTruncated")).FillWidth().FontSize(t.Rem(.85)).TextColor(t.Warning)
	}
	if len(result.Sessions) == 0 && result.State == "available" && !stale {
		ui.Text(c, a.text("sessionsEmpty")).FillWidth().TextColor(t.TextMuted)
	}
	rows := result.Sessions
	if !stale && slices.ContainsFunc(rows, sessionRowWaiting) {
		rows = slices.Clone(rows)
		slices.SortStableFunc(rows, func(left, right sessionRow) int {
			return len(right.ActiveFlags) - len(left.ActiveFlags)
		})
	}
	for _, row := range rows {
		ui.Column(c).FillWidth().Padding(t.Space(3)).Gap(t.Space(1)).Background(t.Surface).Radius(t.Radius).Children(func() {
			color := t.TextMuted
			if !stale && !a.sessionLoading {
				switch row.Status {
				case "active":
					color = t.Success
				case "system_error":
					color = t.Danger
				}
			}
			ui.Row(c).FillWidth().Gap(t.Space(2)).Children(func() {
				ui.Box(c).Size(7, 7).Radius(4).Background(color).AccessHidden(true)
				ui.Text(c, a.text("sessionStatus:"+row.Status)).Grow(1).TextColor(color)
			})
			if !stale {
				for _, flag := range row.ActiveFlags {
					ui.Text(c, a.text("sessionFlag:"+flag)).FillWidth().FontSize(t.Rem(.85)).TextColor(t.Warning)
				}
			}
			ui.Text(c, a.text("threadID")+": "+row.ThreadID).FillWidth().FontSize(t.Rem(.85))
			if row.SessionID != nil {
				ui.Text(c, a.text("sessionID")+": "+*row.SessionID).FillWidth().FontSize(t.Rem(.85))
			}
			if row.CWD != nil {
				ui.Text(c, a.text("sessionCWD")+": "+*row.CWD).FillWidth().FontSize(t.Rem(.85)).TextColor(t.TextMuted)
			}
		})
	}
}

func (a *App) herdrSessionsView(c *ui.Context) {
	t := c.Theme()
	result := a.herdrSessions
	if result == nil {
		return
	}
	a.sessionObservedView(c, result.ObservedAt, a.sessionStale)
	for _, row := range result.Sessions {
		ui.Column(c).FillWidth().Padding(t.Space(3)).Gap(t.Space(1)).Background(t.Surface).Radius(t.Radius).Children(func() {
			ui.Text(c, a.text("herdrStatus")+": "+row.HerdrStatus).FillWidth().Bold().TextColor(t.TextMuted)
			ui.Text(c, a.text("herdrSessionRef")+": "+row.SessionRef.Source+" / "+row.SessionRef.Agent+" / "+row.SessionRef.Kind+" / "+row.SessionRef.Value).FillWidth().FontSize(t.Rem(.85))
			if row.CWD != nil {
				ui.Text(c, a.text("sessionCWD")+": "+*row.CWD).FillWidth().FontSize(t.Rem(.85)).TextColor(t.TextMuted)
			}
		})
	}
}

func (a *App) sessionObservedView(c *ui.Context, observedAt time.Time, stale bool) {
	t := c.Theme()
	if stale {
		ui.Text(c, a.text("sessionsStale")).FillWidth().TextColor(t.Warning)
	}
	ui.Text(c, a.text("observed")+": "+observedAt.Format(time.RFC3339Nano)).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
}
