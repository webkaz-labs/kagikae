package codex

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/adapter"
)

func TestThreadRecordMatchesOnlyDatedRolloutNames(t *testing.T) {
	const id = "12345678-1234-1234-1234-123456789abc"
	const other = "87654321-4321-4321-4321-cba987654321"
	rollout := "rollout-2026-12-10T01-02-03-" + id + ".jsonl"
	write := func(t *testing.T, path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("private-record-canary"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, home string)
		want  adapter.SavedRecordState
	}{
		{name: "no history", setup: func(*testing.T, string) {}},
		{name: "dated rollout", setup: func(t *testing.T, home string) {
			write(t, filepath.Join(home, "sessions", "2026", "12", "10", rollout))
		}, want: adapter.SavedRecordPresent},
		{name: "compressed rollout", setup: func(t *testing.T, home string) {
			write(t, filepath.Join(home, "sessions", "2026", "12", "10", rollout+".zst"))
		}, want: adapter.SavedRecordPresent},
		{name: "another thread", setup: func(t *testing.T, home string) {
			write(t, filepath.Join(home, "sessions", "2026", "12", "10", "rollout-2026-12-10T01-02-03-"+other+".jsonl"))
		}},
		{name: "undated directory", setup: func(t *testing.T, home string) {
			write(t, filepath.Join(home, "sessions", "latest", "12", "10", rollout))
		}},
		{name: "year of the wrong width", setup: func(t *testing.T, home string) {
			write(t, filepath.Join(home, "sessions", "20261", "12", "10", rollout))
		}},
		{name: "too shallow", setup: func(t *testing.T, home string) {
			write(t, filepath.Join(home, "sessions", "2026", "12", rollout))
		}},
		{name: "without the rollout prefix", setup: func(t *testing.T, home string) {
			write(t, filepath.Join(home, "sessions", "2026", "12", "10", "copy-"+id+".jsonl"))
		}},
		{name: "rollout directory", setup: func(t *testing.T, home string) {
			if err := os.MkdirAll(filepath.Join(home, "sessions", "2026", "12", "10", rollout), 0o700); err != nil {
				t.Fatal(err)
			}
		}, want: adapter.SavedRecordUnknown},
		{name: "symlinked day is not followed", setup: func(t *testing.T, home string) {
			elsewhere := filepath.Join(t.TempDir(), "10")
			write(t, filepath.Join(elsewhere, rollout))
			if err := os.MkdirAll(filepath.Join(home, "sessions", "2026", "12"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(elsewhere, filepath.Join(home, "sessions", "2026", "12", "10")); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "symlinked rollout is not a regular record", want: adapter.SavedRecordUnknown, setup: func(t *testing.T, home string) {
			target := filepath.Join(t.TempDir(), "target.jsonl")
			write(t, target)
			day := filepath.Join(home, "sessions", "2026", "12", "10")
			if err := os.MkdirAll(day, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, filepath.Join(day, rollout)); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "archived thread", setup: func(t *testing.T, home string) {
			write(t, filepath.Join(home, "archived_sessions", rollout))
		}},
		{name: "sessions is a file", setup: func(t *testing.T, home string) {
			write(t, filepath.Join(home, "sessions"))
		}, want: adapter.SavedRecordUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			tc.setup(t, home)
			want := tc.want
			if want == "" {
				want = adapter.SavedRecordAbsent
			}
			if got, path := ThreadRecord(home, id); got != want || (path != "") != (want == adapter.SavedRecordPresent) {
				t.Fatalf("ThreadRecord = %v, want %v", got, want)
			}
		})
	}
}

func TestThreadRecordStopsAtItsEntryBound(t *testing.T) {
	const id = "12345678-1234-1234-1234-123456789abc"
	root := filepath.Join(t.TempDir(), "sessions")
	day := filepath.Join(root, "2026", "12", "10")
	if err := os.MkdirAll(day, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"rollout-a.jsonl", "rollout-b.jsonl", "rollout-c.jsonl"} {
		if err := os.WriteFile(filepath.Join(day, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// The walk reads the year, month and day directories (3 entries), then
	// the three rollouts: a bound of five ends before the last.
	if got := threadRecord(root, id, 5); got != adapter.SavedRecordUnknown {
		t.Fatalf("bounded lookup = %v", got)
	}
	if got := threadRecord(root, id, 6); got != adapter.SavedRecordAbsent {
		t.Fatalf("lookup within the bound = %v", got)
	}
}

func TestThreadRecordReachesTheBoundOnTheOldSide(t *testing.T) {
	const id = "12345678-1234-1234-1234-123456789abc"
	root := filepath.Join(t.TempDir(), "sessions")
	for _, day := range []string{"2025/01/01", "2025/01/02", "2026/12/10"} {
		if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(day)), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 20 {
		name := filepath.Join(root, "2025", "01", "01", "rollout-old-"+string(rune('a'+i))+".jsonl")
		if err := os.WriteFile(name, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "2026", "12", "10", "rollout-2026-12-10T01-02-03-"+id+".jsonl"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// The newest day is read before the old one fills the bound.
	if got := threadRecord(root, id, 10); got != adapter.SavedRecordPresent {
		t.Fatalf("newest-first lookup = %v", got)
	}
}
