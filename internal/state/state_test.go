package state

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoadMissingYieldsEmpty(t *testing.T) {
	st, err := Load(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if st.SchemaVersion != 1 || st.Active == nil || len(st.Active) != 0 {
		t.Fatalf("unexpected: %+v", st)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "state.json")
	st := New()
	st.Active["claude"] = "main"
	st.ActiveProfile = "main"
	st.UpdatedAt = time.Date(2026, 6, 11, 0, 0, 0, 0, time.UTC)
	if err := Save(path, st); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("state mode: %v", info.Mode())
	}
	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Active["claude"] != "main" || got.ActiveProfile != "main" {
		t.Fatalf("round trip lost data: %+v", got)
	}
}

func TestLoadCorruptFails(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(path, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("expected error")
	}
}

// A file with managed-binding records carries the state version that makes a
// kae without them refuse it; a file without records carries no mark.
func TestStateVersionFollowsManagedBindings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	st := New()
	if err := Save(path, st); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); strings.Contains(string(data), "state_version") {
		t.Fatalf("a state without records was marked: %s", data)
	}
	st.ClaudeManagedBindings = map[string]ClaudeManagedBinding{"global": {Account: "main", LoginDir: "/data/store-1"}}
	if err := Save(path, st); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), `"state_version": 2`) || st.StateVersion != 0 {
		t.Fatalf("records were saved without the mark, or the caller's state changed: %s", data)
	}
	if got, err := Load(path); err != nil || got.StateVersion != VersionManagedBindings {
		t.Fatalf("load = %+v, %v", got, err)
	}
	newer := strings.Replace(string(data), `"state_version": 2`, `"state_version": 3`, 1)
	if err := os.WriteFile(path, []byte(newer), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "written by a newer kae") {
		t.Fatalf("a newer state version was read: %v", err)
	}
}
