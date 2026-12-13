package proc

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
	"time"

	"github.com/webkaz-labs/kagikae/internal/extern/proc/internal/capture"
	"github.com/webkaz-labs/kagikae/internal/extern/proc/internal/writer"
)

// DefaultWaitDelay is Local's wait for a child's pipes when its WaitDelay is 0.
const DefaultWaitDelay = 3 * time.Second

// pipeGrace is the least wait for the output pipes after a stop whose
// WaitDelay ran out, for the copies to read what the killed child left in them.
const pipeGrace = 100 * time.Millisecond

// errOverflow is the cause a capture cancels its run with.
var errOverflow = errors.New("proc: output limit passed")

// Local runs programs on this machine with os/exec and no policy of its own.
// Its zero value is ready to use.
type Local struct {
	// WaitDelay bounds how long a child and what it started may take to let go
	// once they should; 0 is DefaultWaitDelay. After a stop, Run counts it from
	// the stop for the wait before the child is killed, the wait for what the
	// stop left in the child's own group (GroupTerm), which is killed only then,
	// and the wait for what still holds its output pipes or the pipe its Stdin
	// is copied into (one wait for all three, as os/exec's WaitDelay does), with
	// a short grace past it for what the killed child left in them; Open waits
	// for the group the same way and then up to a whole WaitDelay for its
	// stderr pipe. After a child that ended by itself, it bounds the wait for
	// its pipes.
	// A writer the request gave that does not return from Write, or a Stdin
	// whose Read does not return, is not bounded by it: Run waits for that call,
	// as os/exec does.
	WaitDelay time.Duration
}

var (
	_ Runner = Local{}
	_ Opener = Local{}
	_ Finder = Local{}
)

// Run runs req to its end.
func (l Local) Run(ctx context.Context, req Request) Result {
	start := time.Now()
	res := l.run(ctx, req)
	res.Elapsed = time.Since(start)
	return res
}

func (l Local) run(ctx context.Context, req Request) Result {
	if err := req.Check(); err != nil {
		return notStarted(err)
	}
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	if req.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, req.Timeout)
		defer cancel()
	}
	cmd := l.command(ctx, req)
	outs, err := newOutputs(req, func() { stop(errOverflow) })
	if err != nil {
		return notStarted(err)
	}
	defer outs.close()
	cmd.Stdout, cmd.Stderr = outs.stdout.child, outs.stderr.child
	cmd.Stdin = outs.childStdin(req.Stdin)
	g, err := startGroup(cmd, req)
	if err != nil {
		return notStarted(err)
	}
	flag := watchStop(cmd)
	err = cmd.Start()
	outs.started(err == nil)
	if err == nil {
		err = cmd.Wait()
	}
	stopped := flag.err(ctx)
	// One deadline, WaitDelay from the stop, ends both the wait for the group
	// and then the one for the pipes.
	deadline := l.stopDeadline(flag)
	g.end(stopped != nil, deadline)
	pipesCut, stdinCut := outs.wait(l.pipeWait(deadline))
	if stopped == nil && ctx.Err() != nil {
		// ctx ended though no stop reached the child: as it ended by itself,
		// or while its pipes were waited for.
		g.endDone()
	}
	res := result(stopped, cmd, err, outs)
	res.PipesCut, res.StdinCut = pipesCut, stdinCut
	return res
}

func (l Local) waitDelay() time.Duration {
	if l.WaitDelay == 0 {
		return DefaultWaitDelay
	}
	return l.WaitDelay
}

// stopDeadline is when WaitDelay from the stop that reached the child runs
// out, after which what the stop left in its group is killed; the zero time
// when no stop reached it.
func (l Local) stopDeadline(f *stopFlag) time.Time {
	at, ok := f.sent()
	if !ok {
		return time.Time{}
	}
	return at.Add(l.waitDelay())
}

