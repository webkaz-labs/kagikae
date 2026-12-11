package cmd

import (
	"errors"
	"io/fs"
	"os"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/state"
)

// claudePlaintextKeptRecheck is how long launches repeat a decision to leave
// an unchanged file in place before they look up the item and the accounts again.
const claudePlaintextKeptRecheck = time.Hour

var claudePlaintextKeptTokens = map[claudePlaintextOutcome]string{
	claudePlaintextKeptNewer: constants.ClaudePlaintextKeptNewer,
	claudePlaintextLeft:      constants.ClaudePlaintextKeptUnconfirmed,
	claudePlaintextFailed:    constants.ClaudePlaintextKeptFailed,
}

// This file owns what state.json keeps about plaintext Claude credentials
// (docs/DATA-MODEL.md § State): the paths kae preservation restore put back,
// and the files a launch left in place by their identity.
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
	for path := range st.ClaudePlaintextKept {
		if _, restored := st.ClaudePlaintextRestored[path]; !restored && claudePlaintextAbsent(path) {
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
		delete(st.ClaudePlaintextKept, path)
	})
}

// claudePlaintextKeptResult is the decision st keeps for the file at path when
// the file still has identity and the decision is recent.
func claudePlaintextKeptResult(st *state.State, path string, identity claude.FileIdentity, now time.Time) (claudePlaintextResult, bool) {
	kept, ok := st.ClaudePlaintextKept[path]
	if !ok || now.Sub(kept.CheckedAt) >= claudePlaintextKeptRecheck || kept.CheckedAt.After(now) ||
		!identity.Equal(claude.FileIdentity{Device: kept.Device, Inode: kept.Inode, Size: kept.Size, Modified: kept.ModifiedAt}) {
		return claudePlaintextResult{}, false
	}
	for outcome, token := range claudePlaintextKeptTokens {
		if token == kept.Outcome {
			return claudePlaintextResult{path: path, outcome: outcome, accounts: kept.Accounts}, true
		}
	}
	return claudePlaintextResult{}, false
}

// recordClaudePlaintextKept keeps result, a decision to leave the file read
// as identity in place, for later launches. The caller holds the path's lock.
// A failed save only costs the next launch the lookups again.
func (app *App) recordClaudePlaintextKept(result claudePlaintextResult, identity claude.FileIdentity) {
	token, ok := claudePlaintextKeptTokens[result.outcome]
	if !ok {
		return
	}
	_, _ = app.mutateState(func(st *state.State) {
		if st.ClaudePlaintextKept == nil {
			st.ClaudePlaintextKept = map[string]state.ClaudePlaintextKept{}
		}
		st.ClaudePlaintextKept[result.path] = state.ClaudePlaintextKept{
			Device: identity.Device, Inode: identity.Inode, Size: identity.Size, ModifiedAt: identity.Modified.UTC(),
			Outcome: token, Accounts: result.accounts, CheckedAt: app.Now().UTC(),
		}
	})
}

// dropClaudePlaintextKept removes the kept decision of a file the launch moved.
// The caller holds the path's lock.
func (app *App) dropClaudePlaintextKept(st *state.State, path string) {
	if _, ok := st.ClaudePlaintextKept[path]; !ok {
		return
	}
	_, _ = app.mutateState(func(st *state.State) { delete(st.ClaudePlaintextKept, path) })
}

func claudePlaintextAbsent(path string) bool {
	_, err := os.Lstat(path)
	return errors.Is(err, fs.ErrNotExist)
}
