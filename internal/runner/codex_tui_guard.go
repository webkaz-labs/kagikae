package runner

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/webkaz-labs/kagikae/internal/lock"
)

const codexTUIGuardArg = "__codex-tui-guard"

const CodexTUIProcessFile = "engine.pid"

// Codex can index existing rollout history before publishing its listener.
const CodexTUIStartupTimeout = 5 * time.Minute

// StartCodexTUIGuard detaches the account server from the launching terminal.
// The caller holds the setup lock until the engine PID is published. The guard
// inherits only the credential and lifecycle leases.
func StartCodexTUIGuard(ctx context.Context, env []string, leases []*lock.Lock, binary, socket, lockDir, setup, clients string) (<-chan error, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	bin, err := exec.LookPath(binary)
	if err != nil {
		return nil, err
	}
	bin, err = filepath.Abs(bin)
	if err != nil {
		return nil, err
	}
	guard := exec.Command(self, codexTUIGuardArg, bin, socket, lockDir, setup, clients, strconv.Itoa(len(leases)))
	guard.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	for _, lease := range leases {
		guard.ExtraFiles = append(guard.ExtraFiles, lease.GuardFile())
	}
	setExtraEnv(guard, env)
	if err := guard.Start(); err != nil {
		return nil, err
	}
	done := make(chan error, 1)
	go func() { done <- guard.Wait() }()
	return done, nil
}

// CodexTUIGuard is a private entry point. Descriptor 3 is the credential lease.
// The credential writer never inherits the lease descriptors. The socket
// directory also serves as a fence if this guard exits without cleanup.
func CodexTUIGuard(args []string) (int, bool) {
	if len(args) == 0 || args[0] != codexTUIGuardArg {
		return 0, false
	}
	if len(args) != 7 {
		return 1, true
	}
	bin, socket, lockDir, setup, clients := args[1], args[2], args[3], args[4], args[5]
	count, err := strconv.Atoi(args[6])
	if err != nil || count < 1 || count > 16 {
		return 1, true
	}
	lease := os.NewFile(3, "codex shared-config lease")
	if lease == nil {
		return 1, true
	}
	if _, err := lease.Stat(); err != nil {
		_ = lease.Close()
		return 1, true
	}
	for fd := 3; fd < 3+count; fd++ {
		syscall.CloseOnExec(fd)
	}
	defer lease.Close()
	socketDir := filepath.Dir(socket)
	if filepath.Dir(socketDir) != "/tmp" || filepath.Base(socket) != "app.sock" ||
		!strings.HasPrefix(filepath.Base(socketDir), "kae-codex-tui-") {
		return 1, true
	}
	pidPath := filepath.Join(socketDir, CodexTUIProcessFile)
	var gate, idle *lock.Lock
	defer func() {
		_ = os.Remove(socket)
		_ = os.Remove(pidPath)
		_ = os.Remove(socketDir)
		_ = lease.Close()
		idle.Release()
		gate.Release()
	}()
	engine := exec.Command(bin, "app-server", "--listen", "unix://"+socket)
	engine.Dir = os.Getenv("CODEX_HOME")
	if err := engine.Start(); err != nil {
		return 1, true
	}
	if err := os.WriteFile(pidPath, []byte(strconv.Itoa(engine.Process.Pid)), 0o600); err != nil {
		_ = engine.Process.Kill()
		_ = engine.Wait()
		return 1, true
	}
	startupDeadline := time.Now().Add(CodexTUIStartupTimeout)
	listenerPublished := false
	done := make(chan error, 1)
	go func() { done <- engine.Wait() }()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case err := <-done:
			if err != nil {
				return 1, true
			}
			return 0, true
		case <-ticker.C:
			listenerPublished = listenerPublished || codexTUIListenerPublished(socket)
			if !listenerPublished && time.Now().Before(startupDeadline) {
				continue
			}
			gate, err = lock.Acquire(lockDir, setup)
			if err != nil {
				continue
			}
			idle, err = lock.Acquire(lockDir, clients)
			if err != nil {
				gate.Release()
				gate = nil
				continue
			}
			_ = engine.Process.Signal(syscall.SIGTERM)
			timer := time.NewTimer(3 * time.Second)
			select {
			case <-done:
			case <-timer.C:
				_ = engine.Process.Kill()
				<-done
			}
			timer.Stop()
			return 0, true
		}
	}
}

func codexTUIListenerPublished(socket string) bool {
	info, err := os.Stat(socket)
	return err == nil && info.Mode()&os.ModeSocket != 0
}