// pipeWait is the wait for the output pipes once the child is reaped: after a
// stop that reached it, what is left until its deadline (stopDeadline; the
// kill and the group's wait took the rest), at least pipeGrace or WaitDelay if
// shorter; else, with a zero deadline, all of WaitDelay.
func (l Local) pipeWait(deadline time.Time) time.Duration {
	delay := l.waitDelay()
	if deadline.IsZero() {
		return delay
	}
	return max(time.Until(deadline), min(pipeGrace, delay))
}

// command is req's command without its output streams.
func (l Local) command(ctx context.Context, req Request) *exec.Cmd {
	cmd := exec.CommandContext(ctx, req.Name, req.Args...)
	if req.Dir != DirInherit {
		cmd.Dir = req.Dir
	}
	// Non-nil even when empty: a nil Env would inherit the caller's.
	cmd.Env = append([]string{}, req.Env...)
	cmd.ExtraFiles = req.ExtraFiles
	cmd.WaitDelay = l.waitDelay()
	return cmd
}

// stopFlag records whether a run's stop reached its child, and when it was sent.
type stopFlag struct {
	reached atomic.Bool
	// at is set before reached, and read only once reached is.
	at time.Time
}

// watchStop wraps cmd's Cancel (os/exec's Process.Kill when the group sets
// none) to record whether it reached the child: a Cancel that comes after the
// child ended reports os.ErrProcessDone and stops nothing. Call it after
// startGroup.
func watchStop(cmd *exec.Cmd) *stopFlag {
	f := &stopFlag{}
	cancel := cmd.Cancel
	if cancel == nil {
		cancel = func() error { return cmd.Process.Kill() }
	}
	cmd.Cancel = func() error {
		at := time.Now()
		err := cancel()
		if err == nil {
			f.at = at
			f.reached.Store(true)
		}
		return err
	}
	return f
}

// err is ctx's error when the stop reached the child, else nil: a deadline or
// an overflow after the child ended (while its pipes are waited for, or as it
// exits) stops nothing.
func (f *stopFlag) err(ctx context.Context) error {
	if !f.reached.Load() {
		return nil
	}
	return ctx.Err()
}

// sent is when the stop that reached the child was sent; ok is false when
// none did.
func (f *stopFlag) sent() (at time.Time, ok bool) {
	if !f.reached.Load() {
		return time.Time{}, false
	}
	return f.at, true
}

// LookPath finds name on the caller's PATH, as Run would start it.
func (Local) LookPath(name string) (string, error) { return exec.LookPath(name) }

// result reads a finished cmd: err is its Start's or Wait's error, stopped
// ctx's error when the child ended (nil when nothing stopped it).
func result(stopped error, cmd *exec.Cmd, err error, outs *outputs) Result {
	res := Result{Code: -1}
	res.Stdout, res.Stderr, res.Overflow = outs.captured()
	res.TimedOut = errors.Is(stopped, context.DeadlineExceeded)
	res.Stopped = stopped != nil
	if cmd.Process == nil {
		res.NotStarted, res.Err = true, err
		return res
	}
	if cmd.ProcessState != nil {
		res.Code = cmd.ProcessState.ExitCode()
		res.Signaled, res.Signal = signalOf(cmd.ProcessState)
	}
	var exitErr *exec.ExitError
	switch {
	case err == nil, errors.As(err, &exitErr):
	case stopped != nil && errors.Is(err, stopped):
		// The stop itself: TimedOut, Overflow or the caller's cancel says it.
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		// ctx ended as the child ended by itself; os/exec still reports it.
	default:
		res.Err = err
	}
	if res.Err == nil {
		res.Err = outs.copyErr()
	}
	return res
}

// outputs are the streams a run copies: its two output streams and, for a
// Stdin that is not a file, its input. os/exec copies none of them, so one
// wait (outputs.wait) bounds them all.
type outputs struct {
	stdout, stderr *stream
	// stdin is nil when the child reads the request's Stdin itself: none (the
	// null device) or a file.
	stdin *input
}

