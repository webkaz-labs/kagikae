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
	// Unverified: a report state only, when no observed conversation is
	// covered by the switch.
	Unverified State = constants.SwitchSessionAdoptionUnverified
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

// Row is a decision as a row's `adoption` JSON object.
type Row struct {
	State      State      `json:"state"`
	Reason     Reason     `json:"reason,omitempty"`
	EvidenceAt *time.Time `json:"evidence_at,omitempty"`
}

// Row is d for a report row; EvidenceAt is set only for a settled state.
func (d Decision) Row() *Row {
	row := &Row{State: d.State, Reason: d.Reason}
	if !d.EvidenceAt.IsZero() {
		at := d.EvidenceAt.UTC()
		row.EvidenceAt = &at
	}
	return row
}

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
// switchAt is taken before the switch writes its first credential store.
// before and after are probes of the generation that holds the thread; a nil
// probe had no answer. turns come from that generation.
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
	if !after.Login.valid() {
		return unknown(ReasonProbeFailed)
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
// connection reached observed, the peer generation ("" when it could not be
// read); turnsRead is false when the thread's turns could not be read.
func CodexRow(switchAt time.Time, target Login, before, after *Probe, observed string, turnsRead bool, turns []Turn) Decision {
	if observed == "" {
		return unknown(ReasonProbeFailed)
	}
	if before != nil && after != nil && (observed != before.Generation || observed != after.Generation) {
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

// Fingerprint is the reset times, in Unix seconds, of the rate windows that
// identify an account at one time; 0 is a window without a reading. Reset
// times differ between accounts whose windows started at different times;
// utilization is not used because it moves with use.
type Fingerprint struct {
	FiveHour int64
	SevenDay int64
}

// Open drops the windows that had already reset at at.
func (f Fingerprint) Open(at time.Time) Fingerprint {
	keep := func(resetsAt int64) int64 {
		if resetsAt <= at.Unix() {
			return 0
		}
		return resetsAt
	}
	return Fingerprint{FiveHour: keep(f.FiveHour), SevenDay: keep(f.SevenDay)}
}

// windowPair is one window kind's reset time in two fingerprints.
type windowPair struct{ a, b int64 }

func (f Fingerprint) pairs(g Fingerprint) []windowPair {
	return []windowPair{{f.FiveHour, g.FiveHour}, {f.SevenDay, g.SevenDay}}
}

func near(a, b, tolerance int64) bool { return a-b <= tolerance && b-a <= tolerance }

// Callback is one statusline value of the session, in arrival order.
type Callback struct {
	At      time.Time
	Windows Fingerprint
}

// ClaudeTolerance is how far two reset times may differ and still match.
const ClaudeTolerance = 2

// ClaudeSession decides adoption for one Claude session from its statusline
// values. outgoing is the session's own value before the switch and target
// the new login's windows. Only the window kinds both outgoing and target
// have are compared: without one the accounts cannot be told apart by a value
// (no_window), and when every such window matches they are indistinguishable.
// A value is evidence only when it has at least one compared window and its
// compared windows all match exactly one account; a window it lacks, or one
// only one account has, is ignored. Values repeat the last response's windows
// on timer and UI updates, so a value that matches only the outgoing account
// may repeat a response from before the switch and leaves the session
// pending. A value that matches only the target can come only from a later
// response and settles adoption.
func ClaudeSession(switchAt time.Time, outgoing, target Fingerprint, callbacks []Callback, tolerance int64) Decision {
	var compared []int
	distinct := false
	for i, p := range outgoing.pairs(target) {
		if p.a == 0 || p.b == 0 {
			continue
		}
		compared = append(compared, i)
		distinct = distinct || !near(p.a, p.b, tolerance)
	}
	if len(compared) == 0 {
		return unknown(ReasonNoWindow)
	}
	if !distinct {
		return unknown(ReasonIndistinguishable)
	}
	matches := func(value, account Fingerprint) bool {
		seen := false
		pairs := value.pairs(account)
		for _, i := range compared {
			if pairs[i].a == 0 {
				continue
			}
			if !near(pairs[i].a, pairs[i].b, tolerance) {
				return false
			}
			seen = true
		}
		return seen
	}
	for _, c := range callbacks {
		if !c.At.After(switchAt) {
			continue
		}
		if matches(c.Windows, target) && !matches(c.Windows, outgoing) {
			return Decision{State: Adopted, EvidenceAt: c.At.UTC()}
		}
	}
	return Decision{State: Pending}
}

// Report aggregates the covered rows (nil rows are not covered): not_adopted
// when a row is, else pending when a row is, else unknown when a row is, else
// adopted; without covered rows it is unverified.
func Report(rows []*Row) State {
	covered := false
	seen := map[State]bool{}
	for _, row := range rows {
		if row != nil {
			covered = true
			seen[row.State] = true
		}
	}
	if !covered {
		return Unverified
	}
	for _, s := range []State{NotAdopted, Pending, Unknown} {
		if seen[s] {
			return s
		}
	}
	return Adopted
}
