package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

const writerLockThread = "66666666-6666-4666-8666-666666666666.lock"

// linkCodexSharedFixture runs the link step of a direct launch of side, with
// prepare putting its home in place first, and returns the home, the shared
// home and what the step wrote on stderr.
func linkCodexSharedFixture(t *testing.T, prepare func(home string)) (home, shared, stderr string) {
	t.Helper()
	app := testApp(t, nil)
	home = app.codexSharedRunHome("side")
	mkdirs(t, home, filepath.Join(app.Env.Home, ".codex"))
	shared, err := app.codexSharedSourceHome()
	if err != nil {
		t.Fatal(err)
	}
	if prepare != nil {
		prepare(home)
	}
	homeRoot, err := openCodexRoot(home)
	if err != nil {
		t.Fatal(err)
	}
	defer homeRoot.Close()
	sharedRoot, err := openCodexRoot(shared)
	if err != nil {
		t.Fatal(err)
	}
	defer sharedRoot.Close()
	var linkErr error
	_, stderr = captureStderr(t, func() int {
		linkErr = app.linkCodexSharedItems(t.Context(), homeRoot, home, sharedRoot, shared)
		return 0
	})
	if linkErr != nil {
		t.Fatal(linkErr)
	}
	return home, shared, stderr
}

func holdWriterLock(t *testing.T, path string) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
}

// Codex keeps a second process off a conversation only where both lock it in one
// place, so the home that shares the conversations shares the writer locks.
func TestCodexSharedLaunchSharesTheWriterLocks(t *testing.T) {
	for _, tc := range []struct {
		name    string
		prepare func(t *testing.T, home string)
	}{
		{name: "a new home"},
		{name: "a directory of its own with locks nobody holds", prepare: func(t *testing.T, home string) {
			writeFile(t, filepath.Join(home, codexWriterLocks, writerLockThread), "")
		}},
		{name: "an empty directory of its own", prepare: func(t *testing.T, home string) {
			mkdirs(t, filepath.Join(home, codexWriterLocks))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, shared, stderr := linkCodexSharedFixture(t, func(home string) {
				if tc.prepare != nil {
					tc.prepare(t, home)
				}
			})
			link, err := os.Readlink(filepath.Join(home, codexWriterLocks))
			if err != nil || link != filepath.Join(shared, codexWriterLocks) {
				t.Fatalf("writer locks = %q, %v; want the link to the shared ones", link, err)
			}
			if info, err := os.Lstat(filepath.Join(shared, codexWriterLocks)); err != nil || !info.IsDir() {
				t.Fatalf("shared writer locks = %v, %v", info, err)
			}
			if stderr != "" {
				t.Errorf("stderr = %q", stderr)
			}
		})
	}
}

// A lock still held, or anything kae does not know there, keeps the directory: a
// Codex may be writing a conversation under it.
func TestCodexSharedLaunchKeepsWriterLocksInUse(t *testing.T) {
	for _, tc := range []struct {
		name    string
		prepare func(t *testing.T, locks string)
	}{
		{name: "a held lock", prepare: func(t *testing.T, locks string) {
			writeFile(t, filepath.Join(locks, "55555555-5555-4555-8555-555555555555.lock"), "")
			holdWriterLock(t, filepath.Join(locks, writerLockThread))
		}},
		{name: "a file that is no lock", prepare: func(t *testing.T, locks string) {
			writeFile(t, filepath.Join(locks, "notes.txt"), "kept")
		}},
		{name: "a directory", prepare: func(t *testing.T, locks string) {
			mkdirs(t, filepath.Join(locks, "nested.lock"))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var before []string
			home, _, stderr := linkCodexSharedFixture(t, func(home string) {
				locks := filepath.Join(home, codexWriterLocks)
				writeFile(t, filepath.Join(locks, writerLockThread), "")
				tc.prepare(t, locks)
				before = dirNames(t, locks)
			})
			locks := filepath.Join(home, codexWriterLocks)
			if info, err := os.Lstat(locks); err != nil || !info.IsDir() {
				t.Fatalf("writer locks = %v, %v; want the directory kept", info, err)
			}
			if after := dirNames(t, locks); strings.Join(after, ",") != strings.Join(before, ",") {
				t.Errorf("writer locks = %v, want %v", after, before)
			}
			if !strings.Contains(stderr, locks) || !strings.Contains(stderr, "writer locks") {
				t.Errorf("stderr = %q; want a warning that names %s", stderr, locks)
			}
		})
	}
}

func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}
