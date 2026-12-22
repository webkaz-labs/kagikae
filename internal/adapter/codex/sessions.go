package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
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
	// unsupported is whether the server lacks a method the observation needs.
	unsupported bool
	// listed is whether the first page of loaded threads was read.
	listed bool
	// activeTurns is the server's own count of running turns, when read
	// (sessionRead.countTurns).
	activeTurns *uint64
	State       string    `json:"state"`
	ObservedAt  time.Time `json:"observed_at"`
	Truncated   bool      `json:"truncated"`
	Sessions    []Session `json:"sessions"`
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

	// The turn check of a shared switch reads more than kae sessions, because a
	// thread it leaves out stops the switch (docs/SECURITY.md § Active Codex
	// turns before a shared switch). Its page size is sessionThreadLimit.
	turnCheckTimeout     = 3 * time.Second
	turnCheckTotalLimit  = 8 << 20
	turnCheckThreadLimit = 512
	turnCheckPageLimit   = 16
)

// sessionRead is what one observation reads and how far.
type sessionRead struct {
	timeout                    time.Duration
	totalLimit, threads, pages int
	includeParents             bool
	project                    func(raw []byte, want string) (Session, bool)
	// turnsFor selects the threads whose recent turns are read, each after its
	// status or, with countTurns, after the count; nil reads none.
	turnsFor func(Session) bool
	// stop ends the observation early once a row settles it; nil reads all.
	stop func(Session) bool
	// countTurns declares experimentalApi and, after the threads, reads the
	// server's count of running turns, unless stop ended the observation. The
	// turns are then read only without a usable count.
	countTurns bool
}

// listSessions is the read of kae sessions and session adoption.
func listSessions(includeParents bool, turnsFor func(Session) bool) sessionRead {
	return sessionRead{
		timeout: sessionTimeout, totalLimit: sessionTotalLimit, threads: sessionThreadLimit, pages: sessionPageLimit,
		includeParents: includeParents, project: projectSession, turnsFor: turnsFor,
	}
}

// checkTurns is the read of the turn check.
func checkTurns() sessionRead {
	return sessionRead{
		timeout: turnCheckTimeout, totalLimit: turnCheckTotalLimit, threads: turnCheckThreadLimit, pages: turnCheckPageLimit,
		project:    projectTurnStatus,
		turnsFor:   func(s Session) bool { return s.Status == constants.SessionSystemError },
		stop:       activeSession,
		countTurns: true,
	}
}

func activeSession(s Session) bool { return s.Status == constants.SessionActive }

const sessionObserverClientName = "kagikae_session_observer"

var errSessionShape = errors.New("invalid session metadata")

// errSessionUnsupported is a request the server answered with "method not
// found".
var errSessionUnsupported = fmt.Errorf("%w: method not found", errSessionShape)

// errSessionRefused is a request the server answered with any other error than
// "method not found" and "invalid request", which can pass: an overloaded server
// answers -32001.
var errSessionRefused = fmt.Errorf("%w: request refused", errSessionShape)

// ObserveSessions only observes an already-verified socket. It never resolves a
// credential, runs a subprocess, loads/resumes a thread, or retries a request.
func ObserveSessions(ctx context.Context, dial wsrpc.Dialer, socket, version string, now time.Time, includeParents bool) SessionObservation {
	return observeSessions(ctx, dial, socket, version, now, listSessions(includeParents, nil))
}

// ObserveSessionsWithTurns is ObserveSessions that also reads each listed
// thread's most recent turns with thread/turns/list (itemsView "notLoaded",
// newest first, at most four) on the same connection, for session adoption.
// A thread whose turns cannot be read keeps TurnsRead false; that does not
// change the observation's state.
func ObserveSessionsWithTurns(ctx context.Context, dial wsrpc.Dialer, socket, version string, now time.Time, includeParents bool) SessionObservation {
	return observeSessions(ctx, dial, socket, version, now, listSessions(includeParents, func(Session) bool { return true }))
}

