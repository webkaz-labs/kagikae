package runner

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
)

const codexTUIGuardArg = "__codex-tui-guard"

const (
	CodexTUIProcessFile   = "engine.pid"
	CodexTUIReferenceFile = ".kae-app-server"
)

// Codex can index existing rollout history before publishing its listener.
const CodexTUIStartupTimeout = 5 * time.Minute

// CodexTUIStopGrace is how long the guard lets the account server exit after
// SIGTERM before it kills it. The server finishes a login renewal in flight
// first, and codex allows the provider 45 seconds to answer one; killing the
// server before it saves the answer loses the login. The guard holds the setup
// lock meanwhile, so a launch waits longer than this for that lock.
const CodexTUIStopGrace = time.Minute

// codexTUIStopGrace is CodexTUIStopGrace except in tests.
var codexTUIStopGrace = CodexTUIStopGrace

// StartCodexTUIGuard detaches the account server from the launching terminal.
// The caller holds the setup lock until the engine PID is published. The guard
// inherits the credential and lifecycle leases, managed home and reference file.
// engineArgs go to the server.
func StartCodexTUIGuard(ctx context.Context, env []string, leases []*lock.Lock, home, ref *os.File, binary, socket, lockDir, setup, clients string, engineArgs ...string) (*CodexTUIGuardHandle, error) {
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
	status, report, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer report.Close()
	args := append([]string{codexTUIGuardArg, bin, socket, lockDir, setup, clients, strconv.Itoa(len(leases))}, engineArgs...)
	guard := exec.Command(self, args...)
	guard.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	for _, lease := range leases {
		guard.ExtraFiles = append(guard.ExtraFiles, lease.GuardFile())
	}
	guard.ExtraFiles = append(guard.ExtraFiles, home, ref, report)
	if len(env) > 0 {
		guard.Env = Environ(env...)
	}
	if err := guard.Start(); err != nil {
		_ = status.Close()
		return nil, err
	}
	done := make(chan error, 1)
	go func() {
		defer close(done)
		done <- guard.Wait()
	}()
	events := make(chan CodexTUIStartupEvent, 2)
	go readCodexTUIStartupEvents(status, events)
	return &CodexTUIGuardHandle{Startup: events, Done: done, status: status}, nil
}

// CodexTUIGuard is a private entry point. Descriptor 3 is the credential lease.
// The credential writer never inherits the lease descriptors. The socket
// directory also serves as a fence if this guard exits without cleanup.
func CodexTUIGuard(args []string) (int, bool) {
	if len(args) == 0 || args[0] != codexTUIGuardArg {
		return 0, false
	}
	if len(args) < 7 {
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
	statusFD := 5 + count
	for fd := 3; fd <= statusFD; fd++ {
		syscall.CloseOnExec(fd)
	}
	defer lease.Close()
	status := os.NewFile(uintptr(statusFD), "codex app-server startup")
	defer status.Close()
	statusInfo, err := status.Stat()
	if err != nil || statusInfo.Mode()&os.ModeNamedPipe == 0 || unix.SetNonblock(statusFD, true) != nil {
		return 1, true
	}
	socketDir := filepath.Dir(socket)
	if filepath.Dir(socketDir) != "/tmp" || filepath.Base(socket) != "app.sock" ||
		!strings.HasPrefix(filepath.Base(socketDir), "kae-codex-tui-") {
		return 1, true
	}
	pidPath := filepath.Join(socketDir, CodexTUIProcessFile)
	home := os.Getenv("CODEX_HOME")
	homeFile := os.NewFile(uintptr(3+count), home)
	defer homeFile.Close()
	ref := os.NewFile(uintptr(4+count), CodexTUIReferenceFile)
	if ref != nil {
		defer ref.Close()
	}
	homeInfo, err := homeFile.Stat()
	if err != nil || !homeInfo.IsDir() || !privateCodexConnectionEntry(homeInfo, homeInfo.Mode().Perm()) ||
		homeInfo.Mode().Perm()&0o077 != 0 || !filepath.IsAbs(home) {
		return 1, true
	}
	homeFD := int(homeFile.Fd())
	original, record := captureCodexTUIReference(homeFD, ref, socket)
	var gate, idle *lock.Lock
	var engineStopped bool
	defer func() {
		_ = os.Remove(socket)
		_ = os.Remove(pidPath)
		if err := os.Remove(socketDir); (err == nil || errors.Is(err, fs.ErrNotExist)) && engineStopped && original != nil {
			retireCodexTUIReference(homeFD, original, record)
		}
		_ = lease.Close()
		idle.Release()
		gate.Release()
	}()
	currentHome, err := os.Lstat(home)
	if err != nil || !os.SameFile(homeInfo, currentHome) {
		engineStopped = true
		return 1, true
	}
	engine := exec.Command(bin, append([]string{"app-server", "--listen", "unix://" + socket}, args[7:]...)...)
	engine.Dir = home
	startup := &codexTUIStartupStderr{statusFD: statusFD}
	engine.Stderr = startup
	// A child of the engine may outlive it while holding stderr open.
	engine.WaitDelay = time.Second
	if err := engine.Start(); err != nil {
		engineStopped = true
		return 1, true
	}
	if err := os.WriteFile(pidPath, []byte(strconv.Itoa(engine.Process.Pid)), 0o600); err != nil {
		_ = engine.Process.Kill()
		_ = engine.Wait()
		engineStopped = engine.ProcessState != nil
		return 1, true
	}
	startupDeadline := time.Now().Add(CodexTUIStartupTimeout)
	var listener codexTUIListener
	done := make(chan error, 1)
	go func() { done <- engine.Wait() }()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case err := <-done:
			engineStopped = engine.ProcessState != nil
			startup.reportExit(engine.ProcessState)
			if err != nil && !errors.Is(err, exec.ErrWaitDelay) {
				return 1, true
			}
			return 0, true
		case <-ticker.C:
			if !listener.handlesSignals(socket) && time.Now().Before(startupDeadline) {
				continue
			}
			startup.stop()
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
			timer := time.NewTimer(codexTUIStopGrace)
			select {
			case <-done:
			case <-timer.C:
				_ = engine.Process.Kill()
				<-done
			}
			timer.Stop()
			engineStopped = engine.ProcessState != nil
			startup.reportExit(engine.ProcessState)
			return 0, true
		}
	}
}

