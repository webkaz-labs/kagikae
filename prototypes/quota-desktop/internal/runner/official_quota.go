package runner

import (
	"context"
	json "encoding/json/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"time"
)

// OfficialQuotaFailure contains only a recognized CLI reason, with no output payload.
type OfficialQuotaFailure string

func (f OfficialQuotaFailure) Error() string { return string(f) }

func readOfficialClaudeQuotaFailure(raw []byte) error {
	var report struct {
		Schema int    `json:"schema_version"`
		OK     *bool  `json:"ok"`
		Code   string `json:"error_code"`
		Reason string `json:"reason"`
	}
	if json.Unmarshal(raw, &report) != nil || report.Schema != 1 || report.OK == nil || *report.OK || report.Code != "error" {
		return ErrRead
	}
	switch report.Reason {
	case "claude_quota_client_unavailable", "claude_quota_client_version_unsupported", "claude_quota_login_unavailable",
		"claude_quota_reading_unavailable", "claude_quota_setup_failed":
		return OfficialQuotaFailure(report.Reason)
	default:
		return ErrRead
	}
}

// ReadOfficialQuota runs only supported one-shot quota commands. The caller
// owns the deadline, and the CLI owns its provider child.
func ReadOfficialQuota(ctx context.Context, request ReadRequest) (ReadResult, error) {
	return (*QuotaHandoff)(nil).ReadOfficialQuota(ctx, request)
}

func (h *QuotaHandoff) ReadOfficialQuota(ctx context.Context, request ReadRequest) (ReadResult, error) {
	invalid := ReadResult{ExitCode: -1}
	if _, ok := ctx.Deadline(); !ok {
		return invalid, ErrRead
	}
	if !filepath.IsAbs(request.Binary) || filepath.Clean(request.Binary) != request.Binary ||
		!filepath.IsAbs(request.Dir) || filepath.Clean(request.Dir) != request.Dir ||
		request.CaptureQuotaHandoff {
		return invalid, ErrRead
	}
	claude := slices.Equal(request.Args, []string{"quota", "claude", "--json"})
	if !claude && !slices.Equal(request.Args, []string{"quota", "codex", "--json"}) {
		return invalid, ErrRead
	}
	if !h.permitsExecutable(request.Binary) {
		return invalid, ErrRead
	}
	cmd := exec.CommandContext(ctx, request.Binary, request.Args...)
	cmd.Dir = request.Dir
	cmd.Env = withoutQuotaHandoff(cmd.Environ())
	// Give kae time to interrupt the provider read and reap its child before forcing exit.
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = time.Second
	var out boundedOutput
	var warning diagnosticPresence
	cmd.Stdout, cmd.Stderr = &out, &warning
	err := cmd.Run()
	result := ReadResult{Warning: bool(warning), ExitCode: -1}
	if cmd.ProcessState != nil {
		result.ExitCode = cmd.ProcessState.ExitCode()
	}
	if ctx.Err() != nil || out.exceeded {
		return result, ErrRead
	}
	if err != nil {
		if claude && result.ExitCode == 1 {
			return result, readOfficialClaudeQuotaFailure(out.buffer.Bytes())
		}
		return result, ErrRead
	}
	result.Stdout = out.buffer.Bytes()
	return result, nil
}
