package cmd

import (
	"context"
	"os"
	"os/signal"
	"slices"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/state"
)

// lockWait is how long a command tries a busy lock again (docs/ARCHITECTURE.md
// § Locking): tools for all its tool locks together, state for each state lock.
// The zero value is the single try of every command that does not wait.
type lockWait struct{ tools, state time.Duration }

// typedLockWait is the wait of a command that a person types.
var typedLockWait = lockWait{tools: 5 * time.Second, state: 2 * time.Second}

const lockRetryInterval = 20 * time.Millisecond

// waitForLocks makes the locks of app wait for typedLockWait until the returned
// func is called.
func (app *App) waitForLocks() (stop func()) {
	before := app.lockWait
	app.lockWait = typedLockWait
	if app.lockWaitForTest != nil {
		app.lockWait = *app.lockWaitForTest
	}
	return func() { app.lockWait = before }
}

// retryBusy calls try again while it fails with lock_busy and left lasts, and takes
// each pause from left; waited is whether it paused. The end of ctx ends the wait
// with the busy error.
func (app *App) retryBusy(ctx context.Context, left *time.Duration, try func() error) (waited bool, err error) {
	for {
		err := try()
		if exitOf(err) != constants.ExitLockBusy || *left <= 0 {
			return waited, err
		}
		waited = true
		interval := min(lockRetryInterval, *left)
		app.sleep(ctx, interval)
		*left -= interval
		if ctx.Err() != nil {
			return true, err
		}
	}
}

// acquireLocksWaiting is acquireLocks for a command that waitForLocks may have made
// wait. waited says that another process held a lock, so anything the caller read
// before may have changed. lifecycle also takes the shared isolation lifecycle locks
// of those tools, before the tool locks, within the same wait.
func (app *App) acquireLocksWaiting(ctx context.Context, tools []string, lifecycle ...string) (locks []*lock.Lock, waited bool, err error) {
	if nativeInterruptHeld.Load() {
		// The interrupt would otherwise end nothing (holdNativeInterrupt).
		var stop context.CancelFunc
		ctx, stop = signal.NotifyContext(ctx, os.Interrupt)
		defer stop()
	}
	left := app.lockWait.tools
	try := func(acquire func() ([]*lock.Lock, error)) error {
		paused, err := app.retryBusy(ctx, &left, func() error {
			taken, err := acquire()
			locks = append(locks, taken...)
			return err
		})
		waited = waited || paused
		return err
	}
	err = try(func() ([]*lock.Lock, error) { return app.acquireIsolationLifecycleReaders(lifecycle) })
	for _, tool := range constants.Tools {
		if err == nil && slices.Contains(tools, tool) {
			err = try(func() ([]*lock.Lock, error) { return app.acquireLocks([]string{tool}) })
			if waited && exitOf(err) == constants.ExitLockBusy {
				err = errf(constants.ExitLockBusy, "another kae process is still using %s; a login may be in progress or a kae run -s may be open: finish it, then run the same command again", tool)
			}
		}
	}
	if err != nil {
		releaseLocks(locks)
		return nil, waited, err
	}
	return locks, waited, nil
}

// acquireStateLock takes the state lock, within the wait waitForLocks set.
func (app *App) acquireStateLock() (held *lock.Lock, err error) {
	left := app.lockWait.state
	_, err = app.retryBusy(context.Background(), &left, func() error {
		held, err = app.acquireNamedLock(lockNameState, busyRecordingState)
		return err
	})
	return held, err
}

// loadStateBeforeWrites reads state.json under the state lock, so that a state lock
// that stays busy stops a transaction before its backup and not after its writes.
func (app *App) loadStateBeforeWrites() (st *state.State, err error) {
	err = app.inspectState(func(current *state.State) error {
		st = current
		return nil
	})
	return st, err
}
