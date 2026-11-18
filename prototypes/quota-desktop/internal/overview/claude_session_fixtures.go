package overview

import (
	"encoding/json"
	"time"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/claudemetadata"
)

func demoClaudeSessions(observedAt time.Time, status string) claudemetadata.Report {
	startedAt := time.Date(2026, 11, 17, 4, 0, 0, 0, time.UTC).UnixMilli()
	interactive := map[string]any{
		"kind": "interactive", "sessionId": "session-main", "pid": 420, "startedAt": startedAt,
		"cwd": "/code/side-project", "status": status, "name": "Fictional session",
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

func demoClaudeSessionView(observedAt time.Time) claudeSessionObservation {
	report := demoClaudeSessions(observedAt, "waiting")
	rows := make([]claudeSessionDisplayRow, 0, len(report.Rows))
	for _, row := range report.Rows {
		rows = append(rows, claudeSessionDisplayRow{
			ID: row.SessionID, JobID: row.JobID, Kind: row.Kind, Status: row.ProcessStatus,
			Lifecycle: row.JobState, WaitingFor: row.WaitingFor, CWD: row.CWD,
		})
	}
	return claudeSessionObservation{Preview: true, State: report.State, ObservedAt: report.ObservedAt, Truncated: report.Truncated, Rows: rows}
}
