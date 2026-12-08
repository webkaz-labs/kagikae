//go:build darwin || linux

package runner

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"github.com/webkaz-labs/kagikae/internal/lock"
)

type detachedTaskWaitEndedError struct{}

func (detachedTaskWaitEndedError) Error() string { return "stopped waiting for the detached task" }

// ErrDetachedTaskWaitEnded means the worker started and owns its work and
// leases independently of the caller, which stopped waiting for its receipt.
var ErrDetachedTaskWaitEnded error = detachedTaskWaitEndedError{}

// RunDetachedLeasedTask invokes an internal kae worker. Its output is a final
// receipt, written after its own child has completed. The caller's context
// bounds the wait for that receipt. It never signals the worker. On return
// after a successful start, drop the caller's leases with Close, not Release.
func RunDetachedLeasedTask(ctx context.Context, dir string, env, args []string, leases []*lock.Lock, request []byte) ([]byte, error) {
	const limit = 1 << 20
	if !filepath.IsAbs(dir) || env == nil || len(args) == 0 || len(leases) == 0 || len(request) > limit {
		return nil, ownedStdioError{}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	executable, err := os.Executable()
	if err != nil {
		return nil, ownedStdioError{}
	}
	worker := exec.Command(executable, args...)
	worker.Dir, worker.Env = dir, env
	worker.Stdin = bytes.NewReader(request)
	worker.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	for _, lease := range leases {
		if lease == nil || lease.GuardFile() == nil {
			return nil, ownedStdioError{}
		}
		worker.ExtraFiles = append(worker.ExtraFiles, lease.GuardFile())
	}
	output, err := worker.StdoutPipe()
	if err != nil {
		return nil, ownedStdioError{}
	}
	if worker.Start() != nil {
		_ = output.Close()
		return nil, ownedStdioError{}
	}

	type receipt struct {
		data []byte
		err  error
	}
	done := make(chan receipt, 1)
	go func() {
		data, readErr := io.ReadAll(io.LimitReader(output, limit+1))
		_, drainErr := io.Copy(io.Discard, output)
		waitErr := worker.Wait()
		if readErr != nil || drainErr != nil || waitErr != nil || len(data) > limit {
			done <- receipt{err: ownedStdioError{}}
			return
		}
		done <- receipt{data: data}
	}()
	select {
	case complete := <-done:
		return complete.data, complete.err
	case <-ctx.Done():
		return nil, ErrDetachedTaskWaitEnded
	}
}
