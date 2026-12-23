// Package runner is the test seam for every subprocess kagikae executes
// (security, secret-tool, binary detection probes). Production code never
// calls exec.Command directly.
package runner

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/lock"
)

// Request is one run of a program, in the shape of extern's proc.Request so a
// call site moves onto proc.Runner by a change of type (docs/ROADMAP.md § Shared
// subprocess library (extern)). It has no mode and no default: every field is
// what the child gets.
type Request struct {
	// Name is the program: a path, or a name looked up on kae's PATH.
	Name string
	Args []string
	// Dir is the child's working directory, required and absolute; Check
	// refuses any other. A call that runs a program reading its directory names
	// the command's working directory, which cmd resolves once at the command's
	// entry; a system tool gets SystemDir; kae open's opener gets the place.
	Dir string
	// Env is the child's whole environment; nil is an empty one. Environ builds
	// it from kae's own. The child also gets PWD=Dir, whatever Env says, so a
	// program that trusts PWD agrees with its real directory.
	Env []string
	// Stdin nil is the null device; a reader is copied into a pipe. The seams
	// that hand the child kae's terminal or the null device ignore it.
	Stdin io.Reader
}

// The refusals of Check.
var (
	ErrNoName      = l10n.Errorf("the subprocess request names no program")
	ErrNoDir       = l10n.Errorf("the subprocess request has no working directory")
	ErrRelativeDir = l10n.Errorf("the subprocess working directory is not an absolute path")
)

// Check is nil for a request a Runner may start, or the refusal. Every Runner
// and seam refuses what Check refuses before it starts anything.
func (r Request) Check() error {
	switch {
	case r.Name == "":
		return ErrNoName
	case r.Dir == "":
		return ErrNoDir
	case !filepath.IsAbs(r.Dir):
		return ErrRelativeDir
	}
	return nil
}

type processGroupKey struct{}

// WithProcessGroup makes Local.Run start its child in a process group of its own
// and, when ctx ends first, kill the whole group, so the programs the child
// started (a secret reader a mise template runs) end with it rather than
// outliving kae. Local.Run and ProcLocal.Run read it.
func WithProcessGroup(ctx context.Context) context.Context {
	return context.WithValue(ctx, processGroupKey{}, true)
}

func inProcessGroup(ctx context.Context) bool {
	on, _ := ctx.Value(processGroupKey{}).(bool)
	return on
}

// prepare gives cmd req's directory and its whole environment with PWD=Dir.
func prepare(cmd *exec.Cmd, req Request) {
	cmd.Dir = req.Dir
	cmd.Env = withPWD(req.Env, req.Dir)
}

// withPWD is env with its PWD entries replaced by PWD=dir. It is never nil:
// a nil Env would inherit kae's.
func withPWD(env []string, dir string) []string {
	env = slices.DeleteFunc(slices.Clone(env), func(entry string) bool {
		return strings.HasPrefix(entry, "PWD=")
	})
	return append(env, "PWD="+dir)
}

// Result is what a run left. Code is the exit code, -1 when the child did not
// exit by itself; NotStarted says no child ran (a refused request, a missing
// program, a directory that cannot be entered), with Err saying why. Err is
// also set when the child ran but its streams failed.
type Result struct {
	Stdout     string
	Stderr     string
	Code       int
	NotStarted bool
	Err        error
}

// NotStartedResult is the Result of a request no child ran for.
func NotStartedResult(err error) Result {
	return Result{Code: -1, NotStarted: true, Err: err}
}

// Runner is the seam for a program kae runs to its end and reads.
type Runner interface {
	Run(ctx context.Context, req Request) Result
}

// Local runs the request as a real child process.
type Local struct{}

var Default Runner = Local{}

// Run runs req through Default and answers in the (stdout, stderr, code) form
// the call sites read: a child that did not run, or whose streams failed,
// answers code 1 with the error as stderr.
func Run(ctx context.Context, req Request) (stdout, stderr string, code int) {
	if err := req.Check(); err != nil {
		return tuple(NotStartedResult(err))
	}
	return tuple(Default.Run(ctx, req))
}

// ErrWorkingDirGone is ResolveWorkingDir's error for a working directory that
// no longer exists.
var ErrWorkingDirGone = l10n.Errorf("the current directory no longer exists; change to an existing directory and run the command again")

