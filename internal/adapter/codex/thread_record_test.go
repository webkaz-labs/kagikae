package codex

import (
	"os"
	"path/filepath"
	"testing"
)

func TestThreadRecordExistsMatchesOnlyDatedRolloutNames(t *testing.T) {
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
		want  ThreadRecordState
	}{
		{name: "no history", setup: func(*testing.T, string) {}},
		{name: "dated rollout", setup: func(t *testing.T, home string) {
			write(t, filepath.Join(home, "sessions", "2026", "12", "10", rollout))
		}, want: ThreadRecordPresent},
		{name: "another thread", setup: func(t *testing.T, home string) {
			write(t, filepath.Join(home, "sessions", "2026", "12", "10", "rollout-2026-12-10T01-02-03-"+other+".jsonl"))
		}},
		{name: "undated directory", setup: func(t *testing.T, home string) {
			write(t, filepath.Join(home, "sessions", "latest", "12", "10", rollout))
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
		}},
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
		{name: "symlinked rollout is not a record", setup: func(t *testing.T, home string) {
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
		}, want: ThreadRecordUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			tc.setup(t, home)
			if got := ThreadRecord(home, id); got != tc.want {
				t.Fatalf("ThreadRecord = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestThreadRecordExistsStopsAtItsEntryBound(t *testing.T) {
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
	// Three directories and three files: a bound of five ends before the last.
	if got := threadRecord(root, id, 5); got != ThreadRecordUnknown {
		t.Fatalf("bounded lookup = %v", got)
	}
	if got := threadRecord(root, id, 6); got != ThreadRecordAbsent {
		t.Fatalf("lookup within the bound = %v", got)
	}
}
