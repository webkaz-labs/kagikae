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

	"github.com/webkaz-labs/kagikae/internal/constants"
)

// registryStart is the process start a fixture record names.
var registryStart = time.Date(2026, 12, 11, 10, 28, 54, 0, time.UTC)

// registryRecordJSON is a record as Claude Code 2.1.339 writes it, with the
// fields kae must discard set to canaries.
func registryRecordJSON(pid int, id string, edit func(map[string]any)) []byte {
	rec := map[string]any{
		"pid": pid, "sessionId": id, "cwd": "/code/side-project", "startedAt": registryStart.UnixMilli() + 500,
		"procStart": registryStart.Format("Mon Jan _2 15:04:05 2006"), "version": "2.1.339", "peerProtocol": 1,
		"peerFeatures": []string{"CANARY-PEER"}, "kind": "interactive", "entrypoint": "cli", "asksForConvertedSkills": false,
		"messagingSocketPath": "/tmp/CANARY-SOCKET", "name": "CANARY-NAME", "nameSource": "user", "nameSince": 1,
		"updatedAt": 1, "status": "busy", "statusUpdatedAt": 1,
	}
	if registryPIDDomain != "" {
		rec["pidDomain"] = registryPIDDomain
	}
	if edit != nil {
		edit(rec)
	}
	data, _ := json.Marshal(rec)
	return data
}

func writeRegistryFile(t *testing.T, dir, name string, data []byte, mode os.FileMode) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

// liveAt answers the process start of the given live PIDs.
func liveAt(starts map[int]time.Time) processStartFunc {
	return func(pid int) (time.Time, bool) {
		at, ok := starts[pid]
		return at, ok
	}
}

