package runner

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// staleKeptWorkAge is the age after which a work directory that a run kept for
// a child still running under its completion guard has no child left: the guard
// accepts no limit above leasedStdioCompletionLimit.
const staleKeptWorkAge = 3 * leasedStdioCompletionLimit

// NewKeptWork creates a private work directory in parent for a child that may
// outlive the caller under a completion guard, after removing ones with the
// same prefix that earlier runs kept.
func NewKeptWork(parent, prefix string) (string, error) {
	sweepStaleKeptWork(parent, prefix, time.Now())
	return os.MkdirTemp(parent, prefix)
}

// sweepStaleKeptWork removes this user's directories in dir whose names start
// with prefix and that have not changed for staleKeptWorkAge.
func sweepStaleKeptWork(dir, prefix string, now time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), prefix) {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		info, err := os.Lstat(path)
		if err != nil || !info.IsDir() || info.ModTime().After(now.Add(-staleKeptWorkAge)) {
			continue
		}
		if stat, ok := info.Sys().(*syscall.Stat_t); !ok || int(stat.Uid) != os.Geteuid() {
			continue
		}
		_ = os.RemoveAll(path)
	}
}
