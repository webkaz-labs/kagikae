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

// Save marks a file with the state version its content needs, and Load
// refuses a version this kae does not know.
func TestStateVersionFollowsManagedBindings(t *testing.T) {
	records := map[string]ClaudeManagedBinding{"global": {Account: "main", LoginDir: "/data/store-1"}}
	for _, tc := range []struct {
		name     string
		bindings map[string]ClaudeManagedBinding
		places   map[string]ClaudeLoginPlace
		// rewrite edits the saved file before Load.
		rewrite func(string) string
		mark    string // the saved state_version member; empty is none
		loadErr string
	}{
		{name: "no records stay unmarked"},
		{name: "records are marked", bindings: records, mark: `"state_version": 2`},
		{name: "login places are marked", places: map[string]ClaudeLoginPlace{"alt": {From: "main"}}, mark: `"state_version": 2`},
		{
			name:     "a user settings reference is marked above other records",
			bindings: map[string]ClaudeManagedBinding{"real-home": {Account: "main", LoginDir: "/data/store-1"}},
			mark:     `"state_version": 3`,
		},
		{
			name: "a newer version is refused", bindings: records, mark: `"state_version": 2`,
			rewrite: func(s string) string { return strings.Replace(s, `"state_version": 2`, `"state_version": 4`, 1) },
			loadErr: "written by a newer kae",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "state.json")
			st := New()
			st.ClaudeManagedBindings = tc.bindings
			st.ClaudeLoginPlaces = tc.places
			if err := Save(path, st); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if tc.mark == "" && strings.Contains(string(data), "state_version") ||
				tc.mark != "" && !strings.Contains(string(data), tc.mark) || st.StateVersion != 0 {
				t.Fatalf("saved %s, caller's version %d; want mark %q and the caller's state unchanged", data, st.StateVersion, tc.mark)
			}
			if tc.rewrite != nil {
				if err := os.WriteFile(path, []byte(tc.rewrite(string(data))), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			_, err = Load(path)
			if tc.loadErr == "" && err != nil || tc.loadErr != "" && (err == nil || !strings.Contains(err.Error(), tc.loadErr)) {
				t.Fatalf("load error = %v, want %q", err, tc.loadErr)
			}
		})
	}
}
