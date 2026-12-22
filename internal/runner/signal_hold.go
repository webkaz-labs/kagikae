package runner

import (
	"context"
	"os"
	"os/exec"
	"os/signal"
	"syscall"

	"golang.org/x/sys/unix"
)

// SignalHold keeps SIGINT, SIGTERM and SIGHUP from ending kae while it has
// something to put back (docs/ARCHITECTURE.md § Run Transaction (`run -s`, the
// real-home mode)). While a RunInteractive child of its context runs, it passes on
// the ones the child did not get itself; one that comes before that child starts
// keeps it from starting, and one after it has ended is dropped. A SIGPIPE, from a
// write to a closed output, ends nothing either.
type SignalHold struct {
	received, brokenPipe chan os.Signal
	// terminal is whether kae had a controlling terminal when the hold began.
	terminal bool
}

// SignaledBeforeStartError is RunInteractive's error when its context's hold had
// received Signal before the child started, so no child ran.
type SignaledBeforeStartError struct{ Signal syscall.Signal }

func (e *SignaledBeforeStartError) Error() string {
	return e.Signal.String() + " before the command started"
}

// HoldSignals begins a hold; the caller ends it with Release. A signal kae was
// started with ignored (nohup) stays ignored, for the child too.
func HoldSignals() *SignalHold {
	h := &SignalHold{received: make(chan os.Signal, 8), brokenPipe: make(chan os.Signal, 1)}
	if tty, err := openTerminal(); err == nil {
		h.terminal = true
		_ = unix.Close(tty)
	}
	for _, sig := range []os.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP} {
		if !signal.Ignored(sig) {
			signal.Notify(h.received, sig)
		}
	}
	signal.Notify(h.brokenPipe, syscall.SIGPIPE)
	return h
}

// Release gives the signals their earlier effect back.
func (h *SignalHold) Release() {
	signal.Stop(h.received)
	signal.Stop(h.brokenPipe)
}

type signalHoldKey struct{}

// WithSignalHold makes h apply to RunInteractive. The programs kae runs for
// itself get process groups of their own (WithProcessGroup), so that a Ctrl-C at
// the terminal does not end the ones that put the login back. Under it RunInteractive
// does not apply WithRunLocks or WithCodexConnection; no caller combines them.
func WithSignalHold(ctx context.Context, h *SignalHold) context.Context {
	return context.WithValue(WithProcessGroup(ctx), signalHoldKey{}, h)
}

// run is cmd.Run under the hold.
func (h *SignalHold) run(cmd *exec.Cmd) error {
	select {
	case sig := <-h.received:
		return &SignaledBeforeStartError{Signal: sig.(syscall.Signal)}
	default:
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	// Whether one that came during the start reached the child is unknown. It is
	// passed on: a second one does less harm than none.
	unsure := len(h.received)
	exited, relayed := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(relayed)
		for {
			select {
			case sig := <-h.received:
				if unsure > 0 || !h.reachedChild(sig, cmd.Process.Pid) {
					_ = cmd.Process.Signal(sig)
				}
				unsure--
			case <-exited:
				return
			}
		}
	}()
	err := cmd.Wait()
	close(exited)
	<-relayed
	return err
}

// reachedChild reports whether the terminal sent sig, and so sent it to the child
// as well, unless the child has left kae's process group (as timeout does). The
// kernel does not tell kae who sent a signal, so one that another process sent to
// the whole group is passed on too.
func (h *SignalHold) reachedChild(sig os.Signal, child int) bool {
	if group, err := unix.Getpgid(child); err == nil && group != unix.Getpgrp() {
		return false
	}
	switch sig {
	case syscall.SIGINT:
		// Ctrl-C reaches the terminal's foreground group.
		tty, err := openTerminal()
		if err != nil {
			return false
		}
		defer func() { _ = unix.Close(tty) }()
		foreground, err := unix.IoctlGetInt(tty, unix.TIOCGPGRP)
		return err == nil && foreground == unix.Getpgrp()
	case syscall.SIGHUP:
		// A terminal that closes signals its session's leader alone. The leader, a
		// shell, passes it on to its jobs, or its end makes the kernel do so.
		if session, err := unix.Getsid(0); !h.terminal || err != nil || session == os.Getpid() {
			return false
		}
		tty, err := openTerminal()
		if err != nil {
			return true // kae had a terminal and has none now
		}
		defer func() { _ = unix.Close(tty) }()
		// A closed terminal can stay openable until its session's leader ends, but
		// refuses every write.
		_, err = unix.Write(tty, nil)
		return err != nil
	}
	return false
}

func openTerminal() (int, error) {
	return unix.Open("/dev/tty", unix.O_RDWR|unix.O_NOCTTY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
}
