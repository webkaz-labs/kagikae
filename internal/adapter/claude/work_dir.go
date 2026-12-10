package claude

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// Prefixes of the work directories whose client may outlive kae's wait.
const (
	officialQuotaWorkPrefix  = "kae-claude-quota-"
	ordinaryStatusWorkPrefix = "kae-claude-ordinary-status-"
	nativeRenewalWorkPrefix  = "kae-claude-renewal-"
)

// staleClaudeWorkAge is the age after which a work directory that a run kept
// for a client still running under its completion guard has no client left:
// the guard stops the client upstreamRefreshStale after its start and the
// runner accepts no limit above ten minutes.
const staleClaudeWorkAge = 30 * time.Minute

// newClaudeWork creates a private work directory in the temporary directory
// after removing ones with the same prefix that earlier runs kept.
func newClaudeWork(prefix string) (string, error) {
	sweepStaleClaudeWork(os.TempDir(), prefix, time.Now())
	return os.MkdirTemp("", prefix)
}

// sweepStaleClaudeWork removes this user's directories in dir whose names
// start with prefix and that have not changed for staleClaudeWorkAge.
func sweepStaleClaudeWork(dir, prefix string, now time.Time) {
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
		if err != nil || !info.IsDir() || info.ModTime().After(now.Add(-staleClaudeWorkAge)) {
			continue
		}
		if stat, ok := info.Sys().(*syscall.Stat_t); !ok || int(stat.Uid) != os.Geteuid() {
			continue
		}
		_ = os.RemoveAll(path)
	}
}
