//go:build darwin || linux

package runner

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

// RenewalAnswerTimeout is how long Codex lets the provider take to answer a
// login renewal (docs/ADAPTERS.md § Codex shared-config launch), and
// RenewalSettle is the margin the CLI's guard adds to it (docs/SECURITY.md
// § Concurrency). A process killed after the provider answered and before
// Codex saved the answer loses the login.
const (
	RenewalAnswerTimeout = 45 * time.Second
	RenewalSettle        = 5 * time.Second
)

// renewalGrace is how long past the caller's deadline a child may run before
// it is killed; tests shorten it.
var renewalGrace = RenewalAnswerTimeout + RenewalSettle

// renewalGate admits one child at a time: a second Codex client would renew
// with the refresh token the first may have just replaced.
var renewalGate = make(chan struct{}, 1)

// StdinCommandRenewal is StdinCommand for a child that may be renewing a login
// and so must not be killed when the caller stops waiting. It cannot tell
// whether the child is renewing, so it never signals before the limit.
//
// The child reads its input from a file and writes to files, so it needs no
// pipe to this process, and runs in its own process group. When ctx ends first
// the call returns at once with ErrStdin and a Settled channel while the child
// keeps running; it is killed with its group only renewalGrace after the
// deadline. A later call waits for the earlier child to exit, within its own
// ctx. If this process exits, the child is left to end on its own.
func StdinCommandRenewal(ctx context.Context, request StdinRequest) (ReadResult, error) {
	invalid := ReadResult{ExitCode: -1}
	if !validStdinRequest(ctx, request) {
		return invalid, ErrStdin
	}
	select {
	case renewalGate <- struct{}{}:
	case <-ctx.Done():
		return invalid, ErrStdin
	}
	dir, err := os.MkdirTemp("", "kagikae-stdin-")
	if err != nil {
		<-renewalGate
		return invalid, ErrStdin
	}
	settled := make(chan struct{})
	finish := func() {
		_ = os.RemoveAll(dir)
		<-renewalGate
		close(settled)
	}
	cmd, err := startRenewalChild(dir, request)
	if err != nil {
		finish()
		if errors.Is(err, errRenewalStart) {
			return invalid, ErrStdinUnavailable
		}
		return invalid, ErrStdin
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	select {
	case err := <-exited:
		result, readErr := collectRenewalChild(dir, cmd, err)
		finish()
		return result, readErr
	case <-ctx.Done():
	}
	deadline, _ := ctx.Deadline()
	go func() {
		timer := time.NewTimer(time.Until(deadline) + renewalGrace)
		defer timer.Stop()
		select {
		case <-exited:
		case <-timer.C:
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			<-exited
		}
		finish()
	}()
	return ReadResult{ExitCode: -1, Settled: settled}, ErrStdin
}

var errRenewalStart = errors.New("child did not start")

func startRenewalChild(dir string, request StdinRequest) (*exec.Cmd, error) {
	input := filepath.Join(dir, "in")
	if os.WriteFile(input, request.Input, 0o600) != nil {
		return nil, ErrStdin
	}
	in, err := os.Open(input)
	if err != nil {
		return nil, ErrStdin
	}
	defer in.Close()
	out, err := os.OpenFile(filepath.Join(dir, "out"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, ErrStdin
	}
	defer out.Close()
	warn, err := os.OpenFile(filepath.Join(dir, "err"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, ErrStdin
	}
	defer warn.Close()
	cmd := exec.Command(request.Binary, request.Args...)
	configureStdinCommand(cmd, request)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = in, out, warn
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if cmd.Start() != nil {
		return nil, errRenewalStart
	}
	return cmd, nil
}

func collectRenewalChild(dir string, cmd *exec.Cmd, waitErr error) (ReadResult, error) {
	result := ReadResult{ExitCode: 0}
	if info, err := os.Stat(filepath.Join(dir, "err")); err == nil && info.Size() > 0 {
		result.Warning = true
	}
	if waitErr != nil {
		result.ExitCode = cmd.ProcessState.ExitCode()
		return result, ErrStdin
	}
	file, err := os.Open(filepath.Join(dir, "out"))
	if err != nil {
		return result, ErrStdin
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, MaxStdinOutput+1))
	if err != nil {
		return result, ErrStdin
	}
	if len(data) > MaxStdinOutput {
		return result, ErrStdinOutputLimit
	}
	result.Stdout = data
	return result, nil
}
