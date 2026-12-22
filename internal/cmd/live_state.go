package cmd

import (
	"context"
	"errors"

	"github.com/webkaz-labs/kagikae/internal/backup"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

// liveStateError is a failed shared switch with what it left (docs/CLI.md § Output
// Rules). It keeps the message and, through Unwrap, the exit code of its cause.
type liveStateError struct {
	error
	state constants.LiveState
}

func (e *liveStateError) Unwrap() error { return e.error }

// MessageFormat makes liveStateError an l10n.Message, which renders its cause in the
// process's language.
func (e *liveStateError) MessageFormat() (string, []any) {
	return "%v", []any{e.error}
}

// leftUnchanged marks err as raised before the first write to a current login.
func leftUnchanged(err error) error { return &liveStateError{err, constants.LiveStateUnchanged} }

// leftRestored marks err as raised after applyBackup put back tools (nil: all) from
// meta, unless that restore left something unchecked: a tool whose current store it
// could not resolve, or Claude user settings the backup could not read.
func (app *App) leftRestored(ctx context.Context, err error, meta backup.Meta, tools map[string]bool) error {
	covers := func(tool string) bool { return tools == nil || tools[tool] }
	if ref := meta.ClaudeUserSettings; ref != nil && ref.Unread && covers(constants.ToolClaude) {
		return err
	}
	_, unresolved := app.currentSpecs(ctx, meta)
	for _, u := range unresolved {
		if covers(u.Tool) {
			return err
		}
	}
	return &liveStateError{err, constants.LiveStateRestored}
}

// liveStateOf is the mark err carries, "" without one.
func liveStateOf(err error) constants.LiveState {
	var left *liveStateError
	if errors.As(err, &left) {
		return left.state
	}
	return ""
}
