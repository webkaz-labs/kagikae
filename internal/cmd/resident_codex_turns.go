package cmd

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

// waitForCodexTurns observes the real-home managed daemon before any switch
// credential reads are cached. An idle inventory is only a point-in-time
// observation. Codex can admit more work before its restart begins.
func (app *App) waitForCodexTurns(parent context.Context) error {
	parent, stop := signal.NotifyContext(parent, os.Interrupt, syscall.SIGTERM)
	defer stop()
	limit := app.codexTurnWaitTimeout
	if limit <= 0 {
		limit = 5 * time.Minute
	}
	ctx, cancel := context.WithTimeout(parent, limit)
	defer cancel()
	if err := codexTurnWaitError(ctx); err != nil {
		return err
	}

	spec := (codex.Codex{}).ResidentDaemon(app.realHomeEnv())
	socket, status := socketOf(spec, app.euid())
	if status == constants.ResidentObservedAbsent {
		return codexTurnWaitError(ctx)
	}
	if status != "" {
		return codexTurnUnavailable()
	}
	original, err := os.Lstat(socket)
	if err != nil || !ownedSocket(socket, app.euid()) {
		return codexTurnUnavailable()
	}

	statusCtx, cancelStatus := context.WithTimeout(ctx, 5*time.Second)
	out, code := app.queryDaemonVersion(statusCtx, spec)
	cancelStatus()
	if err := codexTurnWaitError(ctx); err != nil {
		return err
	}
	if daemonSocket := codex.ManagedPIDDaemonSocket([]byte(out)); code != 0 || daemonSocket == "" || !sameSocket(daemonSocket, spec.Socket) {
		return codexTurnUnavailable()
	}

	samePeerSocket := func() bool {
		current, status := socketOf(spec, app.euid())
		if status != "" || current != socket {
			return false
		}
		info, err := os.Lstat(current)
		return err == nil && os.SameFile(original, info)
	}
	interval := app.codexTurnPollInterval
	if interval <= 0 {
		interval = time.Second
	}
	waiting, warnedOriginator := false, false
	for {
		if !samePeerSocket() {
			return codexTurnUnavailable()
		}
		active, verified, originated := codex.ObserveRunningTurns(ctx, app.unixDialer(), socket, toolVersion)
		if originated && !warnedOriginator {
			warnf("Codex: the turn check set the managed daemon's client name until its next restart.")
			warnedOriginator = true
		}
		if err := codexTurnWaitError(ctx); err != nil {
			return err
		}
		if !verified || !samePeerSocket() {
			return codexTurnUnavailable()
		}
		if !active {
			return codexTurnWaitError(ctx)
		}
		if !waiting {
			notef("Waiting for active Codex turns to finish before switching.")
			waiting = true
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return codexTurnWaitError(ctx)
		case <-timer.C:
		}
	}
}

func codexTurnUnavailable() *cmdError {
	return errf(constants.ExitUnsafeRefused, "Could not verify turn status on the managed Codex daemon. Retry after its work finishes.").
		withReason(constants.CodexTurnStatusUnavailable)
}

func codexTurnWaitError(ctx context.Context) error {
	switch {
	case errors.Is(ctx.Err(), context.Canceled):
		return errf(constants.ExitUnsafeRefused, "Canceled the wait for active Codex turns.").
			withReason(constants.CodexTurnWaitCanceled)
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return errf(constants.ExitUnsafeRefused, "Timed out waiting for active Codex turns. Retry after they finish.").
			withReason(constants.CodexTurnWaitTimeout)
	}
	return nil
}
