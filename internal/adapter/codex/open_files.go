package codex

import (
	"path/filepath"
	"regexp"
	"strings"
)

// Files codex keeps in its own home (docs/ADAPTERS.md § Resident processes). A
// sessions path says nothing of the home: kae run links that directory to the
// real home's.
var (
	homeLock   = regexp.MustCompile(`^(/.*)/(?:tmp/arg0[^/]*/codex-arg0[^/]*/\.lock|thread-writer-locks/[^/]+\.lock)$`)
	homeSQLite = regexp.MustCompile(`^(/.*)/(?:state|logs|queue|goals|memories)_[0-9]+\.sqlite(?:-wal|-shm)?$`)
)

// HomeOfOpenFiles reads which codex home the open file paths of one codex
// process belong to: own is whether it is home, and holds whether the process
// has a conversation open itself. known is false when no file tells the home or
// they name home among several; a kae run on a login copy keeps its writer locks
// in the home of the account's other runs.
func HomeOfOpenFiles(paths []string, home string) (own, holds, known bool) {
	homes := map[string]bool{}
	for _, form := range []*regexp.Regexp{homeLock, homeSQLite} {
		for _, path := range paths {
			if m := form.FindStringSubmatch(path); m != nil {
				homes[m[1]] = true
			}
		}
		// The databases can be configured elsewhere; the locks cannot.
		if len(homes) > 0 {
			break
		}
	}
	for _, path := range paths {
		if strings.HasPrefix(path, filepath.Join(home, "thread-writer-locks")+"/") ||
			strings.HasPrefix(path, filepath.Join(home, HistoryItem)+"/") && strings.HasSuffix(path, ".jsonl") {
			holds = true
		}
	}
	return homes[home], holds, len(homes) == 1 || len(homes) > 1 && !homes[home]
}
