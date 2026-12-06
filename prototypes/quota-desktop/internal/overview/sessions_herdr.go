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

type herdrSessionReference struct {
	Source string `json:"source"`
	Agent  string `json:"agent"`
	Kind   string `json:"kind"`
	Value  string `json:"value"`
}

type herdrSessionRow struct {
	SessionRef  herdrSessionReference `json:"session_ref"`
	HerdrStatus string                `json:"herdr_status"`
	CWD         *string               `json:"cwd,omitempty"`
}

type herdrSessionReport struct {
	Schema     int               `json:"schema_version"`
	Tool       string            `json:"tool"`
	Source     string            `json:"source"`
	Scope      string            `json:"scope"`
	State      string            `json:"state"`
	ObservedAt time.Time         `json:"observed_at"`
	ActualAuth string            `json:"actual_auth"`
	Truncated  *bool             `json:"truncated"`
	Sessions   []herdrSessionRow `json:"sessions"`
}

func (ref herdrSessionReference) matchesCaller(expectedID string) bool {
	return ref.Source == "herdr:codex" && ref.Agent == "codex" && ref.Kind == "id" && ref.Value == expectedID && safeName.MatchString(ref.Value)
}

func (r herdrSessionReport) validEnvelope() bool {
	return r.Schema == 1 && r.Tool == "codex" && r.Source == sessionSourceHerdr && r.Scope == "current_caller_pane" && r.ActualAuth == "unknown" && !r.ObservedAt.IsZero() && r.Truncated != nil && !*r.Truncated && r.Sessions != nil
}

func (r *herdrSessionReport) statusFreshnessRemaining(now time.Time) time.Duration {
	if r == nil || len(r.Sessions) == 0 {
		return 0
	}
	return sessionFreshnessRemaining(r.ObservedAt, now)
}

func (a *App) herdrStatusStale(r *herdrSessionReport) bool {
	return a.sessionLoading || a.sessionStale || len(r.Sessions) > 0 && r.statusFreshnessRemaining(a.Now()) == 0
}

func (r *Reader) herdrSessions(ctx context.Context, expectedID string) (herdrSessionReport, error) {
	if !safeName.MatchString(expectedID) {
		return herdrSessionReport{}, errRead
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	raw, err := r.read(ctx, r.dir, "sessions", "codex", "--source", "herdr", "--json")
	if err != nil {
		return herdrSessionReport{}, errRead
	}
	var report herdrSessionReport
	decoder := json.NewDecoder(bytes.NewReader(raw.Stdout))
	decoder.DisallowUnknownFields()
	if !utf8.Valid(raw.Stdout) || decoder.Decode(&report) != nil || decoder.Decode(new(any)) != io.EOF || !report.validEnvelope() || !slices.Contains([]string{"available", "partial", "unavailable", "unsupported"}, report.State) {
		return herdrSessionReport{}, errRead
	}
	if len(report.Sessions) > 1 || (report.State == "unavailable" || report.State == "unsupported") && len(report.Sessions) != 0 || (report.State == "available" || report.State == "partial") && len(report.Sessions) != 1 {
		return herdrSessionReport{}, errRead
	}
	for _, row := range report.Sessions {
		ref := row.SessionRef
		if !ref.matchesCaller(expectedID) || row.CWD != nil && !absolutePath(*row.CWD) || !slices.Contains([]string{"idle", "working", "blocked", "done", "unknown"}, row.HerdrStatus) {
			return herdrSessionReport{}, errRead
		}
	}
	if raw.Warning && report.State == "available" {
		report.State = "partial"
	}
	return report, nil
}
