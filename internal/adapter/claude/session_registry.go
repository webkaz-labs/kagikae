package claude

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

// SessionRegistryItem is the config dir entry where Claude Code keeps one
// record per running process. Its shape is undocumented; docs/ADAPTERS.md
// § Verified Upstream Versions records the observed key set and
// docs/SECURITY.md § Claude session registry observation owns this reader.
const SessionRegistryItem = "sessions"

// RegistrySessionLimit is how many running sessions a reading keeps.
const RegistrySessionLimit = 32

const (
	registryEntryLimit  = 1024
	registryRecordLimit = 64
	registryRecordBytes = 16 << 10
)

// registryRecordName is the only name read: the adjacent <pid>.<hex>.key
// files are private and never opened.
var registryRecordName = regexp.MustCompile(`^[1-9][0-9]{0,9}\.json$`)

// registryRecordPID is the PID a record's file name names; false for any
// other name.
func registryRecordPID(name string) (int, bool) {
	if !registryRecordName.MatchString(name) {
		return 0, false
	}
	digits, _, _ := strings.Cut(name, ".")
	pid, err := strconv.Atoi(digits)
	return pid, err == nil
}

// RegistrySession is one running session of the registry.
type RegistrySession struct {
	SessionID string
	PID       int
	// CWD is "" when the record has none.
	CWD       string
	StartedAt time.Time
	// Status is constants.SessionBusy, constants.SessionIdle or
	// constants.SessionUnknown.
	Status string
}

// RegistryReading is one read of the registry. State is
// constants.SessionAvailable, constants.SessionUnavailable (the directory is
// missing or unreadable) or constants.SessionUnsupported (no process start
// check on this platform). Sessions are newest StartedAt first.
type RegistryReading struct {
	State     string
	Truncated bool
	// Missing is an unavailable reading of a directory that does not exist: no
	// Claude that keeps a registry has run.
	Missing bool
	// Unreadable is whether the record of a live process could not be read, as
	// after a change of its format. The record stays out of Sessions; a record
	// of an earlier process with the same PID does not count.
	Unreadable bool
	Sessions   []RegistrySession
}

// Complete reports whether Sessions is every running session: the directory was
// read, within the bounds, and every record of a live process with it.
func (r RegistryReading) Complete() bool {
	return r.State == constants.SessionAvailable && !r.Truncated && !r.Unreadable
}

// processStartFunc reports the start time of pid when it is a live process of
// the current user; false otherwise.
type processStartFunc func(pid int) (time.Time, bool)

// ReadSessionRegistry reads the real home's registry, home/.claude/sessions.
// It ignores CLAUDE_CONFIG_DIR, connects to nothing and starts no process.
func ReadSessionRegistry(home string) RegistryReading {
	return readSessionRegistry(filepath.Join(home, ".claude", SessionRegistryItem), processStart)
}

