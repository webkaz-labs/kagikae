package runner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/patch"
)

type CodexConnectionScope struct {
	LockDir string
	Account string
	Home    string
}

type CodexConnection struct {
	PID        int    `json:"pid"`
	Route      string `json:"route"`
	ThreadID   string `json:"thread_id,omitempty"`
	Controller bool   `json:"controller,omitempty"`
}

type codexConnectionLaunch struct {
	Scope    CodexConnectionScope
	Route    string
	ThreadID string
	locks    []*lock.Lock
}

type codexConnectionKey struct{}

func WithCodexConnection(ctx context.Context, scope CodexConnectionScope, route, threadID string, locks ...*lock.Lock) context.Context {
	return context.WithValue(ctx, codexConnectionKey{}, codexConnectionLaunch{
		Scope: scope, Route: route, ThreadID: threadID, locks: locks,
	})
}

type codexProcessBirth struct {
	Seconds  uint64
	Fraction uint64
}

type codexProcessIdentity struct {
	Birth  codexProcessBirth
	Parent int
}

type codexConnectionRecord struct {
	Birth       codexProcessBirth
	Connections []CodexConnection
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
	held, err := openCodexConnectionFile(path, unix.O_CREAT|unix.O_RDWR)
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
		record: codexConnectionRecord{Birth: birth, Connections: []CodexConnection{connection}},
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
		return listCodexConnections(dir)
	}
	return observeCodexConnectionPID(dir, pid)
}

func listCodexConnections(dir string) ([]CodexConnection, error) {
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
		connections, err := observeCodexConnectionPID(dir, pid)
		out = append(out, connections...)
		if readErr == nil {
			readErr = err
		}
	}
	return out, readErr
}

func observeCodexConnectionPID(dir string, pid int) ([]CodexConnection, error) {
	empty := []CodexConnection{}
	path := lock.Path(dir, strconv.Itoa(pid))
	file, err := openCodexConnectionFile(path, unix.O_RDONLY)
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
	file, err = openCodexConnectionFile(path+".json", unix.O_RDONLY)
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

func openCodexConnectionFile(path string, flags int) (*os.File, error) {
	fd, err := unix.Open(path, flags|unix.O_NONBLOCK|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0o600)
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
