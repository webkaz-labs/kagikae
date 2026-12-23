package runner

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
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
	return runOwnedStdioProcess(parent, binary, dir, env, args, exchange, false, false)
}

// RunOwnedStdioGroup also stops descendants in the child's process group before
// returning. Use it when cleanup depends on ending a subprocess writer.
var RunOwnedStdioGroup = func(parent context.Context, binary, dir string, env, args []string, exchange func(io.WriteCloser, io.Reader) error) error {
	return runOwnedStdioProcess(parent, binary, dir, env, args, exchange, true, false)
}

// RunOwnedProtocolPipeGroup exchanges private data on child descriptors 3
// (input) and 4 (output), and stops the process group before returning.
var RunOwnedProtocolPipeGroup = func(parent context.Context, binary, dir string, env, args []string, exchange func(io.WriteCloser, io.Reader) error) error {
	return runOwnedStdioProcess(parent, binary, dir, env, args, exchange, true, true)
}

type ownedGroupOutput struct {
	*os.File
	group int
}

func OwnedOutputProcessGroup(output io.Reader) int {
	if owned, ok := output.(ownedGroupOutput); ok {
		return owned.group
	}
	return 0
}

type ownedLoginGroupKey struct{}

func WithOwnedLoginGroup(ctx context.Context, group int) context.Context {
	return context.WithValue(ctx, ownedLoginGroupKey{}, group)
}

func OwnedLoginGroup(ctx context.Context) int {
	group, _ := ctx.Value(ownedLoginGroupKey{}).(int)
	return group
}

type groupEndsWithCallerKey struct{}

// WithGroupEndingWithCaller makes RunOwnedStdioGroup and RunOwnedProtocolPipeGroup
// kill the child's process group also when kae ends without running its own code, as
// after SIGKILL or a hangup. When that cannot be arranged, the run fails before its
// exchange starts. Do not use it for a client that may be renewing a login.
func WithGroupEndingWithCaller(ctx context.Context) context.Context {
	return context.WithValue(ctx, groupEndsWithCallerKey{}, true)
}

type ownedGroupRunningError struct{}

func (ownedGroupRunningError) Error() string { return "owned process group did not stop" }

var ErrOwnedGroupStillRunning error = ownedGroupRunningError{}

func runOwnedStdioProcess(parent context.Context, binary, dir string, env, args []string, exchange func(io.WriteCloser, io.Reader) error, group, protocolPipe bool) error {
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
	if protocolPipe {
		cmd.ExtraFiles = []*os.File{childInput, childOutput}
	} else {
		cmd.Stdin, cmd.Stdout = childInput, childOutput
	}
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
	var watchErr error
	if on, _ := ctx.Value(groupEndsWithCallerKey{}).(bool); on && group {
		var release func()
		if release, watchErr = stopGroupWithCaller(cmd.Process.Pid); watchErr == nil {
			// Deferred first, so it runs once the group has been stopped.
			defer release()
		}
	}
	_ = childInput.Close()
	_ = childOutput.Close()
	// Cancellation interrupts I/O even when a descendant inherits a pipe.
	stop := context.AfterFunc(ctx, func() {
		if protocolPipe {
			_ = cmd.Cancel()
		}
		_ = input.Close()
		_ = output.Close()
	})
	defer func() {
		stop()
		cancel()
		if cmd.ProcessState == nil {
			_ = cmd.Wait()
		}
	}()

	var ownedOutput io.Reader = output
	if group && !protocolPipe {
		ownedOutput = ownedGroupOutput{output, cmd.Process.Pid}
	}
	if err = watchErr; err == nil {
		err = exchange(input, ownedOutput)
	}
	if err != nil && protocolPipe {
		// Stop the browser before EOF can detach the DevTools session and
		// allow an intercepted request to continue.
		_ = cmd.Cancel()
	}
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

// stopGroupWithCaller starts the watcher of WithGroupEndingWithCaller. release ends
// it without a signal to the group.
func stopGroupWithCaller(group int) (release func(), err error) {
	lifetime, owner, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer lifetime.Close()
	// Only kae holds the other end, so the read ends when kae does.
	watcher := exec.Command("/bin/sh", "-c", `read -r _; kill -s KILL -- "-$1"`, "sh", strconv.Itoa(group))
	watcher.Dir, watcher.Env, watcher.Stdin = SystemDir, []string{}, lifetime
	// A signal to kae's whole process group must not end the watcher as well.
	watcher.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := watcher.Start(); err != nil {
		_ = owner.Close()
		return nil, err
	}
	return func() {
		_ = watcher.Process.Kill()
		_ = watcher.Wait()
		_ = owner.Close()
	}, nil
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
