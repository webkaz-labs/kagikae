package runner

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"time"
)

// CodexSocketUnused checks the local macOS process list without returning
// process arguments. A failed or unsupported query cannot prove absence.
func CodexSocketUnused(ctx context.Context, socket string) bool {
	if runtime.GOOS != "darwin" {
		return false
	}
	return probeCodexSocketUnused(ctx, socket, (*exec.Cmd).Run)
}

func probeCodexSocketUnused(ctx context.Context, socket string, run func(*exec.Cmd) error) bool {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/pgrep", "-u", strconv.Itoa(os.Geteuid()), "-f", "--", regexp.QuoteMeta(socket))
	var exited *exec.ExitError
	return errors.As(run(cmd), &exited) && exited.ExitCode() == 1 && ctx.Err() == nil
}
