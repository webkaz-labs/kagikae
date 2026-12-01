package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"

	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/lock"
)

const (
	execLockGuardArg = "__run-lock-guard"
	execLockChildArg = "__run-lock-child"
	runLockModeCodex = "codex"
	runLockModeChild = "child"

	runLockReady              byte = 1
	runLockWatcherUnavailable byte = 2
)

var errRunLockWatcherUnavailable = l10n.Errorf("could not establish the run lock guard")

type runLocksKey struct{}

// WithRunLocks lets RunInteractive pass caller-held locks to the process guard.
// The caller retains its locks until RunInteractive returns, including on hosts
// where process-exit observation is unavailable.
func WithRunLocks(ctx context.Context, locks ...*lock.Lock) context.Context {
	return context.WithValue(ctx, runLocksKey{}, locks)
}

// ExecInteractive replaces kae while a detached helper keeps the locks
// alive. Only the helper receives the descriptors; the launched tool and its
// children cannot hold the locks open after it exits.
var ExecInteractive = func(ctx context.Context, extraEnv []string, locks []*lock.Lock, name string, args ...string) error {
	path, err := exec.LookPath(name)
	if err != nil {
		return err
	}
	var observation *codexConnectionLaunch
	if launch, ok := ctx.Value(codexConnectionKey{}).(codexConnectionLaunch); ok {
		observation = &launch
	}
	guard, err := startRunLockGuard(ctx, os.Getpid(), locks, observation)
	if err != nil {
		return err
	}
	defer stopRunLockGuard(guard)
	child := exec.Command(path, args...)
	setExtraEnv(child, extraEnv)
	return syscall.Exec(path, append([]string{name}, args...), child.Environ())
}

var startRunLockGuard = func(ctx context.Context, pid int, locks []*lock.Lock, launch *codexConnectionLaunch) (*exec.Cmd, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	ready, notify, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer ready.Close()
	defer notify.Close()
	waitUntil, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	deadline, _ := waitUntil.Deadline()
	if err := ready.SetReadDeadline(deadline); err != nil {
		return nil, err
	}
	stop := context.AfterFunc(waitUntil, func() { _ = ready.Close() })
	defer stop()
	guard := exec.Command(self, execLockGuardArg, strconv.Itoa(pid))
	guard.Env = []string{}
	guard.Stdout = notify
	guard.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if launch != nil {
		data, err := json.Marshal(launch)
		if err != nil {
			return nil, err
		}
		guard.Args = append(guard.Args, runLockModeCodex)
		guard.Stdin = bytes.NewReader(data)
	} else if pid != os.Getpid() {
		guard.Args = append(guard.Args, runLockModeChild)
	}
	if pid != os.Getpid() {
		guard.Args = append(guard.Args, strconv.Itoa(os.Getpid()))
	}
	for _, held := range locks {
		guard.ExtraFiles = append(guard.ExtraFiles, held.GuardFile())
	}
	if err := guard.Start(); err != nil {
		return nil, err
	}
	_ = notify.Close()
	status, err := readRunLockStatus(ready)
	if err != nil || status != runLockReady {
		stopRunLockGuard(guard)
		if err == nil && status == runLockWatcherUnavailable && waitUntil.Err() == nil {
			return nil, errRunLockWatcherUnavailable
		}
		return nil, l10n.Errorf("could not establish the run lock guard")
	}
	if err := waitUntil.Err(); err != nil {
		stopRunLockGuard(guard)
		return nil, err
	}
	return guard, nil
}

func stopRunLockGuard(guard *exec.Cmd) {
	_ = guard.Process.Kill()
	_ = guard.Wait()
}

func readRunLockStatus(source io.Reader) (byte, error) {
	var ack [1]byte
	_, err := io.ReadFull(source, ack[:])
	return ack[0], err
}

func runLockCapabilityUnavailable(err error) bool {
	return errors.Is(err, errors.ErrUnsupported) || errors.Is(err, syscall.ENOSYS) ||
		errors.Is(err, syscall.ENOTSUP) || errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM)
}

func reportRunLockIdentityUnavailable(pid int, err error) {
	var pathErr *os.PathError
	if runLockCapabilityUnavailable(err) ||
		(errors.Is(err, fs.ErrNotExist) && errors.As(err, &pathErr) && syscall.Kill(pid, 0) == nil) {
		_, _ = os.Stdout.Write([]byte{runLockWatcherUnavailable})
	}
}

// ExecLockGuard handles the private run guard and foreground child entrypoints.
func ExecLockGuard(args []string) (int, bool) {
	if len(args) == 0 {
		return 0, false
	}
	if args[0] == leasedStdioGuardArg {
		return leasedStdioGuard(args[1:]), true
	}
	if args[0] == execLockChildArg {
		return execGuardedChild(args), true
	}
	if args[0] != execLockGuardArg {
		return 0, false
	}
	if len(args) < 2 || len(args) > 4 {
		return 1, true
	}
	sibling := len(args) == 4
	observeCodex := len(args) >= 3 && args[2] == runLockModeCodex
	if len(args) >= 3 && !observeCodex && (!sibling || args[2] != runLockModeChild) {
		return 1, true
	}
	pid, err := strconv.Atoi(args[1])
	parent := os.Getppid()
	if err != nil || pid <= 1 || parent <= 1 {
		return 1, true
	}
	var identity codexProcessIdentity
	var identityErr error
	if sibling || observeCodex {
		identity, identityErr = readCodexProcessIdentity(pid)
	}
	if sibling {
		issuer, err := strconv.Atoi(args[3])
		if err != nil || issuer != parent {
			return 1, true
		}
		if identityErr != nil {
			reportRunLockIdentityUnavailable(pid, identityErr)
			return 1, true
		}
		if identity.Parent != parent {
			return 1, true
		}
	} else if pid != parent {
		return 1, true
	}
	wait, err := watchProcessExit(pid)
	if os.Getppid() != parent {
		return 1, true
	}
	if err != nil {
		if runLockCapabilityUnavailable(err) {
			_, _ = os.Stdout.Write([]byte{runLockWatcherUnavailable})
		}
		return 1, true
	}
	if sibling {
		watched, err := readCodexProcessIdentity(pid)
		if err != nil {
			reportRunLockIdentityUnavailable(pid, err)
			return 1, true
		}
		if watched != identity {
			return 1, true
		}
	}
	if observeCodex {
		var launch codexConnectionLaunch
		if json.NewDecoder(io.LimitReader(os.Stdin, 1<<20)).Decode(&launch) == nil && identityErr == nil {
			defer registerCodexConnectionBirth(launch, pid, identity.Birth).close()
		}
	}
	if _, err := os.Stdout.Write([]byte{runLockReady}); err != nil {
		return 1, true
	}
	_ = os.Stdout.Close()
	wait()
	return 0, true
}