func observeSessions(ctx context.Context, dial wsrpc.Dialer, socket, version string, now time.Time, read sessionRead) SessionObservation {
	report := EmptySessions(now)
	ctx, cancel := context.WithTimeout(ctx, read.timeout)
	defer cancel()
	var parentClaims map[string]string
	if read.includeParents {
		parentClaims = make(map[string]string)
	}
	err := wsrpc.Sequential(ctx, dial, socket, sessionMessageLimit, read.totalLimit, func(ex *wsrpc.Exchange) error {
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
				if json.Unmarshal(reply.Error, &code) == nil {
					switch code.Code {
					case -32601:
						return response{}, errSessionUnsupported
					case -32600:
						// Upstream's answer to a method it does not know, and to
						// parameters it does not accept.
						return response{}, errSessionShape
					}
				}
				return response{}, errSessionRefused
			}
			if len(reply.Result) == 0 || string(reply.Result) == "null" {
				return response{}, errSessionShape
			}
			parentValid := read.includeParents && method == "thread/read" && exactSessionReadReply(msg, id-1)
			return response{result: reply.Result, parentValid: parentValid}, nil
		}
		type clientInfo struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		}
		type capabilities struct {
			ExperimentalAPI bool `json:"experimentalApi"`
		}
		params := struct {
			ClientInfo   clientInfo    `json:"clientInfo"`
			Capabilities *capabilities `json:"capabilities,omitempty"`
		}{ClientInfo: clientInfo{sessionObserverClientName, version}}
		if read.countTurns {
			params.Capabilities = &capabilities{ExperimentalAPI: true}
		}
		init, err := call("initialize", params, nil)
		if err != nil {
			return err
		}
		report.originated = adapter.ClientOriginated(init.result, sessionObserverClientName)
		var initialized struct{}
		if json.Unmarshal(init.result, &initialized) != nil {
			return errSessionShape
		}
		readTurns := func(row *Session) error {
			raw, err := call("thread/turns/list", struct {
				ThreadID      string `json:"threadId"`
				ItemsView     string `json:"itemsView"`
				SortDirection string `json:"sortDirection"`
				Limit         int    `json:"limit"`
			}{row.ThreadID, "notLoaded", "desc", sessionTurnLimit}, nil)
			if err == nil {
				row.Turns, row.TurnsRead = projectTurns(raw.result)
			}
			return err
		}
		before := [][]byte{[]byte(`{"jsonrpc":"2.0","method":"initialized"}`)}
		readThreads := func() error {
			cursor := ""
			cursors := map[string]bool{}
			seen := map[string]bool{}
			for page := 0; page < read.pages; page++ {
				params := struct {
					Limit  int    `json:"limit"`
					Cursor string `json:"cursor,omitempty"`
				}{sessionThreadLimit, cursor}
				raw, err := call("thread/loaded/list", params, before)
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
				report.listed = true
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
					if len(report.Sessions) == read.threads {
						report.Truncated = true
						break
					}
					seen[thread] = true
					row := Session{ThreadID: thread, Status: constants.SessionUnknown, ActiveFlags: []string{}}
					metadata, readErr := call("thread/read", struct {
						ThreadID     string `json:"threadId"`
						IncludeTurns bool   `json:"includeTurns"`
					}{thread, false}, nil)
					if readErr != nil {
						report.State = constants.SessionPartial
					} else if projected, ok := read.project(metadata.result, thread); ok {
						row = projected
						if metadata.parentValid {
							if parent, valid := suppliedParentThreadID(metadata.result, thread); valid {
								parentClaims[thread] = parent
							}
						}
					} else {
						report.State = constants.SessionPartial
					}
					if readErr == nil && !read.countTurns && read.turnsFor != nil && read.turnsFor(row) {
						// A turn read the server does not support or answers badly
						// leaves this row's turns unread, not the observation.
						if turnsErr := readTurns(&row); turnsErr != nil && (ctx.Err() != nil || !errors.Is(turnsErr, errSessionShape)) {
							report.Sessions = append(report.Sessions, row)
							return turnsErr
						}
					}
					report.Sessions = append(report.Sessions, row)
					if readErr != nil && (errors.Is(readErr, errSessionUnsupported) || ctx.Err() != nil || !errors.Is(readErr, errSessionShape)) {
						return readErr
					}
					if read.stop != nil && read.stop(row) {
						return nil
					}
				}
				if list.Cursor == nil || *list.Cursor == "" {
					return nil
				}
				cursor = *list.Cursor
				if report.Truncated || len(report.Sessions) == read.threads || page+1 == read.pages || len(cursor) > sessionCursorLimit || !safeSessionText(cursor) || cursors[cursor] {
					report.Truncated = true
					return nil
				}
				cursors[cursor] = true
			}
			return nil
		}
		err = readThreads()
		stopped := read.stop != nil && slices.ContainsFunc(report.Sessions, read.stop)
		if !read.countTurns || stopped || err != nil && !errors.Is(err, errSessionShape) {
			return err
		}
		readCount := func() (*uint64, error) {
			diagnostics, err := call("server/diagnostics", struct{}{}, nil)
			if err != nil {
				return nil, err
			}
			return projectActiveTurns(diagnostics.result)
		}
		// The count is always the last thing read of a server that gives one, so that
		// a turn that began while anything else was read counts. An answer without a
		// usable count leaves the verdict to the threads; a refusal that can pass
		// leaves the observation unreadable, for the next one to count.
		count, countErr := readCount()
		if errors.Is(countErr, errSessionRefused) || countErr != nil && !errors.Is(countErr, errSessionShape) {
			return countErr
		}
		report.activeTurns = count
		if err != nil || count != nil || read.turnsFor == nil {
			return err
		}
		turnsRead := false
		for i := range report.Sessions {
			if row := &report.Sessions[i]; read.turnsFor(*row) {
				if err := readTurns(row); err != nil {
					// Without this thread's turns the threads show nothing.
					return err
				}
				turnsRead = true
			}
		}
		if !turnsRead || countErr != nil {
			return nil
		}
		// The gauge was only missing: the server's first turn can have begun since,
		// also in a thread already read as idle.
		count, err = readCount()
		if errors.Is(err, errSessionShape) {
			return errSessionShape // unreadable, but not for lack of a needed method
		}
		if err == nil && count != nil && *count > 0 {
			report.activeTurns = count
		}
		return err
	})
	// The error is that of a method the observation needs, or of the connection.
	report.unsupported = errors.Is(err, errSessionUnsupported)
	if err != nil {
		switch {
		case report.unsupported && !report.listed:
			report.State = constants.SessionUnsupported
		case report.listed:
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

// TurnObservation is the verdict of one turn check; no thread metadata leaves it.
type TurnObservation struct {
	// Active is whether the server counts a running turn or a thread was read as
	// active. It is Verified whatever else could not be read.
	Active bool
	// Verified is false when nothing shows a running turn and the reads do not
	// show that none runs.
	Verified bool
	// Unsupported is whether the server lacks a method the thread reads need, so
	// that another observation cannot help an unverified one.
	Unsupported bool
	// Originated is whether the check set the server's client name.
	Originated bool
}

// ObserveRunningTurns makes one bounded read of the managed server's threads and
// its count of running turns. It stops at the first active thread. A count
// decides over threads that could not be read; without one, every thread must
// be read as stopped.
func ObserveRunningTurns(ctx context.Context, dial wsrpc.Dialer, socket, version string) TurnObservation {
	observed := observeSessions(ctx, dial, socket, version, time.Time{}, checkTurns())
	verdict := TurnObservation{Unsupported: observed.unsupported, Originated: observed.originated}
	count := observed.activeTurns
	switch {
	case slices.ContainsFunc(observed.Sessions, activeSession), count != nil && *count > 0:
		verdict.Active, verdict.Verified = true, true
	case count != nil:
		verdict.Verified = observed.listed
	default:
		verdict.Verified = observed.State == constants.SessionAvailable &&
			!slices.ContainsFunc(observed.Sessions, func(s Session) bool { return !stoppedSession(s) })
	}
	return verdict
}

// activeTurnsGauge is upstream's process-wide count of running turns. The server
// lists it only once a first turn has started.
const activeTurnsGauge = "core.turns.active"

// projectActiveTurns keeps that count of a server/diagnostics result, nil when it
// is absent. One named twice or not a non-negative integer is an error.
func projectActiveTurns(raw []byte) (*uint64, error) {
	var doc struct {
		Gauges []struct {
			Name  string          `json:"name"`
			Value json.RawMessage `json:"value"`
		} `json:"gauges"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return nil, errSessionShape
	}
	var count *uint64
	for _, gauge := range doc.Gauges {
		if gauge.Name != activeTurnsGauge {
			continue
		}
		value, err := strconv.ParseUint(string(gauge.Value), 10, 64)
		if err != nil || count != nil {
			return nil, errSessionShape
		}
		count = &value
	}
	return count, nil
}

// stoppedSession reports whether a thread's status proves that no turn of it
// runs or waits.
func stoppedSession(session Session) bool {
	switch session.Status {
	case constants.SessionIdle, constants.SessionNotLoaded:
		// Upstream reports these only when no turn runs or waits.
		return true
	case constants.SessionSystemError:
		// An error event during a turn also sets this status, and upstream
		// does not lift it back to active. Only a newest turn that
		// thread/turns/list reports as finished shows that nothing runs.
		return latestTurnFinished(session.Turns, session.TurnsRead)
	}
	return false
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
	row := Session{ThreadID: want, ActiveFlags: []string{}}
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
	row.Status = sessionStatusOf(*t.Status.Type)
	if row.Status == constants.SessionActive {
		if t.Status.Flags == nil {
			return Session{}, false
		}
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

// projectTurnStatus is the turn check's projection: the thread ID, which must be
// want, and the status type. The other fields decide nothing there, so an
// invalid working directory, session ID or active flag does not hide a status.
func projectTurnStatus(raw []byte, want string) (Session, bool) {
	var doc struct {
		Thread *struct {
			ID     string `json:"id"`
			Status *struct {
				Type *string `json:"type"`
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
	return Session{ThreadID: want, Status: sessionStatusOf(*t.Status.Type), ActiveFlags: []string{}}, true
}

// sessionStatusOf maps an upstream thread status type to kae's token.
func sessionStatusOf(kind string) string {
	switch kind {
	case "idle":
		return constants.SessionIdle
	case "notLoaded":
		return constants.SessionNotLoaded
	case "systemError":
		return constants.SessionSystemError
	case "active":
		return constants.SessionActive
	}
	return constants.SessionUnknown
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
