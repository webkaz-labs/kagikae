package cmd

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"syscall"
)

// releaseCodexWriterLocks removes the writer locks that the home of root has of
// its own, left by a launch from before kae shared them, so that the launch can
// link the shared ones. It does so only when the directory holds nothing but lock
// files and it can take every one of their locks, and it holds them until the
// directory is gone, so a Codex with a conversation open there keeps it. It says
// whether the directory is gone; a lock file that appears meanwhile keeps it.
func releaseCodexWriterLocks(root *os.Root) (bool, error) {
	locks, err := root.OpenRoot(codexWriterLocks)
	if err != nil {
		return false, err
	}
	defer locks.Close()
	entries, err := fs.ReadDir(locks.FS(), ".")
	if err != nil {
		return false, err
	}
	var held []*os.File
	defer func() {
		for _, file := range held {
			_ = file.Close()
		}
	}()
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), ".lock") {
			return false, nil
		}
		file, err := locks.Open(entry.Name())
		if err != nil {
			return false, err
		}
		held = append(held, file)
		if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() {
			return false, err
		}
		if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); errors.Is(err, syscall.EWOULDBLOCK) {
			return false, nil
		} else if err != nil {
			return false, err
		}
	}
	for _, entry := range entries {
		if err := locks.Remove(entry.Name()); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return false, err
		}
	}
	err = root.Remove(codexWriterLocks)
	if errors.Is(err, syscall.ENOTEMPTY) || errors.Is(err, syscall.EEXIST) {
		return false, nil
	}
	return err == nil, err
}
