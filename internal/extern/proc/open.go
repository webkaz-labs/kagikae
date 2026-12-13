package proc

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"
)

// ErrOpenStreams is Open's refusal of a request that sets Stdin or Stdout,
// which Open makes into the Pipe.
var ErrOpenStreams = errors.New("proc: Open makes the child's stdin and stdout; the request sets them")

// ErrNoPipe is the Err of a Pipe's Wait when the Pipe was not made by NewPipe.
var ErrNoPipe = errors.New("proc: the Pipe was not made by NewPipe")

// Pipe is a child an Opener started: write to In, read from Out. Close In and
// read Out to its end (or stop reading) before Wait, which may close Out.
type Pipe struct {
	In  io.WriteCloser
	Out io.Reader

	once sync.Once
	wait func() Result
	res  Result
}

// NewPipe is a Pipe over in and out whose Wait returns wait's Result, called
// once: the way another Opener (a policy layer, a fake) makes one.
func NewPipe(in io.WriteCloser, out io.Reader, wait func() Result) *Pipe {
	return &Pipe{In: in, Out: out, wait: wait}
}

// Wait waits for the child to end and returns what Run would have; a second
// call returns the same Result.
func (p *Pipe) Wait() Result {
	p.once.Do(func() {
		if p.wait == nil {
			p.res = notStarted(ErrNoPipe)
			return
		}
		p.res = p.wait()
	})
	return p.res
}

// Open starts req with pipes for its stdin and stdout; Stderr is captured or
// goes to the writer given, as in Run. GroupAnchor is refused.
func (l Local) Open(ctx context.Context, req Request) (*Pipe, error) {
	start := time.Now()
	if err := req.Check(); err != nil {
		return nil, err
	}
	if req.Stdin != nil || req.Stdout != nil {
		return nil, ErrOpenStreams
	}
	if req.Group == GroupAnchor {
		return nil, ErrGroup
	}
	ctx, stop := context.WithCancelCause(ctx)
	cancel := context.CancelFunc(func() {})
	if req.Timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, req.Timeout)
	}
	release := func() {
		cancel()
		stop(nil)
	}
	cmd := l.command(ctx, req)
	// Only stderr is the run's to copy: stdout is the Pipe's. It is made before
	// the Pipe's two, so its failure leaves no descriptor open.
	stderr, err := newStream(req.Stderr, req.Limit(), func() { stop(errOverflow) }, nil)
	if err != nil {
		release()
		return nil, err
	}
	outs := &outputs{stdout: &stream{}, stderr: stderr}
	cmd.Stderr = stderr.child
	in, err := cmd.StdinPipe()
	if err != nil {
		outs.close()
		release()
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		outs.close()
		release()
		return nil, err
	}
	g, err := startGroup(cmd, req)
	if err != nil {
		outs.close()
		release()
		return nil, err
	}
	flag := watchStop(cmd)
	if err := cmd.Start(); err != nil {
		outs.close()
		g.end(false, time.Time{})
		release()
		return nil, err
	}
	outs.started(true)
	return NewPipe(in, out, func() Result {
		err := cmd.Wait()
		stopped := flag.err(ctx)
		g.end(stopped != nil, l.stopDeadline(flag))
		cut, _ := outs.wait(l.waitDelay())
		res := result(stopped, cmd, err, outs)
		res.PipesCut = cut
		outs.close()
		release()
		res.Elapsed = time.Since(start)
		return res
	}), nil
}
