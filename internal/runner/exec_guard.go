package runner

import (
	"context"
	"io"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"

	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/lock"
)

const execLockGuardArg = "__run-lock-guard"

// ExecInteractive replaces kae while a detached helper keeps the locks
// alive. Only the helper receives the descriptors; the launched tool and its
// children cannot hold the locks open after it exits.
var ExecInteractive = func(ctx context.Context, extraEnv []string, locks []*lock.Lock, name string, args ...string) error {
	path, err := exec.LookPath(name)
	if err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	ready, notify, err := os.Pipe()
	if err != nil {
		return err
	}
	defer ready.Close()
	defer notify.Close()
	waitUntil, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	deadline, _ := waitUntil.Deadline()
	if err := ready.SetReadDeadline(deadline); err != nil {
		return err
	}
	stop := context.AfterFunc(waitUntil, func() { _ = ready.Close() })
	defer stop()
	guard := exec.Command(self, execLockGuardArg, strconv.Itoa(os.Getpid()))
	guard.Env = []string{}
	guard.Stdout = notify
	guard.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	for _, held := range locks {
		guard.ExtraFiles = append(guard.ExtraFiles, held.GuardFile())
	}
	if err := guard.Start(); err != nil {
		return err
	}
	defer func() {
		_ = guard.Process.Kill()
		_ = guard.Wait()
	}()
	_ = notify.Close()
	var ack [1]byte
	if _, err := io.ReadFull(ready, ack[:]); err != nil || ack[0] != 1 {
		return l10n.Errorf("could not establish the run lock guard")
	}
	if err := waitUntil.Err(); err != nil {
		return err
	}
	child := exec.Command(path, args...)
	setExtraEnv(child, extraEnv)
	return syscall.Exec(path, append([]string{name}, args...), child.Environ())
}

// ExecLockGuard handles the private entrypoint used by ExecInteractive. Its
// inherited lock files are closed by the kernel when the helper exits.
func ExecLockGuard(args []string) (int, bool) {
	if len(args) == 0 || args[0] != execLockGuardArg {
		return 0, false
	}
	if len(args) != 2 {
		return 1, true
	}
	pid, err := strconv.Atoi(args[1])
	if err != nil || pid != os.Getppid() || pid <= 1 {
		return 1, true
	}
	wait, err := watchProcessExit(pid)
	if err != nil {
		return 1, true
	}
	if _, err := os.Stdout.Write([]byte{1}); err != nil {
		return 1, true
	}
	_ = os.Stdout.Close()
	wait()
	return 0, true
}
