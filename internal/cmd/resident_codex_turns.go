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
	// codexTurnUnreadableLimit bounds how long the wait repeats an attempt that
	// verified nothing; each verified one starts it again.
	codexTurnUnreadableLimit = 30 * time.Second
	codexTurnWaitInterval    = time.Second
	// codexTurnUnreadableNote is how long nothing is verified before text mode
	// says so.
	codexTurnUnreadableNote = 5 * time.Second
	// codexTurnFinalLimit bounds the whole final check, under the switch lock.
	codexTurnFinalLimit    = 10 * time.Second
	codexTurnFinalInterval = 500 * time.Millisecond
	// codexTurnVersionLimit bounds the management query of either check.
	codexTurnVersionLimit = 5 * time.Second
)

// codexTurnCheck is the turn check of one switch: the wait, then the final check
// before the backup. Both read whichever daemon is behind the declared socket.
type codexTurnCheck struct {
	spec  adapter.DaemonSpec
	human bool
	// peer is the daemon the last attempt verified; nil when there was no socket
	// or the attempt verified nothing. The next attempt then identifies it anew.
	peer *codexTurnPeer
	// seen is whether this run found a socket. One that disappears afterwards
	// does not show that its daemon's turns ended.
	seen bool
	// unmanaged is whether the last status answer named a server that is not
	// PID-managed.
	unmanaged        bool
	warnedOriginator bool
	saidUnreadable   bool
	// waited is whether an active turn held the switch.
	waited bool
}

// codexTurnPeer is one identified daemon.
type codexTurnPeer struct {
	socket     string
	info       os.FileInfo
	generation string
}

// codexTurnAttempt is how an attempt to read the turns ended.
type codexTurnAttempt int

const (
	// codexTurnUnreadable: nothing verified; another attempt may.
	codexTurnUnreadable codexTurnAttempt = iota
	codexTurnRead
	// codexTurnRefused: another attempt cannot help.
	codexTurnRefused
)