// ResolveWorkingDir is kae's working directory as an absolute logical path
// (os.Getwd: $PWD when it names the directory, so a symlinked spelling is
// kept). It is the one place kae decides how its directory is spelled; a
// caller that needs the kernel's physical answer reads it separately. A
// directory deleted under kae is ErrWorkingDirGone: Linux fails getcwd, while
// darwin answers the deleted path, which no longer exists.
func ResolveWorkingDir() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", ErrWorkingDirGone
		}
		return "", err
	}
	// The path must still name the directory kae is in: a directory removed
	// and made again at the same path is another directory.
	named, err := os.Stat(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", ErrWorkingDirGone
		}
		return "", err
	}
	current, err := os.Stat(".")
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", ErrWorkingDirGone
		}
		return "", err
	}
	if !os.SameFile(named, current) {
		return "", ErrWorkingDirGone
	}
	return dir, nil
}

func tuple(res Result) (string, string, int) {
	if res.Err != nil {
		return res.Stdout, res.Err.Error(), 1
	}
	return res.Stdout, res.Stderr, res.Code
}

// SystemDir is the Dir of a system tool whose working directory has no meaning
// to it: a directory that always exists, so a deleted or unreadable caller
// directory cannot fail the call. This is the one list of those tools:
// security (by name and /usr/bin/security), secret-tool, osascript, launchctl,
// open (open -b, open -n -a and open with a URL), getconf, ps (through
// /usr/bin/env), pgrep, lsof and the /bin/sh of WithGroupEndingWithCaller.
const SystemDir = "/"

// Command is the Request for name with args, run in dir with kae's whole
// environment and the null device as stdin.
func Command(dir, name string, args ...string) Request {
	return Request{Name: name, Args: args, Dir: dir, Env: Environ()}
}

// Environ is kae's environment with extra appended, as the whole environment of
// a child: a KEY=VALUE entry replaces kae's value of KEY (the last entry for a
// key wins), and a bare KEY removes it. Each key appears once: Go keeps a
// key's first value when kae starts, so kae's environment never repeats a key,
// and an extra entry replaces every earlier one for its key.
func Environ(extra ...string) []string {
	env := os.Environ()
	for _, entry := range extra {
		key, _, set := strings.Cut(entry, "=")
		env = slices.DeleteFunc(env, func(value string) bool {
			return strings.HasPrefix(value, key+"=")
		})
		if set {
			env = append(env, entry)
		}
	}
	return env
}

type interactiveOutputKey struct{}

// WithInteractiveOutputWithheld discards a RunInteractive child's stdout and
// stderr, so a machine caller receives only kae's own report and diagnostics.
func WithInteractiveOutputWithheld(ctx context.Context) context.Context {
	return context.WithValue(ctx, interactiveOutputKey{}, true)
}

// InteractiveOutputWithheld reports WithInteractiveOutputWithheld.
func InteractiveOutputWithheld(ctx context.Context) bool {
	on, _ := ctx.Value(interactiveOutputKey{}).(bool)
	return on
}

// RunInteractive runs req with kae's stdio (req.Stdin is not used) for login
// flows and kae run children. A refused request is 1 and the refusal. Under
// WithSignalHold a child that a signal ended is 128 plus the signal's number, and
// one that a signal kept from starting a *SignaledBeforeStartError.
// Overridable in tests.
var RunInteractive = func(ctx context.Context, req Request) (int, error) {
	if err := req.Check(); err != nil {
		return 1, err
	}
	cmd := exec.CommandContext(ctx, req.Name, req.Args...)
	prepare(cmd, req)
	cmd.Stdin = os.Stdin
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if InteractiveOutputWithheld(ctx) {
		// Nil writers attach the null device directly; a writer such as
		// io.Discard would add pipes that a descendant can hold open.
		cmd.Stdout, cmd.Stderr = nil, nil
	}
	var err error
	hold, _ := ctx.Value(signalHoldKey{}).(*SignalHold)
	if hold != nil {
		err = hold.run(cmd)
	} else if launch, ok := ctx.Value(codexConnectionKey{}).(codexConnectionLaunch); ok {
		err = runGuardedInteractive(ctx, cmd, launch.locks, &launch)
	} else if locks, _ := ctx.Value(runLocksKey{}).([]*lock.Lock); len(locks) > 0 {
		err = runGuardedInteractive(ctx, cmd, locks, nil)
	} else {
		err = cmd.Run()
	}
	if err == nil {
		return 0, nil
	}
	if exitErr, ok := err.(*exec.ExitError); ok {
		if status, ok := exitErr.Sys().(syscall.WaitStatus); ok && hold != nil && status.Signaled() {
			// What a shell reports for a command that a signal ended.
			return 128 + int(status.Signal()), nil
		}
		return exitErr.ExitCode(), nil
	}
	return 1, err
}

