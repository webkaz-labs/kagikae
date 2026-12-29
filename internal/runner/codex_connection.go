package runner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/wsrpc"
)

// CodexAppServerGeneration identifies the engine behind a unique, managed
// socket reference without connecting. The guard supplies the engine PID.
func CodexAppServerGeneration(socket string, pid int) string {
	identity, err := readCodexProcessIdentity(pid)
	if err != nil {
		return ""
	}
	digest := sha256.Sum256(fmt.Appendf(nil, "%s\x00%d\x00%d\x00%d", socket, pid, identity.Birth.Seconds, identity.Birth.Fraction))
	return hex.EncodeToString(digest[:])
}

// CodexAppServerPeerGeneration derives the identity from the actual Unix peer.
func CodexAppServerPeerGeneration(socket string, conn net.Conn) string {
	peer, ok := conn.(*net.UnixConn)
	if !ok {
		return ""
	}
	pid, err := codexConnectionPeerPID(peer)
	if err != nil {
		return ""
	}
	return CodexAppServerGeneration(socket, pid)
}

// CaptureCodexAppServerPeer dials through base (the standard dialer when nil)
// and records the peer generation of the connection in *generation ("" when
// it cannot be read). Callers publish the identity only after the exchange
// succeeds.
func CaptureCodexAppServerPeer(base wsrpc.Dialer, generation *string) wsrpc.Dialer {
	if base == nil {
		base = (&net.Dialer{}).DialContext
	}
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		conn, err := base(ctx, network, address)
		if err == nil {
			*generation = CodexAppServerPeerGeneration(address, conn)
		}
		return conn, err
	}
}

type CodexConnectionScope struct {
	LockDir string
	Account string
	Home    string
}

type CodexConnection struct {
	PID         int    `json:"pid"`
	Route       string `json:"route"`
	ThreadID    string `json:"thread_id,omitempty"`
	Controller  bool   `json:"controller,omitempty"`
	TurnStarted bool   `json:"turn_started,omitempty"`
	// TurnGeneration comes from the enclosing live receipt, never from a row.
	TurnGeneration string `json:"-"`
}

type codexConnectionLaunch struct {
	Scope            CodexConnectionScope
	Route            string
	ThreadID         string
	ServerGeneration string
	locks            []*lock.Lock
}

type codexConnectionKey struct{}

func WithCodexConnection(ctx context.Context, scope CodexConnectionScope, route, threadID string, locks ...*lock.Lock) context.Context {
	return context.WithValue(ctx, codexConnectionKey{}, codexConnectionLaunch{
		Scope: scope, Route: route, ThreadID: threadID, locks: locks,
	})
}

// WithInitializedCodexSharedConnection records a successful shared launch
// exchange in the same lease that tracks the terminal process.
func WithInitializedCodexSharedConnection(ctx context.Context, scope CodexConnectionScope, generation string, locks ...*lock.Lock) context.Context {
	return context.WithValue(ctx, codexConnectionKey{}, codexConnectionLaunch{
		Scope: scope, Route: constants.RunConnectionShared, ServerGeneration: generation, locks: locks,
	})
}

type codexProcessBirth struct {
	Seconds  uint64
	Fraction uint64
}

// ProcessBirth is pid's start time as text, owned by this user: what tells a
// running process from a later one that reuses its pid. It fails for a process
// that is gone, belongs to another user, or on a platform without the read.
func ProcessBirth(pid int) (string, error) {
	identity, err := readCodexProcessIdentity(pid)
	if err != nil {
		return "", err
	}
	return strconv.FormatUint(identity.Birth.Seconds, 10) + "." + strconv.FormatUint(identity.Birth.Fraction, 10), nil
}

// ProcessIDReused reports whether the process that has pid now started after at, so that
// it is not the one that had the ID then. It is false when that cannot be read, as for a
// process of another user, and on Linux, where a start time is not a wall-clock time.
func ProcessIDReused(pid int, at time.Time) bool {
	identity, err := readCodexProcessIdentity(pid)
	return err == nil && identity.Birth.Seconds > 0 && time.Unix(int64(identity.Birth.Seconds), 0).After(at)
}

