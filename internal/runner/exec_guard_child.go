package runner

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strconv"
	"syscall"

	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/lock"
)

// The foreground shim waits for its guard before it execs the target.
func runGuardedInteractive(ctx context.Context, cmd *exec.Cmd, locks []*lock.Lock, launch *codexConnectionLaunch) error {
	if cmd.Err != nil {
		return cmd.Err
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	permission, allow, err := os.Pipe()
	if err != nil {
		return err
	}
	defer permission.Close()
	defer allow.Close()
	result, report, err := os.Pipe()
	if err != nil {
		return err
	}
	defer result.Close()
	defer report.Close()

	shim := exec.CommandContext(ctx, self, append([]string{execLockChildArg, cmd.Path}, cmd.Args...)...)
	shim.Dir, shim.Env = cmd.Dir, cmd.Env
	shim.Stdin, shim.Stdout, shim.Stderr = cmd.Stdin, cmd.Stdout, cmd.Stderr
	shim.ExtraFiles = []*os.File{permission, report}
	if err := shim.Start(); err != nil {
		return err
	}
	_ = permission.Close()
	_ = report.Close()

	guard, err := startRunLockGuard(ctx, shim.Process.Pid, locks, launch)
	if err != nil {
		_ = allow.Close()
		_ = shim.Wait()
		if errors.Is(err, errRunLockWatcherUnavailable) {
			if err := cmd.Start(); err != nil {
				return err
			}
			if launch != nil {
				defer registerCodexConnection(*launch, cmd.Process.Pid).close()
			}
			return cmd.Wait()
		}
		return err
	}
	defer guard.Wait()
	startupErr := startGuardedChild(allow, result, cmd.Path)
	waitErr := shim.Wait()
	if startupErr != nil {
		return startupErr
	}
	return waitErr
}

func startGuardedChild(allow *os.File, result io.Reader, target string) error {
	_, err := allow.Write([]byte{runLockReady})
	_ = allow.Close()
	if err != nil {
		return err
	}
	data, err := io.ReadAll(io.LimitReader(result, 16))
	if err != nil || len(data) == 0 {
		return err
	}
	if errno, err := strconv.ParseUint(string(data), 10, 32); err == nil && errno != 0 {
		return &os.PathError{Op: "fork/exec", Path: target, Err: syscall.Errno(errno)}
	}
	return l10n.Errorf("could not establish the run lock guard")
}

func execGuardedChild(args []string) int {
	if len(args) < 3 {
		return 1
	}
	permission := os.NewFile(3, "run-launch-permission")
	result := os.NewFile(4, "run-launch-result")
	defer result.Close()
	status, err := readRunLockStatus(permission)
	_ = permission.Close()
	if err != nil || status != runLockReady {
		return 1
	}
	syscall.CloseOnExec(4)
	err = syscall.Exec(args[1], args[2:], os.Environ())
	if errno, ok := err.(syscall.Errno); ok {
		_, _ = result.WriteString(strconv.FormatUint(uint64(errno), 10))
	} else {
		_, _ = result.WriteString("exec")
	}
	return 1
}
