package cmd

import (
	"context"
	"errors"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

// The limits of the Codex turn check (docs/SECURITY.md § Active Codex turns
// before a shared switch).
const (
	codexTurnWaitLimit = 5 * time.Minute
	// codexTurnUnreadableLimit bounds how long the wait repeats an observation
	// that could not be read; each verified one starts it again.
	codexTurnUnreadableLimit = 30 * time.Second
	codexTurnWaitInterval    = time.Second
	// codexTurnFinalLimit bounds the whole final check, under the switch lock.
	codexTurnFinalLimit    = 10 * time.Second
	codexTurnFinalInterval = 500 * time.Millisecond
	// codexTurnVersionLimit bounds the management query of either check.
	codexTurnVersionLimit = 5 * time.Second
)

type codexTurnPeer struct {
	spec             adapter.DaemonSpec
	socket           string
	info             os.FileInfo // nil when the declared socket was absent
	generation       string
	warnedOriginator bool
	// waited is whether an active turn held the switch.
	waited bool
}

// waitForCodexTurns records the real-home daemon before switch credential reads
// are cached. The transaction checks the same endpoint again before writing.
func (app *App) waitForCodexTurns(parent context.Context, human bool) (*codexTurnPeer, error) {
	parent, stop := signal.NotifyContext(parent, os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(parent, orDefault(app.codexTurnWaitTimeout, codexTurnWaitLimit))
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

	statusCtx, cancelStatus := context.WithTimeout(ctx, codexTurnVersionLimit)
	peer.generation = app.codexTurnDaemonGeneration(statusCtx, peer)
	cancelStatus()
	if err := codexTurnWaitError(ctx); err != nil {
		return nil, err
	}
	if peer.generation == "" {
		return nil, codexTurnUnavailable()
	}

	interval := orDefault(app.codexTurnPollInterval, codexTurnWaitInterval)
	unreadable := orDefault(app.codexTurnUnreadableTimeout, codexTurnUnreadableLimit)
	const noteInterval = 30 * time.Second
	waiting := false
	var waitStarted time.Time
	nextNote := noteInterval
	for {
		readCtx, cancelRead := context.WithTimeout(ctx, unreadable)
		active, verified := app.readCodexTurns(readCtx, peer, interval)
		cancelRead()
		if err := codexTurnWaitError(ctx); err != nil {
			return nil, err
		}
		if !verified {
			return nil, codexTurnUnavailable()
		}
		if !active {
			return peer, codexTurnWaitError(ctx)
		}
		if !waiting {
			reportOperationStage(ctx, codexTurnWaiting)
			if human {
				waitStarted = app.Now()
				notef("Waiting for active Codex turns to finish before switching.")
			}
			waiting, peer.waited = true, true
		} else if human {
			elapsed := app.Now().Sub(waitStarted)
			if elapsed >= nextNote {
				notef("Waiting for active Codex turns (%d seconds elapsed).", int(elapsed/time.Second))
				nextNote = elapsed + noteInterval
			}
		}
		if !pause(ctx, interval) {
			return nil, codexTurnWaitError(ctx)
		}
	}
}

func orDefault(value, fallback time.Duration) time.Duration {
	if value > 0 {
		return value
	}
	return fallback
}

// readCodexTurns repeats a whole observation of peer until one is verified or
// ctx ends; no result carries over to the next. It gives up at once when the
// socket or the process behind it is not peer's, or the server lacks a method.
func (app *App) readCodexTurns(ctx context.Context, peer *codexTurnPeer, interval time.Duration) (active, verified bool) {
	for {
		if !peer.sameSocket(app.euid()) {
			return false, false
		}
		observed, samePeer := app.observeCodexTurns(ctx, peer)
		if !samePeer || !peer.sameSocket(app.euid()) {
			return false, false
		}
		if observed.Verified {
			return observed.Active, true
		}
		if observed.Unsupported || !pause(ctx, interval) {
			return false, false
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

// codexPIDGeneration is the process generation of the live process a stock
// PID record at path names, behind socket; "" when it names none.
func codexPIDGeneration(socket, path string) string {
	pid := codex.ReadManagedDaemonPID(path)
	if pid == 0 {
		return ""
	}
	return runner.CodexAppServerGeneration(socket, pid)
}

func (app *App) codexTurnDaemonGeneration(ctx context.Context, peer *codexTurnPeer) string {
	generation := func(path string) string { return codexPIDGeneration(peer.socket, path) }
	// The report selects the PID namespace. Snapshot both first so that the
	// selected process generation must span the upstream management check.
	legacy, current := codex.ManagedDaemonPIDFiles(peer.spec)
	previous := map[string]string{legacy: generation(legacy), current: generation(current)}
	out, code, err := app.queryDaemonVersion(ctx, peer.spec)
	socket, path := codex.ManagedPIDDaemonStatus([]byte(out), peer.spec)
	if ctx.Err() != nil || err != nil || code != 0 || socket == "" || !sameSocket(socket, peer.spec.Socket) {
		return ""
	}
	before := previous[path]
	if before == "" || generation(path) != before {
		return ""
	}
	return before
}

// observeCodexTurns makes one observation. samePeer is false when a connection
// reached a process other than peer's; nothing was sent to it.
func (app *App) observeCodexTurns(ctx context.Context, peer *codexTurnPeer) (observed codex.TurnObservation, samePeer bool) {
	samePeer = true
	dial := app.unixDialer()
	verifiedDial := func(ctx context.Context, network, address string) (net.Conn, error) {
		conn, err := dial(ctx, network, address)
		if err != nil {
			return nil, err
		}
		if runner.CodexAppServerPeerGeneration(address, conn) != peer.generation {
			_ = conn.Close()
			samePeer = false
			return nil, codexTurnUnavailable()
		}
		return conn, nil
	}
	observed = codex.ObserveRunningTurns(ctx, verifiedDial, peer.socket, toolVersion)
	if observed.Originated && !peer.warnedOriginator {
		warnf("Codex: the turn check set the managed daemon's client name until its next restart.")
		peer.warnedOriginator = true
	}
	return observed, samePeer
}

func (app *App) recheckCodexTurns(parent context.Context, peer *codexTurnPeer) error {
	parent, stop := signal.NotifyContext(parent, os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(parent, orDefault(app.codexTurnFinalTimeout, codexTurnFinalLimit))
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
	versionCtx, cancelVersion := context.WithTimeout(ctx, codexTurnVersionLimit)
	generation := app.codexTurnDaemonGeneration(versionCtx, peer)
	cancelVersion()
	if err := codexTurnWaitError(parent); err != nil {
		return err
	}
	if generation != peer.generation {
		return codexTurnUnavailable()
	}
	active, verified := app.readCodexTurns(ctx, peer, orDefault(app.codexTurnPollInterval, codexTurnFinalInterval))
	if err := codexTurnWaitError(parent); err != nil {
		return err
	}
	switch {
	case !verified:
		return codexTurnUnavailable()
	case active:
		return codexTurnStartedError()
	case ctx.Err() != nil:
		return codexTurnUnavailable()
	}
	return nil
}

func codexTurnStartedError() *cmdError {
	return errf(constants.ExitUnsafeRefused, "A Codex turn started before the switch. Retry after it finishes. %v.", codexNoRestartRemedy()).
		withReason(constants.CodexTurnStarted)
}

// codexNoRestartRemedy is the next step every turn refusal names: a run that
// restarts nothing has no turn to protect, so it skips the check.
func codexNoRestartRemedy() l10n.Msg {
	return l10n.Msgf("To switch now, run the same command with --no-restart; the managed daemon and the ChatGPT app keep running, and their sessions keep the previous account until they restart")
}

func codexTurnUnavailable() *cmdError {
	return errf(constants.ExitUnsafeRefused, "Could not verify turn status on the managed Codex daemon. Retry after its work finishes. %v.", codexNoRestartRemedy()).
		withReason(constants.CodexTurnStatusUnavailable)
}

func codexTurnWaitError(ctx context.Context) error {
	switch {
	case errors.Is(ctx.Err(), context.Canceled):
		return errf(constants.ExitUnsafeRefused, "Canceled the wait for active Codex turns. %v.", codexNoRestartRemedy()).
			withReason(constants.CodexTurnWaitCanceled)
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return errf(constants.ExitUnsafeRefused, "Timed out waiting for active Codex turns. Retry after they finish. %v.", codexNoRestartRemedy()).
			withReason(constants.CodexTurnWaitTimeout)
	}
	return nil
}
