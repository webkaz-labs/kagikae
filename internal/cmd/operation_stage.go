package cmd

import (
	"context"
	"os"

	"golang.org/x/sys/unix"
)

type operationStage byte

const (
	codexTurnWaiting operationStage = 1
	codexTurnChecked operationStage = 2
)

type operationStageKey struct{}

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
	return context.WithValue(ctx, operationStageKey{}, send), closePipe
}

func reportOperationStage(ctx context.Context, stage operationStage) {
	if send, ok := ctx.Value(operationStageKey{}).(func(operationStage)); ok {
		send(stage)
	}
}
