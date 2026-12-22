package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
	"github.com/webkaz-labs/kagikae/internal/wsrpc"
)

// SessionObservation is the managed server's allowlisted session metadata.
type SessionObservation struct {
	originated bool
	State      string    `json:"state"`
	ObservedAt time.Time `json:"observed_at"`
	Truncated  bool      `json:"truncated"`
	Sessions   []Session `json:"sessions"`
}

// Session is an allowlisted metadata projection; it never holds titles or previews.
type Session struct {
	ParentThreadID string                    `json:"parent_thread_id,omitempty"`
	ThreadID       string                    `json:"thread_id"`
	SessionID      string                    `json:"session_id,omitempty"`
	Status         string                    `json:"status"`
	ActiveFlags    reportschema.List[string] `json:"active_flags"`
	CWD            string                    `json:"cwd,omitempty"`
	// Turns are the thread's most recent turns when the observation read them
	// (ObserveSessionsWithTurns), status and seconds only; TurnsRead is false
	// when they were not read. Neither is printed.
	Turns     []SessionTurn `json:"-"`
	TurnsRead bool          `json:"-"`
}

// SessionTurn is the projection of one thread/turns/list turn: its status
// (completed, interrupted, failed, inProgress, or "" for anything else) and
// its start and completion in Unix seconds, 0 when absent. Items, previews and
// errors are discarded.
type SessionTurn struct {
	Status      string
	StartedAt   int64
	CompletedAt int64
}

// EmptySessions is an unavailable observation, rather than an empty healthy list.
func EmptySessions(now time.Time) SessionObservation {
	return SessionObservation{State: constants.SessionUnavailable, ObservedAt: now.UTC(), Sessions: []Session{}}
}

const (
	sessionTimeout      = 2 * time.Second
	sessionMessageLimit = 1 << 20
	sessionTotalLimit   = 2 << 20
	sessionThreadLimit  = 32
	sessionPageLimit    = 4
	sessionCursorLimit  = 4096
	// sessionTurnLimit is the thread/turns/list page size (docs/SECURITY.md
	// § Existing Codex session observation).
	sessionTurnLimit = 4
)

const sessionObserverClientName = "kagikae_session_observer"

var errSessionShape = errors.New("invalid session metadata")

// errSessionUnsupported is a request the server answered with "method not
// found".
var errSessionUnsupported = fmt.Errorf("%w: method not found", errSessionShape)

// ObserveSessions only observes an already-verified socket. It never resolves a
// credential, runs a subprocess, loads/resumes a thread, or retries a request.
func ObserveSessions(ctx context.Context, dial wsrpc.Dialer, socket, version string, now time.Time, includeParents bool) SessionObservation {
	return observeSessions(ctx, dial, socket, version, now, includeParents, nil)
}

// ObserveSessionsWithTurns is ObserveSessions that also reads each listed
// thread's most recent turns with thread/turns/list (itemsView "notLoaded",
// newest first, at most four) on the same connection, for session adoption.
// A thread whose turns cannot be read keeps TurnsRead false; that does not
// change the observation's state.
func ObserveSessionsWithTurns(ctx context.Context, dial wsrpc.Dialer, socket, version string, now time.Time, includeParents bool) SessionObservation {
	return observeSessions(ctx, dial, socket, version, now, includeParents, func(Session) bool { return true })
}

