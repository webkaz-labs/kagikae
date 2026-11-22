package runner

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
)

type ownedStdioError struct{}

func (ownedStdioError) Error() string { return "owned process failed" }

// RunOwnedStdio gives exchange the pipes of one child, with no stderr capture.
// The caller sets a deadline and may close stdin to finish its protocol. The
// callback must not keep either pipe. A failed exchange terminates this child.
var RunOwnedStdio = runOwnedStdio

func runOwnedStdio(parent context.Context, binary, dir string, env, args []string, exchange func(io.WriteCloser, io.Reader) error) error {
	failure := ownedStdioError{}
	if !filepath.IsAbs(binary) || !filepath.IsAbs(dir) || env == nil || exchange == nil {
		return failure
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	childInput, input, err := os.Pipe()
	if err != nil {
		return failure
	}
	defer childInput.Close()
	defer input.Close()
	output, childOutput, err := os.Pipe()
	if err != nil {
		return failure
	}
	defer output.Close()
	defer childOutput.Close()

	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Dir, cmd.Env = dir, env
	cmd.Stdin, cmd.Stdout = childInput, childOutput
	if cmd.Start() != nil {
		return failure
	}
	_ = childInput.Close()
	_ = childOutput.Close()
	// Cancellation interrupts I/O even when a descendant inherits a pipe.
	stop := context.AfterFunc(ctx, func() {
		_ = input.Close()
		_ = output.Close()
	})
	defer stop()
	defer func() {
		cancel()
		if cmd.ProcessState == nil {
			_ = cmd.Wait()
		}
	}()

	err = exchange(input, output)
	_ = input.Close()
	if err != nil {
		cancel()
	}
	if waitErr := cmd.Wait(); err != nil || waitErr != nil || ctx.Err() != nil {
		return failure
	}
	return nil
}
