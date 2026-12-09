package runner

import (
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	quotaHandoffEnv       = "KAE_QUOTA_HANDOFF_SOCKET"
	legacyQuotaHandoffEnv = "KAE_QUOTA_SWITCH_HANDOFF"
	quotaHandoffLimit     = 4096
	quotaHandoffWait      = 100 * time.Millisecond
	quotaConnectWait      = time.Second
)

// QuotaHandoff keeps the latest opaque receipt for one app lifetime.
type QuotaHandoff struct {
	executableGuard func(string) error
	mu              sync.Mutex
	receipt         []byte
	closed          bool
	active          map[*quotaExchange]struct{}
}

// SetExecutableGuard binds the CLI used by this app before any commands start.
func (h *QuotaHandoff) SetExecutableGuard(guard func(string) error) {
	h.executableGuard = guard
}

func (h *QuotaHandoff) permitsExecutable(path string) bool {
	return h == nil || h.executableGuard == nil || h.executableGuard(path) == nil
}

func (h *QuotaHandoff) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	h.receipt = nil
	for exchange := range h.active {
		exchange.abort()
	}
	h.active = nil
}

func (h *QuotaHandoff) replace(receipt []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.closed {
		h.receipt = receipt
	}
}

func withoutQuotaHandoff(env []string) []string {
	return slices.DeleteFunc(env, func(value string) bool {
		name, _, _ := strings.Cut(value, "=")
		return strings.EqualFold(name, quotaHandoffEnv) || strings.EqualFold(name, legacyQuotaHandoffEnv)
	})
}

type quotaExchange struct {
	listener  *net.UnixListener
	directory string
	done      chan []byte
	unlink    sync.Once
	mu        sync.Mutex
	conn      *net.UnixConn
	aborted   bool
}

func (h *QuotaHandoff) start(cmd *exec.Cmd, capture bool) (*quotaExchange, error) {
	if h == nil || runtime.GOOS != "darwin" {
		return nil, cmd.Start()
	}
	x := h.openExchange()
	if x == nil {
		return nil, cmd.Start()
	}
	cmd.Env = append(cmd.Env, quotaHandoffEnv+"="+x.listener.Addr().String())
	if err := cmd.Start(); err != nil {
		x.abort()
		h.forgetExchange(x)
		return nil, err
	}
	childPID := cmd.Process.Pid
	go func() { x.done <- h.exchange(x, childPID, capture) }()
	return x, nil
}

func (h *QuotaHandoff) openExchange() *quotaExchange {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil
	}
	// Darwin sockaddr_un limits the pathname to 103 bytes plus its terminator.
	dir, err := os.MkdirTemp("/private/tmp", "kae-quota-")
	if err != nil {
		return nil
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(dir, "s"), Net: "unix"})
	if err != nil {
		_ = os.Remove(dir)
		return nil
	}
	x := &quotaExchange{listener: listener, directory: dir, done: make(chan []byte, 1)}
	if h.active == nil {
		h.active = make(map[*quotaExchange]struct{})
	}
	h.active[x] = struct{}{}
	return x
}

func (h *QuotaHandoff) forgetExchange(x *quotaExchange) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.active, x)
}

func (h *QuotaHandoff) exchange(x *quotaExchange, childPID int, capture bool) []byte {
	defer h.forgetExchange(x)
	defer x.closeListener()
	if err := x.listener.SetDeadline(time.Now().Add(quotaConnectWait)); err != nil {
		return nil
	}
	for {
		conn, err := x.listener.AcceptUnix()
		if err != nil {
			return nil
		}
		if quotaSocketPeerPID(conn) == childPID {
			return h.exchangeWithChild(x, conn, capture)
		}
		_ = conn.Close()
	}
}

func (h *QuotaHandoff) exchangeWithChild(x *quotaExchange, conn *net.UnixConn, capture bool) []byte {
	defer conn.Close()
	x.closeListener()
	x.mu.Lock()
	if x.aborted {
		x.mu.Unlock()
		return nil
	}
	x.conn = conn
	x.mu.Unlock()
	if !h.sendReceipt(conn) {
		return nil
	}
	if !capture {
		// Keep the peer connected until the CLI verifies our PID and closes.
		if conn.SetReadDeadline(time.Now().Add(quotaConnectWait)) == nil {
			var unexpected [1]byte
			_, _ = conn.Read(unexpected[:])
		}
		return nil
	}
	receipt, err := io.ReadAll(io.LimitReader(conn, quotaHandoffLimit+1))
	if err != nil || len(receipt) == 0 || len(receipt) > quotaHandoffLimit {
		return nil
	}
	return receipt
}

func (h *QuotaHandoff) sendReceipt(conn *net.UnixConn) bool {
	if err := conn.SetWriteDeadline(time.Now().Add(quotaHandoffWait)); err != nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return false
	}
	_, err := conn.Write(h.receipt)
	return err == nil && conn.CloseWrite() == nil
}

func (x *quotaExchange) closeListener() {
	x.unlink.Do(func() {
		_ = x.listener.Close()
		_ = os.Remove(x.directory)
	})
}

func (x *quotaExchange) abort() {
	x.closeListener()
	x.mu.Lock()
	defer x.mu.Unlock()
	x.aborted = true
	if x.conn != nil {
		_ = x.conn.Close()
	}
}

// finish is called after the child exits. Cancel accepts immediately and allow
// a bounded drain for the already accepted connection.
func (x *quotaExchange) finish() []byte {
	if x == nil {
		return nil
	}
	x.closeListener()
	timer := time.NewTimer(quotaHandoffWait)
	defer timer.Stop()
	select {
	case receipt := <-x.done:
		return receipt
	case <-timer.C:
		x.abort()
		return nil
	}
}
