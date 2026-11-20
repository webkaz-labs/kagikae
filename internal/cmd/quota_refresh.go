package cmd

import (
	"bytes"
	"errors"
	"io"
	"os"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/l10n"
)

const quotaRefreshChunkBytes = 4096

type quotaRefreshInput struct {
	ready chan struct{}
	done  chan struct{}
	err   error // Read only after ready closes.
}

func startQuotaRefreshInput(stdin *os.File) (*quotaRefreshInput, func(), error) {
	info, err := stdin.Stat()
	if err != nil || info.Mode()&os.ModeNamedPipe == 0 {
		return nil, nil, l10n.Errorf("--refresh-stdin requires a stdin pipe")
	}
	stopRead, stopWrite, err := os.Pipe()
	if err != nil {
		return nil, nil, l10n.Errorf("cannot read quota refresh stdin")
	}
	input := &quotaRefreshInput{ready: make(chan struct{}, 1), done: make(chan struct{})}
	go func() {
		defer close(input.done)
		defer close(input.ready)
		input.err = input.read(stdin, stopRead)
	}()
	return input, func() {
		// Closing the wake pipe releases Poll even when the stdin writer
		// is still open. Join before releasing the read side.
		_ = stopWrite.Close()
		<-input.done
		_ = stopRead.Close()
	}, nil
}

func (input *quotaRefreshInput) read(stdin, stop *os.File) error {
	fds := []unix.PollFd{
		{Fd: int32(stdin.Fd()), Events: unix.POLLIN},
		{Fd: int32(stop.Fd()), Events: unix.POLLIN},
	}
	var buf [quotaRefreshChunkBytes]byte
	for {
		_, err := unix.Poll(fds, -1)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil || fds[0].Revents&(unix.POLLERR|unix.POLLNVAL) != 0 {
			return l10n.Errorf("cannot read quota refresh stdin")
		}
		if fds[1].Revents != 0 {
			return nil
		}
		n, err := stdin.Read(buf[:])
		if bytes.IndexByte(buf[:n], '\n') >= 0 {
			select {
			case input.ready <- struct{}{}:
			default:
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return l10n.Errorf("cannot read quota refresh stdin")
		}
	}
}