type codexProcessIdentity struct {
	Birth  codexProcessBirth
	Parent int
}

type codexConnectionRecord struct {
	Birth            codexProcessBirth
	Connections      []CodexConnection
	ServerGeneration string `json:",omitempty"`
}

type codexConnectionLease struct {
	path   string
	held   *os.File
	record codexConnectionRecord
}

const codexConnectionRecordLimit = 16 << 10

func (s CodexConnectionScope) connectionDir() (string, error) {
	if s.Account == "" || strings.ContainsRune(s.Account, 0) || !filepath.IsAbs(s.LockDir) || !filepath.IsAbs(s.Home) {
		return "", fs.ErrInvalid
	}
	home, err := filepath.EvalSymlinks(s.Home)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256([]byte(s.Account + "\x00" + home))
	return filepath.Join(s.LockDir, "codex-connection-"+hex.EncodeToString(digest[:])), nil
}

func registerCodexConnection(launch codexConnectionLaunch, pid int) *codexConnectionLease {
	process, err := readCodexProcessIdentity(pid)
	if err != nil {
		return nil
	}
	return registerCodexConnectionBirth(launch, pid, process.Birth)
}

func registerCodexConnectionBirth(launch codexConnectionLaunch, pid int, birth codexProcessBirth) *codexConnectionLease {
	connection := CodexConnection{PID: pid, Route: launch.Route, ThreadID: launch.ThreadID}
	if !validCodexConnection(connection) {
		return nil
	}
	dir, err := launch.Scope.connectionDir()
	if err != nil || os.MkdirAll(dir, 0o700) != nil || checkCodexConnectionDir(dir) != nil {
		return nil
	}
	name := strconv.Itoa(pid)
	path := lock.Path(dir, name)
	held, err := openPrivateCodexFile(path, unix.O_CREAT|unix.O_RDWR)
	if err != nil {
		return nil
	}
	if err := unix.Flock(int(held.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = held.Close()
		return nil
	}
	lease := &codexConnectionLease{
		path:   path,
		held:   held,
		record: codexConnectionRecord{Birth: birth, Connections: []CodexConnection{connection}, ServerGeneration: launch.ServerGeneration},
	}
	if lease.publish() != nil {
		lease.close()
		return nil
	}
	return lease
}

func (l *codexConnectionLease) publish() error {
	data, err := json.Marshal(l.record)
	if err != nil {
		return err
	}
	return patch.WriteFileAtomic(l.path+".json", data, 0o600)
}

func (l *codexConnectionLease) close() {
	if l == nil || l.held == nil {
		return
	}
	_ = os.Remove(l.path + ".json")
	_ = os.Remove(l.path)
	_ = l.held.Close()
	l.held = nil
}

// ObserveCodexConnections snapshots live launches for one PID, or all PIDs when pid is zero.
func ObserveCodexConnections(scope CodexConnectionScope, pid int) ([]CodexConnection, error) {
	return observeCodexConnections(scope, pid, "")
}

// HasInitializedCodexAppServer requires a live receipt for this exact engine
// from the selected launch mode. Older receipts still appear in status.
func HasInitializedCodexAppServer(scope CodexConnectionScope, generation, route string) (bool, error) {
	if generation == "" {
		return false, nil
	}
	connections, err := observeCodexConnections(scope, 0, generation)
	return slices.ContainsFunc(connections, func(connection CodexConnection) bool {
		return connection.Route == route
	}), err
}

func observeCodexConnections(scope CodexConnectionScope, pid int, generation string) ([]CodexConnection, error) {
	empty := []CodexConnection{}
	if pid < 0 {
		return empty, fs.ErrInvalid
	}
	if pid == 1 {
		return empty, nil
	}
	dir, err := scope.connectionDir()
	if err == nil {
		err = checkCodexConnectionDir(dir)
	}
	if errors.Is(err, fs.ErrNotExist) {
		return empty, nil
	}
	if err != nil {
		return empty, err
	}
	if pid == 0 {
		return listCodexConnections(dir, generation)
	}
	return observeCodexConnectionPID(dir, pid, generation)
}

func listCodexConnections(dir, generation string) ([]CodexConnection, error) {
	out := []CodexConnection{}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	var pids []int
	for _, entry := range entries {
		name, lockFile := strings.CutSuffix(entry.Name(), ".lock")
		if !lockFile {
			continue
		}
		pid, err := strconv.Atoi(name)
		if err == nil && pid > 1 && strconv.Itoa(pid) == name {
			pids = append(pids, pid)
		}
	}
	slices.Sort(pids)
	var readErr error
	for _, pid := range pids {
		connections, err := observeCodexConnectionPID(dir, pid, generation)
		out = append(out, connections...)
		if readErr == nil {
			readErr = err
		}
	}
	return out, readErr
}

func observeCodexConnectionPID(dir string, pid int, generation string) ([]CodexConnection, error) {
	empty := []CodexConnection{}
	path := lock.Path(dir, strconv.Itoa(pid))
	file, err := openPrivateCodexFile(path, unix.O_RDONLY)
	if errors.Is(err, fs.ErrNotExist) {
		return empty, nil
	}
	if err != nil {
		return empty, err
	}
	if held, err := lock.AcquireSharedFile(file); !errors.Is(err, lock.ErrBusy) {
		held.Release()
		return empty, err
	}
	file, err = openPrivateCodexFile(path+".json", unix.O_RDONLY)
	if errors.Is(err, fs.ErrNotExist) {
		return empty, nil
	}
	if err != nil {
		return empty, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, codexConnectionRecordLimit+1))
	var record codexConnectionRecord
	if err != nil || len(data) > codexConnectionRecordLimit || json.Unmarshal(data, &record) != nil {
		return empty, fs.ErrInvalid
	}
	process, err := readCodexProcessIdentity(pid)
	if err != nil || process.Birth != record.Birth {
		return empty, nil
	}
	for _, connection := range record.Connections {
		if connection.PID != pid || !validCodexConnection(connection) {
			return empty, fs.ErrInvalid
		}
	}
	if generation != "" && record.ServerGeneration != generation {
		return empty, nil
	}
	for i, c := range record.Connections {
		if c.TurnStarted && c.Controller {
			record.Connections[i].TurnGeneration = record.ServerGeneration
		}
	}
	return append(empty, record.Connections...), nil
}