// RunWithEnv runs req as a real child rather than through Default, for probes
// whose environment carries a specific credential (e.g. resolving a token's
// live login by running a CLI with the token in its env var), and answers as
// Run does. Overridable in tests.
var RunWithEnv = func(ctx context.Context, req Request) (string, string, int) {
	return tuple(Local{}.Run(ctx, req))
}

// Launcher is the optional seam for a program kae starts and does not read.
// Launch returns its exit code, or an error when it could not be started. Its
// output is not captured: a captured pipe is inherited by anything the program
// leaves running (a file manager an opener starts), and Wait would not return
// until that exits.
type Launcher interface {
	Launch(ctx context.Context, req Request) (int, error)
}

// Launch runs req through Default's Launch after Check. A Default without one —
// the Runner test doubles — answers through Run, which records the call; the
// output is dropped.
func Launch(ctx context.Context, req Request) (int, error) {
	if err := req.Check(); err != nil {
		return 1, err
	}
	if l, ok := Default.(Launcher); ok {
		return l.Launch(ctx, req)
	}
	res := Default.Run(ctx, req)
	if res.NotStarted {
		return 1, res.Err
	}
	return res.Code, nil
}

// Launch passes stdin and stdout as the null device and stderr as kae's own,
// files rather than pipes, so it waits for the program itself only; req.Stdin is
// not used.
func (Local) Launch(ctx context.Context, req Request) (int, error) {
	if err := req.Check(); err != nil {
		return 1, err
	}
	cmd := exec.CommandContext(ctx, req.Name, req.Args...)
	prepare(cmd, req)
	cmd.Stderr = os.Stderr // Stdin and Stdout nil: the null device
	return launchResult(cmd.Run())
}

// ErrStillRunning is LaunchWithEnv's error when ctx ended before the program
// exited: kae stopped waiting and left the program running.
var ErrStillRunning = errors.New("still running")

// LaunchWithEnv is Launch for a program kae starts with its own environment
// (req.Env) and whose report on stdout kae reads once it has exited. stdin and
// stderr are the null device and stdout an unlinked temporary file, as
// QueryWithEnv's, so a daemon the program leaves running holds no pipe of kae's
// and kae waits for the program only. The program runs in a session of its own,
// so the interrupt and hangup of kae's terminal do not reach it, and it is never
// killed: when ctx ends first, LaunchWithEnv stops waiting and returns -1 and
// ErrStillRunning, leaving the program running past kae's own exit, and reads
// none of its output. A program that has exited by then is reported as exited,
// with at most QueryMaxOutput bytes of its stdout (empty when they cannot be
// read). A ctx already ended starts nothing: 1 and ctx's error, as does a
// temporary file that cannot be made, and a refused request. Overridable in
// tests.
var LaunchWithEnv = func(ctx context.Context, req Request) (stdout string, code int, err error) {
	if err := ctx.Err(); err != nil {
		return "", 1, err
	}
	if err := req.Check(); err != nil {
		return "", 1, err
	}
	out, err := unlinkedTemp("kae-launch-*")
	if err != nil {
		return "", 1, err
	}
	// The program has its own descriptor of the file; kae's is closed on return,
	// also when the program is left running.
	defer func() { _ = out.Close() }()
	cmd := exec.Command(req.Name, req.Args...) // Stdin, Stderr nil: the null device
	prepare(cmd, req)
	cmd.Stdout = out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return "", 1, err
	}
	// The goroutine reaps the program whenever it exits, also after kae stopped
	// waiting, so a kae that lives on leaves no zombie.
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	exited := func(err error) (string, int, error) {
		code, err := launchResult(err)
		if err != nil {
			return "", code, err
		}
		data, _ := readQueryOutput(out)
		return data, code, nil
	}
	select {
	case err := <-done:
		return exited(err)
	case <-ctx.Done():
		select { // a program that exited as ctx ended counts as exited
		case err := <-done:
			return exited(err)
		default:
			return "", -1, ErrStillRunning
		}
	}
}

