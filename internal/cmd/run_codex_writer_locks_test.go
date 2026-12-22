package cmd

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

const writerLockThread = "66666666-6666-4666-8666-666666666666.lock"

// linkCodexSharedFixture runs the link step of a direct launch of side, with
// prepare putting its home in place first, and returns the home, the shared
// home and what the step wrote on stderr.
func linkCodexSharedFixture(t *testing.T, prepare func(app *App, home string)) (home, shared, stderr string) {
	t.Helper()
	app := testApp(t, nil)
	home = app.codexSharedRunHome("side")
	mkdirs(t, home, filepath.Join(app.Env.Home, ".codex"))
	shared, err := app.codexSharedSourceHome()
	if err != nil {
		t.Fatal(err)
	}
	if prepare != nil {
		prepare(app, home)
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

// linkCodexSharedItems links the shared items into home and refuses any other link
// there, as prepareCodexSharedRun does without moving conversations.
func (app *App) linkCodexSharedItems(ctx context.Context, root *os.Root, home string, sharedRoot *os.Root, shared string) error {
	intended, err := app.linkCodexItems(ctx, root, home, sharedRoot, shared, codexSharedItems)
	if err != nil {
		return err
	}
	return refuseOtherCodexLinks(root, home, func(name string) bool { return intended[name] })
}

func holdWriterLock(t *testing.T, path string) {
	t.Helper()
	holdWriterLockAs(t, path, syscall.LOCK_EX)
}

// holdWriterLockAs holds path with mode, as a Codex does; mode is LOCK_SH for the
// coordination lock of a Codex creating a conversation's lock.
func holdWriterLockAs(t *testing.T, path string, mode int) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	if err := syscall.Flock(int(file.Fd()), mode|syscall.LOCK_NB); err != nil {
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
		{name: "a coordination lock nobody holds", prepare: func(t *testing.T, home string) {
			writeFile(t, filepath.Join(home, codexWriterLocks, codexWriterCoordination), "")
			writeFile(t, filepath.Join(home, codexWriterLocks, writerLockThread), "")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, shared, stderr := linkCodexSharedFixture(t, func(_ *App, home string) {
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
		{name: "a coordination lock a Codex holds", prepare: func(t *testing.T, locks string) {
			writeFile(t, filepath.Join(locks, codexWriterCoordination), "")
			holdWriterLockAs(t, filepath.Join(locks, codexWriterCoordination), syscall.LOCK_SH)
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
			home, _, stderr := linkCodexSharedFixture(t, func(_ *App, home string) {
				locks := filepath.Join(home, codexWriterLocks)
				writeFile(t, filepath.Join(locks, writerLockThread), "")
				tc.prepare(t, locks)
				before = dirNames(t, locks)
			})
			locks := filepath.Join(home, codexWriterLocks)
			if info, err := os.Lstat(locks); err != nil || !info.IsDir() {
				t.Fatalf("writer locks = %v, %v; want the directory kept", info, err)
			}
			// kae may leave the coordination lock it made, as any Codex there does.
			after := slices.DeleteFunc(dirNames(t, locks), func(name string) bool { return name == codexWriterCoordination })
			before = slices.DeleteFunc(before, func(name string) bool { return name == codexWriterCoordination })
			if !slices.Equal(after, before) {
				t.Errorf("writer locks = %v, want %v", after, before)
			}
			if !strings.Contains(stderr, locks) || !strings.Contains(stderr, "stay apart") {
				t.Errorf("stderr = %q; want a warning that names %s", stderr, locks)
			}
		})
	}
}

// A Codex that creates the directory again after kae removed it keeps it, as any
// local copy, and the launch warns.
func TestCodexSharedLaunchKeepsWriterLocksCreatedAgain(t *testing.T) {
	home, _, stderr := linkCodexSharedFixture(t, func(app *App, home string) {
		mkdirs(t, filepath.Join(home, codexWriterLocks))
		app.afterCodexWriterLocksReleaseForTest = func() {
			writeFile(t, filepath.Join(home, codexWriterLocks, writerLockThread), "")
		}
	})
	locks := filepath.Join(home, codexWriterLocks)
	if info, err := os.Lstat(locks); err != nil || !info.IsDir() {
		t.Fatalf("writer locks = %v, %v; want the directory Codex made", info, err)
	}
	if !strings.Contains(stderr, locks) {
		t.Errorf("stderr = %q; want a warning that names %s", stderr, locks)
	}
}

// A home that an earlier kae linked goes on writing the shared conversations.
func TestCodexWriterLocksWarningNamesALinkFromBefore(t *testing.T) {
	_, _, stderr := linkCodexSharedFixture(t, func(app *App, home string) {
		writeFile(t, filepath.Join(home, codexWriterLocks, "notes.txt"), "kept")
		shared, err := app.codexSharedSourceHome()
		if err != nil {
			t.Fatal(err)
		}
		mkdirs(t, filepath.Join(shared, "sessions"))
		mustSymlink(t, filepath.Join(shared, "sessions"), filepath.Join(home, "sessions"))
	})
	if !strings.Contains(stderr, "are not kept off") || strings.Contains(stderr, "stay apart") {
		t.Errorf("stderr = %q", stderr)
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
