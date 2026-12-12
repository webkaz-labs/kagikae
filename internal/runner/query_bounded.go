package runner

import (
	"context"
	"io"
	"os/exec"
	"time"
)

// QueryBounded runs a program in dir (Request.Dir's rule) and captures at most
// QueryMaxOutput bytes in memory. stdin and stderr are the null device; failures
// discard stdout. The caller supplies the deadline. Cancellation kills only this
// command, while WaitDelay bounds inherited pipes. Unlike QueryWithEnv, no file is
// written. Overridable in tests.
var QueryBounded = func(ctx context.Context, dir, name string, args ...string) (string, int) {
	req := Request{Name: name, Args: args, Dir: dir, Env: Environ()}
	if ctx.Err() != nil || req.Check() != nil {
		return "", 1
	}
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	out := boundedQueryOutput{data: make([]byte, 0, QueryMaxOutput), cancel: cancel}
	cmd := exec.CommandContext(child, name, args...)
	prepare(cmd, req)
	cmd.Stdout = &out
	cmd.WaitDelay = 100 * time.Millisecond
	err := cmd.Run()
	if err != nil || ctx.Err() != nil || out.overflow {
		code, _ := launchResult(err)
		if code == 0 {
			code = 1
		}
		return "", code
	}
	return string(out.data), 0
}

type boundedQueryOutput struct {
	data     []byte
	cancel   context.CancelFunc
	overflow bool
}

func (out *boundedQueryOutput) Write(p []byte) (int, error) {
	n := min(len(p), QueryMaxOutput-len(out.data))
	out.data = append(out.data, p[:n]...)
	if n < len(p) {
		out.overflow = true
		out.cancel()
		return n, io.ErrShortBuffer
	}
	return n, nil
}