// newOutputs makes req's streams: each a file the child gets as it is, or a
// pipe this process copies into the request's writer or a capture.
func newOutputs(req Request, stop func()) (*outputs, error) {
	var shared *sharedOutput
	if writer.Same(req.Stdout, req.Stderr) {
		shared = &sharedOutput{lock: &sync.Mutex{}}
	}
	stdout, err := newStream(req.Stdout, req.Limit(), stop, shared)
	if err != nil {
		return nil, err
	}
	stderr, err := newStream(req.Stderr, req.Limit(), stop, shared)
	if err != nil {
		stdout.closeAll()
		return nil, err
	}
	stdin, err := newInput(req.Stdin)
	if err != nil {
		stdout.closeAll()
		stderr.closeAll()
		return nil, err
	}
	if shared != nil {
		stdout.peer, stderr.peer = stderr, stdout
	}
	return &outputs{stdout: stdout, stderr: stderr, stdin: stdin}, nil
}

// childStdin is what the child reads: the pipe the input is copied into, or
// the request's own Stdin.
func (o *outputs) childStdin(stdin io.Reader) io.Reader {
	if o.stdin == nil {
		return stdin
	}
	return o.stdin.child
}

// started closes this process's copies of the children's ends and starts the
// copies; it is called after the start, whether it failed (ok false: the
// input is not read) or not.
func (o *outputs) started(ok bool) {
	o.stdout.started()
	o.stderr.started()
	if o.stdin != nil {
		o.stdin.started(ok)
	}
}

// wait waits for the copies to end, up to delay in all; past it, it closes
// their pipes, waits for the copies to end (so none outlives the run) and
// says which were cut: an output pipe's (pipesCut) or the input's (stdinCut).
func (o *outputs) wait(delay time.Duration) (pipesCut, stdinCut bool) {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	for _, done := range o.copies() {
		select {
		case <-done:
		case <-timer.C:
			pipesCut = running(o.stdout.done) || running(o.stderr.done)
			stdinCut = o.stdin != nil && running(o.stdin.done)
			o.close()
			for _, done := range o.copies() {
				<-done
			}
			return pipesCut, stdinCut
		}
	}
	return false, false
}

// copies are the done channels of the copies a run made.
func (o *outputs) copies() []chan struct{} {
	var all []chan struct{}
	for _, done := range []chan struct{}{o.stdout.done, o.stderr.done} {
		if done != nil {
			all = append(all, done)
		}
	}
	if o.stdin != nil {
		all = append(all, o.stdin.done)
	}
	return all
}

// running says the copy whose done channel it is has not ended; no copy
// (nil) is not running.
func running(done chan struct{}) bool {
	if done == nil {
		return false
	}
	select {
	case <-done:
		return false
	default:
		return true
	}
}

func (o *outputs) captured() (stdout, stderr string, overflow bool) {
	stdout, overOut := o.stdout.captured()
	stderr, overErr := o.stderr.captured()
	return stdout, stderr, overOut || overErr
}

// copyErr reports a shared writer's first error. For separate writers, it
// prefers stdout's error to stderr's. If neither failed, it reports the Read
// error that ended the input's copy.
func (o *outputs) copyErr() error {
	switch {
	case o.stdout.err != nil:
		return o.stdout.err
	case o.stderr.err != nil:
		return o.stderr.err
	case o.stdin != nil:
		return o.stdin.err
	}
	return nil
}

func (o *outputs) close() {
	o.stdout.closeAll()
	o.stderr.closeAll()
	if o.stdin != nil {
		o.stdin.closeAll()
	}
}

// input copies a Stdin that is not a file into the pipe the child reads, as
// os/exec does, with the reader's error kept apart from the pipe's.
type input struct {
	src io.Reader
	// child is the pipe's end the child reads, write this process's.
	child, write *os.File
	done         chan struct{}
	// err is src's Read error that ended the copy, never io.EOF; set before
	// done closes.
	err error
}

// newInput is nil for a Stdin the child reads itself: none, or a file.
func newInput(src io.Reader) (*input, error) {
	if src == nil {
		return nil, nil
	}
	if f, ok := src.(*os.File); ok && f != nil {
		return nil, nil
	}
	child, write, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	return &input{src: src, child: child, write: write}, nil
}

