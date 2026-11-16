package runner

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"time"
)

var ErrRead = errors.New("CLI information could not be read")

// Run accepts the account reader's fixed argv without a shell.
type Run func(context.Context, string, ...string) ([]byte, error)

// ReadRun is the read-only subprocess seam; diagnostics are reduced to presence.
type (
	ReadRun     func(context.Context, ReadRequest) (ReadResult, error)
	ReadRequest struct {
		Binary, Dir string
		Args        []string
	}
)

type ReadResult struct {
	Stdout   []byte
	Warning  bool
	ExitCode int
}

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

type diagnosticPresence bool

func (p *diagnosticPresence) Write(b []byte) (int, error) {
	if len(b) > 0 {
		*p = true
	}
	return len(b), nil
}

func ReadCommand(ctx context.Context, request ReadRequest) (ReadResult, error) {
	if request.Dir != "" && (!filepath.IsAbs(request.Dir) || filepath.Clean(request.Dir) != request.Dir) {
		return ReadResult{ExitCode: -1}, ErrRead
	}
	cmd := exec.CommandContext(ctx, request.Binary, request.Args...)
	cmd.Dir = request.Dir
	// Bound pipe cleanup if a child leaves inherited output descriptors open.
	cmd.WaitDelay = 100 * time.Millisecond
	var out boundedOutput
	var warning diagnosticPresence
	cmd.Stdout = &out
	cmd.Stderr = &warning
	err := cmd.Run()
	code := 0
	if err != nil {
		code = -1
		if cmd.ProcessState != nil {
			code = cmd.ProcessState.ExitCode()
		}
	}
	result := ReadResult{Warning: bool(warning), ExitCode: code}
	if err != nil || out.exceeded {
		return result, ErrRead
	}
	result.Stdout = out.buffer.Bytes()
	return result, nil
}

func Command(ctx context.Context, binary string, args ...string) ([]byte, error) {
	result, err := ReadCommand(ctx, ReadRequest{Binary: binary, Args: args})
	return result.Stdout, err
}
