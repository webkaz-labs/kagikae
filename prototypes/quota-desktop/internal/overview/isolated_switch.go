package overview

import (
	"context"
	"encoding/json"
	"path/filepath"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
)

func (s *Switcher) executeIsolated(ctx context.Context, target switchTarget, preview bool) switchOutcome {
	result := switchOutcome{Target: target, Preview: preview}
	if target.Mode != switchIsolated || !target.eligible() || target.Restart || ctx.Err() != nil {
		return result
	}
	args := []string{"use", "-i", "--json"}
	if preview {
		args = append(args, "--dry-run")
	}
	args = append(args, "--no-restart", target.Tool, target.Account)
	raw, err := s.run(ctx, runner.ReadRequest{Binary: s.binary, Dir: filepath.Dir(s.binary), Args: args})
	result.Warning = raw.Warning
	if err != nil || ctx.Err() != nil || len(raw.Stdout) > 1<<20 {
		return result
	}

	var report struct {
		Schema    int             `json:"schema_version"`
		OK        *bool           `json:"ok"`
		DryRun    *bool           `json:"dry_run"`
		Fragment  string          `json:"fragment"`
		Profile   json.RawMessage `json:"profile"`
		ErrorCode string          `json:"error_code"`
		Results   []struct {
			Tool    string          `json:"tool"`
			Account string          `json:"account"`
			Home    string          `json:"home"`
			Applied json.RawMessage `json:"applied"`
		} `json:"results"`
	}
	if json.Unmarshal(raw.Stdout, &report) != nil || report.Schema != 1 || report.OK == nil {
		return result
	}
	if raw.ExitCode != 0 {
		if !*report.OK {
			result.ErrorCode = switchErrorCode(report.ErrorCode)
		}
		return result
	}
	if !*report.OK || report.DryRun == nil || *report.DryRun != preview || report.Profile != nil || len(report.Results) != 1 || !absolutePath(report.Fragment) {
		return result
	}
	row := report.Results[0]
	if row.Tool != target.Tool || row.Account != target.Account || row.Applied != nil || !absolutePath(row.Home) {
		return result
	}
	result.Confirmed = true
	result.Applied = !preview
	result.Fragment = report.Fragment
	result.Home = row.Home
	return result
}
