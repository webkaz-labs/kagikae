package topic

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// staleRootAge is when a trial's private directory has no process left: a
// process is killed five minutes after it starts (docs/SECURITY.md
// § Concurrency), unless the app quit first and nothing enforced that.
const staleRootAge = 15 * time.Minute

// newRoot creates a trial's private directory in parent after removing this
// user's directories with the same prefix that earlier runs left behind when the
// app quit while their process ran.
func newRoot(parent, prefix string) (string, error) {
	if parent == "" {
		parent = os.TempDir()
	}
	sweepStaleRoots(parent, prefix, time.Now())
	return os.MkdirTemp(parent, prefix)
}

func sweepStaleRoots(parent, prefix string, now time.Time) {
	entries, err := os.ReadDir(parent)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), prefix) {
			continue
		}
		path := filepath.Join(parent, entry.Name())
		info, err := os.Lstat(path)
		if err != nil || !info.IsDir() || info.ModTime().After(now.Add(-staleRootAge)) {
			continue
		}
		if stat, ok := info.Sys().(*syscall.Stat_t); !ok || int(stat.Uid) != os.Geteuid() {
			continue
		}
		_ = os.RemoveAll(path)
	}
}
