// Package claudemetadata projects metadata from supplied Claude session lists.
package claudemetadata

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/jsoncheck"
)

const (
	MaxInputBytes = 1 << 20
	MaxRows       = 32
)

var (
	errInput = errors.New("invalid Claude session metadata")
	safeID   = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,128}$`)
)

// Report describes the source and scope of one supplied list.
type Report struct {
	Source     string    `json:"source"`
	Scope      string    `json:"scope"`
	ActualAuth string    `json:"actual_auth"`
	ObservedAt time.Time `json:"observed_at"`
	State      string    `json:"state"`
	Truncated  bool      `json:"truncated"`
	Rows       []Row     `json:"rows"`
}

type Row struct {
	Kind          string    `json:"kind"`
	IdentityKind  string    `json:"identity_kind"`
	JobID         string    `json:"job_id,omitempty"`
	JobState      string    `json:"job_state,omitempty"`
	StartedAt     time.Time `json:"started_at,omitzero"`
	ProcessStatus string    `json:"process_status"`
	WaitingFor    string    `json:"waiting_for,omitempty"`
	SessionID     string    `json:"session_id,omitempty"`
	CWDState      string    `json:"cwd_state"`
	CWD           string    `json:"cwd,omitempty"`
}

// processIdentity is used only to detect duplicate input records.
type processIdentity struct {
	pid       int64
	startedAt int64
}

type projectedRow struct {
	Row
	process processIdentity
}

// Project accepts in-memory bytes only. The caller supplies observation time;
// session IDs, CWD and job states never establish an account or task association.
func Project(raw []byte, observedAt time.Time) (Report, error) {
	if len(raw) > MaxInputBytes || observedAt.IsZero() || !utf8.Valid(raw) || !json.Valid(raw) || !jsoncheck.SurrogateEscapesValid(raw) {
		return Report{}, errInput
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if validateValue(d, 0) != nil {
		return Report{}, errInput
	}
	if _, err := d.Token(); err != io.EOF {
		return Report{}, errInput
	}
	var inputs []json.RawMessage
	if json.Unmarshal(raw, &inputs) != nil || inputs == nil {
		return Report{}, errInput
	}
	r := Report{Source: "claude_cli_agents", Scope: "unverified_config_root", ActualAuth: "unknown", ObservedAt: observedAt.UTC(), State: "available", Rows: []Row{}}
	jobs := map[string]bool{}
	processes := map[processIdentity]bool{}
	for _, input := range inputs {
		row, err := projectRow(input)
		if err != nil || row.JobID != "" && jobs[row.JobID] || row.process.pid != 0 && processes[row.process] {
			return Report{}, errInput
		}
		if row.JobID != "" {
			jobs[row.JobID] = true
		}
		if row.process.pid != 0 {
			processes[row.process] = true
		}
		if len(r.Rows) < MaxRows {
			r.Rows = append(r.Rows, row.Row)
		} else {
			r.Truncated, r.State = true, "partial"
		}
	}
	return r, nil
}

func projectRow(input []byte) (projectedRow, error) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(input, &fields) != nil || fields == nil {
		return projectedRow{}, errInput
	}
	// Exact map lookups avoid encoding/json's case-insensitive struct matching.
	values := map[string]string{}
	for _, key := range []string{"kind", "id", "state", "status", "waitingFor", "sessionId", "cwd"} {
		if value, exists := fields[key]; exists {
			var s string
			if bytes.Equal(bytes.TrimSpace(value), []byte("null")) || json.Unmarshal(value, &s) != nil {
				return projectedRow{}, errInput
			}
			values[key] = s
		}
	}
	r := projectedRow{Row: Row{Kind: values["kind"], ProcessStatus: "unknown", CWDState: "unknown"}}
	switch r.Kind {
	case "background":
		r.IdentityKind = "claimed_process"
		if id, present := values["id"]; present {
			if !safeID.MatchString(id) {
				return projectedRow{}, errInput
			}
			r.IdentityKind, r.JobID = "job", id
			r.JobState = known(values["state"], "working", "blocked", "done", "failed", "stopped")
		}
	case "interactive":
		r.IdentityKind = "claimed_process"
	default:
		return projectedRow{}, errInput
	}
	pid, pidPresent, err := positiveInteger(fields, "pid")
	if err != nil {
		return projectedRow{}, errInput
	}
	started, startedPresent, err := positiveInteger(fields, "startedAt")
	if err != nil || r.IdentityKind == "claimed_process" && (!pidPresent || !startedPresent) || pidPresent && !startedPresent {
		return projectedRow{}, errInput
	}
	if startedPresent {
		r.StartedAt = time.UnixMilli(started).UTC()
		if r.StartedAt.Year() > 9999 {
			return projectedRow{}, errInput
		}
	}
	if pidPresent {
		r.process = processIdentity{pid: pid, startedAt: started}
		r.ProcessStatus = known(values["status"], "busy", "waiting", "idle")
		if r.ProcessStatus == "waiting" {
			r.WaitingFor = known(values["waitingFor"], "permission prompt", "input needed", "sandbox request", "worker request", "dialog open")
		}
	}
	if session, exists := values["sessionId"]; exists {
		if !safeID.MatchString(session) {
			return projectedRow{}, errInput
		}
		r.SessionID = session
	}
	if cwd, exists := values["cwd"]; exists {
		if len(cwd) > 4096 || !utf8.ValidString(cwd) || !filepath.IsAbs(cwd) || filepath.Clean(cwd) != cwd || strings.IndexFunc(cwd, func(r rune) bool {
			return unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp)
		}) >= 0 {
			return projectedRow{}, errInput
		}
		r.CWD, r.CWDState = cwd, "provider_reported"
	}
	return r, nil
}

func positiveInteger(fields map[string]json.RawMessage, key string) (int64, bool, error) {
	raw, present := fields[key]
	if !present {
		return 0, false, nil
	}
	var value int64
	if json.Unmarshal(raw, &value) != nil || value <= 0 {
		return 0, true, errInput
	}
	return value, true, nil
}

func known(value string, choices ...string) string {
	for _, choice := range choices {
		if value == choice {
			return value
		}
	}
	return "unknown"
}

// Existing currentactivity's object-only parser is private and discards arrays.
// A token walk adds only the missing depth/duplicate checks to standard JSON;
// unknown values are checked without retaining content in the output model.
func validateValue(d *json.Decoder, depth int) error {
	token, err := d.Token()
	if err != nil {
		return errInput
	}
	delim, container := token.(json.Delim)
	if !container {
		return nil
	}
	if depth >= 64 {
		return errInput
	}
	switch delim {
	case '{':
		seen := map[string]bool{}
		for d.More() {
			key, err := d.Token()
			name, ok := key.(string)
			if err != nil || !ok || seen[name] {
				return errInput
			}
			seen[name] = true
			if validateValue(d, depth+1) != nil {
				return errInput
			}
		}
		end, err := d.Token()
		if err != nil || end != json.Delim('}') {
			return errInput
		}
	case '[':
		for d.More() {
			if validateValue(d, depth+1) != nil {
				return errInput
			}
		}
		end, err := d.Token()
		if err != nil || end != json.Delim(']') {
			return errInput
		}
	default:
		return errInput
	}
	return nil
}
