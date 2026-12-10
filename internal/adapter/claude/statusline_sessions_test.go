package claude

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/lock"
)

var sessionsT0 = time.Date(2026, 6, 11, 1, 23, 45, 0, time.UTC)

func sessionInput(id string, five, week int64) []byte {
	return fmt.Appendf(nil, `{"session_id":%q,"transcript_path":"/home/side-project/t.jsonl","rate_limits":{"five_hour":{"used_percentage":12,"resets_at":%d},"seven_day":{"used_percentage":40,"resets_at":%d}}}`, id, five, week)
}

func TestStatuslineInputReadsOnlyIDAndResetTimes(t *testing.T) {
	in := ParseStatuslineInput(sessionInput("s-1_A", 1_800_010_000, 1_800_300_000))
	if in.SessionID != "s-1_A" || in.Session != (SessionValue{1_800_010_000, 1_800_300_000}) || !in.usage {
		t.Fatalf("got %+v", in)
	}
	in = ParseStatuslineInput([]byte(`{"session_id":"s1","rate_limits":{"five_hour":{"used_percentage":"bad","resets_at":1}}}`))
	if in.SessionID != "s1" || !in.Session.Empty() {
		t.Fatalf("invalid window kept: %+v", in)
	}
	// A session_id of the wrong type does not cost the usage reading.
	if in := ParseStatuslineInput([]byte(`{"session_id":7,"rate_limits":{"five_hour":{"used_percentage":3,"resets_at":1800010000}}}`)); in.SessionID != "" || !in.usage {
		t.Fatalf("got %+v", in)
	}
	for _, input := range []string{
		`{"session_id":"../escape"}`, `{"session_id":""}`, `{"session_id":7}`, `{}`, `not json`,
		`{"session_id":"` + strings.Repeat("a", 129) + `"}`, `{"session_id":"a b"}`,
	} {
		if in := ParseStatuslineInput([]byte(input)); in.SessionID != "" {
			t.Errorf("accepted %s", input)
		}
	}
	if in := ParseStatuslineInput([]byte(`{"session_id":"` + strings.Repeat("a", 128) + `"}`)); in.SessionID == "" {
		t.Error("rejected a 128-byte ID")
	}
}