// QueryMaxOutput caps how much of a QueryWithEnv or LaunchWithEnv program's
// stdout is read.
const QueryMaxOutput = 1 << 20

// QueryWithEnv runs req, a program kae reads the stdout of and that may leave
// a process running holding its stdio (a daemon a status command starts).
// stdout is an unlinked temporary file rather than a pipe, and stdin and stderr
// the null device, so kae waits for the program only: a pipe would keep Wait
// open until whatever inherited it exits, and closing kae's end early would
// leave that process writing into a broken pipe. At most QueryMaxOutput bytes
// are read, from the start of the file without moving the offset the process
// shares with kae (readQueryOutput); what the program and anything it leaves
// running write is not capped, only kae's read of it. code is the exit status,
// and -1 when ctx killed the program. A request refused, a program that could
// not start and output that could not be read are 1 and the error.
// Overridable in tests.
var QueryWithEnv = func(ctx context.Context, req Request) (stdout string, code int, err error) {
	if err := req.Check(); err != nil {
		return "", 1, err
	}
	out, err := unlinkedTemp("kae-query-*")
	if err != nil {
		return "", 1, err
	}
	defer func() { _ = out.Close() }()
	cmd := exec.CommandContext(ctx, req.Name, req.Args...) // Stdin, Stderr nil: the null device
	prepare(cmd, req)
	cmd.Stdout = out
	code, err = launchResult(cmd.Run())
	if err != nil {
		return "", 1, err
	}
	data, err := readQueryOutput(out)
	if err != nil {
		return "", 1, err
	}
	return data, code, nil
}

// unlinkedTemp creates a temporary file for a program's stdout and unlinks it at
// once: the open descriptors keep it readable, and nothing is left on disk
// whatever the program leaves running. The caller closes it.
func unlinkedTemp(pattern string) (*os.File, error) {
	f, err := os.CreateTemp("", pattern)
	if err != nil {
		return nil, err
	}
	if err := os.Remove(f.Name()); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

// readQueryOutput reads up to QueryMaxOutput bytes of f from its start with
// positioned reads. It never seeks: a process QueryWithEnv's program left running
// shares f's offset and may still be writing, and moving the offset back would
// make its next write land over the start of the output.
func readQueryOutput(f *os.File) (string, error) {
	data, err := io.ReadAll(io.NewSectionReader(f, 0, QueryMaxOutput))
	return string(data), err
}

// launchResult is the (exit code, error) of a launched program from its Run
// error: 0 on success, the exit code when it exited non-zero, or an error when
// it could not be started.
func launchResult(err error) (int, error) {
	if err == nil {
		return 0, nil
	}
	if exitErr := (*exec.ExitError)(nil); errors.As(err, &exitErr) {
		return exitErr.ExitCode(), nil
	}
	return 1, err
}

// Snippet truncates subprocess stderr for safe inclusion in diagnostics.
// It must never be applied to stdout of credential reads, which is secret.
func Snippet(stderr string) string {
	s := strings.TrimSpace(stderr)
	if len(s) > 200 {
		s = s[:200] + "..."
	}
	return s
}

// With replaces the process-wide runner for a single test. Do not use it from
// tests that call t.Parallel; inject Runner directly when parallelism matters.
func With(r Runner, fn func()) {
	saved := Default
	Default = r
	defer func() { Default = saved }()
	fn()
}

// Run runs req to its end, capturing stdout and stderr.
func (Local) Run(ctx context.Context, req Request) Result {
	if err := req.Check(); err != nil {
		return NotStartedResult(err)
	}
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, req.Name, req.Args...)
	prepare(cmd, req)
	cmd.Stdin = req.Stdin
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if inProcessGroup(ctx) {
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.Cancel = func() error {
			if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); !errors.Is(err, syscall.ESRCH) {
				return err
			}
			return os.ErrProcessDone
		}
		// A program the child started may hold the output pipes past the kill.
		cmd.WaitDelay = 100 * time.Millisecond
	}
	if err := cmd.Start(); err != nil {
		return NotStartedResult(err)
	}
	err := cmd.Wait()
	res := Result{Stdout: stdout.String(), Stderr: stderr.String()}
	if exitErr := (*exec.ExitError)(nil); errors.As(err, &exitErr) {
		res.Code = exitErr.ExitCode()
	} else if err != nil {
		res.Code, res.Err = -1, err
	}
	return res
}