func validCodexConnection(c CodexConnection) bool {
	if c.PID <= 1 || (c.ThreadID != "" && !ValidCodexThreadID(c.ThreadID)) ||
		(c.Controller && (c.Route != constants.RunConnectionTerminalLocal || c.ThreadID == "")) {
		return false
	}
	switch c.Route {
	case constants.RunConnectionTerminalLocal, constants.RunConnectionDirect, constants.RunConnectionShared:
		return true
	default:
		return false
	}
}

func checkCodexConnectionDir(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || !privateCodexConnectionEntry(info, 0o700) {
		return fs.ErrPermission
	}
	return nil
}

func openPrivateCodexFile(path string, flags int) (*os.File, error) {
	return openPrivateCodexFileAt(unix.AT_FDCWD, path, flags)
}

func openPrivateCodexFileAt(parent int, path string, flags int) (*os.File, error) {
	fd, err := unix.Openat(parent, path, flags|unix.O_NONBLOCK|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), path)
	info, err := file.Stat()
	if err == nil && info.Mode().IsRegular() && privateCodexConnectionEntry(info, 0o600) {
		stat := info.Sys().(*syscall.Stat_t)
		if stat.Nlink == 1 {
			return file, nil
		}
		if stat.Nlink == 0 {
			_ = file.Close()
			return nil, fs.ErrNotExist
		}
	}
	_ = file.Close()
	return nil, fs.ErrPermission
}

func privateCodexConnectionEntry(info fs.FileInfo, mode fs.FileMode) bool {
	owner, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(owner.Uid) == os.Geteuid() && info.Mode().Perm() == mode
}