func TestReadSessionRegistry(t *testing.T) {
	live := liveAt(map[int]time.Time{101: registryStart, 102: registryStart, 103: registryStart.Add(72 * time.Hour), 104: registryStart})
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, dir string)
		start processStartFunc
		state string
		ids   []string
		// count replaces ids when only the number of sessions is fixed.
		count int
		trunc bool
		// unread is whether a live process's record could not be read.
		unread bool
	}{
		{name: "running session", setup: func(t *testing.T, dir string) {
			writeRegistryFile(t, dir, "101.json", registryRecordJSON(101, "s-live", nil), 0o644)
		}, ids: []string{"s-live"}},
		{name: "exited process", setup: func(t *testing.T, dir string) {
			writeRegistryFile(t, dir, "999.json", registryRecordJSON(999, "s-gone", nil), 0o644)
		}},
		{name: "pid reused by a later process", setup: func(t *testing.T, dir string) {
			writeRegistryFile(t, dir, "103.json", registryRecordJSON(103, "s-reused", nil), 0o644)
		}},
		{name: "procStart one second off", setup: func(t *testing.T, dir string) {
			writeRegistryFile(t, dir, "101.json", registryRecordJSON(101, "s-off", func(m map[string]any) {
				m["procStart"] = registryStart.Add(time.Second).Format("Mon Jan _2 15:04:05 2006")
			}), 0o644)
		}},
		{name: "space-padded day", setup: func(t *testing.T, dir string) {
			writeRegistryFile(t, dir, "104.json", registryRecordJSON(104, "s-pad", func(m map[string]any) {
				m["procStart"] = "Fri Dec  4 10:28:54 2026"
			}), 0o644)
		}, start: liveAt(map[int]time.Time{104: time.Date(2026, 12, 4, 10, 28, 54, 0, time.UTC)}), ids: []string{"s-pad"}},
		{name: "broken JSON", setup: func(t *testing.T, dir string) {
			writeRegistryFile(t, dir, "101.json", []byte(`{"pid":101,"sessionId":"s-broken"`), 0o644)
		}, unread: true},
		{name: "malformed fields", setup: func(t *testing.T, dir string) {
			for pid, edit := range map[int]func(map[string]any){
				101: func(m map[string]any) { m["pid"] = 102 },
				102: func(m map[string]any) { m["sessionId"] = "../escape" },
				104: func(m map[string]any) { m["procStart"] = "yesterday" },
			} {
				writeRegistryFile(t, dir, fmt.Sprintf("%d.json", pid), registryRecordJSON(pid, fmt.Sprintf("s-%d", pid), edit), 0o644)
			}
		}, unread: true},
		{name: "a renamed field beside a running session", setup: func(t *testing.T, dir string) {
			writeRegistryFile(t, dir, "101.json", registryRecordJSON(101, "s-new", func(m map[string]any) {
				m["session"] = m["sessionId"]
				delete(m, "sessionId")
			}), 0o644)
			writeRegistryFile(t, dir, "104.json", registryRecordJSON(104, "s-live", nil), 0o644)
		}, ids: []string{"s-live"}, unread: true},
		{name: "invalid cwd", setup: func(t *testing.T, dir string) {
			writeRegistryFile(t, dir, "101.json", registryRecordJSON(101, "s-cwd", func(m map[string]any) { m["cwd"] = "relative/dir" }), 0o644)
		}, unread: true},
		{name: "another pid domain", setup: func(t *testing.T, dir string) {
			writeRegistryFile(t, dir, "102.json", registryRecordJSON(102, "s-domain", func(m map[string]any) { m["pidDomain"] = "other" }), 0o644)
		}},
		{name: "key file and other names are not read", setup: func(t *testing.T, dir string) {
			// A readable record under a key name, and an unreadable key file:
			// neither is opened, so neither lists or fails the reading.
			writeRegistryFile(t, dir, "101.1a2b.key", registryRecordJSON(101, "s-key", nil), 0o600)
			writeRegistryFile(t, dir, "102.3c4d.key", []byte("secret"), 0o000)
			writeRegistryFile(t, dir, "102.json.bak", registryRecordJSON(102, "s-bak", nil), 0o644)
			writeRegistryFile(t, dir, "104.json", registryRecordJSON(104, "s-live", nil), 0o644)
		}, ids: []string{"s-live"}},
		{name: "symlink and directory", setup: func(t *testing.T, dir string) {
			target := filepath.Join(t.TempDir(), "101.json")
			if err := os.WriteFile(target, registryRecordJSON(101, "s-link", nil), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, filepath.Join(dir, "101.json")); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(filepath.Join(dir, "102.json"), 0o700); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "oversized record", setup: func(t *testing.T, dir string) {
			writeRegistryFile(t, dir, "101.json", registryRecordJSON(101, "s-big", func(m map[string]any) {
				m["name"] = strings.Repeat("x", registryRecordBytes)
			}), 0o644)
		}, unread: true},
		{name: "duplicate session keeps the later start", setup: func(t *testing.T, dir string) {
			writeRegistryFile(t, dir, "101.json", registryRecordJSON(101, "s-dup", nil), 0o644)
			writeRegistryFile(t, dir, "102.json", registryRecordJSON(102, "s-dup", func(m map[string]any) {
				m["startedAt"] = registryStart.UnixMilli() + 9000
				m["status"] = "idle"
			}), 0o644)
		}, ids: []string{"s-dup"}},
		{name: "too many live records", setup: func(t *testing.T, dir string) {
			for pid := 1000; pid < 1000+registryRecordLimit+1; pid++ {
				writeRegistryFile(t, dir, fmt.Sprintf("%d.json", pid), registryRecordJSON(pid, "s-same", nil), 0o644)
			}
		}, start: func(int) (time.Time, bool) { return registryStart, true }, ids: []string{"s-same"}, trunc: true},
		{name: "exited records do not count toward the bound", setup: func(t *testing.T, dir string) {
			for pid := 3000; pid < 3000+registryRecordLimit+1; pid++ {
				writeRegistryFile(t, dir, fmt.Sprintf("%d.json", pid), registryRecordJSON(pid, fmt.Sprintf("s-%d", pid), nil), 0o644)
			}
			writeRegistryFile(t, dir, "4000.json", registryRecordJSON(4000, "s-live", nil), 0o644)
		}, start: liveAt(map[int]time.Time{4000: registryStart}), ids: []string{"s-live"}},
		{name: "too many running sessions", setup: func(t *testing.T, dir string) {
			for pid := 2000; pid < 2000+RegistrySessionLimit+1; pid++ {
				writeRegistryFile(t, dir, fmt.Sprintf("%d.json", pid), registryRecordJSON(pid, fmt.Sprintf("s-%d", pid), nil), 0o644)
			}
		}, start: func(int) (time.Time, bool) { return registryStart, true }, count: RegistrySessionLimit, trunc: true},
		{name: "too many entries", setup: func(t *testing.T, dir string) {
			for i := range registryEntryLimit + 1 {
				if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("x%d", i)), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
		}, trunc: true},
		{name: "missing directory", setup: func(t *testing.T, dir string) {
			if err := os.Remove(dir); err != nil {
				t.Fatal(err)
			}
		}, state: constants.SessionUnavailable},
		{name: "symlinked directory", setup: func(t *testing.T, dir string) {
			target := t.TempDir()
			writeRegistryFile(t, target, "101.json", registryRecordJSON(101, "s-live", nil), 0o644)
			if err := os.Remove(dir); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, dir); err != nil {
				t.Fatal(err)
			}
		}, state: constants.SessionUnavailable},
		{name: "unsupported platform", start: nil, state: constants.SessionUnsupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), SessionRegistryItem)
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if tc.setup != nil {
				tc.setup(t, dir)
			}
			start := tc.start
			if start == nil && tc.state != constants.SessionUnsupported {
				start = live
			}
			reading := readSessionRegistry(dir, start)
			want := tc.state
			if want == "" {
				want = constants.SessionAvailable
			}
			if reading.State != want || reading.Truncated != tc.trunc {
				t.Fatalf("state %q truncated %v, want %q %v", reading.State, reading.Truncated, want, tc.trunc)
			}
			if reading.Unreadable != tc.unread {
				t.Fatalf("unreadable = %v, want %v", reading.Unreadable, tc.unread)
			}
			if complete := want == constants.SessionAvailable && !tc.trunc && !tc.unread; reading.Complete() != complete {
				t.Fatalf("complete = %v, want %v", reading.Complete(), complete)
			}
			var ids []string
			for _, s := range reading.Sessions {
				ids = append(ids, s.SessionID)
			}
			if tc.count > 0 {
				if len(ids) != tc.count {
					t.Fatalf("%d sessions, want %d", len(ids), tc.count)
				}
			} else if !slices.Equal(ids, tc.ids) {
				t.Fatalf("sessions %v, want %v", ids, tc.ids)
			}
			if dump := fmt.Sprintf("%+v", reading); strings.Contains(dump, "CANARY") {
				t.Fatalf("a discarded field reached the reading: %s", dump)
			}
		})
	}
}

// A running record keeps the allowlisted values, and a status kae does not
// know reads as unknown.
func TestReadSessionRegistryProjection(t *testing.T) {
	dir := t.TempDir()
	writeRegistryFile(t, dir, "101.json", registryRecordJSON(101, "s-busy", nil), 0o644)
	writeRegistryFile(t, dir, "102.json", registryRecordJSON(102, "s-odd", func(m map[string]any) {
		m["status"] = "napping"
		m["startedAt"] = registryStart.UnixMilli() + 2000
		delete(m, "cwd")
	}), 0o644)
	reading := readSessionRegistry(dir, liveAt(map[int]time.Time{101: registryStart, 102: registryStart}))
	want := []RegistrySession{
		{SessionID: "s-odd", PID: 102, StartedAt: registryStart.Add(2 * time.Second), Status: constants.SessionUnknown},
		{SessionID: "s-busy", PID: 101, CWD: "/code/side-project", StartedAt: registryStart.Add(500 * time.Millisecond), Status: constants.SessionBusy},
	}
	if !slices.Equal(reading.Sessions, want) {
		t.Fatalf("sessions %+v, want %+v", reading.Sessions, want)
	}
}