func captureCodexTUIReference(homeFD int, ref *os.File, socket string) (os.FileInfo, []byte) {
	if ref == nil {
		return nil, nil
	}
	original, err := ref.Stat()
	if err != nil {
		return nil, nil
	}
	current, err := openPrivateCodexFileAt(homeFD, CodexTUIReferenceFile, unix.O_RDONLY)
	if err != nil {
		return nil, nil
	}
	defer current.Close()
	info, err := current.Stat()
	if err != nil || info.Mode() != 0o600 || !os.SameFile(original, info) {
		return nil, nil
	}
	const digestLen = 2 * sha256.Size
	buf := make([]byte, len(socket)+2+digestLen+len(constants.RunConnectionTerminalLocal)+1)
	n, err := current.ReadAt(buf, 0)
	if err != io.EOF {
		return nil, nil
	}
	endpoint, rest, _ := strings.Cut(string(buf[:n]), "\n")
	key, mode, _ := strings.Cut(rest, "\n")
	if endpoint != socket || len(key) != digestLen ||
		(mode != constants.RunConnectionTerminalLocal && mode != constants.RunConnectionShared) {
		return nil, nil
	}
	if _, err := hex.DecodeString(key); err != nil {
		return nil, nil
	}
	return original, buf[:n]
}

// The guard still holds the exclusive credential lease, so another managed
// launcher cannot publish a replacement between validation and removal.
func retireCodexTUIReference(homeFD int, original os.FileInfo, record []byte) {
	current, err := openPrivateCodexFileAt(homeFD, CodexTUIReferenceFile, unix.O_RDONLY)
	if err != nil {
		return
	}
	defer current.Close()
	opened, err := current.Stat()
	if err != nil || opened.Mode() != 0o600 || !os.SameFile(original, opened) {
		return
	}
	buf := make([]byte, len(record)+1)
	n, err := current.ReadAt(buf, 0)
	if err != io.EOF || !bytes.Equal(buf[:n], record) {
		return
	}
	expected := opened.Sys().(*syscall.Stat_t)
	var info unix.Stat_t
	if unix.Fstatat(homeFD, CodexTUIReferenceFile, &info, unix.AT_SYMLINK_NOFOLLOW) == nil &&
		info.Dev == expected.Dev && info.Ino == expected.Ino && info.Mode == unix.S_IFREG|0o600 &&
		info.Nlink == 1 && int(info.Uid) == os.Geteuid() {
		_ = unix.Unlinkat(homeFD, CodexTUIReferenceFile, 0)
	}
}

// codexTUIListener follows a starting server by its socket.
type codexTUIListener struct{ published bool }

// handlesSignals reports a server that can be asked to stop. The server
// publishes its listener just before it handles SIGTERM, so the call that first
// sees the listener still reports false.
func (l *codexTUIListener) handlesSignals(socket string) bool {
	if l.published {
		return true
	}
	info, err := os.Stat(socket)
	l.published = err == nil && info.Mode()&os.ModeSocket != 0
	return false
}
