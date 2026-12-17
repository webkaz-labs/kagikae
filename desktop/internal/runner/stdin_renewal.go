//go:build darwin || linux

package runner

import (
	"context"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// Codex lets the provider take renewalAnswerTimeout to answer a login renewal
// (docs/ADAPTERS.md § Codex shared-config launch). renewalLimit is how long
// after its start a child may run before it is killed; it is the limit the kae
// guard uses (docs/SECURITY.md § Concurrency), and a test in the root module
// keeps both equal to the CLI's values. A child killed after the provider
// answered and before Codex saved the answer loses the login.
//
// The two are variables so that tests can read them from source and shorten
// the limit.
var (
	renewalAnswerTimeout = 45 * time.Second
	renewalLimit         = 5 * time.Minute
)

// Tests replace the clock to move time between a child's start and its cancel.
var (
	renewalNow   = time.Now
	renewalAfter = time.After
)

// renewalGate admits one child at a time: a second Codex client would renew
// with the refresh token the first may have just replaced.
var renewalGate = make(chan struct{}, 1)

// StdinCommandRenewal is StdinCommand for a child that may be renewing a login
// and so must not be killed when the caller stops waiting. It cannot tell
// whether the child is renewing, so it never signals before renewalLimit.
//
// The child reads its input from an unlinked file and writes to unlinked files,
// so it needs no pipe to this process, and runs in its own process group. When
// ctx ends first the call returns at once with ErrStdin and a Settled channel
// while the child keeps running; it is killed with its group renewalLimit after
// it started. A later call waits for the earlier child to exit, within its own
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
	// Both can be ready at once and select picks at random.
	if ctx.Err() != nil {
		<-renewalGate
		return invalid, ErrStdin
	}
	started := renewalNow()
	files, err := openRenewalFiles(request.Input)
	if err != nil {
		<-renewalGate
		return invalid, ErrStdin
	}
	settled := make(chan struct{})
	finish := func() {
		files.close()
		<-renewalGate
		close(settled)
	}
	cmd := exec.Command(request.Binary, request.Args...)
	configureStdinCommand(cmd, request)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = files.in, files.out, files.warn
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if cmd.Start() != nil {
		finish()
		return invalid, ErrStdinUnavailable
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	select {
	case err := <-exited:
		result, readErr := files.collect(cmd, err)
		finish()
		return result, readErr
	case <-ctx.Done():
	}
	killAfter := started.Add(renewalLimit).Sub(renewalNow())
	go func() {
		select {
		case <-exited:
		case <-renewalAfter(killAfter):
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			<-exited
		}
		finish()
	}()
	return ReadResult{ExitCode: -1, Settled: settled}, ErrStdin
}

type renewalFiles struct{ in, out, warn *os.File }

// openRenewalFiles creates the child's three files and unlinks them at once,
// so nothing is left behind however the child or this process ends.
func openRenewalFiles(input []byte) (renewalFiles, error) {
	var files renewalFiles
	for _, target := range []**os.File{&files.in, &files.out, &files.warn} {
		file, err := os.CreateTemp("", "kagikae-stdin-")
		if err != nil {
			files.close()
			return renewalFiles{}, err
		}
		*target = file
		if err := os.Remove(file.Name()); err != nil {
			files.close()
			return renewalFiles{}, err
		}
	}
	if _, err := files.in.Write(input); err != nil {
		files.close()
		return renewalFiles{}, err
	}
	if _, err := files.in.Seek(0, io.SeekStart); err != nil {
		files.close()
		return renewalFiles{}, err
	}
	return files, nil
}

func (f renewalFiles) close() {
	for _, file := range []*os.File{f.in, f.out, f.warn} {
		if file != nil {
			_ = file.Close()
		}
	}
}

func (f renewalFiles) collect(cmd *exec.Cmd, waitErr error) (ReadResult, error) {
	result := ReadResult{ExitCode: 0}
	if info, err := f.warn.Stat(); err == nil && info.Size() > 0 {
		result.Warning = true
	}
	if waitErr != nil {
		result.ExitCode = cmd.ProcessState.ExitCode()
		return result, ErrStdin
	}
	data, err := io.ReadAll(io.NewSectionReader(f.out, 0, MaxStdinOutput+1))
	if err != nil {
		return result, ErrStdin
	}
	if len(data) > MaxStdinOutput {
		return result, ErrStdinOutputLimit
	}
	result.Stdout = data
	return result, nil
}
