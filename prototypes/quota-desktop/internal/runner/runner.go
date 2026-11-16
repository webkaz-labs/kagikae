package runner

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
)

var ErrRead = errors.New("account overview could not be read")

// Run accepts a fixed argv from the source, never a shell command.
type Run func(context.Context, string, ...string) ([]byte, error)

type boundedOutput struct {
	buffer   bytes.Buffer
	exceeded bool
}

func (b *boundedOutput) Write(p []byte) (int, error) {
	n := len(p)
	const limit = 1 << 20
	if len(p) > limit-b.buffer.Len() {
		p = p[:limit-b.buffer.Len()]
		b.exceeded = true
	}
	_, _ = b.buffer.Write(p)
	return n, nil
}

func Command(ctx context.Context, binary string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, binary, args...)
	var out boundedOutput
	cmd.Stdout = &out
	// Discard stderr: upstream diagnostics may contain private paths or content.
	if err := cmd.Run(); err != nil || out.exceeded {
		return nil, ErrRead
	}
	return out.buffer.Bytes(), nil
}
