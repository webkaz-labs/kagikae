package claude

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"time"

	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/patch"
)

// SessionRecordsFile is the statusline bridge's record of real-home shared
// sessions in the state directory (docs/DATA-MODEL.md § State); its lock is
// the adjacent SessionRecordsFile + ".lock".
const SessionRecordsFile = "claude-sessions.json"

// SessionRecordLimit is how many sessions the record file keeps, the least
// recently seen dropped first.
const SessionRecordLimit = 32

// RecentSessionWindow is how recently a session must have been seen for a
// switch to cover it (docs/CLI.md § `kae use ... --json` (the switch report)).
const RecentSessionWindow = 24 * time.Hour

const (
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
//
// The field order is the file's: seenRecently reads a record's first fields
// from the bytes.
type SessionRecord struct {
	SessionID string    `json:"session_id"`
	SeenAt    time.Time `json:"seen_at"`
	SessionValue
	ChangedAt time.Time             `json:"changed_at"`
	Previous  *PreviousSessionValue `json:"previous,omitempty"`
}

type sessionRecords struct {
	SchemaVersion int             `json:"schema_version"`
	Sessions      []SessionRecord `json:"sessions"`
}

// ReadStatuslineSessions reads the session records under stateDir, most
// recently seen first. ok is false when the file is unreadable or invalid; a
// missing file is no records.
func ReadStatuslineSessions(stateDir string) ([]SessionRecord, bool) {
	records, status := readSessionRecords(stateDir)
	slices.SortStableFunc(records, func(a, b SessionRecord) int { return b.SeenAt.Compare(a.SeenAt) })
	return records, status == privateFileAbsent || status == privateFileValid
}

// RecentStatuslineSessions is the sessions ReadStatuslineSessions returns
// that were last seen in the RecentSessionWindow up to now; an unreadable file
// has none.
func RecentStatuslineSessions(stateDir string, now time.Time) []SessionRecord {
	records, _ := ReadStatuslineSessions(stateDir)
	return slices.DeleteFunc(records, func(r SessionRecord) bool {
		return r.SeenAt.After(now) || now.Sub(r.SeenAt) > RecentSessionWindow
	})
}

func readSessionRecords(stateDir string) ([]SessionRecord, privateFileStatus) {
	body, status := readSessionBytes(stateDir)
	if status != privateFileValid {
		return nil, status
	}
	return decodeSessionRecords(body)
}

func readSessionBytes(stateDir string) ([]byte, privateFileStatus) {
	dir, err := os.Open(stateDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, privateFileAbsent
	}
	if err != nil {
		return nil, privateFileRefused
	}
	defer dir.Close()
	body, _, status := readPrivateFile(dir, SessionRecordsFile, sessionRecordsByteLimit)
	return body, status
}

func decodeSessionRecords(body []byte) ([]SessionRecord, privateFileStatus) {
	var doc sessionRecords
	if json.Unmarshal(body, &doc) != nil || doc.SchemaVersion != 1 || len(doc.Sessions) > SessionRecordLimit {
		return nil, privateFileMalformed
	}
	seen := map[string]bool{}
	for _, r := range doc.Sessions {
		if !statuslineSessionID.MatchString(r.SessionID) || seen[r.SessionID] || !r.valid() ||
			r.ChangedAt.IsZero() || r.SeenAt.IsZero() ||
			r.Previous != nil && (!r.Previous.valid() || r.Previous.ChangedAt.IsZero()) {
			return nil, privateFileMalformed
		}
		seen[r.SessionID] = true
	}
	return doc.Sessions, privateFileValid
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
	// The common callback repeats a value within the minute: read the file
	// without the lock, and stop there when its bytes show it. The file is
	// replaced whole by rename, so the bytes are one writer's complete file.
	if body, status := readSessionBytes(stateDir); status == privateFileRefused {
		return os.ErrPermission
	} else if status == privateFileValid && seenRecently(body, id, value, now) {
		return nil
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	held, err := acquireWithin(sessionLockBudget, func() (*lock.Lock, error) { return lock.Acquire(stateDir, SessionRecordsFile) })
	if err != nil {
		return err
	}
	defer held.Release()
	records, status := readSessionRecords(stateDir)
	switch status {
	case privateFileRefused:
		return os.ErrPermission
	case privateFileMalformed:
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
	return patch.WriteFileAtomic(path, data, patch.CredentialFileMode)
}

// seenRecently is unchangedSession read from the file's bytes without
// decoding them: the record of id begins with its session ID, seen_at and
// value as json.Marshal writes them (SessionRecord's field order). It is false
// whenever the bytes do not show that, and the caller then decodes the file
// under the lock.
func seenRecently(body []byte, id string, value SessionValue, now time.Time) bool {
	prefix := []byte(`{"session_id":"` + id + `","seen_at":"`)
	i := bytes.Index(body, prefix)
	if i < 0 {
		return false
	}
	rest := body[i+len(prefix):]
	end := bytes.IndexByte(rest, '"')
	if end < 0 {
		return false
	}
	seen, err := time.Parse(time.RFC3339Nano, string(rest[:end]))
	if err != nil || now.Before(seen) || now.Sub(seen) >= sessionSeenInterval {
		return false
	}
	if value.Empty() {
		return true
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return false
	}
	// The whole value up to changed_at, so a value that omits a window does
	// not match a stored one that has it.
	want := append(append([]byte{','}, encoded[1:len(encoded)-1]...), `,"changed_at":`...)
	return bytes.HasPrefix(rest[end+1:], want)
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
	if len(records) > SessionRecordLimit {
		records = records[:SessionRecordLimit]
	}
	return records
}
