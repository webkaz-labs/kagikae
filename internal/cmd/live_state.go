package cmd

import (
	"errors"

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

// leftAs marks err with what the switch left, unless err already says it; "" says that
// kae cannot tell.
func leftAs(err error, left constants.LiveState) error {
	var marked *liveStateError
	if err == nil || errors.As(err, &marked) {
		return err
	}
	return &liveStateError{err, left}
}

// finishSwitch is finish for a shared switch, the one place that reports what a failed one
// left. An unmarked error is reported as having left the logins as they were:
// buildSwitchTargets marks every failure after its first write to a current login, and a
// caller marks what fails after a completed switch with leftAs(err, "").
func finishSwitch(opts commonOpts, err error) int {
	return finish(opts, leftAs(err, constants.LiveStateUnchanged))
}

// leftRestored marks err as raised after restoreBackup put the logins back, or, unless it
// checked them all, as one whose result kae cannot tell.
func leftRestored(err error, checked bool) error {
	if !checked {
		return leftAs(err, "")
	}
	return leftAs(err, constants.LiveStateRestored)
}

// liveStateOf is the mark err carries, "" without one.
func liveStateOf(err error) constants.LiveState {
	var left *liveStateError
	if errors.As(err, &left) {
		return left.state
	}
	return ""
}
