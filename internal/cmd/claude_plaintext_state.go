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
// Each read a decision rests on, each change and each removal happens under
// the path's lock (acquireClaudePlaintextLock), which a restore holds from its
// mark to its write (docs/ARCHITECTURE.md § Locking).

// claudePlaintextRestored reports that kae preservation restore put the file
// at path back. Call it under the path's lock with state read under it.
func claudePlaintextRestored(st *state.State, path string) bool {
	_, ok := st.ClaudePlaintextRestored[path]
	return ok
}

// markClaudePlaintextRestored records that the user is putting the file at
// path back, so a launch leaves it in place until it finds the path absent.
// The caller holds the path's lock and calls undo when its write fails; undo
// puts back what state held before.
func (app *App) markClaudePlaintextRestored(path string) (undo func() error, err error) {
	var before time.Time
	var had bool
	if _, err := app.mutateState(func(st *state.State) {
		before, had = st.ClaudePlaintextRestored[path]
		if st.ClaudePlaintextRestored == nil {
			st.ClaudePlaintextRestored = map[string]time.Time{}
		}
		st.ClaudePlaintextRestored[path] = app.Now().UTC()
	}); err != nil {
		return nil, err
	}
	return func() error {
		_, err := app.mutateState(func(st *state.State) {
			if had {
				st.ClaudePlaintextRestored[path] = before
			} else {
				delete(st.ClaudePlaintextRestored, path)
			}
		})
		return err
	}, nil
}

// forgetAbsentClaudePlaintext drops the entry of each path in st that a launch
// now finds absent, each under its path's lock; a busy lock keeps the entry
// for a later launch. A failed save only keeps a stale entry.
func (app *App) forgetAbsentClaudePlaintext(st *state.State) {
	for path := range st.ClaudePlaintextRestored {
		if claudePlaintextAbsent(path) {
			app.forgetClaudePlaintext(path)
		}
	}
}

func (app *App) forgetClaudePlaintext(path string) {
	release, err := app.acquireClaudePlaintextLock(path)
	if err != nil {
		return
	}
	defer release()
	if !claudePlaintextAbsent(path) {
		return
	}
	_, _ = app.mutateState(func(st *state.State) {
		delete(st.ClaudePlaintextRestored, path)
	})
}

func claudePlaintextAbsent(path string) bool {
	_, err := os.Lstat(path)
	return errors.Is(err, fs.ErrNotExist)
}
