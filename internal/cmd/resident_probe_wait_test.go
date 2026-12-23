package cmd

import (
	"context"
	"os"
	"os/signal"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/testutil/wsrpctest"
)

// daemonInternalError is what a daemon answers when the question it asks its backend
// before an account/read failed or was overtaken by a change of its login.
const daemonInternalError = `{"jsonrpc":"2.0","id":2,"error":{"code":-32603,"message":"` + probeEmail + `"}}`

const noteDaemonWait = "kae: note: codex: waiting up to 60 seconds for the managed daemon to say which account it uses"

func isAccountRead(msg string) bool { return strings.Contains(msg, `"method":"account/read"`) }

// startsSlowly answers account/read as a daemon that has just started: only after the
// limit of a probe nobody waits for (residentProbeLimit), which it shortens.
func startsSlowly(app *App, reply string) func(*wsrpctest.Peer, string) bool {
	app.residentProbeTimeout = 50 * time.Millisecond
	app.residentWaitTimeout = time.Minute
	return func(p *wsrpctest.Peer, msg string) bool {
		if !isAccountRead(msg) {
			return false
		}
		<-time.After(3 * app.residentProbeTimeout)
		_ = p.Send(wsrpctest.Text(reply))
		return true
	}
}

// A daemon that has just started answers late, or first with an internal error. kae
// waits on the one connection, or sends the same requests on another.
func TestProbeResidentDaemonWaitsForADaemonThatJustStarted(t *testing.T) {
	t.Run("late answer", func(t *testing.T) {
		app, ad, h := probeFixture(t, probeAccount)
		d := startFakeDaemonWithTurns(t, "", startsSlowly(app, accountReadReply(probeOtherAcct)))
		linkSocket(t, app, h, d.socket)
		var got string
		_, stdout, stderr := captureBoth(t, func() int {
			got = probe(t, app, ad, h)
			return 0
		})
		if got != constants.ResidentObservedDiffers {
			t.Errorf("probe = %q, want differs", got)
		}
		if n := d.accepted.Load(); n != 1 {
			t.Errorf("connected %d times, want once", n)
		}
		if stdout != "" || stderr != noteDaemonWait+"\n" {
			t.Errorf("said %q and %q, want the note on stderr", stdout, stderr)
		}
	})
	t.Run("internal error first", func(t *testing.T) {
		app, ad, h := probeFixture(t, probeAccount)
		app.residentWaitTimeout, app.residentRetryInterval = time.Minute, time.Millisecond
		var reads atomic.Int32
		var d *fakeDaemon
		d = startFakeDaemonWithTurns(t, accountReadReply(probeOtherAcct), func(p *wsrpctest.Peer, msg string) bool {
			if !isAccountRead(msg) || reads.Add(1) > 1 {
				return false
			}
			d.initializes(otherOriginatorAgent)
			_ = p.Send(wsrpctest.Text(daemonInternalError))
			return true
		})
		d.initializes(probeOriginatorAgent)
		linkSocket(t, app, h, d.socket)
		got := app.askResidentDaemon(t.Context(), h, h.ResidentDaemon(app.Env), liveCredential(ad, app.Env))
		if got.observed != constants.ResidentObservedDiffers {
			t.Errorf("probe = %q, want differs", got.observed)
		}
		if !got.originated {
			t.Error("lost that the first connection became the daemon's originator")
		}
		var want strings.Builder
		for range 2 {
			for _, req := range adapter.DaemonProbeRequests() {
				want.Write(req)
			}
		}
		if sent := strings.Join(d.received(), ""); sent != want.String() {
			t.Errorf("sent %s, want the fixed requests twice", sent)
		}
	})
}

