package cmd

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/patch"
)

const (
	reloginWatchRetryFile  = "relogin-watch-retry.json"
	reloginWatchRetryLimit = 64 << 10
	reloginWatchRetryWait  = 15 * time.Minute
)

type codexWatchRetries struct {
	SchemaVersion int                  `json:"schema_version"`
	AttemptedAt   map[string]time.Time `json:"attempted_at"`
}

func (app *App) readCodexWatchRetries(ctx context.Context) (codexWatchRetries, quotaSourceFile, error) {
	var retries codexWatchRetries
	var source quotaSourceFile
	dir, err := filepath.EvalSymlinks(app.Paths.StateDir)
	if err != nil {
		return retries, source, err
	}
	raw, err := source.read(ctx, filepath.Join(dir, reloginWatchRetryFile), true)
	if err != nil {
		return retries, source, err
	}
	if len(raw) > reloginWatchRetryLimit || json.Unmarshal(raw, &retries, json.RejectUnknownMembers(true)) != nil ||
		retries.SchemaVersion != constants.SchemaVersion || retries.AttemptedAt == nil {
		return codexWatchRetries{}, source, fs.ErrInvalid
	}
	for name, at := range retries.AttemptedAt {
		if !config.ValidFileName(name) || at.IsZero() {
			return codexWatchRetries{}, source, fs.ErrInvalid
		}
	}
	return retries, source, nil
}

// The renewal lease and Codex tool lock cover this read-modify-write and
// the following attempt. An empty status authorizes the attempt.
func (app *App) recordCodexWatchAttempt(ctx context.Context, name string) string {
	unavailable := constants.ReloginWatchUnavailable
	if ctx.Err() != nil || !config.ValidFileName(name) || os.MkdirAll(app.Paths.StateDir, 0o700) != nil {
		return unavailable
	}
	retries, source, err := app.readCodexWatchRetries(ctx)
	missing := errors.Is(err, fs.ErrNotExist)
	switch {
	case missing && source.path != "":
		retries = codexWatchRetries{SchemaVersion: constants.SchemaVersion, AttemptedAt: make(map[string]time.Time)}
	case err != nil:
		return unavailable
	}

	now := app.Now().UTC()
	rebased := false
	for label, at := range retries.AttemptedAt {
		switch {
		case at.After(now):
			// A backward clock adjustment must neither reopen the gate nor
			// postpone renewal beyond a new retry window.
			retries.AttemptedAt[label] = now
			rebased = true
		case !now.Before(at.Add(reloginWatchRetryWait)):
			delete(retries.AttemptedAt, label)
		}
	}
	status := ""
	if _, waiting := retries.AttemptedAt[name]; waiting {
		status = constants.ReloginWatchRetryLater
		if !rebased {
			return status
		}
	} else {
		retries.AttemptedAt[name] = now
	}
	raw, err := json.Marshal(retries)
	if err != nil || ctx.Err() != nil || !source.current(ctx) {
		return unavailable
	}
	if len(raw) > reloginWatchRetryLimit {
		return constants.ReloginWatchRetryLater
	}
	write := patch.WriteFileAtomic
	if missing {
		write = patch.WriteFileAtomicNew
	}
	if err := write(source.path, raw, 0o600); err != nil {
		return unavailable
	}
	return status
}
