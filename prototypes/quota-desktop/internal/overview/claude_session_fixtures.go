package overview

import (
	"encoding/json"
	"fmt"
	"path"
	"time"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/activity"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/claudeactivity"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/claudemetadata"
)

const (
	demoClaudeSessionID                     = "19bd6470-1727-43e1-b58b-a0c1a1c563a1"
	demoClaudeSessionCWD                    = "/code/side-project"
	demoClaudeScope      claudeFixtureScope = 1
)

var demoClaudeProcessStates = [...]string{"busy", "waiting", "idle"}

func demoClaudeSessionName(japanese bool) string {
	topic := "Input validation"
	if japanese {
		topic = "入力検証"
	}
	return path.Base(demoClaudeSessionCWD) + " / " + topic
}

func demoClaudeObservedAt(index int) time.Time {
	return time.Date(2026, 11, 17, 5, 30+2*index, 0, 0, time.UTC)
}

func demoClaudeSessions(observedAt time.Time, status string) claudemetadata.Report {
	startedAt := time.Date(2026, 11, 17, 4, 0, 0, 0, time.UTC).UnixMilli()
	interactive := map[string]any{
		"kind": "interactive", "sessionId": demoClaudeSessionID, "pid": 420, "startedAt": startedAt,
		"cwd": demoClaudeSessionCWD, "status": status, "name": "Fictional session",
	}
	if status == "waiting" {
		interactive["waitingFor"] = "input needed"
	}
	raw, err := json.Marshal([]map[string]any{
		interactive,
		{
			"kind": "background", "id": "job-side", "startedAt": startedAt,
			"cwd": "/code/main-app", "state": "working",
		},
	})
	if err != nil {
		return claudemetadata.Report{State: "unavailable"}
	}
	report, err := claudemetadata.Project(raw, observedAt)
	if err != nil {
		return claudemetadata.Report{State: "unavailable"}
	}
	return report
}

func demoClaudeSessionView() claudeSessionObservation {
	last := len(demoClaudeProcessStates) - 1
	report := demoClaudeSessions(demoClaudeObservedAt(last), demoClaudeProcessStates[last])
	herdr := claudeSessionDisplayRow{
		ID: demoClaudeSessionID, Kind: "interactive", Status: "waiting", WaitingFor: "permission prompt", CWD: demoClaudeSessionCWD,
		fixtureScope: demoClaudeScope, fixtureKey: "claude-timeline:fixture-herdr",
		source: "claudeHerdrFixtureSource", observedAt: demoClaudeObservedAt(last).Add(-time.Minute), stale: true,
	}
	return claudeFixtureSessionView(report, []claudeSessionDisplayRow{herdr})
}

func claudeFixtureSessionView(report claudemetadata.Report, herdr []claudeSessionDisplayRow) claudeSessionObservation {
	state := report.State
	cliUnavailable := state != "available" && state != "partial"
	registry := report.Rows
	if cliUnavailable {
		registry = nil
		if len(herdr) > 0 {
			state = "partial"
		}
	}
	rows := make([]claudeSessionDisplayRow, 0, len(registry)+len(herdr))
	for _, row := range registry {
		display := claudeSessionDisplayRow{
			ID: row.SessionID, JobID: row.JobID, Kind: row.Kind, Status: row.ProcessStatus,
			Lifecycle: row.JobState, WaitingFor: row.WaitingFor, CWD: row.CWD,
			source: "claudeSessionsSource", observedAt: report.ObservedAt,
		}
		if row.Kind == "interactive" {
			display.fixtureKey = "claude-timeline:" + report.Source + ":" + row.SessionID
			// Only the declared demo launch supplies a scope. The projected
			// CLI metadata carries no verified scope.
			if row.SessionID == demoClaudeSessionID {
				display.fixtureScope = demoClaudeScope
			}
		}
		rows = append(rows, display)
	}
	rows = append(rows, herdr...)
	return claudeSessionObservation{
		Preview: true, State: state, ObservedAt: report.ObservedAt, cliUnavailable: cliUnavailable && len(rows) > 0,
		Truncated: report.Truncated, Rows: correlateClaudeFixtureRows(rows), fixtureActivity: demoClaudeFixtureActivity,
	}
}

type claudeFixtureScope uint8

type claudeFixtureIdentity struct {
	scope claudeFixtureScope
	id    string
}

func (row claudeSessionDisplayRow) fixtureIdentity() (claudeFixtureIdentity, bool) {
	if row.Kind != "interactive" || row.fixtureScope == 0 || !claudeactivity.IsSessionUUID(row.ID) {
		return claudeFixtureIdentity{}, false
	}
	return claudeFixtureIdentity{scope: row.fixtureScope, id: row.ID}, true
}

func (row claudeSessionDisplayRow) demoWorkName(japanese bool) string {
	id, comparable := row.fixtureIdentity()
	if !comparable || id.scope != demoClaudeScope || id.id != demoClaudeSessionID || row.CWD != demoClaudeSessionCWD {
		return ""
	}
	return demoClaudeSessionName(japanese)
}

func correlateClaudeFixtureRows(observations []claudeSessionDisplayRow) []claudeSessionDisplayRow {
	rows := make([]claudeSessionDisplayRow, 0, len(observations))
	matched := make(map[claudeFixtureIdentity]int)
	for _, row := range observations {
		id, comparable := row.fixtureIdentity()
		if comparable {
			if index, exists := matched[id]; exists {
				rows[index].otherObservations = append(rows[index].otherObservations, claudeStatusObservation{
					status: row.Status, waitingFor: row.WaitingFor, source: row.source, observedAt: row.observedAt, stale: row.stale,
				})
				continue
			}
			matched[id] = len(rows)
			row.fixtureKey = fmt.Sprintf("claude-timeline:%d:%s", id.scope, id.id)
		}
		rows = append(rows, row)
	}
	return rows
}

type claudeFixtureActivity struct {
	scope          claudeFixtureScope
	saved, process []activity.Batch
}

func demoClaudeFixtureActivity(japanese bool) claudeFixtureActivity {
	return claudeFixtureActivity{
		scope:   demoClaudeScope,
		saved:   activityDemoBatches("claude-saved", japanese),
		process: activityDemoBatches("claude-state", japanese),
	}
}

func (fixture claudeFixtureActivity) forRow(row claudeSessionDisplayRow) claudeFixtureActivity {
	id, comparable := row.fixtureIdentity()
	if !comparable || id.scope != fixture.scope {
		return claudeFixtureActivity{}
	}
	return claudeFixtureActivity{
		saved:   claudeActivityForSession(fixture.saved, id.id, "claude_saved"),
		process: claudeActivityForSession(fixture.process, id.id, "fictional"),
	}
}

func claudeActivityForSession(batches []activity.Batch, id, source string) []activity.Batch {
	if len(batches) == 0 {
		return nil
	}
	root := batches[0]
	if root.Availability == activity.Unavailable || root.Session.Parent != nil ||
		root.Session.Tool != "claude" || root.Session.Ref.Kind != "session" || root.Session.Ref.ID != id || root.Session.Ref.Source != source {
		return nil
	}
	// Fixture families supply each parent before its children.
	attached := map[activity.SessionRef]bool{root.Session.Ref: true}
	for _, batch := range batches[1:] {
		session := batch.Session
		if session.Tool != "claude" || session.Parent == nil || !attached[*session.Parent] || attached[session.Ref] {
			return nil
		}
		attached[session.Ref] = true
	}
	return batches
}
