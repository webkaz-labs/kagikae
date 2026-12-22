package cmd

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/webkaz-labs/kagikae/internal/lock"
)

// codexWriterCoordination is the lock Codex takes in codexWriterLocks, shared
// before it creates the lock of a conversation and exclusively before it removes
// one.
const codexWriterCoordination = ".coordination.lock"

// releaseCodexWriterLocks removes the writer locks that the home of root has of
// its own, left by a launch from before kae shared them, so that the launch can
// link the shared ones. It first takes the coordination lock exclusively: while
// kae holds it, no Codex creates or removes the lock of a conversation, so the
// directory read stays what is there. It goes on only when the directory holds
// nothing but lock files and it can take every one of their locks, and it holds
// them until the directory is gone, so a Codex with a conversation open there
// keeps it. It says whether the directory is gone.
func releaseCodexWriterLocks(root *os.Root) (bool, error) {
	locks, err := root.OpenRoot(codexWriterLocks)
	if err != nil {
		return false, err
	}
	defer locks.Close()
	file, err := locks.OpenFile(codexWriterCoordination, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return false, err
	}
	if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() {
		_ = file.Close()
		return false, err
	}
	coordination, err := lock.AcquireFile(file)
	if errors.Is(err, lock.ErrBusy) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	defer coordination.Release()
	entries, err := fs.ReadDir(locks.FS(), ".")
	if err != nil {
		return false, err
	}
	var held []*lock.Lock
	defer func() {
		for _, l := range held {
			l.Release()
		}
	}()
	var names []string
	for _, entry := range entries {
		name := entry.Name()
		if name == codexWriterCoordination {
			continue
		}
		if !entry.Type().IsRegular() || !strings.HasSuffix(name, ".lock") {
			return false, nil
		}
		file, err := locks.Open(name)
		if errors.Is(err, fs.ErrNotExist) {
			// A Codex that does not take the coordination lock removed it.
			continue
		} else if err != nil {
			return false, err
		}
		if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() {
			_ = file.Close()
			return false, err
		}
		l, err := lock.AcquireFile(file)
		if errors.Is(err, lock.ErrBusy) {
			return false, nil
		} else if err != nil {
			return false, err
		}
		held = append(held, l)
		names = append(names, name)
	}
	for _, name := range append(names, codexWriterCoordination) {
		if err := locks.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return false, err
		}
	}
	err = root.Remove(codexWriterLocks)
	if errors.Is(err, syscall.ENOTEMPTY) || errors.Is(err, syscall.EEXIST) {
		return false, nil
	}
	return err == nil, err
}

// warnCodexWriterLocksKept says that the writer locks in home stay its own. Only a link
// from an earlier launch still leads to the shared conversations then.
func warnCodexWriterLocksKept(root *os.Root, home string) {
	if !hasCodexConversationLink(root) {
		warnf("kae kept %s, where a lock is held or something other than Codex writer locks is there, so the conversations of this account stay apart from those of the shared Codex home for now. Quit every Codex of this account, move anything else out of it, then start one again", filepath.Join(home, codexWriterLocks))
		return
	}
	warnf("kae kept %s, where a lock is held or something other than Codex writer locks is there, so the conversations of this account are not kept off those of the shared Codex home. Quit every Codex of this account, move anything else out of it, then start one again", filepath.Join(home, codexWriterLocks))
}