// A daemon that keeps failing, as offline, is asked twice and not until the limit.
func TestProbeResidentDaemonAsksOnceMoreAfterAnInternalError(t *testing.T) {
	t.Parallel()
	app, ad, h := probeFixture(t, probeAccount)
	app.residentWaitTimeout, app.residentRetryInterval = time.Minute, time.Millisecond
	d := startFakeDaemon(t, daemonInternalError)
	linkSocket(t, app, h, d.socket)
	if got := probe(t, app, ad, h); got != constants.ResidentObservedUnknown {
		t.Errorf("probe = %q, want unknown", got)
	}
	if n := d.accepted.Load(); n != 2 {
		t.Errorf("connected %d times, want twice", n)
	}
}

// The daemon can exit after an internal error, or its socket become another's: kae
// checks both before it connects again.
func TestProbeResidentDaemonChecksTheSocketBeforeAskingAgain(t *testing.T) {
	t.Parallel()
	for want, change := range map[string]func(app *App, declared string){
		constants.ResidentObservedAbsent: func(_ *App, declared string) { _ = os.Remove(declared) },
		constants.ResidentObservedUnknown: func(app *App, _ string) {
			app.euidForTest = func() int { return os.Geteuid() + 1 }
		},
	} {
		app, ad, h := probeFixture(t, probeAccount)
		app.residentWaitTimeout, app.residentRetryInterval = time.Minute, time.Millisecond
		var declared string
		d := startFakeDaemonWithTurns(t, "", func(p *wsrpctest.Peer, msg string) bool {
			if isAccountRead(msg) {
				change(app, declared)
				_ = p.Send(wsrpctest.Text(daemonInternalError))
			}
			return true
		})
		declared = linkSocket(t, app, h, d.socket)
		if got := probe(t, app, ad, h); got != want {
			t.Errorf("probe = %q, want %q", got, want)
		}
		if n := d.accepted.Load(); n != 1 {
			t.Errorf("%s: connected %d times, want once", want, n)
		}
	}
}

// The end of ctx also ends the pause between two connections.
func TestProbeResidentDaemonPauseEndsWithItsContext(t *testing.T) {
	t.Parallel()
	app, ad, h := probeFixture(t, probeAccount)
	app.residentWaitTimeout, app.residentRetryInterval = time.Minute, time.Minute
	ctx, cancel := context.WithCancel(t.Context())
	d := startFakeDaemonWithTurns(t, "", func(p *wsrpctest.Peer, msg string) bool {
		if isAccountRead(msg) {
			_ = p.Send(wsrpctest.Text(daemonInternalError))
			cancel()
		}
		return true
	})
	linkSocket(t, app, h, d.socket)
	start := time.Now()
	got := app.askResidentDaemon(ctx, h, h.ResidentDaemon(app.Env), liveCredential(ad, app.Env)).observed
	if got != constants.ResidentObservedUnknown {
		t.Errorf("probe = %q, want unknown", got)
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Errorf("the probe went on for %v", elapsed)
	}
}

// slowDaemon serves the managed daemon of f, which holds accountID and has just started.
func (f *residentFixture) slowDaemon(t *testing.T, accountID string) {
	t.Helper()
	slow := startsSlowly(f.app, accountReadReply(accountID))
	f.withDaemonTurns(t, accountID, func(p *wsrpctest.Peer, msg string) bool {
		if strings.Contains(msg, `"method":"thread/loaded/list"`) {
			_ = p.Send(wsrpctest.Text(`{"id":2,"result":{"data":[]}}`))
			return true
		}
		return slow(p, msg)
	})
}

// A switch right after the one that restarted the daemon still restarts it.
func TestUseRestartsADaemonThatJustStarted(t *testing.T) {
	f := newResidentFixture(t)
	f.slowDaemon(t, residentSide)
	f.stubRestart(t, f.restartTo(t))
	stdout, stderr := f.use(t, t.Context(), commonOpts{Format: formatJSON}, constants.ToolCodex, "main")
	wantCodexResidents(t, stdout, "switch_report",
		daemonEntry(constants.ResidentObservedDiffers, constants.ResidentOutcomeRestarted), sessionEntry)
	if strings.Count(stderr, noteDaemonWait+"\n") != 1 || strings.Contains(stderr, warnUnknown) {
		t.Errorf("stderr = %s", stderr)
	}
}

