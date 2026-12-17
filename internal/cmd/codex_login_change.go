package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/artifact"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/patch"
)

// codexLoginChange is when kae last wrote or removed the login of the user's own
// Codex home (docs/DATA-MODEL.md § Codex login change). It is a file of its own
// because a credential must be restorable while state.json is locked, and because
// readers of an older kae refuse state.json members they do not know.
type codexLoginChange struct {
	SchemaVersion int       `json:"schema_version"`
	At            time.Time `json:"at"`
	// Unfinished is written before the login and cleared after it, so a kae that
	// dies in between leaves no time to trust.
	Unfinished bool `json:"unfinished,omitempty"`
}

// applyLive is the one way kae writes a credential artifact to its live location
// (TestLiveWritesGoThroughTheSeam), so that no write of the user's own Codex login
// goes unrecorded: an app that was already open keeps the login it started with.
func (app *App) applyLive(ctx context.Context, sp artifact.Spec, v artifact.Value) error {
	if !app.isOwnCodexLogin(sp) {
		return artifact.ApplyLive(ctx, app.Env.Keychain(), sp, v)
	}
	began := app.recordCodexLoginChange(true)
	if err := artifact.ApplyLive(ctx, app.Env.Keychain(), sp, v); err != nil {
		return err
	}
	// One record of the two is enough: the first alone says the time is unknown.
	if ended := app.recordCodexLoginChange(false); began != nil && ended != nil {
		warnf("kae could not record that it changed the Codex login (%v), so kae app list can name the wrong account for an open ChatGPT app", ended)
	}
	return nil
}

// isOwnCodexLogin reports whether sp is the login of the user's own Codex home,
// and also when kae cannot tell: a recorded change only makes kae app list less sure.
func (app *App) isOwnCodexLogin(sp artifact.Spec) bool {
	switch sp.Kind {
	case constants.KindKeychain:
		return sp.Target == codex.KeychainService
	case constants.KindFile:
		if filepath.Base(sp.Target) != codexSharedAuthFile {
			return false
		}
		own, err := app.codexSharedSourceHome()
		if err != nil {
			return true
		}
		dir, err := filepath.EvalSymlinks(filepath.Dir(sp.Target))
		return err != nil && !errors.Is(err, os.ErrNotExist) || dir == own
	}
	return false
}

func (app *App) recordCodexLoginChange(unfinished bool) error {
	data, err := json.Marshal(codexLoginChange{SchemaVersion: constants.SchemaVersion, At: app.Now().UTC(), Unfinished: unfinished})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(app.Paths.StateDir, 0o700); err != nil {
		return err
	}
	return patch.WriteFileAtomic(app.Paths.CodexLoginChangeFile(), append(data, '\n'), 0o600)
}

// codexLoginChangedAt is when kae last changed the login of the user's own Codex
// home. ok is false when no kae that records it has, and after an unfinished write.
func (app *App) codexLoginChangedAt() (at time.Time, ok bool) {
	data, err := os.ReadFile(app.Paths.CodexLoginChangeFile())
	if err != nil {
		return time.Time{}, false
	}
	var change codexLoginChange
	if err := json.Unmarshal(data, &change); err != nil || change.SchemaVersion != constants.SchemaVersion || change.Unfinished {
		return time.Time{}, false
	}
	return change.At, !change.At.IsZero()
}
