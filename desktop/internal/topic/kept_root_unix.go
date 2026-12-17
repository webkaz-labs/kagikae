//go:build darwin || linux

package topic

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// staleRootAge is when a trial's private directory has no process left: a
// process is killed five minutes after Codex starts (docs/SECURITY.md
// § Concurrency), unless the app quit first and nothing enforced that.
const staleRootAge = 15 * time.Minute

func sweepStaleRoots(parent, prefix string) { sweepStaleRootsAt(parent, prefix, time.Now()) }

func sweepStaleRootsAt(parent, prefix string, now time.Time) {
	entries, err := os.ReadDir(parent)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), prefix) {
			continue
		}
		path := filepath.Join(parent, entry.Name())
		if _, used := rootsInUse.Load(path); used {
			continue
		}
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