// started closes this process's copy of the child's end and, once the child
// started (ok), starts the copy; a start that failed reads nothing of src.
func (in *input) started(ok bool) {
	in.child.Close()
	in.done = make(chan struct{})
	if !ok {
		in.write.Close()
		close(in.done)
		return
	}
	go in.copy()
}

// copy moves src's bytes into the pipe and closes it, which ends the child's
// input. It ends at src's end, at src's first Read error (kept), or at the
// first failed write, which is not src's: the pipe's other end is gone (EPIPE;
// ERROR_BROKEN_PIPE or ERROR_NO_DATA on Windows, which os/exec's
// skipStdinCopyError skips too) or wait closed the pipe (whose error os/exec
// drops as well).
func (in *input) copy() {
	defer close(in.done)
	defer in.write.Close()
	buf := make([]byte, 32<<10)
	for {
		n, err := in.src.Read(buf)
		if n > 0 {
			if _, werr := in.write.Write(buf[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			if err != io.EOF {
				in.err = err
			}
			return
		}
	}
}

// closeAll closes both ends of the pipe; a copy blocked on a write to it then
// ends.
func (in *input) closeAll() {
	in.child.Close()
	in.write.Close()
}

// sharedOutput serializes writes to one writer used for both streams and
// keeps its first error under the same lock.
type sharedOutput struct {
	// The test substitutes a lock that reports when the second copy waits.
	lock sync.Locker
	err  error
}

// stream is one output stream of a run.
type stream struct {
	// child is the file the child writes to.
	child *os.File
	// read is this process's end of the pipe; nil when child is the request's
	// own file.
	read    *os.File
	dest    io.Writer
	capture *capture.Buffer
	shared  *sharedOutput
	// peer is the other output stream when both have one writer; the
	// writer's first error closes its pipe too.
	peer *stream
	done chan struct{}
	// err holds the writer's first error and is set before done closes.
	// When the streams share a writer, that error can come from the peer's write.
	err error
}

func newStream(w io.Writer, limit int, stop func(), shared *sharedOutput) (*stream, error) {
	if f, ok := w.(*os.File); ok && f != nil {
		return &stream{child: f}, nil
	}
	s := &stream{dest: w, shared: shared}
	if w == nil {
		s.capture = capture.New(limit, stop)
		s.dest = s.capture
	}
	read, write, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	s.read, s.child = read, write
	return s, nil
}

func (s *stream) started() {
	if s.read == nil {
		return
	}
	s.child.Close()
	s.done = make(chan struct{})
	go s.copy()
}

// copy moves the pipe's bytes to dest until the pipe ends. At dest's first
// error it keeps the error and closes this process's end of the pipe, and of
// the peer's when the writer is the peer's too, as os/exec does with its one
// pipe for one writer: the child's later writes to them fail (EPIPE or
// SIGPIPE), and what still holds them no longer keeps the run waiting, so wait
// does not count those streams as cut.
func (s *stream) copy() {
	defer close(s.done)
	buf := make([]byte, 32<<10)
	for {
		n, err := s.read.Read(buf)
		if n > 0 {
			if werr := s.write(buf[:n]); werr != nil {
				s.err = werr
				s.read.Close()
				if s.peer != nil && s.peer.read != nil {
					s.peer.read.Close()
				}
				return
			}
		}
		if err != nil {
			return
		}
	}
}

func (s *stream) write(p []byte) error {
	if s.shared == nil {
		_, err := s.dest.Write(p)
		return err
	}
	shared := s.shared
	shared.lock.Lock()
	defer shared.lock.Unlock()
	if shared.err == nil {
		_, shared.err = s.dest.Write(p)
	}
	return shared.err
}

func (s *stream) captured() (string, bool) {
	if s.capture == nil {
		return "", false
	}
	return s.capture.Read()
}

// closeAll closes the pipe this stream made; the request's own file is the
// caller's to close.
func (s *stream) closeAll() {
	if s.read == nil {
		return
	}
	s.read.Close()
	s.child.Close()
}
