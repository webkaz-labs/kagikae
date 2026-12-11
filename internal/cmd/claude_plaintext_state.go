package cmd

import (
	"errors"
	"io/fs"
	"os"
	"time"

	"github.com/webkaz-labs/kagikae/internal/state"
)

// This file owns what state.json keeps about plaintext Claude credentials
// (docs/DATA-MODEL.md § State): the paths kae preservation restore put back.

// claudePlaintextRestored is the set of paths kae preservation restore put
// back. It first forgets each path a launch now finds absent. ok is false when
// state cannot be read, which leaves every file in place.
func (app *App) claudePlaintextRestored() (map[string]bool, bool) {
	st, err := app.loadState()
	if err != nil {
		return nil, false
	}
	absent := func(path string) bool {
		_, err := os.Lstat(path)
		return errors.Is(err, fs.ErrNotExist)
	}
	restored := map[string]bool{}
	gone := false
	for path := range st.ClaudePlaintextRestored {
		if absent(path) {
			gone = true
			continue
		}
		restored[path] = true
	}
	if gone {
		// A failed save only keeps a stale entry, whose path is absent anyway.
		_, _ = app.mutateState(func(st *state.State) {
			for path := range st.ClaudePlaintextRestored {
				if absent(path) {
					delete(st.ClaudePlaintextRestored, path)
				}
			}
		})
	}
	return restored, true
}

// markClaudePlaintextRestored records that the user put the file at path back,
// so a launch leaves it in place until it finds the path absent.
func (app *App) markClaudePlaintextRestored(path string) error {
	_, err := app.mutateState(func(st *state.State) {
		if st.ClaudePlaintextRestored == nil {
			st.ClaudePlaintextRestored = map[string]time.Time{}
		}
		st.ClaudePlaintextRestored[path] = app.Now().UTC()
	})
	return err
}