func readSessionsFile(t *testing.T, dir string) sessionRecords {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, SessionRecordsFile))
	if err != nil {
		t.Fatal(err)
	}
	var doc sessionRecords
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestRecordStatuslineSessionKeepsValueHistoryAndThrottlesSeen(t *testing.T) {
	dir := t.TempDir()
	a := SessionValue{1_800_010_000, 1_800_300_000}
	b := SessionValue{1_800_015_000, 1_800_400_000}
	step := func(at time.Duration, v SessionValue) {
		t.Helper()
		if err := RecordStatuslineSession(dir, "s1", v, sessionsT0.Add(at)); err != nil {
			t.Fatal(err)
		}
	}
	step(0, a)
	info, err := os.Stat(filepath.Join(dir, SessionRecordsFile))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("record mode %v %v", info, err)
	}
	if _, err := os.Stat(filepath.Join(dir, SessionRecordsFile+".lock")); err != nil {
		t.Fatalf("adjacent lock missing: %v", err)
	}
	step(30*time.Second, a)
	if got := readSessionsFile(t, dir).Sessions[0]; !got.SeenAt.Equal(sessionsT0) {
		t.Fatalf("seen_at advanced within the minute: %v", got.SeenAt)
	}
	step(61*time.Second, a)
	if got := readSessionsFile(t, dir).Sessions[0]; !got.SeenAt.Equal(sessionsT0.Add(61*time.Second)) || !got.ChangedAt.Equal(sessionsT0) || got.Previous != nil {
		t.Fatalf("unchanged value after a minute: %+v", got)
	}
	step(70*time.Second, b)
	got := readSessionsFile(t, dir).Sessions[0]
	if got.SessionValue != b || !got.ChangedAt.Equal(sessionsT0.Add(70*time.Second)) || got.Previous == nil ||
		got.Previous.SessionValue != a || !got.Previous.ChangedAt.Equal(sessionsT0) {
		t.Fatalf("changed value: %+v", got)
	}
	// A value without reset times keeps the last value.
	step(200*time.Second, SessionValue{})
	got = readSessionsFile(t, dir).Sessions[0]
	if got.SessionValue != b || !got.SeenAt.Equal(sessionsT0.Add(200*time.Second)) {
		t.Fatalf("empty value replaced the last one: %+v", got)
	}
	// A value that drops a window within the minute is a changed value.
	partial := SessionValue{FiveHourResetsAt: a.FiveHourResetsAt}
	if err := RecordStatuslineSession(dir, "s2", a, sessionsT0); err != nil {
		t.Fatal(err)
	}
	if err := RecordStatuslineSession(dir, "s2", partial, sessionsT0.Add(10*time.Second)); err != nil {
		t.Fatal(err)
	}
	records, _ := ReadStatuslineSessions(dir)
	i := slices.IndexFunc(records, func(r SessionRecord) bool { return r.SessionID == "s2" })
	if i < 0 || records[i].SessionValue != partial || !records[i].ChangedAt.Equal(sessionsT0.Add(10*time.Second)) ||
		records[i].Previous == nil || records[i].Previous.SessionValue != a {
		t.Fatalf("partial value: %+v", records)
	}
	// A seen_at after now (the clock went back) is rewritten to now.
	if err := RecordStatuslineSession(dir, "s3", a, sessionsT0.Add(60*time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := RecordStatuslineSession(dir, "s3", a, sessionsT0); err != nil {
		t.Fatal(err)
	}
	records, _ = ReadStatuslineSessions(dir)
	if i := slices.IndexFunc(records, func(r SessionRecord) bool { return r.SessionID == "s3" }); i < 0 || !records[i].SeenAt.Equal(sessionsT0) {
		t.Fatalf("future seen_at kept: %+v", records)
	}
	data, _ := os.ReadFile(filepath.Join(dir, SessionRecordsFile))
	for _, banned := range []string{"used", "percent", "transcript", "side-project"} {
		if strings.Contains(string(data), banned) {
			t.Fatalf("record carries %q: %s", banned, data)
		}
	}
}

func TestRecordStatuslineSessionBoundsAndPrunes(t *testing.T) {
	dir := t.TempDir()
	v := SessionValue{FiveHourResetsAt: 1_800_010_000}
	if err := RecordStatuslineSession(dir, "stale", v, sessionsT0); err != nil {
		t.Fatal(err)
	}
	start := sessionsT0.Add(7*24*time.Hour + time.Minute)
	for i := range 33 {
		if err := RecordStatuslineSession(dir, fmt.Sprintf("s%02d", i), v, start.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	doc := readSessionsFile(t, dir)
	if len(doc.Sessions) != 32 || doc.Sessions[0].SessionID != "s32" || doc.Sessions[31].SessionID != "s01" {
		t.Fatalf("sessions %d first %s last %s", len(doc.Sessions), doc.Sessions[0].SessionID, doc.Sessions[len(doc.Sessions)-1].SessionID)
	}
	for _, r := range doc.Sessions {
		if r.SessionID == "stale" || r.SessionID == "s00" {
			t.Fatalf("kept %s", r.SessionID)
		}
	}
	records, ok := ReadStatuslineSessions(dir)
	if !ok || len(records) != 32 {
		t.Fatalf("read %d %v", len(records), ok)
	}
}

// A session not seen for seven days is dropped by the next write, well
// within the count bound; one seen just inside the seven days is kept.
func TestRecordStatuslineSessionDropsSessionsNotSeenForSevenDays(t *testing.T) {
	dir := t.TempDir()
	v := SessionValue{FiveHourResetsAt: 1_800_010_000}
	for _, r := range []struct {
		id string
		at time.Time
	}{
		{"stale", sessionsT0},
		{"kept", sessionsT0.Add(2 * time.Minute)},
		{"fresh", sessionsT0.Add(7*24*time.Hour + time.Minute)},
	} {
		if err := RecordStatuslineSession(dir, r.id, v, r.at); err != nil {
			t.Fatal(err)
		}
	}
	var ids []string
	for _, r := range readSessionsFile(t, dir).Sessions {
		ids = append(ids, r.SessionID)
	}
	if strings.Join(ids, ",") != "fresh,kept" {
		t.Fatalf("sessions %v", ids)
	}
}

// RecentStatuslineSessions keeps the sessions seen in the last 24 hours, and
// none seen after now.
func TestRecentStatuslineSessions(t *testing.T) {
	dir := t.TempDir()
	v := SessionValue{FiveHourResetsAt: 1_800_010_000}
	now := sessionsT0.Add(48 * time.Hour)
	for id, at := range map[string]time.Time{
		"old": now.Add(-RecentSessionWindow - time.Second), "edge": now.Add(-RecentSessionWindow), "recent": now.Add(-time.Minute), "later": now.Add(time.Minute),
	} {
		if err := RecordStatuslineSession(dir, id, v, at); err != nil {
			t.Fatal(err)
		}
	}
	var ids []string
	for _, r := range RecentStatuslineSessions(dir, now) {
		ids = append(ids, r.SessionID)
	}
	if strings.Join(ids, ",") != "recent,edge" {
		t.Fatalf("sessions %v", ids)
	}
}

func TestStatuslineSessionFileSafety(t *testing.T) {
	v := SessionValue{FiveHourResetsAt: 1_800_010_000}
	t.Run("missing is no records", func(t *testing.T) {
		if records, ok := ReadStatuslineSessions(t.TempDir()); !ok || len(records) != 0 {
			t.Fatalf("%v %v", records, ok)
		}
	})
	t.Run("malformed is unavailable and replaced", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, SessionRecordsFile)
		if err := os.WriteFile(path, []byte(`{"schema_version":1,"sessions":[{"session_id":"../x"}]}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, ok := ReadStatuslineSessions(dir); ok {
			t.Fatal("malformed file read as available")
		}
		if err := RecordStatuslineSession(dir, "s1", v, sessionsT0); err != nil {
			t.Fatal(err)
		}
		if records, ok := ReadStatuslineSessions(dir); !ok || len(records) != 1 {
			t.Fatalf("not replaced: %v %v", records, ok)
		}
	})
	for name, prepare := range map[string]func(t *testing.T, path string){
		"group readable": func(t *testing.T, path string) {
			if err := os.WriteFile(path, []byte(`{"schema_version":1,"sessions":[]}`), 0o644); err != nil {
				t.Fatal(err)
			}
		},
		"symlink": func(t *testing.T, path string) {
			target := filepath.Join(filepath.Dir(path), "elsewhere.json")
			if err := os.WriteFile(target, []byte(`{"schema_version":1,"sessions":[]}`), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, path); err != nil {
				t.Fatal(err)
			}
		},
		"directory": func(t *testing.T, path string) {
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name+" is neither read nor replaced", func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, SessionRecordsFile)
			prepare(t, path)
			before, _ := os.Lstat(path)
			if _, ok := ReadStatuslineSessions(dir); ok {
				t.Fatal("read an unsafe path")
			}
			if err := RecordStatuslineSession(dir, "s1", v, sessionsT0); err == nil {
				t.Fatal("replaced an unsafe path")
			}
			after, _ := os.Lstat(path)
			if !os.SameFile(before, after) || before.Mode() != after.Mode() {
				t.Fatal("unsafe path changed")
			}
		})
	}
	t.Run("invalid ID is not written", func(t *testing.T) {
		dir := t.TempDir()
		if err := RecordStatuslineSession(dir, "../x", v, sessionsT0); err == nil {
			t.Fatal("accepted invalid ID")
		}
		if _, err := os.Stat(filepath.Join(dir, SessionRecordsFile)); !os.IsNotExist(err) {
			t.Fatal("wrote a record")
		}
	})
}

func TestRecordStatuslineSessionRepeatSkipsTheLock(t *testing.T) {
	dir := t.TempDir()
	v := SessionValue{1_800_010_000, 1_800_300_000}
	if err := RecordStatuslineSession(dir, "s1", v, sessionsT0); err != nil {
		t.Fatal(err)
	}
	held, err := lock.Acquire(dir, SessionRecordsFile)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	if err := RecordStatuslineSession(dir, "s1", v, sessionsT0.Add(30*time.Second)); err != nil {
		t.Fatalf("a repeat waited for the lock: %v", err)
	}
}