func readSessionRegistry(dir string, start processStartFunc) RegistryReading {
	if start == nil {
		return RegistryReading{State: constants.SessionUnsupported}
	}
	fd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return RegistryReading{State: constants.SessionUnavailable, Missing: errors.Is(err, unix.ENOENT)}
	}
	handle := os.NewFile(uintptr(fd), dir)
	defer handle.Close()
	entries, err := handle.ReadDir(registryEntryLimit + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return RegistryReading{State: constants.SessionUnavailable}
	}
	reading := RegistryReading{State: constants.SessionAvailable, Sessions: []RegistrySession{}}
	if len(entries) > registryEntryLimit {
		reading.Truncated = true
		entries = entries[:registryEntryLimit]
	}
	// The directory order is arbitrary; read the names in a fixed order.
	slices.SortFunc(entries, func(a, b os.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	live := 0
	for _, entry := range entries {
		pid, ok := registryRecordPID(entry.Name())
		if !ok || !entry.Type().IsRegular() {
			continue
		}
		// A record outlives its process: one left by an exited process is
		// dropped unopened and does not count toward the bound.
		started, running := start(pid)
		if !running {
			continue
		}
		if live++; live > registryRecordLimit {
			reading.Truncated = true
			break
		}
		switch session, state := readRegistryRecord(fd, entry.Name(), pid, started); state {
		case recordRunning:
			reading.Sessions = append(reading.Sessions, session)
		case recordUnreadable:
			reading.Unreadable = true
		}
	}
	reading.Sessions = newestPerSession(reading.Sessions)
	if len(reading.Sessions) > RegistrySessionLimit {
		reading.Truncated = true
		reading.Sessions = reading.Sessions[:RegistrySessionLimit]
	}
	return reading
}

// registryRecord holds the allowlisted fields only; the decoder skips the
// others (name, messagingSocketPath, peer*, ...) without keeping them.
type registryRecord struct {
	PID       *int64  `json:"pid"`
	SessionID *string `json:"sessionId"`
	CWD       *string `json:"cwd"`
	StartedAt *int64  `json:"startedAt"`
	ProcStart *string `json:"procStart"`
	Status    *string `json:"status"`
	PIDDomain *string `json:"pidDomain"`
}

type recordState int

const (
	recordRunning recordState = iota
	// recordOther is a record of another process: removed since the listing,
	// left by an earlier process with the same PID, or of another PID domain.
	recordOther
	recordUnreadable
)

// readRegistryRecord is the running session of the record of pid, a live
// process that started at started.
func readRegistryRecord(dir int, name string, pid int, started time.Time) (RegistrySession, recordState) {
	body, err := readRegistryFile(dir, name)
	if errors.Is(err, unix.ENOENT) {
		return RegistrySession{}, recordOther
	}
	var rec registryRecord
	if err != nil || json.Unmarshal(body, &rec) != nil {
		return RegistrySession{}, recordUnreadable
	}
	if rec.PIDDomain != nil && *rec.PIDDomain != registryPIDDomain {
		return RegistrySession{}, recordOther
	}
	if rec.ProcStart == nil {
		return RegistrySession{}, recordUnreadable
	}
	procStart, ok := parseProcStart(*rec.ProcStart)
	if !ok {
		return RegistrySession{}, recordUnreadable
	}
	// The PID can name a later process than the record's.
	if started.Unix() != procStart.Unix() {
		return RegistrySession{}, recordOther
	}
	if rec.PID == nil || *rec.PID != int64(pid) || rec.SessionID == nil || !statuslineSessionID.MatchString(*rec.SessionID) ||
		rec.StartedAt == nil || *rec.StartedAt <= 0 || *rec.StartedAt >= 1e14 || rec.CWD != nil && !adapter.ValidSessionPath(*rec.CWD) {
		return RegistrySession{}, recordUnreadable
	}
	session := RegistrySession{SessionID: *rec.SessionID, PID: pid, StartedAt: time.UnixMilli(*rec.StartedAt).UTC(), Status: constants.SessionUnknown}
	if rec.CWD != nil {
		session.CWD = *rec.CWD
	}
	if rec.Status != nil {
		switch *rec.Status {
		case "busy":
			session.Status = constants.SessionBusy
		case "idle":
			session.Status = constants.SessionIdle
		}
	}
	return session, recordRunning
}

// readRegistryFile reads one record without following a symlink: a regular
// file of the current user, at most registryRecordBytes.
func readRegistryFile(dir int, name string) ([]byte, error) {
	fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || uint32(st.Mode)&unix.S_IFMT != unix.S_IFREG || int(st.Uid) != os.Geteuid() ||
		st.Size > registryRecordBytes {
		return nil, fs.ErrInvalid
	}
	body, err := io.ReadAll(io.LimitReader(f, st.Size+1))
	if err != nil || int64(len(body)) != st.Size {
		return nil, fs.ErrInvalid
	}
	return body, nil
}

// parseProcStart reads procStart, the process start in C ctime form in UTC
// ("Fri Dec 11 10:28:54 2026", the day possibly space-padded).
func parseProcStart(value string) (time.Time, bool) {
	at, err := time.ParseInLocation("Mon Jan 2 15:04:05 2006", strings.Join(strings.Fields(value), " "), time.UTC)
	return at, err == nil
}

// newestPerSession keeps one record per session ID, the latest started (then
// the lowest PID), and orders them newest first, then by session ID.
func newestPerSession(sessions []RegistrySession) []RegistrySession {
	slices.SortStableFunc(sessions, func(a, b RegistrySession) int {
		if c := b.StartedAt.Compare(a.StartedAt); c != 0 {
			return c
		}
		if c := strings.Compare(a.SessionID, b.SessionID); c != 0 {
			return c
		}
		return a.PID - b.PID
	})
	seen := map[string]bool{}
	return slices.DeleteFunc(sessions, func(s RegistrySession) bool {
		duplicate := seen[s.SessionID]
		seen[s.SessionID] = true
		return duplicate
	})
}
