package runner

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"time"
)

// ReadOfficialCodexQuota runs only the one-shot quota command. The caller owns
// its deadline, and the CLI owns the app-server child.
func ReadOfficialCodexQuota(ctx context.Context, request ReadRequest) (ReadResult, error) {
	invalid := ReadResult{ExitCode: -1}
	if _, ok := ctx.Deadline(); !ok {
		return invalid, ErrRead
	}
	if !filepath.IsAbs(request.Binary) || filepath.Clean(request.Binary) != request.Binary ||
		!filepath.IsAbs(request.Dir) || filepath.Clean(request.Dir) != request.Dir ||
		request.CaptureQuotaHandoff || !slices.Equal(request.Args, []string{"quota", "codex", "--json"}) {
		return invalid, ErrRead
	}
	cmd := exec.CommandContext(ctx, request.Binary, "quota", "codex", "--json")
	cmd.Dir = request.Dir
	cmd.Env = withoutQuotaHandoff(cmd.Environ())
	// Give kae time to interrupt its RPC and reap the app-server before forcing exit.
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
