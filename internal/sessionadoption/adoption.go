// Package sessionadoption decides whether an open conversation has used the
// login a shared switch applied (docs/CLI.md § Session adoption after a
// switch). It holds the decision rules only: callers read the evidence and
// render the result.
package sessionadoption

import (
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
)

// State is a conversation's adoption state.
type State string

const (
	// Pending: the new login is applied and no response of this conversation
	// since the switch is attributed yet.
	Pending State = constants.AdoptionPending
	// Adopted: a response that started after the switch was attributed to the
	// new login.
	Adopted State = constants.AdoptionAdopted
	// NotAdopted: a turn that started after the switch completed under the
	// previous login.
	NotAdopted State = constants.AdoptionNotAdopted
	// Unknown: the evidence cannot tell the logins apart.
	Unknown State = constants.AdoptionUnknown
)

// Reason accompanies Unknown.
type Reason string

const (
	ReasonIndistinguishable Reason = constants.AdoptionReasonIndistinguishable
	ReasonNoWindow          Reason = constants.AdoptionReasonNoWindow
	ReasonServerReplaced    Reason = constants.AdoptionReasonServerReplaced
	ReasonLoginMoved        Reason = constants.AdoptionReasonLoginMoved
	ReasonProbeFailed       Reason = constants.AdoptionReasonProbeFailed
)

// Decision is one conversation's state, the reason for Unknown, and the time
// of the value or turn that settled Adopted or NotAdopted.
type Decision struct {
	State      State
	Reason     Reason
	EvidenceAt time.Time
}

func unknown(reason Reason) Decision { return Decision{State: Unknown, Reason: reason} }

// Login is an opaque digest of a Codex login (the codex adapter's
// LoginDigest); "" is no readable login.
type Login string

func (l Login) valid() bool { return l != "" }

// Probe is one account/read (refreshToken false) answered by one verified
// server generation (kernel PID and process start).
type Probe struct {
	Generation string
	At         time.Time
	Login      Login
}

// Turn is a thread/turns/list turn summary. StartedAt and CompletedAt have
// one-second resolution in the App Server schema.
type Turn struct {
	StartedAt   int64
	CompletedAt int64
	Status      string // completed, interrupted, failed, inProgress
}

// CodexThread decides adoption for one loaded thread on the shared daemon.
// switchAt is when the switch committed the target login. before and after
// are probes of the generation that holds the thread; a nil probe had no
// answer. turns come from that generation.
//
// A turn proves adoption only when it completed and lies strictly inside two
// probes of the same generation that both report the target. Same-second
// timestamps cannot be ordered and do not count.
func CodexThread(switchAt time.Time, target Login, before, after *Probe, turns []Turn) Decision {
	if !target.valid() || before == nil || !before.Login.valid() {
		return unknown(ReasonProbeFailed)
	}
	if after == nil {
		return unknown(ReasonProbeFailed)
	}
	if after.Generation != before.Generation {
		// The server restarted between the probes, so a turn between them
		// cannot be attributed.
		return unknown(ReasonServerReplaced)
	}
	if after.Login != before.Login {
		return unknown(ReasonLoginMoved)
	}
	state := Adopted
	if before.Login != target {
		state = NotAdopted
	}
	for _, t := range turns {
		if bracketed(switchAt, before, after, t) {
			return Decision{State: state, EvidenceAt: time.Unix(t.CompletedAt, 0).UTC()}
		}
	}
	return Decision{State: Pending}
}

// CodexRow is CodexThread for a row of a manual observation whose own
// connection reached observed, the peer generation; turnsRead is false when
// the thread's turns could not be read.
func CodexRow(switchAt time.Time, target Login, before, after *Probe, observed string, turnsRead bool, turns []Turn) Decision {
	if before != nil && after != nil && (observed == "" || observed != before.Generation || observed != after.Generation) {
		return unknown(ReasonServerReplaced)
	}
	if !turnsRead {
		return unknown(ReasonProbeFailed)
	}
	return CodexThread(switchAt, target, before, after, turns)
}

func bracketed(switchAt time.Time, before, after *Probe, t Turn) bool {
	if t.Status != "completed" || t.StartedAt == 0 || t.CompletedAt == 0 {
		return false
	}
	lower := max(switchAt.Unix(), before.At.Unix())
	return t.StartedAt > lower && t.CompletedAt < after.At.Unix()
}

// Window is one rate window: its reset time in Unix seconds.
type Window struct {
	ResetsAt int64
}

// Fingerprint is the set of rate windows that identify an account at one
// time. Reset times differ between accounts whose windows started at
// different times; utilization is not used because it moves with use.
type Fingerprint struct {
	FiveHour *Window
	SevenDay *Window
}

func (f Fingerprint) empty() bool { return f.FiveHour == nil && f.SevenDay == nil }

// Open drops the windows that had already reset at at.
func (f Fingerprint) Open(at time.Time) Fingerprint {
	keep := func(w *Window) *Window {
		if w == nil || w.ResetsAt <= at.Unix() {
			return nil
		}
		return w
	}
	return Fingerprint{FiveHour: keep(f.FiveHour), SevenDay: keep(f.SevenDay)}
}

func sameWindow(a, b *Window, tolerance int64) bool {
	if a == nil || b == nil {
		return false
	}
	d := a.ResetsAt - b.ResetsAt
	return d <= tolerance && d >= -tolerance
}

func matches(f, account Fingerprint, tolerance int64) bool {
	if f.empty() {
		return false
	}
	if f.FiveHour != nil && !sameWindow(f.FiveHour, account.FiveHour, tolerance) {
		return false
	}
	if f.SevenDay != nil && !sameWindow(f.SevenDay, account.SevenDay, tolerance) {
		return false
	}
	return true
}

// Callback is one statusline value for one session, in arrival order.
type Callback struct {
	SessionID string
	At        time.Time
	Windows   Fingerprint
}

// ClaudeTolerance is how far two reset times may differ and still match.
const ClaudeTolerance = 2

// ClaudeSession decides adoption for one Claude session from statusline
// values. outgoing is the session's own value before the switch and target
// the new login's windows. A value is evidence only when its windows match
// exactly one account. Values repeat the last response's windows on timer and
// UI updates, so a value that matches only the outgoing account may repeat a
// response from before the switch and leaves the session pending. A value
// that matches only the target can come only from a later response and
// settles adoption.
func ClaudeSession(sessionID string, switchAt time.Time, outgoing, target Fingerprint, callbacks []Callback, tolerance int64) Decision {
	if outgoing.empty() || target.empty() {
		return unknown(ReasonNoWindow)
	}
	if matches(target, outgoing, tolerance) || matches(outgoing, target, tolerance) {
		return unknown(ReasonIndistinguishable)
	}
	decision := Decision{State: Pending}
	for _, c := range callbacks {
		if c.SessionID != sessionID || !c.At.After(switchAt) {
			continue
		}
		toTarget := matches(c.Windows, target, tolerance)
		toOutgoing := matches(c.Windows, outgoing, tolerance)
		if toTarget && !toOutgoing && decision.State != Adopted {
			decision = Decision{State: Adopted, EvidenceAt: c.At.UTC()}
		}
	}
	return decision
}

// Report aggregates the covered rows: not_adopted when a row is, else pending
// when a row is, else unknown when a row is, else adopted; without covered
// rows it is unverified.
func Report(rows []State) string {
	if len(rows) == 0 {
		return constants.SwitchSessionAdoptionUnverified
	}
	for _, s := range []State{NotAdopted, Pending, Unknown} {
		for _, row := range rows {
			if row == s {
				return string(s)
			}
		}
	}
	return string(Adopted)
}
