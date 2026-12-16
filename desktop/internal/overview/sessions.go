package overview

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"slices"
	"time"
	"unicode/utf8"
)

const (
	sessionSourceManaged = "managed_server"
	sessionSourceHerdr   = "herdr"
	sessionWaitFreshness = time.Minute
	// sessionRowLimit bounds an observation of either tool.
	sessionRowLimit = 32
)

type sessionRow struct {
	ThreadID       string       `json:"thread_id"`
	ParentThreadID string       `json:"parent_thread_id,omitempty"`
	SessionID      *string      `json:"session_id,omitempty"`
	Status         string       `json:"status"`
	ActiveFlags    []string     `json:"active_flags"`
	CWD            *string      `json:"cwd,omitempty"`
	Adoption       *adoptionRow `json:"adoption,omitempty"`
}

type sessionReport struct {
	Schema     int              `json:"schema_version"`
	Tool       string           `json:"tool"`
	Source     string           `json:"source"`
	Scope      string           `json:"scope"`
	State      string           `json:"state"`
	ObservedAt time.Time        `json:"observed_at"`
	ActualAuth string           `json:"actual_auth"`
	Truncated  *bool            `json:"truncated"`
	Sessions   []sessionRow     `json:"sessions"`
	Adoption   *adoptionSummary `json:"adoption,omitempty"`
}

func (r *sessionReport) hasObservation() bool {
	return r != nil && (r.State == "available" || r.State == "partial")
}

func (r *Reader) sessions(ctx context.Context) (sessionReport, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	raw, err := r.read(ctx, r.dir, "sessions", "codex", "--json")
	if err != nil {
		return sessionReport{}, errRead
	}
	var report sessionReport
	decoder := json.NewDecoder(bytes.NewReader(raw.Stdout))
	decoder.DisallowUnknownFields()
	if !utf8.Valid(raw.Stdout) || decoder.Decode(&report) != nil || decoder.Decode(new(any)) != io.EOF || report.Schema != 1 || report.Tool != "codex" || report.Source != "managed_server" || report.Scope != "real_home_managed" || report.ActualAuth != "unknown" || report.ObservedAt.IsZero() || report.Truncated == nil || report.Sessions == nil || !slices.Contains([]string{"available", "partial", "unavailable", "unsupported"}, report.State) {
		return sessionReport{}, errRead
	}
	if len(report.Sessions) > sessionRowLimit || *report.Truncated && report.State != "partial" {
		return sessionReport{}, errRead
	}
	seen := map[string]bool{}
	for i := range report.Sessions {
		row := &report.Sessions[i]
		if row.ParentThreadID != "" && !safeName.MatchString(row.ParentThreadID) {
			row.ParentThreadID = ""
		}
		if !safeName.MatchString(row.ThreadID) || seen[row.ThreadID] || row.SessionID != nil && !safeName.MatchString(*row.SessionID) || row.CWD != nil && !absolutePath(*row.CWD) || row.ActiveFlags == nil || !slices.Contains([]string{"idle", "active", "not_loaded", "system_error", "unknown"}, row.Status) {
			return sessionReport{}, errRead
		}
		if row.Status != "active" && len(row.ActiveFlags) != 0 {
			return sessionReport{}, errRead
		}
		seen[row.ThreadID] = true
		if row.Adoption != nil {
			normalized := row.Adoption.normalized()
			row.Adoption = &normalized
		}
		for i, flag := range row.ActiveFlags {
			if !slices.Contains([]string{"waiting_on_approval", "waiting_on_user_input"}, flag) || slices.Contains(row.ActiveFlags[:i], flag) {
				return sessionReport{}, errRead
			}
		}
	}
	if (report.State == "unavailable" || report.State == "unsupported") && len(report.Sessions) != 0 {
		return sessionReport{}, errRead
	}
	report.normalizeManagedSessionLinks()
	if raw.Warning && report.State == "available" {
		report.State = "partial"
	}
	return report, nil
}

func (a *App) invalidateSessions() {
	a.cancelSessionRead()
	a.markSessionObservationStale()
	if a.SessionWaitChanged != nil {
		a.SessionWaitChanged(false)
	}
}

func (a *App) markSessionObservationStale() {
	if a.sessionExpiry != nil {
		a.sessionExpiry.Stop()
		a.sessionExpiry = nil
	}
	a.sessionStale = a.sessions != nil || a.herdrSessions != nil
}

func (a *App) cancelSessionRead() {
	a.closeSessionDetail()
	a.sessionGeneration++
	if a.sessionCancel != nil {
		a.sessionCancel()
		a.sessionCancel = nil
	}
	a.sessionLoading = false
}

// HideSessionPresentation cancels pending work while the last completed observation ages in place.
func (a *App) HideSessionPresentation() {
	if a.sessionDetail == (sessionIdentity{}) && a.sessionActivity == nil {
		a.CloseSessionActivity()
	}
	a.cancelSessionRead()
	if a.SessionWaitChanged != nil {
		a.SessionWaitChanged(a.freshSessionWaitCount(a.Now()) > 0)
	}
}

func (a *App) setSessionSource(source string) {
	if a.closed || a.mutationRunning() || a.collectionBusy || source == a.sessionSource || source != sessionSourceManaged && source != sessionSourceHerdr {
		return
	}
	a.invalidateSessions()
	a.sessionSource = source
	a.sessionFilter = ""
	a.sessionControlsOpen = false
	a.sessions, a.herdrSessions = nil, nil
	a.sessionState = ""
	a.sessionStale = false
}