// The probe inside the final turn check is brief and not repeated: waiting out that
// check's deadline would refuse the switch.
func TestReplanDoesNotWaitForTheDaemon(t *testing.T) {
	for _, answer := range []string{"", daemonInternalError} {
		f := newResidentFixture(t)
		if answer == "" {
			// It answers after the short limit, so a longer wait would read it.
			f.slowDaemon(t, residentSide)
		} else {
			f.app.residentWaitTimeout, f.app.residentRetryInterval = time.Minute, time.Millisecond
			f.withDaemon(t, residentSide).answers(answer)
		}
		slot := residentSlot{Residents: []residentEntry{{}}}
		target := func(context.Context) ([]byte, bool) {
			return []byte(codexChatGPTAuth(residentMain, "fixture")), true
		}
		_, _, stderr := captureBoth(t, func() int {
			f.app.replanResidentDaemon(t.Context(), constants.ToolCodex, target, &slot, residentMode{})
			return 0
		})
		want := daemonEntry(constants.ResidentObservedUnknown, constants.ResidentOutcomeWarned)
		if got := slot.Residents[0]; got != want {
			t.Errorf("answer %q: daemon = %+v, want %+v", answer, got, want)
		}
		if n := f.daemon.accepted.Load(); n > 1 {
			t.Errorf("answer %q: connected %d times, want once", answer, n)
		}
		if stderr != warnUnknown+"\n" {
			t.Errorf("answer %q: stderr = %s", answer, stderr)
		}
	}
}

func TestDoctorResidentDriftWaitsForADaemonThatJustStarted(t *testing.T) {
	app, _, h := probeFixture(t, probeAccount)
	linkSocket(t, app, h, startFakeDaemonWithTurns(t, "", startsSlowly(app, accountReadReply(probeOtherAcct))).socket)
	rows := residentDriftRows(doctorWithResidentSocket(app, constants.ToolCodex))
	if len(rows) != 1 || !strings.Contains(rows[0].Message.Error(), "is not using the live credential's account") {
		t.Errorf("rows = %+v, want the account to differ", rows)
	}
}

// Native's interrupt, which does not end the process once the turn checks hold it,
// ends the wait for the daemon's account and the switch, before anything is written.
func TestNativeInterruptEndsTheWaitForTheDaemonsAccount(t *testing.T) {
	f := newResidentFixture(t)
	f.app.residentWaitTimeout = time.Minute
	received := make(chan os.Signal, 1)
	signal.Notify(received, os.Interrupt)
	nativeInterruptHeld.Store(true)
	t.Cleanup(func() {
		nativeInterruptHeld.Store(false)
		signal.Stop(received)
	})
	f.withDaemonTurns(t, residentSide, func(p *wsrpctest.Peer, msg string) bool {
		switch {
		case strings.Contains(msg, `"method":"thread/loaded/list"`):
			_ = p.Send(wsrpctest.Text(`{"id":2,"result":{"data":[]}}`))
		case isAccountRead(msg):
			_ = syscall.Kill(os.Getpid(), syscall.SIGINT)
		default:
			return false
		}
		return true
	})
	start := time.Now()
	code, stdout, stderr := captureBoth(t, func() int {
		return runSwitch(t.Context(), f.app, commonOpts{Format: formatJSON}, constants.ToolCodex, "main")
	})
	mustExit(t, constants.ExitUnsafeRefused, code, stdout+stderr)
	if !strings.Contains(stdout, constants.CodexTurnWaitCanceled) ||
		!strings.Contains(stdout, "managed Codex daemon's account") {
		t.Errorf("report = %s", stdout)
	}
	if got := f.liveAccountID(t); got != residentSide {
		t.Error("the canceled switch changed the live login")
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Errorf("the switch went on for %v", elapsed)
	}
}
