package cmd

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

type codexTurnPeer struct {
	spec             adapter.DaemonSpec
	socket           string
	info             os.FileInfo // nil when the declared socket was absent
	warnedOriginator bool
}

// waitForCodexTurns records the real-home daemon before switch credential reads
// are cached. The transaction checks the same endpoint again before writing.
func (app *App) waitForCodexTurns(parent context.Context) (*codexTurnPeer, error) {
	parent, stop := signal.NotifyContext(parent, os.Interrupt, syscall.SIGTERM)
	defer stop()
	limit := app.codexTurnWaitTimeout
	if limit <= 0 {
		limit = 5 * time.Minute
	}
	ctx, cancel := context.WithTimeout(parent, limit)
	defer cancel()
	if err := codexTurnWaitError(ctx); err != nil {
		return nil, err
	}

	spec := (codex.Codex{}).ResidentDaemon(app.realHomeEnv())
	socket, info, status := socketInfoOf(spec, app.euid())
	peer := &codexTurnPeer{spec: spec, socket: socket, info: info}
	if status == constants.ResidentObservedAbsent {
		return peer, codexTurnWaitError(ctx)
	}
	if status != "" {
		return nil, codexTurnUnavailable()
	}

	statusCtx, cancelStatus := context.WithTimeout(ctx, 5*time.Second)
	managed := app.verifiedCodexTurnDaemon(statusCtx, spec)
	cancelStatus()
	if err := codexTurnWaitError(ctx); err != nil {
		return nil, err
	}
	if !managed {
		return nil, codexTurnUnavailable()
	}

	interval := app.codexTurnPollInterval
	if interval <= 0 {
		interval = time.Second
	}
	waiting := false
	for {
		if !peer.sameSocket(app.euid()) {
			return nil, codexTurnUnavailable()
		}
		active, verified := app.observeCodexTurns(ctx, peer)
		if err := codexTurnWaitError(ctx); err != nil {
			return nil, err
		}
		if !verified || !peer.sameSocket(app.euid()) {
			return nil, codexTurnUnavailable()
		}
		if !active {
			return peer, codexTurnWaitError(ctx)
		}
		if !waiting {
			notef("Waiting for active Codex turns to finish before switching.")
			waiting = true
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, codexTurnWaitError(ctx)
		case <-timer.C:
		}
	}
}

func (peer *codexTurnPeer) sameSocket(uid int) bool {
	socket, info, status := socketInfoOf(peer.spec, uid)
	if peer.info == nil {
		return status == constants.ResidentObservedAbsent
	}
	return status == "" && socket == peer.socket && os.SameFile(peer.info, info)
}

func (app *App) verifiedCodexTurnDaemon(ctx context.Context, spec adapter.DaemonSpec) bool {
	out, code := app.queryDaemonVersion(ctx, spec)
	socket := codex.ManagedPIDDaemonSocket([]byte(out))
	return ctx.Err() == nil && code == 0 && socket != "" && sameSocket(socket, spec.Socket)
}

func (app *App) observeCodexTurns(ctx context.Context, peer *codexTurnPeer) (active, verified bool) {
	active, verified, originated := codex.ObserveRunningTurns(ctx, app.unixDialer(), peer.socket, toolVersion)
	if originated && !peer.warnedOriginator {
		warnf("Codex: the turn check set the managed daemon's client name until its next restart.")
		peer.warnedOriginator = true
	}
	return active, verified
}

func (app *App) recheckCodexTurns(parent context.Context, peer *codexTurnPeer) error {
	parent, stop := signal.NotifyContext(parent, os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	if err := codexTurnWaitError(parent); err != nil {
		return err
	}
	spec := (codex.Codex{}).ResidentDaemon(app.realHomeEnv())
	if spec.Socket != peer.spec.Socket || !peer.sameSocket(app.euid()) {
		return codexTurnUnavailable()
	}
	if peer.info == nil {
		if err := codexTurnWaitError(parent); err != nil {
			return err
		}
		if ctx.Err() != nil {
			return codexTurnUnavailable()
		}
		return nil
	}
	managed := app.verifiedCodexTurnDaemon(ctx, peer.spec)
	if err := codexTurnWaitError(parent); err != nil {
		return err
	}
	if !managed || !peer.sameSocket(app.euid()) {
		return codexTurnUnavailable()
	}
	active, verified := app.observeCodexTurns(ctx, peer)
	unchanged := peer.sameSocket(app.euid())
	if err := codexTurnWaitError(parent); err != nil {
		return err
	}
	if ctx.Err() != nil || !verified || !unchanged {
		return codexTurnUnavailable()
	}
	if active {
		return errf(constants.ExitUnsafeRefused, "A Codex turn started before the switch. Retry after it finishes.").
			withReason(constants.CodexTurnStarted)
	}
	return nil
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
