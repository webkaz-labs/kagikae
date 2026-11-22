package overview

import (
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"time"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/activity"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/claudeactivity"
	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/claudemetadata"
)

const (
	demoClaudeSessionID                     = "19bd6470-1727-43e1-b58b-a0c1a1c563a1"
	demoClaudeClearedID                     = "29bd6470-1727-43e1-b58b-a0c1a1c563a1"
	demoClaudeSessionCWD                    = "/code/side-project"
	demoClaudeScope      claudeFixtureScope = 1
)

var demoClaudeProcessStates = [...]string{"busy", "waiting", "idle"}

type claudeFixtureStep uint8

const (
	claudeFixtureInitial claudeFixtureStep = iota
	claudeFixtureStatusChanged
	claudeFixtureCleared
)

type claudeFixtureProcess struct {
	scope     claudeFixtureScope
	pid       int
	startedAt int64
}

var demoClaudeLaunch = claudeFixtureProcess{
	scope: demoClaudeScope, pid: 420,
	startedAt: time.Date(2026, 11, 17, 4, 0, 0, 0, time.UTC).UnixMilli(),
}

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

type claudeFixtureRegistry struct {
	claudemetadata.Report
	firstProcess claudeFixtureProcess
}

func demoClaudeSessions(observedAt time.Time, status, sessionID string, process claudeFixtureProcess) claudeFixtureRegistry {
	interactive := map[string]any{
		"kind": "interactive", "sessionId": sessionID, "pid": process.pid, "startedAt": process.startedAt,
		"cwd": demoClaudeSessionCWD, "status": status, "name": "Fictional session",
	}
	if status == "waiting" {
		interactive["waitingFor"] = "input needed"
	}
	raw, err := json.Marshal([]map[string]any{
		interactive,
		{
			"kind": "background", "id": "job-side", "startedAt": process.startedAt,
			"cwd": "/code/main-app", "state": "working",
		},
	})
	if err != nil {
		return claudeFixtureRegistry{Report: claudemetadata.Report{State: "unavailable"}}
	}
	report, err := claudemetadata.Project(raw, observedAt)
	if err != nil {
		return claudeFixtureRegistry{Report: claudemetadata.Report{State: "unavailable"}}
	}
	registry := claudeFixtureRegistry{Report: report}
	// The fixture's first input is the declared process. Preserve its proof
	// alongside that exact projected row because generic metadata omits the PID.
	if len(report.Rows) > 0 {
		first := report.Rows[0]
		if first.Kind == "interactive" && first.SessionID == sessionID && first.StartedAt.UnixMilli() == process.startedAt {
			registry.firstProcess = process
		}
	}
	return registry
}

func demoClaudeSessionView() claudeSessionObservation {
	return demoClaudeSessionViewAt(claudeFixtureInitial, demoClaudeLaunch)
}

func demoClaudeSessionViewAt(step claudeFixtureStep, process claudeFixtureProcess) claudeSessionObservation {
	initial := len(demoClaudeProcessStates) - 1
	status, sessionID := demoClaudeProcessStates[initial], demoClaudeSessionID
	switch step {
	case claudeFixtureStatusChanged:
		status = "waiting"
	case claudeFixtureCleared:
		status, sessionID = "busy", demoClaudeClearedID
	}
	report := demoClaudeSessions(demoClaudeObservedAt(initial+int(step)), status, sessionID, process)
	herdr := claudeSessionDisplayRow{
		ID: demoClaudeSessionID, Kind: "interactive", Status: "waiting", WaitingFor: "permission prompt", CWD: demoClaudeSessionCWD,
		fixtureScope: demoClaudeScope, fixtureKey: "claude-timeline:fixture-herdr",
		source: "claudeHerdrFixtureSource", observedAt: demoClaudeObservedAt(initial).Add(-time.Minute), stale: true,
	}
	if step == claudeFixtureCleared {
		// The stale pane report no longer supplies a binding to current activity.
		herdr.fixtureScope, herdr.fixtureKey = 0, ""
	}
	observations := claudeFixtureSessionView(report, []claudeSessionDisplayRow{herdr})
	if step == claudeFixtureStatusChanged {
		observations.fixtureActivity = func(japanese bool) claudeFixtureActivity {
			states := append(slices.Clone(demoClaudeProcessStates[:]), status)
			return demoClaudeFixtureActivityForStates(japanese, states)
		}
	}
	return observations
}

func claudeFixtureSessionView(report claudeFixtureRegistry, herdr []claudeSessionDisplayRow) claudeSessionObservation {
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
	for i, row := range registry {
		display := claudeSessionDisplayRow{
			ID: row.SessionID, JobID: row.JobID, Kind: row.Kind, Status: row.ProcessStatus,
			Lifecycle: row.JobState, WaitingFor: row.WaitingFor, CWD: row.CWD,
			source: "claudeSessionsSource", observedAt: report.ObservedAt,
		}
		if row.Kind == "interactive" {
			display.fixtureKey = "claude-timeline:" + report.Source + ":" + row.SessionID
			if i == 0 {
				display.fixtureScope = report.firstProcess.scope
				display.fixtureProcess = report.firstProcess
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
	processLaunch  claudeFixtureProcess
	saved, process []activity.Batch
}

func demoClaudeFixtureActivity(japanese bool) claudeFixtureActivity {
	return demoClaudeFixtureActivityForStates(japanese, demoClaudeProcessStates[:])
}

func demoClaudeFixtureActivityForStates(japanese bool, states []string) claudeFixtureActivity {
	return claudeFixtureActivity{
		scope:         demoClaudeScope,
		processLaunch: demoClaudeLaunch,
		saved:         activityDemoBatches("claude-saved", japanese),
		process:       demoClaudeProcessActivity(japanese, states),
	}
}

func (fixture claudeFixtureActivity) forRow(row claudeSessionDisplayRow) claudeFixtureActivity {
	id, comparable := row.fixtureIdentity()
	if !comparable || id.scope != fixture.scope {
		return claudeFixtureActivity{}
	}
	bound := claudeFixtureActivity{saved: claudeActivityForSession(fixture.saved, id.id, "claude_saved")}
	if fixture.processLaunch.pid != 0 && fixture.processLaunch == row.fixtureProcess {
		bound.process = claudeActivityForSession(fixture.process, id.id, "fictional")
	}
	return bound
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
