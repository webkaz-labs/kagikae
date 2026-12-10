package codex

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// ThreadRecordState is the answer of a saved-thread lookup.
type ThreadRecordState int

const (
	ThreadRecordAbsent ThreadRecordState = iota
	ThreadRecordPresent
	// ThreadRecordUnknown means the lookup failed or stopped at its entry bound
	// before it could tell.
	ThreadRecordUnknown
)

// threadRecordEntryLimit bounds the directory entries one lookup reads.
const threadRecordEntryLimit = 100_000

// threadRecordDirWidths are the digit widths of the year, month and day
// directories Codex files a saved thread's rollout under.
var threadRecordDirWidths = []int{4, 2, 2}

// ThreadRecord reports whether home's history holds a saved rollout for thread
// id, a lowercase UUID: a regular file named rollout-*-<id>.jsonl under
// sessions/<year>/<month>/<day>/. It reads directory entries only and opens no
// rollout. It follows no symlink below sessions (docs/SECURITY.md § Resume
// record lookup). Archived threads are not looked for.
func ThreadRecord(home, id string) ThreadRecordState {
	return threadRecord(filepath.Join(home, "sessions"), id, threadRecordEntryLimit)
}

func threadRecord(root, id string, limit int) ThreadRecordState {
	info, err := os.Stat(root)
	if errors.Is(err, fs.ErrNotExist) {
		return ThreadRecordAbsent
	}
	if err != nil || !info.IsDir() {
		return ThreadRecordUnknown
	}
	lookup := threadRecordLookup{suffix: "-" + id + ".jsonl", limit: limit}
	return lookup.walk(root, 0)
}

type threadRecordLookup struct {
	suffix string
	limit  int
	seen   int
}

func (l *threadRecordLookup) walk(dir string, depth int) ThreadRecordState {
	f, err := os.Open(dir)
	if err != nil {
		return ThreadRecordUnknown
	}
	defer f.Close()
	for {
		entries, err := f.ReadDir(256)
		for _, entry := range entries {
			if l.seen++; l.seen > l.limit {
				return ThreadRecordUnknown
			}
			name := entry.Name()
			if depth < len(threadRecordDirWidths) {
				// DirEntry reports a symlink as a symlink, so none is followed.
				if !entry.IsDir() || !digitsOfWidth(name, threadRecordDirWidths[depth]) {
					continue
				}
				if state := l.walk(filepath.Join(dir, name), depth+1); state != ThreadRecordAbsent {
					return state
				}
				continue
			}
			if entry.Type().IsRegular() && strings.HasPrefix(name, "rollout-") && strings.HasSuffix(name, l.suffix) {
				return ThreadRecordPresent
			}
		}
		if errors.Is(err, io.EOF) {
			return ThreadRecordAbsent
		}
		if err != nil {
			return ThreadRecordUnknown
		}
	}
}

func digitsOfWidth(name string, width int) bool {
	if len(name) != width {
		return false
	}
	for i := range len(name) {
		if name[i] < '0' || name[i] > '9' {
			return false
		}
	}
	return true
}