func (a *App) canReadSessions() bool {
	return !a.closed && !a.mutationRunning() && !a.collectionBusy && !a.sessionLoading && !a.sessionRequestBusy() &&
		a.managementTool() == "codex" && a.managementIsCLI() && a.managementWindowPresented() && a.Reader != nil && a.Publish != nil
}

func (a *App) canReadHerdrAfterManagedFailure() bool {
	return a.managementSection == managementSessions && a.sessionDetail == (sessionIdentity{}) &&
		a.sessionSource == sessionSourceManaged && a.herdrCallerPresent &&
		(a.sessionState == "unavailable" || a.sessionState == "unsupported") && a.canReadSessions()
}

func (a *App) readHerdrAfterManagedFailure(generation uint64) {
	if generation != a.sessionGeneration || !a.canReadHerdrAfterManagedFailure() {
		return
	}
	a.setSessionSource(sessionSourceHerdr)
	a.managementFocusTarget = "sessions-source:" + sessionSourceHerdr
	a.readSessions()
}

// sessionScope is what a session read belongs to: its tool and the selected
// project. The list does not depend on the selected account.
func (a *App) sessionScope() managementScope {
	scope := a.managementScope()
	scope.Account = ""
	return scope
}

func (a *App) readSessions() {
	if !a.canReadSessions() {
		return
	}
	a.cancelSessionRead()
	if a.sessionSource == sessionSourceHerdr && !a.herdrCallerPresent {
		a.markSessionObservationStale()
		a.sessionState = "unavailable"
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.sessionCancel = cancel
	a.sessionLoading = true
	if a.SessionWaitChanged != nil {
		a.SessionWaitChanged(false)
	}
	generation, scope, source := a.sessionGeneration, a.sessionScope(), a.sessionSource
	expectedID := a.herdrExpectedSessionID
	reader, publish := a.Reader, a.Publish
	done := make(chan struct{})
	a.sessionDone = done
	go func() {
		var result sessionReport
		var herdrResult herdrSessionReport
		var err error
		if source == sessionSourceHerdr {
			herdrResult, err = reader.herdrSessions(ctx, expectedID)
		} else {
			result, err = reader.sessions(ctx)
		}
		// Close waits for subprocess IO, never for a synchronous main-thread publisher.
		close(done)
		publish(func() {
			if a.closed || ctx.Err() != nil || generation != a.sessionGeneration || source != a.sessionSource || scope != a.sessionScope() || !a.managementIsCLI() {
				return
			}
			if !a.managementWindowPresented() {
				a.HideSessionPresentation()
				return
			}
			a.sessionLoading = false
			a.sessionCancel = nil
			cancel()
			a.markSessionObservationStale()
			if err != nil {
				a.sessionState = "unavailable"
			} else if source == sessionSourceHerdr {
				a.sessionState = herdrResult.State
				if herdrResult.State == "available" || herdrResult.State == "partial" || a.herdrSessions == nil {
					a.herdrSessions = &herdrResult
					a.sessionStale = false
				}
			} else {
				a.sessionState = result.State
				if result.hasObservation() || a.sessions == nil {
					a.sessions = &result
					a.sessionStale = false
				}
				if result.hasObservation() {
					a.expireSessionObservation(a.sessions, publish)
				}
			}
			if source == sessionSourceManaged && a.sessions.hasObservation() && (a.sessionState == "unavailable" || a.sessionState == "unsupported") {
				a.sessionControlsOpen = true
			}
		})
	}()
}

func sessionFreshnessRemaining(observedAt, now time.Time) time.Duration {
	age := now.Sub(observedAt)
	if age < 0 || age >= sessionWaitFreshness {
		return 0
	}
	return sessionWaitFreshness - age
}

func (a *App) freshSessionWaitCount(now time.Time) int {
	if a.closed || a.sessionStale || a.sessionSource != sessionSourceManaged || a.sessions == nil || sessionFreshnessRemaining(a.sessions.ObservedAt, now) == 0 {
		return 0
	}
	count := 0
	for _, row := range a.sessions.Sessions {
		if sessionRowWaiting(row) {
			count++
		}
	}
	return count
}

func sessionRowWaiting(row sessionRow) bool {
	// The decoder accepts flags only for approval and input waits on active rows.
	return len(row.ActiveFlags) > 0
}

func (a *App) expireSessionObservation(report *sessionReport, publish func(func())) {
	now := a.Now()
	remaining := sessionFreshnessRemaining(report.ObservedAt, now)
	if remaining == 0 {
		a.sessionStale = true
		return
	}
	a.sessionExpiry = time.AfterFunc(remaining, func() {
		publish(func() {
			if a.closed || a.sessionExpiry == nil || a.sessions != report {
				return
			}
			a.sessionExpiry = nil
			a.sessionStale = true
			if a.SessionWaitChanged != nil {
				a.SessionWaitChanged(false)
			}
		})
	})
	if a.SessionWaitChanged != nil {
		a.SessionWaitChanged(a.freshSessionWaitCount(now) > 0)
	}
}

func (a *App) sessionRequestBusy() bool {
	if a.sessionDone != nil {
		select {
		case <-a.sessionDone:
		default:
			return true
		}
	}
	return false
}
