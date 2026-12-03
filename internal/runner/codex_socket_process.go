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

// CodexSocketUnused checks the local process list without returning
// process arguments. A failed or unsupported query cannot prove absence.
func CodexSocketUnused(ctx context.Context, socket, home string) bool {
	switch runtime.GOOS {
	case "darwin":
		return probeCodexSocketUnused(ctx, socket, home, (*exec.Cmd).Run)
	case "linux":
		return probeCodexProcSocketUnused(ctx, "/proc", socket, home, os.Geteuid())
	default:
		return false
	}
}

func probeCodexSocketUnused(ctx context.Context, socket, home string, run func(*exec.Cmd) error) bool {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	noMatch := func(name string, args ...string) bool {
		cmd := exec.CommandContext(ctx, name, args...)
		warnings := boundedQueryOutput{cancel: cancel}
		cmd.Stderr = &warnings
		var exited *exec.ExitError
		return errors.As(run(cmd), &exited) && exited.ExitCode() == 1 &&
			len(warnings.data) == 0 && !warnings.overflow && ctx.Err() == nil
	}
	// The App Server starts in its shared home. Check that kernel-held
	// directory as well, since pgrep can lack a process's full argv.
	return noMatch("/usr/bin/pgrep", "-u", strconv.Itoa(os.Geteuid()), "-f", "--", regexp.QuoteMeta(socket)) &&
		noMatch("/usr/sbin/lsof", "-nP", "-a", "-d", "cwd", "-F", "p", "--", home)
}
