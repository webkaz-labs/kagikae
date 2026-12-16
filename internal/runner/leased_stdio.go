package runner

import (
	"context"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/lock"
)

const leasedStdioGuardArg = "__leased-stdio-guard"

// RunLeasedStdio supervises a writer even if the caller exits. After granting
// descriptors to the guard, callers must use Lock.Close instead of Lock.Release.
// The guard stops the writer as soon as the caller exits or ctx ends.
var RunLeasedStdio = runLeasedStdio

// RunLeasedStdioToCompletion is RunLeasedStdio for a writer that must not be
// interrupted, such as a credential renewal whose provider may already have
// rotated the grant: when the caller exits or ctx ends, the guard lets the
// writer run until limit after its start before it stops the writer. The
// caller still returns as RunLeasedStdio does, except that a clean exit is
// success even when ctx ended while the caller waited for it. leases may be
// empty for a writer that needs only the guard's completion.
var RunLeasedStdioToCompletion = runLeasedStdioToCompletion

// RunLeasedStdioRenewal is RunLeasedStdioToCompletion for a server that renews
// a login and starts to exit when its input ends, giving requests in flight
// less time than the renewal may take. The exchange closes its input only once
// no request is outstanding. When the caller instead exits, ctx ends or the
// exchange fails with the input open, the guard holds the writer's input open
// for settle after that before it lets the writer exit on its own. limit must
// leave room for the caller's wait, settle and the writer's exit: a writer
// still running then is stopped.
var RunLeasedStdioRenewal = runLeasedStdioRenewal

// leasedStdioCompletionLimit bounds the limit a caller may ask for.
const leasedStdioCompletionLimit = 10 * time.Minute

// ErrLeasedStdioNotStarted means the guard, and so the writer, never started.
var ErrLeasedStdioNotStarted error = leasedStdioNotStartedError{}

type leasedStdioNotStartedError struct{}

func (leasedStdioNotStartedError) Error() string { return "owned process did not start" }

func runLeasedStdio(ctx context.Context, binary, dir string, env, args []string, leases []*lock.Lock, exchange func(io.WriteCloser, io.Reader) error) error {
	return runLeasedStdioGuarded(ctx, binary, dir, env, args, leases, 0, 0, exchange)
}

func runLeasedStdioToCompletion(ctx context.Context, binary, dir string, env, args []string, leases []*lock.Lock, limit time.Duration, exchange func(io.WriteCloser, io.Reader) error) error {
	if limit <= 0 || limit > leasedStdioCompletionLimit {
		return ErrLeasedStdioNotStarted
	}
	return runLeasedStdioGuarded(ctx, binary, dir, env, args, leases, limit, 0, exchange)
}

func runLeasedStdioRenewal(ctx context.Context, binary, dir string, env, args []string, leases []*lock.Lock, settle, limit time.Duration, exchange func(io.WriteCloser, io.Reader) error) error {
	if settle <= 0 || limit <= settle || limit > leasedStdioCompletionLimit {
		return ErrLeasedStdioNotStarted
	}
	return runLeasedStdioGuarded(ctx, binary, dir, env, args, leases, limit, settle, exchange)
}

// settledInput is the exchange's end of the writer's input under a settle
// time. Closing it tells the guard, which holds another copy, that no request
// is outstanding.
type settledInput struct {
	*os.File
	owner *os.File
}

func (in settledInput) Close() error {
	_, _ = in.owner.Write([]byte{1})
	return in.File.Close()
}

func runLeasedStdioGuarded(ctx context.Context, binary, dir string, env, args []string, leases []*lock.Lock, limit, settle time.Duration, exchange func(io.WriteCloser, io.Reader) error) error {
	failure := ErrLeasedStdioNotStarted
	if ctx.Err() != nil || !filepath.IsAbs(binary) || !filepath.IsAbs(dir) || env == nil || (len(leases) == 0 && limit == 0) || exchange == nil {
		return failure
	}
	self, err := os.Executable()
	if err != nil {
		return failure
	}
	lifetime, owner, err := os.Pipe()
	if err != nil {
		return failure
	}
	defer lifetime.Close()
	defer owner.Close()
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

	guard := exec.Command(self, append([]string{
		leasedStdioGuardArg, strconv.Itoa(len(leases)),
		strconv.FormatInt(limit.Milliseconds(), 10), strconv.FormatInt(settle.Milliseconds(), 10), binary,
	}, args...)...)
	guard.Dir, guard.Env = dir, env
	guard.Stdin, guard.Stdout = childInput, childOutput
	guard.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	guard.ExtraFiles = []*os.File{lifetime}
	for _, lease := range leases {
		guard.ExtraFiles = append(guard.ExtraFiles, lease.GuardFile())
	}
	if settle > 0 {
		guard.ExtraFiles = append(guard.ExtraFiles, input)
	}
	if err := guard.Start(); err != nil {
		return failure
	}
	failure = ownedStdioError{}
	_ = lifetime.Close()
	_ = childInput.Close()
	_ = childOutput.Close()
	done := make(chan error, 1)
	go func() { done <- guard.Wait() }()
	stop := context.AfterFunc(ctx, func() {
		if settle == 0 {
			// Under a settle time the interrupted exchange still says
			// through owner whether a request is outstanding.
			_ = owner.Close()
		}
		_ = input.Close()
		_ = output.Close()
	})
	defer stop()

	var exchangeInput io.WriteCloser = input
	if settle > 0 {
		exchangeInput = settledInput{input, owner}
	}
	err = exchange(exchangeInput, output)
	_ = input.Close()
	if err != nil {
		_ = owner.Close()
	}
	select {
	case waitErr := <-done:
		// A writer that runs to completion is not stopped when ctx ends, so
		// its clean exit stands even if ctx ended during this wait.
		if err == nil && waitErr == nil && (limit > 0 || ctx.Err() == nil) {
			return nil
		}
	case <-time.After(3 * time.Second):
		// The detached guard retains the leases until its writer is gone.
		return ErrOwnedGroupStillRunning
	}
	return failure
}

