package cmd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/webkaz-labs/kagikae/internal/patch"
)

const codexQueueReference = ".kae-app-server-queue"

type codexConnectionQueue struct {
	CodexHome  string `json:"codex_home"`
	SQLiteHome string `json:"sqlite_home"`
}

// The server keeps its launch override even if config.toml, the environment
// or a symlink changes before another terminal attaches.
func (q codexConnectionQueue) fingerprint() string {
	var identity strings.Builder
	for _, path := range []string{q.CodexHome, q.SQLiteHome} {
		if !filepath.IsAbs(path) || !utf8.ValidString(path) {
			return ""
		}
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			return ""
		}
		info, err := codexSharedEntry(resolved, true, false)
		if err != nil {
			return ""
		}
		stat := info.Sys().(*syscall.Stat_t)
		fmt.Fprintf(&identity, "%s\x00%s\x00%d:%d\x00", path, resolved, stat.Dev, stat.Ino)
	}
	return codexTUIHash(identity.String())
}

func (q codexConnectionQueue) record(root *os.Root, generation, before string) {
	if generation == "" || before == "" || q.fingerprint() != before {
		return
	}
	// A missing or stale receipt disables queue discovery only.
	record := codexTUIHash(generation+before) + "\n" + q.SQLiteHome
	_ = patch.WriteFileAtomicRoot(root, codexQueueReference, []byte(record), 0o600)
}

func readCodexQueue(ctx context.Context, home, generation string) *codexConnectionQueue {
	home, err := filepath.EvalSymlinks(home)
	if err != nil || generation == "" {
		return nil
	}
	raw, err := readCodexPrivateRecord(ctx, filepath.Join(home, codexQueueReference), 16<<10)
	if err != nil {
		return nil
	}
	digest, databases, ok := strings.Cut(raw, "\n")
	queue := codexConnectionQueue{CodexHome: home, SQLiteHome: databases}
	if !ok {
		return nil
	}
	if current := queue.fingerprint(); current == "" || digest != codexTUIHash(generation+current) {
		return nil
	}
	return &queue
}
