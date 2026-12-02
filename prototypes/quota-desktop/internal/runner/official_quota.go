package runner

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"time"
)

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
	if !slices.Equal(request.Args, []string{"quota", "codex", "--json"}) &&
		!slices.Equal(request.Args, []string{"quota", "claude", "--json"}) {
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
	if err != nil || ctx.Err() != nil || out.exceeded {
		return result, ErrRead
	}
	result.Stdout = out.buffer.Bytes()
	return result, nil
}
