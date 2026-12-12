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
	noMatch := func(emptySuccess bool, name string, args ...string) bool {
		cmd := exec.CommandContext(ctx, name, args...)
		cmd.Dir = SystemDir
		records := boundedQueryOutput{cancel: cancel}
		warnings := boundedQueryOutput{cancel: cancel}
		cmd.Stdout, cmd.Stderr = &records, &warnings
		err := run(cmd)
		if ctx.Err() != nil || len(records.data) != 0 || len(warnings.data) != 0 || records.overflow || warnings.overflow {
			return false
		}
		if err == nil {
			return emptySuccess
		}
		var exited *exec.ExitError
		return errors.As(err, &exited) && exited.ExitCode() == 1
	}

	// The App Server starts in its shared home. Check that kernel-held
	// directory as well, since pgrep can lack a process's full argv. Darwin
	// lsof can exit successfully without emitting any cwd PID records when
	// the directory is open through a descriptor, including kae's own fence.
	return noMatch(false, "/usr/bin/pgrep", "-u", strconv.Itoa(os.Geteuid()), "-f", "--", regexp.QuoteMeta(socket)) &&
		noMatch(true, "/usr/sbin/lsof", "-nP", "-a", "-d", "cwd", "-F", "p", "--", home)
}
