package claude

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"time"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/patch"
)

// SessionRecordsFile is the statusline bridge's record of real-home shared
// sessions in the state directory (docs/DATA-MODEL.md § State); its lock is
// the adjacent SessionRecordsFile + ".lock".
const SessionRecordsFile = "claude-sessions.json"

const (
	sessionRecordLimit      = 32
	sessionRecordMaxAge     = 7 * 24 * time.Hour
	sessionSeenInterval     = time.Minute
	sessionRecordsByteLimit = 64 << 10
	sessionLockBudget       = 100 * time.Millisecond
)

var statuslineSessionID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// SessionValue is the reset times, in Unix seconds, of the valid windows of
// one statusline value; 0 is a window without a reset time.
type SessionValue struct {
	FiveHourResetsAt int64 `json:"five_hour_resets_at,omitempty"`
	SevenDayResetsAt int64 `json:"seven_day_resets_at,omitempty"`
}

// Empty reports a value with no reset time.
func (v SessionValue) Empty() bool { return v == SessionValue{} }

func (v SessionValue) valid() bool {
	ok := func(s int64) bool { return s >= 0 && s < 1e12 }
	return ok(v.FiveHourResetsAt) && ok(v.SevenDayResetsAt)
}

// PreviousSessionValue is the previous distinct value and when it was first
// seen.
type PreviousSessionValue struct {
	SessionValue
	ChangedAt time.Time `json:"changed_at"`
}

// SessionRecord is one session's last value, when that value was first seen,
// the previous distinct value, and the latest callback time. It holds no
// percentage, path, transcript or credential.
type SessionRecord struct {
	SessionID string `json:"session_id"`
	SessionValue
	ChangedAt time.Time             `json:"changed_at"`
	Previous  *PreviousSessionValue `json:"previous,omitempty"`
	SeenAt    time.Time             `json:"seen_at"`
}

type sessionRecords struct {
	SchemaVersion int             `json:"schema_version"`
	Sessions      []SessionRecord `json:"sessions"`
}

// StatuslineSession reads the session_id and the reset times of the valid
// rate windows from Claude's statusline input. ok is false without a valid
// session ID. Everything else in the input is ignored.
func StatuslineSession(input []byte) (id string, value SessionValue, ok bool) {
	var doc struct {
		SessionID  *string                    `json:"session_id"`
		RateLimits map[string]json.RawMessage `json:"rate_limits"`
	}
	if json.Unmarshal(input, &doc) != nil || doc.SessionID == nil || !statuslineSessionID.MatchString(*doc.SessionID) {
		return "", SessionValue{}, false
	}
	if _, exact, valid := parseStatuslineWindow(doc.RateLimits["five_hour"], constants.UsageWindowFiveHour, 300); valid {
		value.FiveHourResetsAt = int64(exact.ResetsAt)
	}
	if _, exact, valid := parseStatuslineWindow(doc.RateLimits["seven_day"], constants.UsageWindowSevenDay, 10080); valid {
		value.SevenDayResetsAt = int64(exact.ResetsAt)
	}
	return *doc.SessionID, value, true
}

type sessionFileStatus int

const (
	sessionFileAbsent sessionFileStatus = iota
	sessionFileValid
	// sessionFileMalformed is a private file whose content is invalid: read as
	// unavailable and replaced by the next valid write.
	sessionFileMalformed
	// sessionFileRefused is a path that is not a private regular file owned by
	// the current user: neither read nor replaced.
	sessionFileRefused
)

// ReadStatuslineSessions reads the session records under stateDir. ok is
// false when the file is unreadable or invalid; a missing file is no records.
func ReadStatuslineSessions(stateDir string) ([]SessionRecord, bool) {
	records, status := readSessionRecords(filepath.Join(stateDir, SessionRecordsFile))
	return records, status == sessionFileAbsent || status == sessionFileValid
}