// leasedStdioGuard runs the writer. Its arguments are the lease count, the
// completion limit in milliseconds (0 stops the writer as soon as the owner
// goes), the settle time in milliseconds (0 passes no copy of the writer's
// input) and the writer's argv.
func leasedStdioGuard(args []string) int {
	if len(args) < 4 || !filepath.IsAbs(args[3]) {
		return 1
	}
	limitMs, err := strconv.ParseInt(args[1], 10, 64)
	if err != nil || limitMs < 0 || limitMs > leasedStdioCompletionLimit.Milliseconds() {
		return 1
	}
	// Only a writer that runs to completion may go without leases.
	count, err := strconv.Atoi(args[0])
	if err != nil || count < 0 || count > 16 || (count == 0 && limitMs == 0) {
		return 1
	}
	settleMs, err := strconv.ParseInt(args[2], 10, 64)
	if err != nil || settleMs < 0 || (settleMs > 0 && settleMs >= limitMs) {
		return 1
	}
	limit, settle := time.Duration(limitMs)*time.Millisecond, time.Duration(settleMs)*time.Millisecond
	binary, argv := args[3], args[4:]
	lifetime := os.NewFile(3, "leased subprocess lifetime")
	defer lifetime.Close()
	fds := 4 + count
	var held *os.File
	if settle > 0 {
		held = os.NewFile(uintptr(fds), "leased subprocess input")
		defer held.Close()
		fds++
	}
	for fd := 3; fd < fds; fd++ {
		var info unix.Stat_t
		if unix.Fstat(fd, &info) != nil {
			return 1
		}
		syscall.CloseOnExec(fd)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := time.Now()
	go func() {
		finished, _ := lifetime.Read(make([]byte, 1))
		if held != nil {
			if finished == 0 {
				time.Sleep(settle)
			}
			_ = held.Close()
			_, _ = io.Copy(io.Discard, lifetime)
		}
		// A writer that must complete keeps running until its limit.
		time.Sleep(time.Until(started.Add(limit)))
		cancel()
	}()
	writer := exec.CommandContext(ctx, binary, argv...)
	writer.Env = os.Environ()
	writer.Stdin, writer.Stdout = os.Stdin, os.Stdout
	writer.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var relay, sink *os.File
	relayed := make(chan struct{})
	if limit > 0 {
		// A writer that outlives its caller must not die on a write to the
		// caller's closed pipe, so the guard relays its output and discards
		// it once the caller is gone. With SIGPIPE handled, a write to the
		// closed stdout returns EPIPE to the guard instead of killing it.
		signal.Notify(make(chan os.Signal, 1), syscall.SIGPIPE)
		if relay, sink, err = os.Pipe(); err != nil {
			return 1
		}
		writer.Stdout = sink
	}
	if err := prepareLeasedStdioWriter(writer); err != nil {
		return 1
	}
	if err := writer.Start(); err != nil {
		return 1
	}
	_ = os.Stdin.Close()
	if relay != nil {
		_ = sink.Close()
		go func() {
			defer close(relayed)
			if _, err := io.Copy(os.Stdout, relay); err != nil {
				_, _ = io.Copy(io.Discard, relay)
			}
		}()
	} else {
		_ = os.Stdout.Close()
	}
	err = waitLeasedStdioWriter(writer)
	if relay != nil {
		// The writer's group is gone. A descendant that left it could still
		// hold the pipe, so the relay gets a moment to drain, not forever.
		select {
		case <-relayed:
		case <-time.After(time.Second):
		}
		_ = relay.Close()
		<-relayed
		_ = os.Stdout.Close()
	}
	if err != nil || ctx.Err() != nil {
		return 1
	}
	return 0
}
