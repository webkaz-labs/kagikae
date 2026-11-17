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
	if !utf8.Valid(raw.Stdout) || decoder.Decode(&report) != nil || decoder.Decode(new(any)) != io.EOF || report.Schema != 1 || report.Tool != "codex" || report.Source != sessionSourceHerdr || report.Scope != "current_caller_pane" || report.ActualAuth != "unknown" || report.ObservedAt.IsZero() || report.Truncated == nil || *report.Truncated || report.Sessions == nil || !slices.Contains([]string{"available", "partial", "unavailable", "unsupported"}, report.State) {
		return herdrSessionReport{}, errRead
	}
	if len(report.Sessions) > 1 || (report.State == "unavailable" || report.State == "unsupported") && len(report.Sessions) != 0 || (report.State == "available" || report.State == "partial") && len(report.Sessions) != 1 {
		return herdrSessionReport{}, errRead
	}
	for _, row := range report.Sessions {
		ref := row.SessionRef
		if ref.Source != "herdr:codex" || ref.Agent != "codex" || ref.Kind != "id" || ref.Value != expectedID || !safeName.MatchString(ref.Value) || row.CWD != nil && !absolutePath(*row.CWD) || !slices.Contains([]string{"idle", "working", "blocked", "done", "unknown"}, row.HerdrStatus) {
			return herdrSessionReport{}, errRead
		}
	}
	if raw.Warning && report.State == "available" {
		report.State = "partial"
	}
	return report, nil
}
