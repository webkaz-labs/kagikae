package cmd

import (
	"context"
	"os"
	"os/signal"
	"sync/atomic"

	"golang.org/x/sys/unix"
)

type operationStage byte

const (
	codexTurnWaiting operationStage = 1
	codexTurnChecked operationStage = 2
)

type operationStageKey struct{}

// nativeProgressKey marks a command that took Native's real progress pipe.
// Tests that report stages in process set only operationStageKey.
type nativeProgressKey struct{}

// Native supplies a write-only pipe on descriptor 3. Take it before starting
// children so they cannot emit progress or keep the channel open.
func operationStageContext(ctx context.Context) (context.Context, func()) {
	const name = "KAE_OPERATION_PROGRESS_FD"
	const fd = 3
	if os.Getenv(name) != "3" {
		return ctx, func() {}
	}
	_ = os.Unsetenv(name)
	var stat unix.Stat_t
	flags, err := unix.FcntlInt(fd, unix.F_GETFL, 0)
	if err != nil || flags&unix.O_ACCMODE != unix.O_WRONLY || unix.Fstat(fd, &stat) != nil || stat.Mode&unix.S_IFMT != unix.S_IFIFO {
		return ctx, func() {}
	}
	unix.CloseOnExec(fd)
	closePipe := func() { _ = unix.Close(fd) }
	if unix.SetNonblock(fd, true) != nil {
		return ctx, closePipe
	}
	send := func(stage operationStage) { _, _ = unix.Write(fd, []byte{byte(stage)}) }
	ctx = context.WithValue(ctx, nativeProgressKey{}, true)
	return context.WithValue(ctx, operationStageKey{}, send), closePipe
}

// nativeInterruptHeld is whether holdNativeInterrupt has registered its hold.
var nativeInterruptHeld atomic.Bool

// holdNativeInterrupt keeps an interrupt from ending a command that Native runs
// with its progress pipe. Native interrupts a switch only to end its Codex turn
// checks: the wait and the final check before the backup each take the signal
// themselves (codexTurnWaitError) and refuse, and so do the waits between them
// (interruptible). One that arrives after the final
// check must not end the transaction. It registers a channel nobody reads
// rather than signal.Ignore, because a check's own signal.NotifyContext would
// lift an ignore and its stop would restore the default exit. The hold lasts
// for the rest of the process.
func holdNativeInterrupt(ctx context.Context) {
	if native, _ := ctx.Value(nativeProgressKey{}).(bool); native {
		if nativeInterruptHeld.CompareAndSwap(false, true) {
			signal.Notify(make(chan os.Signal, 1), os.Interrupt)
		}
	}
}

// interruptible makes an interrupt end ctx while holdNativeInterrupt keeps it from
// ending the process; without that hold it ends the process, and ctx stays as it is.
func interruptible(ctx context.Context) (context.Context, context.CancelFunc) {
	if nativeInterruptHeld.Load() {
		return signal.NotifyContext(ctx, os.Interrupt)
	}
	return ctx, func() {}
}

func reportOperationStage(ctx context.Context, stage operationStage) {
	if send, ok := ctx.Value(operationStageKey{}).(func(operationStage)); ok {
		send(stage)
	}
}
