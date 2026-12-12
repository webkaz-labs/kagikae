package codex

import (
	"context"
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

// HerdrSessionObservation keeps caller-pane metadata distinct from server threads.
type HerdrSessionObservation struct {
	State      string
	ObservedAt time.Time
	Sessions   []HerdrSession
}

type HerdrSessionReference struct {
	Source string `json:"source"`
	Agent  string `json:"agent"`
	Kind   string `json:"kind"`
	Value  string `json:"value"`
}

type HerdrSession struct {
	SessionRef  HerdrSessionReference `json:"session_ref"`
	HerdrStatus string                `json:"herdr_status"`
	CWD         string                `json:"cwd,omitempty"`
}

func EmptyHerdrSessions(now time.Time) HerdrSessionObservation {
	return HerdrSessionObservation{State: constants.SessionUnavailable, ObservedAt: now.UTC(), Sessions: []HerdrSession{}}
}

// HerdrCallerContext refuses default-server or focused-pane discovery before IO.
// The command layer still checks the returned socket's type and ownership.
func HerdrCallerContext(getenv func(string) string) (expectedID, socket string, ok bool) {
	if getenv("HERDR_ENV") != "1" {
		return "", "", false
	}
	pane := getenv("HERDR_PANE_ID")
	if len(pane) == 0 || len(pane) > 128 || !safeSessionID(strings.ReplaceAll(pane, ":", "-")) {
		return "", "", false
	}
	expectedID, socket = getenv("CODEX_SESSION_ID"), getenv("HERDR_SOCKET_PATH")
	if !safeSessionID(expectedID) || !adapter.ValidSessionPath(socket) {
		return "", "", false
	}
	return expectedID, socket, true
}

// ObserveHerdrSessions receives only an already-checked inherited caller context.
// The exact expected ID prevents a replacement pane occupant satisfying the read.
func ObserveHerdrSessions(ctx context.Context, query func(ctx context.Context, dir, name string, args ...string) (string, int), expectedID string, now time.Time) HerdrSessionObservation {
	report := EmptyHerdrSessions(now)
	if !safeSessionID(expectedID) || ctx.Err() != nil {
		return report
	}
	ctx, cancel := context.WithTimeout(ctx, sessionTimeout)
	defer cancel()
	raw, code := query(ctx, runner.WorkingDir(), "herdr", "pane", "current", "--current")
	if code != 0 || ctx.Err() != nil || len(raw) > runner.QueryMaxOutput || !utf8.ValidString(raw) {
		return report
	}
	var reply struct {
		Result *struct {
			Type string `json:"type"`
			Pane *struct {
				Agent        string                 `json:"agent"`
				AgentSession *HerdrSessionReference `json:"agent_session"`
				Status       *string                `json:"agent_status"`
				CWD          *string                `json:"cwd"`
			} `json:"pane"`
		} `json:"result"`
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal([]byte(raw), &reply) != nil || reply.Result == nil || reply.Result.Type != "pane_current" || reply.Result.Pane == nil || len(reply.Error) != 0 && string(reply.Error) != "null" {
		return report
	}
	pane := reply.Result.Pane
	ref := pane.AgentSession
	if pane.Agent != constants.ToolCodex || ref == nil || ref.Source != constants.SessionRefHerdrCodex || ref.Agent != constants.ToolCodex || ref.Kind != constants.SessionRefID || ref.Value != expectedID || pane.Status == nil || len(*pane.Status) == 0 || len(*pane.Status) > 128 || !safeSessionText(*pane.Status) {
		return report
	}
	row := HerdrSession{SessionRef: *ref, HerdrStatus: *pane.Status}
	if pane.CWD != nil {
		if !adapter.ValidSessionPath(*pane.CWD) {
			return report
		}
		row.CWD = *pane.CWD
	}
	report.State = constants.SessionAvailable
	switch row.HerdrStatus {
	case constants.SessionIdle, constants.HerdrWorking, constants.HerdrBlocked, constants.HerdrDone, constants.SessionUnknown:
	default:
		row.HerdrStatus = constants.SessionUnknown
		report.State = constants.SessionPartial
	}
	report.Sessions = append(report.Sessions, row)
	return report
}
