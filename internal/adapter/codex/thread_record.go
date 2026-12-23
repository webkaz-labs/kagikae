package codex

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/webkaz-labs/kagikae/internal/adapter"
)

// HistoryItem is the Codex home entry that holds saved thread rollouts.
const HistoryItem = "sessions"

// threadRecordEntryLimit bounds the directory entries one lookup reads.
const threadRecordEntryLimit = 100_000

// threadRecordBatch is how many directory entries one read returns.
const threadRecordBatch = 256

// threadRecordDirWidths are the digit widths of the year, month and day
// directories Codex files a saved thread's rollout under.
var threadRecordDirWidths = []int{4, 2, 2}

// ThreadRecord reports whether home's history holds a saved rollout for thread
// id, a lowercase UUID: a regular file that RolloutThread names as one of its under
// sessions/<year>/<month>/<day>/. A matching name that is not a regular file
// gives unknown. It reads directory entries only and opens no
// rollout. It follows no symlink below sessions and walks the newest dates
// first, so a long history reaches the entry bound on its old side
// (docs/SECURITY.md § Resume record lookup). Archived threads are not looked
// for.
//
// path is that file when there is one.
func ThreadRecord(home, id string) (state adapter.SavedRecordState, path string) {
	lookup := threadRecordLookup{id: id, limit: threadRecordEntryLimit}
	state = lookup.find(filepath.Join(home, HistoryItem))
	return state, lookup.path
}

func threadRecord(root, id string, limit int) adapter.SavedRecordState {
	lookup := threadRecordLookup{id: id, limit: limit}
	return lookup.find(root)
}

func (l *threadRecordLookup) find(root string) adapter.SavedRecordState {
	info, err := os.Stat(root)
	if errors.Is(err, fs.ErrNotExist) {
		return adapter.SavedRecordAbsent
	}
	if err != nil || !info.IsDir() {
		return adapter.SavedRecordUnknown
	}
	return l.walk(root, 0)
}

type threadRecordLookup struct {
	id    string
	limit int
	seen  int
	path  string // of the regular file it found
}

func (l *threadRecordLookup) walk(dir string, depth int) adapter.SavedRecordState {
	var dated []string
	state := adapter.SavedRecordAbsent
	complete := l.readNames(dir, func(entry fs.DirEntry) bool {
		name := entry.Name()
		if depth < len(threadRecordDirWidths) {
			// DirEntry reports a symlink as a symlink, so none is followed.
			if entry.IsDir() && digitsOfWidth(name, threadRecordDirWidths[depth]) {
				dated = append(dated, name)
			}
			return true
		}
		if thread, ok := RolloutThread(name); !ok || thread != l.id {
			return true
		}
		// The first matching name ends the listing.
		state = adapter.SavedRecordUnknown
		if entry.Type().IsRegular() {
			state, l.path = adapter.SavedRecordPresent, filepath.Join(dir, name)
		}
		return false
	})
	if state != adapter.SavedRecordAbsent {
		return state
	}
	if !complete {
		return adapter.SavedRecordUnknown
	}
	// Equal-width digit names sort by date as strings.
	slices.Sort(dated)
	for _, name := range slices.Backward(dated) {
		if state := l.walk(filepath.Join(dir, name), depth+1); state != adapter.SavedRecordAbsent {
			return state
		}
	}
	return adapter.SavedRecordAbsent
}

// readNames passes dir's entries to visit until visit returns false. It
// reports whether the listing finished without an error or reaching the bound;
// a stop asked for by visit counts as finished.
func (l *threadRecordLookup) readNames(dir string, visit func(fs.DirEntry) bool) bool {
	f, err := os.Open(dir)
	if err != nil {
		return false
	}
	defer f.Close()
	for {
		entries, err := f.ReadDir(threadRecordBatch)
		for _, entry := range entries {
			if l.seen++; l.seen > l.limit {
				return false
			}
			if !visit(entry) {
				return true
			}
		}
		if errors.Is(err, io.EOF) {
			return true
		}
		if err != nil {
			return false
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