func readSessionRecords(path string) ([]SessionRecord, sessionFileStatus) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) {
		return nil, sessionFileAbsent
	}
	if err != nil {
		return nil, sessionFileRefused
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Mode&0o077 != 0 ||
		int(st.Uid) != os.Geteuid() || st.Nlink != 1 {
		return nil, sessionFileRefused
	}
	if st.Size > sessionRecordsByteLimit {
		return nil, sessionFileMalformed
	}
	body, err := io.ReadAll(io.LimitReader(f, sessionRecordsByteLimit+1))
	if err != nil || len(body) > sessionRecordsByteLimit {
		return nil, sessionFileMalformed
	}
	var doc sessionRecords
	if json.Unmarshal(body, &doc) != nil || doc.SchemaVersion != 1 || len(doc.Sessions) > sessionRecordLimit {
		return nil, sessionFileMalformed
	}
	seen := map[string]bool{}
	for _, r := range doc.Sessions {
		if !statuslineSessionID.MatchString(r.SessionID) || seen[r.SessionID] || !r.valid() ||
			r.ChangedAt.IsZero() || r.SeenAt.IsZero() ||
			r.Previous != nil && (!r.Previous.valid() || r.Previous.ChangedAt.IsZero()) {
			return nil, sessionFileMalformed
		}
		seen[r.SessionID] = true
	}
	return doc.Sessions, sessionFileValid
}

// RecordStatuslineSession keeps one statusline value of session id under
// stateDir: a changed value moves the last one to previous, an unchanged one
// advances seen_at at most once a minute, and a value without any reset time
// only advances seen_at of a known session. Sessions not seen for seven days
// and the least recently seen beyond 32 are dropped. The file is private and
// replaced atomically under the adjacent lock; a busy lock skips the write.
func RecordStatuslineSession(stateDir, id string, value SessionValue, now time.Time) error {
	if !statuslineSessionID.MatchString(id) || !value.valid() {
		return os.ErrInvalid
	}
	now = now.UTC()
	path := filepath.Join(stateDir, SessionRecordsFile)
	// The common callback repeats a value within the minute: read without the
	// lock and stop there.
	if records, status := readSessionRecords(path); status == sessionFileValid && unchangedSession(records, id, value, now) {
		return nil
	} else if status == sessionFileRefused {
		return os.ErrPermission
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	held, err := acquireSessionLock(stateDir)
	if err != nil {
		return err
	}
	defer held.Release()
	records, status := readSessionRecords(path)
	switch status {
	case sessionFileRefused:
		return os.ErrPermission
	case sessionFileMalformed:
		records = nil
	}
	if unchangedSession(records, id, value, now) {
		return nil
	}
	records = updateSession(records, id, value, now)
	data, err := json.Marshal(sessionRecords{SchemaVersion: 1, Sessions: records})
	if err != nil {
		return err
	}
	return patch.WriteFileAtomic(path, data, 0o600)
}

func acquireSessionLock(stateDir string) (*lock.Lock, error) {
	deadline := time.Now().Add(sessionLockBudget)
	for {
		held, err := lock.Acquire(stateDir, SessionRecordsFile)
		if !errors.Is(err, lock.ErrBusy) || time.Now().After(deadline) {
			return held, err
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func unchangedSession(records []SessionRecord, id string, value SessionValue, now time.Time) bool {
	i := slices.IndexFunc(records, func(r SessionRecord) bool { return r.SessionID == id })
	if i < 0 {
		return false
	}
	r := records[i]
	same := value.Empty() || r.SessionValue == value
	return same && !now.Before(r.SeenAt) && now.Sub(r.SeenAt) < sessionSeenInterval
}

func updateSession(records []SessionRecord, id string, value SessionValue, now time.Time) []SessionRecord {
	records = slices.DeleteFunc(slices.Clone(records), func(r SessionRecord) bool {
		return r.SessionID != id && now.Sub(r.SeenAt) > sessionRecordMaxAge
	})
	i := slices.IndexFunc(records, func(r SessionRecord) bool { return r.SessionID == id })
	if i < 0 {
		records = append(records, SessionRecord{SessionID: id, SessionValue: value, ChangedAt: now, SeenAt: now})
	} else {
		r := &records[i]
		if !value.Empty() && r.SessionValue != value {
			r.Previous = &PreviousSessionValue{SessionValue: r.SessionValue, ChangedAt: r.ChangedAt}
			r.SessionValue, r.ChangedAt = value, now
		}
		r.SeenAt = now
	}
	// Newest first; the least recently seen beyond the limit is dropped.
	slices.SortStableFunc(records, func(a, b SessionRecord) int { return b.SeenAt.Compare(a.SeenAt) })
	if len(records) > sessionRecordLimit {
		records = records[:sessionRecordLimit]
	}
	return records
}