func observeSessions(ctx context.Context, dial wsrpc.Dialer, socket, version string, now time.Time, includeParents bool, turnsFor func(Session) bool) SessionObservation {
	report := EmptySessions(now)
	ctx, cancel := context.WithTimeout(ctx, sessionTimeout)
	defer cancel()
	unsupported := false
	listed := false
	var parentClaims map[string]string
	if includeParents {
		parentClaims = make(map[string]string)
	}
	err := wsrpc.Sequential(ctx, dial, socket, sessionMessageLimit, sessionTotalLimit, func(ex *wsrpc.Exchange) error {
		type response struct {
			result      json.RawMessage
			parentValid bool
		}
		id := 1
		call := func(method string, params any, before [][]byte) (response, error) {
			req, err := json.Marshal(struct {
				JSONRPC string `json:"jsonrpc"`
				ID      int    `json:"id"`
				Method  string `json:"method"`
				Params  any    `json:"params"`
			}{"2.0", id, method, params})
			if err != nil {
				return response{}, errSessionShape
			}
			msg, err := ex.Call(append(before, req), id)
			id++
			if err != nil {
				return response{}, err
			}
			var reply struct {
				Result json.RawMessage `json:"result"`
				Error  json.RawMessage `json:"error"`
			}
			if json.Unmarshal(msg, &reply) != nil {
				return response{}, errSessionShape
			}
			if len(reply.Error) > 0 && string(reply.Error) != "null" {
				var code struct {
					Code int `json:"code"`
				}
				if json.Unmarshal(reply.Error, &code) == nil && code.Code == -32601 {
					return response{}, errSessionUnsupported
				}
				return response{}, errSessionShape
			}
			if len(reply.Result) == 0 || string(reply.Result) == "null" {
				return response{}, errSessionShape
			}
			parentValid := includeParents && method == "thread/read" && exactSessionReadReply(msg, id-1)
			return response{result: reply.Result, parentValid: parentValid}, nil
		}
		// required is call for the methods an observation needs: a server
		// without one does not support session observation.
		required := func(method string, params any, before [][]byte) (response, error) {
			r, err := call(method, params, before)
			if errors.Is(err, errSessionUnsupported) {
				unsupported = true
			}
			return r, err
		}
		init, err := required("initialize", struct {
			ClientInfo struct {
				Name    string `json:"name"`
				Version string `json:"version"`
			} `json:"clientInfo"`
		}{struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		}{sessionObserverClientName, version}}, nil)
		if err != nil {
			return err
		}
		report.originated = adapter.ClientOriginated(init.result, sessionObserverClientName)
		var initialized struct{}
		if json.Unmarshal(init.result, &initialized) != nil {
			return errSessionShape
		}
		before := [][]byte{[]byte(`{"jsonrpc":"2.0","method":"initialized"}`)}
		cursor := ""
		cursors := map[string]bool{}
		seen := map[string]bool{}
		for page := 0; page < sessionPageLimit; page++ {
			params := struct {
				Limit  int    `json:"limit"`
				Cursor string `json:"cursor,omitempty"`
			}{sessionThreadLimit, cursor}
			raw, err := required("thread/loaded/list", params, before)
			before = nil
			if err != nil {
				return err
			}
			var list struct {
				Data   *[]string `json:"data"`
				Cursor *string   `json:"nextCursor"`
			}
			if json.Unmarshal(raw.result, &list) != nil || list.Data == nil {
				return errSessionShape
			}
			listed = true
			if report.State != constants.SessionPartial {
				report.State = constants.SessionAvailable
			}
			for _, thread := range *list.Data {
				if !safeSessionID(thread) {
					report.State = constants.SessionPartial
					continue
				}
				if seen[thread] {
					continue
				}
				if len(report.Sessions) == sessionThreadLimit {
					report.Truncated = true
					break
				}
				seen[thread] = true
				row := Session{ThreadID: thread, Status: constants.SessionUnknown, ActiveFlags: []string{}}
				metadata, readErr := required("thread/read", struct {
					ThreadID     string `json:"threadId"`
					IncludeTurns bool   `json:"includeTurns"`
				}{thread, false}, nil)
				if readErr != nil {
					report.State = constants.SessionPartial
				} else if projected, ok := projectSession(metadata.result, thread); ok {
					row = projected
					if metadata.parentValid {
						if parent, valid := suppliedParentThreadID(metadata.result, thread); valid {
							parentClaims[thread] = parent
						}
					}
				} else {
					report.State = constants.SessionPartial
				}
				if readErr == nil && turnsFor != nil && turnsFor(row) {
					// A turn read the server does not support or answers badly
					// leaves this row's turns unread, not the observation.
					raw, turnsErr := call("thread/turns/list", struct {
						ThreadID      string `json:"threadId"`
						ItemsView     string `json:"itemsView"`
						SortDirection string `json:"sortDirection"`
						Limit         int    `json:"limit"`
					}{thread, "notLoaded", "desc", sessionTurnLimit}, nil)
					if turnsErr == nil {
						row.Turns, row.TurnsRead = projectTurns(raw.result)
					} else if ctx.Err() != nil || !errors.Is(turnsErr, errSessionShape) {
						report.Sessions = append(report.Sessions, row)
						return turnsErr
					}
				}
				report.Sessions = append(report.Sessions, row)
				if readErr != nil && (unsupported || ctx.Err() != nil || !errors.Is(readErr, errSessionShape)) {
					return readErr
				}
			}
			if list.Cursor == nil || *list.Cursor == "" {
				return nil
			}
			cursor = *list.Cursor
			if report.Truncated || len(report.Sessions) == sessionThreadLimit || page+1 == sessionPageLimit || len(cursor) > sessionCursorLimit || !safeSessionText(cursor) || cursors[cursor] {
				report.Truncated = true
				return nil
			}
			cursors[cursor] = true
		}
		return nil
	})
	if err != nil {
		switch {
		case unsupported && !listed:
			report.State = constants.SessionUnsupported
		case listed:
			report.State = constants.SessionPartial
		default:
			report.State = constants.SessionUnavailable
		}
	}
	if report.Truncated {
		report.State = constants.SessionPartial
	}
	if parentClaims != nil {
		for i := range report.Sessions {
			row := &report.Sessions[i]
			row.ParentThreadID = observedParentThreadID(row.ThreadID, parentClaims)
		}
	}
	slices.SortFunc(report.Sessions, func(a, b Session) int { return strings.Compare(a.ThreadID, b.ThreadID) })
	return report
}

