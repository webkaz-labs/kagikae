package runner

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

type ownedStdioError struct{}

func (ownedStdioError) Error() string { return "owned process failed" }

// RunOwnedStdio gives exchange the pipes of one child, with no stderr capture.
// The caller sets a deadline and may close stdin to finish its protocol. The
// callback must not keep either pipe. A failed exchange terminates this child.
var RunOwnedStdio = runOwnedStdio

func runOwnedStdio(parent context.Context, binary, dir string, env, args []string, exchange func(io.WriteCloser, io.Reader) error) error {
	return runOwnedStdioProcess(parent, binary, dir, env, args, exchange, false)
}

// RunOwnedStdioGroup also stops descendants in the child's process group before
// returning. Use it when cleanup depends on ending a subprocess writer.
var RunOwnedStdioGroup = func(parent context.Context, binary, dir string, env, args []string, exchange func(io.WriteCloser, io.Reader) error) error {
	return runOwnedStdioProcess(parent, binary, dir, env, args, exchange, true)
}

type ownedGroupRunningError struct{}

func (ownedGroupRunningError) Error() string { return "owned process group did not stop" }

var ErrOwnedGroupStillRunning error = ownedGroupRunningError{}

func runOwnedStdioProcess(parent context.Context, binary, dir string, env, args []string, exchange func(io.WriteCloser, io.Reader) error, group bool) error {
	failure := ownedStdioError{}
	if !filepath.IsAbs(binary) || !filepath.IsAbs(dir) || env == nil || exchange == nil {
		return failure
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	childInput, input, err := os.Pipe()
	if err != nil {
		return failure
	}
	defer childInput.Close()
	defer input.Close()
	output, childOutput, err := os.Pipe()
	if err != nil {
		return failure
	}
	defer output.Close()
	defer childOutput.Close()

	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Dir, cmd.Env = dir, env
	cmd.Stdin, cmd.Stdout = childInput, childOutput
	if group {
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.Cancel = func() error {
			if err := unix.Kill(-cmd.Process.Pid, unix.SIGKILL); err != unix.ESRCH {
				return err
			}
			return os.ErrProcessDone
		}
	}
	if cmd.Start() != nil {
		return failure
	}
	_ = childInput.Close()
	_ = childOutput.Close()
	// Cancellation interrupts I/O even when a descendant inherits a pipe.
	stop := context.AfterFunc(ctx, func() {
		_ = input.Close()
		_ = output.Close()
	})
	defer stop()
	defer func() {
		cancel()
		if cmd.ProcessState == nil {
			_ = cmd.Wait()
		}
	}()

	err = exchange(input, output)
	_ = input.Close()
	if err != nil {
		cancel()
	}
	waitErr := cmd.Wait()
	if group && !ownedStdioGroupStopped(cmd.Process.Pid) {
		return ErrOwnedGroupStillRunning
	}
	if err != nil || waitErr != nil || ctx.Err() != nil {
		return failure
	}
	return nil
}

func ownedStdioGroupStopped(pid int) bool {
	err := unix.Kill(-pid, unix.SIGKILL)
	if err == unix.ESRCH {
		return true
	}
	if err != nil && err != unix.EPERM {
		return false
	}
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	poll := time.NewTicker(20 * time.Millisecond)
	defer poll.Stop()
	for {
		select {
		case <-poll.C:
			if err := unix.Kill(-pid, 0); err == unix.ESRCH {
				return true
			}
		case <-deadline.C:
			return false
		}
	}
}