// waitForCodexTurns waits until the real-home daemon reports no running turn,
// before switch credential reads are cached. The transaction checks again before
// writing.
func (app *App) waitForCodexTurns(parent context.Context, human bool) (*codexTurnCheck, error) {
	parent, stop := signal.NotifyContext(parent, os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(parent, orDefault(app.codexTurnWaitTimeout, codexTurnWaitLimit))
	defer cancel()
	if err := codexTurnWaitError(ctx); err != nil {
		return nil, err
	}

	check := &codexTurnCheck{spec: (codex.Codex{}).ResidentDaemon(app.realHomeEnv()), human: human}
	interval := orDefault(app.codexTurnPollInterval, codexTurnWaitInterval)
	unreadable := orDefault(app.codexTurnUnreadableTimeout, codexTurnUnreadableLimit)
	const noteInterval = 30 * time.Second
	var waitStarted time.Time
	nextNote := noteInterval
	for {
		readCtx, cancelRead := context.WithTimeout(ctx, unreadable)
		active, verified := app.readCodexTurns(readCtx, check, interval)
		cancelRead()
		if err := codexTurnWaitError(ctx); err != nil {
			return nil, err
		}
		if !verified {
			return nil, codexTurnUnavailable()
		}
		if !active {
			return check, nil
		}
		if !check.waited {
			reportOperationStage(ctx, codexTurnWaiting)
			if human {
				waitStarted = app.Now()
				notef("Waiting for active Codex turns to finish before switching.")
			}
			check.waited = true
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

// readCodexTurns repeats an attempt until one is verified, one cannot be, or ctx
// ends. After an unverified attempt the next one identifies the daemon again; no
// result carries over.
func (app *App) readCodexTurns(ctx context.Context, check *codexTurnCheck, interval time.Duration) (active, verified bool) {
	started := app.Now()
	for {
		active, attempt := app.attemptCodexTurns(ctx, check)
		if attempt == codexTurnRead {
			return active, true
		}
		check.peer = nil
		if attempt == codexTurnRefused || ctx.Err() != nil {
			return false, false
		}
		if check.human && !check.saidUnreadable && app.Now().Sub(started) >= codexTurnUnreadableNote {
			notef("Could not verify Codex turn status yet; checking again.")
			check.saidUnreadable = true
		}
		if !pause(ctx, interval) {
			return false, false
		}
	}
}

// attemptCodexTurns identifies the daemon, unless the last attempt verified one,
// and reads its turns. A daemon replaced meanwhile is unreadable, never an answer.
func (app *App) attemptCodexTurns(ctx context.Context, check *codexTurnCheck) (active bool, attempt codexTurnAttempt) {
	if check.peer == nil {
		socket, info, status := socketInfoOf(check.spec, app.euid())
		if status == constants.ResidentObservedAbsent && !check.seen {
			return false, codexTurnRead
		}
		check.seen = true
		if status != "" {
			return false, codexTurnUnreadable
		}
		generation, identified := app.identifyCodexDaemon(ctx, check, socket)
		if identified != codexTurnRead {
			return false, identified
		}
		check.peer = &codexTurnPeer{socket: socket, info: info, generation: generation}
	}
	peer := check.peer
	if !peer.sameSocket(check.spec, app.euid()) {
		return false, codexTurnUnreadable
	}
	observed := app.observeCodexTurns(ctx, check)
	if !peer.sameSocket(check.spec, app.euid()) {
		return false, codexTurnUnreadable
	}
	switch {
	case observed.Verified:
		return observed.Active, codexTurnRead
	case observed.Unsupported:
		return false, codexTurnRefused
	}
	return false, codexTurnUnreadable
}

func (peer *codexTurnPeer) sameSocket(spec adapter.DaemonSpec, uid int) bool {
	socket, info, status := socketInfoOf(spec, uid)
	return status == "" && socket == peer.socket && os.SameFile(peer.info, info)
}

// sameDaemon reports whether two checked daemons are one process at one socket;
// nil is no daemon.
func (peer *codexTurnPeer) sameDaemon(other *codexTurnPeer) bool {
	if peer == nil || other == nil {
		return peer == other
	}
	return peer.generation == other.generation && os.SameFile(peer.info, other.info)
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

// identifyCodexDaemon returns the process generation of the PID-managed daemon
// that upstream reports at socket, read with codexTurnRead only.
func (app *App) identifyCodexDaemon(ctx context.Context, check *codexTurnCheck, socket string) (string, codexTurnAttempt) {
	spec := check.spec
	unmanagedBefore := check.unmanaged
	check.unmanaged = false
	ctx, cancel := context.WithTimeout(ctx, codexTurnVersionLimit)
	defer cancel()
	generation := func(path string) string { return codexPIDGeneration(socket, path) }
	// The report selects the PID namespace. Snapshot both first so that the
	// selected process generation must span the upstream management check.
	legacy, current := codex.ManagedDaemonPIDFiles(spec)
	previous := map[string]string{legacy: generation(legacy), current: generation(current)}
	out, code, err := app.queryDaemonVersion(ctx, spec)
	if errors.Is(err, errDaemonCommandMissing) {
		return "", codexTurnRefused
	}
	if ctx.Err() != nil || err != nil || code != 0 {
		return "", codexTurnUnreadable
	}
	reported, path, unmanaged := codex.ManagedPIDDaemonStatus([]byte(out), spec)
	if unmanaged {
		// Upstream reads the PID record after it has reached the socket, so a daemon
		// that stops in between looks unmanaged once.
		check.unmanaged = true
		if unmanagedBefore {
			return "", codexTurnRefused
		}
		return "", codexTurnUnreadable
	}
	if reported == "" || !sameSocket(reported, spec.Socket) {
		return "", codexTurnUnreadable
	}
	before := previous[path]
	if before == "" || generation(path) != before {
		return "", codexTurnUnreadable
	}
	return before, codexTurnRead
}

// observeCodexTurns makes one observation of check's peer. A connection that
// reached another process is closed before anything is sent to it.
func (app *App) observeCodexTurns(ctx context.Context, check *codexTurnCheck) codex.TurnObservation {
	dial := app.unixDialer()
	verifiedDial := func(ctx context.Context, network, address string) (net.Conn, error) {
		conn, err := dial(ctx, network, address)
		if err != nil {
			return nil, err
		}
		if runner.CodexAppServerPeerGeneration(address, conn) != check.peer.generation {
			_ = conn.Close()
			return nil, codexTurnUnavailable()
		}
		return conn, nil
	}
	observed := codex.ObserveRunningTurns(ctx, verifiedDial, check.peer.socket, toolVersion)
	if observed.Originated && !check.warnedOriginator {
		warnf("Codex: the turn check set the managed daemon's client name until its next restart.")
		check.warnedOriginator = true
	}
	return observed
}

// recheckCodexTurns is the final check, from the daemon's identity on. When the
// daemon is not the one the wait ended on, replan reads the new one's account and
// the turns are checked once more, so that nothing but the backup follows them.
func (app *App) recheckCodexTurns(parent context.Context, check *codexTurnCheck, replan func(context.Context)) error {
	parent, stop := signal.NotifyContext(parent, os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(parent, orDefault(app.codexTurnFinalTimeout, codexTurnFinalLimit))
	defer cancel()
	interval := orDefault(app.codexTurnPollInterval, codexTurnFinalInterval)
	for {
		planned := check.peer
		check.peer = nil
		active, verified := app.readCodexTurns(ctx, check, interval)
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
		case planned.sameDaemon(check.peer):
			return nil
		}
		replan(ctx)
	}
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