// ObserveRunningTurns reports whether a complete, bounded managed-session read
// found active work. Statuses alone leave this function.
func ObserveRunningTurns(ctx context.Context, dial wsrpc.Dialer, socket, version string) (active, verified, originated bool) {
	observed := observeSessions(ctx, dial, socket, version, time.Time{}, false, func(s Session) bool { return s.Status == constants.SessionSystemError })
	if observed.State != constants.SessionAvailable || observed.Truncated {
		return false, false, observed.originated
	}
	for _, session := range observed.Sessions {
		switch session.Status {
		case constants.SessionActive:
			active = true
		case constants.SessionIdle, constants.SessionNotLoaded:
			// Upstream reports these only when no turn runs or waits.
		case constants.SessionSystemError:
			// An error event during a turn also sets this status, and upstream
			// does not lift it back to active. Only a newest turn that
			// thread/turns/list reports as finished shows that nothing runs.
			if !latestTurnFinished(session.Turns, session.TurnsRead) {
				return false, false, observed.originated
			}
		default:
			return false, false, observed.originated
		}
	}
	return active, true, observed.originated
}

// latestTurnFinished reports whether a read turn list proves its newest turn
// (the list is newest first) is no longer running. An empty or unread list
// proves nothing. Neither does a status without a completion time: upstream
// returns a turn that still runs in a systemError thread as interrupted, with
// no completedAt.
func latestTurnFinished(turns []SessionTurn, read bool) bool {
	if !read || len(turns) == 0 {
		return false
	}
	switch turns[0].Status {
	case "completed", "interrupted", "failed":
		return turns[0].CompletedAt > 0
	}
	return false
}

func safeSessionID(id string) bool {
	if len(id) == 0 || len(id) > 128 {
		return false
	}
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
		default:
			return false
		}
	}
	return true
}

func safeSessionText(value string) bool {
	return utf8.ValidString(value) && !strings.ContainsFunc(value, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) })
}

func projectSession(raw []byte, want string) (Session, bool) {
	var doc struct {
		Thread *struct {
			ID        string  `json:"id"`
			SessionID *string `json:"sessionId"`
			CWD       *string `json:"cwd"`
			Status    *struct {
				Type  *string   `json:"type"`
				Flags *[]string `json:"activeFlags"`
			} `json:"status"`
		} `json:"thread"`
	}
	if !utf8.Valid(raw) || json.Unmarshal(raw, &doc) != nil || doc.Thread == nil {
		return Session{}, false
	}
	t := doc.Thread
	if t.ID != want || t.Status == nil || t.Status.Type == nil {
		return Session{}, false
	}
	row := Session{ThreadID: want, Status: constants.SessionUnknown, ActiveFlags: []string{}}
	if t.SessionID != nil {
		if !safeSessionID(*t.SessionID) {
			return Session{}, false
		}
		row.SessionID = *t.SessionID
	}
	if t.CWD != nil {
		if !adapter.ValidSessionPath(*t.CWD) {
			return Session{}, false
		}
		row.CWD = *t.CWD
	}
	switch *t.Status.Type {
	case "idle":
		row.Status = constants.SessionIdle
	case "notLoaded":
		row.Status = constants.SessionNotLoaded
	case "systemError":
		row.Status = constants.SessionSystemError
	case "active":
		if t.Status.Flags == nil {
			return Session{}, false
		}
		row.Status = constants.SessionActive
		for _, flag := range *t.Status.Flags {
			var value string
			switch flag {
			case "waitingOnApproval":
				value = constants.SessionWaitingApproval
			case "waitingOnUserInput":
				value = constants.SessionWaitingInput
			default:
				row.Status = constants.SessionUnknown
				row.ActiveFlags = []string{}
				return row, true
			}
			if !slices.Contains(row.ActiveFlags, value) {
				row.ActiveFlags = append(row.ActiveFlags, value)
			}
		}
		slices.Sort(row.ActiveFlags)
	}
	return row, true
}

// projectTurns keeps status and seconds of at most sessionTurnLimit turns of a
// thread/turns/list result. ok is false for a result without a data array or
// with an entry that is not a turn object.
func projectTurns(raw []byte) ([]SessionTurn, bool) {
	var doc struct {
		Data *[]struct {
			Status      *string `json:"status"`
			StartedAt   *int64  `json:"startedAt"`
			CompletedAt *int64  `json:"completedAt"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &doc) != nil || doc.Data == nil || len(*doc.Data) > sessionTurnLimit {
		return nil, false
	}
	turns := make([]SessionTurn, 0, len(*doc.Data))
	for _, t := range *doc.Data {
		if t.Status == nil {
			return nil, false
		}
		turn := SessionTurn{}
		switch *t.Status {
		case "completed", "interrupted", "failed", "inProgress":
			turn.Status = *t.Status
		}
		if t.StartedAt != nil && *t.StartedAt > 0 {
			turn.StartedAt = *t.StartedAt
		}
		if t.CompletedAt != nil && *t.CompletedAt > 0 {
			turn.CompletedAt = *t.CompletedAt
		}
		turns = append(turns, turn)
	}
	return turns, true
}
