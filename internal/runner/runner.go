// Package runner is the test seam for every subprocess kagikae executes
// (security, secret-tool, binary detection probes). Production code never
// calls exec.Command directly.
package runner

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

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
	// Dir is the child's working directory, required and absolute. kae inherits
	// no working directory: a call names the caller's directory, resolved once,
	// when the program reads it (git, mise and the tools a mise shim selects by
	// it), "/" for a system tool that does not (security, secret-tool,
	// osascript, launchctl, open -b), and the place itself for kae open.
	Dir string
	// Env is the child's whole environment; nil is an empty one. Environ builds
	// it from kae's own.
	Env []string
	// Stdin nil is the null device; a reader is copied into a pipe.
	Stdin io.Reader
}

// The refusals of Check, as proc words them.
var (
	ErrNoName      = errors.New("runner: the request names no program")
	ErrNoDir       = errors.New("runner: the request has no working directory")
	ErrRelativeDir = errors.New("runner: the working directory is not absolute")
)

// Check is nil for a request a Runner may start, or the refusal. Every Runner
// refuses what Check refuses before it starts anything.
func (r Request) Check() error {
	return checkDir(r.Name, r.Dir)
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

// WorkingDir is kae's working directory as an absolute path, the Dir of a
// program that reads it, or "" when it cannot be resolved (a deleted
// directory), which Check refuses rather than running the program elsewhere.
func WorkingDir() string {
	dir, err := os.Getwd()
	if err != nil {
		return ""
	}
	return dir
}

func tuple(res Result) (string, string, int) {
	if res.Err != nil {
		return res.Stdout, res.Err.Error(), 1
	}
	return res.Stdout, res.Stderr, res.Code
}

// SystemDir is the Dir of a system tool whose working directory has no meaning
// to it (security, secret-tool, osascript, launchctl, open -b, getconf, ps):
// a directory that always exists, so a deleted or unreadable caller directory
// cannot fail the call.
const SystemDir = "/"

// Command is the Request for name with args, run in dir with kae's whole
// environment and the null device as stdin.
func Command(dir, name string, args ...string) Request {
	return Request{Name: name, Args: args, Dir: dir, Env: Environ()}
}

// Environ is kae's environment with extra appended, as the whole environment of
// a child: a KEY=VALUE entry replaces kae's value of KEY (the last entry for a
// key wins), and a bare KEY removes it.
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

// RunInteractive runs a command in dir (Request.Dir's rule) with inherited stdio
// for login flows and kae run children. extraEnv entries (KEY=VALUE) are
// appended to the current environment. Overridable in tests.
var RunInteractive = func(ctx context.Context, dir string, extraEnv []string, name string, args ...string) (int, error) {
	if err := checkDir(name, dir); err != nil {
		return 1, err
	}
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Stdin = os.Stdin
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if InteractiveOutputWithheld(ctx) {
		// Nil writers attach the null device directly; a writer such as
		// io.Discard would add pipes that a descendant can hold open.
		cmd.Stdout, cmd.Stderr = nil, nil
	}
	setExtraEnv(cmd, extraEnv)
	var err error
	if launch, ok := ctx.Value(codexConnectionKey{}).(codexConnectionLaunch); ok {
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
		return exitErr.ExitCode(), nil
	}
	return 1, err
}

// RunWithEnv runs a program in dir with Environ(extraEnv...) as its whole
// environment, for probes that need a specific credential present (e.g.
// resolving a token's live login by running a CLI with the token in its env
// var). It runs a real child, not Default, and answers as Run does; pass a nil
// extraEnv for kae's own environment. Overridable in tests.
var RunWithEnv = func(ctx context.Context, dir string, extraEnv []string, name string, args ...string) (string, string, int) {
	return tuple(Local{}.Run(ctx, Request{Name: name, Args: args, Dir: dir, Env: Environ(extraEnv...)}))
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
	cmd.Dir, cmd.Env = req.Dir, append([]string{}, req.Env...)
	cmd.Stderr = os.Stderr // Stdin and Stdout nil: the null device
	return launchResult(cmd.Run())
}

// ErrStillRunning is LaunchWithEnv's error when ctx ended before the program
// exited: kae stopped waiting and left the program running.
var ErrStillRunning = errors.New("still running")

// LaunchWithEnv is Launch for a program kae starts with extra KEY=VALUE entries
// appended to its environment (the last entry for a key wins, as os/exec
// documents) and whose report on stdout kae reads once it has exited. stdin and
// stderr are the null device and stdout an unlinked temporary file, as
// QueryWithEnv's, so a daemon the program leaves running holds no pipe of kae's
// and kae waits for the program only. The program runs in a session of its own,
// so the interrupt and hangup of kae's terminal do not reach it, and it is never
// killed: when ctx ends first, LaunchWithEnv stops waiting and returns -1 and
// ErrStillRunning, leaving the program running past kae's own exit, and reads
// none of its output. A program that has exited by then is reported as exited,
// with at most QueryMaxOutput bytes of its stdout (empty when they cannot be
// read). A ctx already ended starts nothing: 1 and ctx's error, as does a
// temporary file that cannot be made. Overridable in tests.
var LaunchWithEnv = func(ctx context.Context, dir string, extraEnv []string, name string, args ...string) (stdout string, code int, err error) {
	if err := ctx.Err(); err != nil {
		return "", 1, err
	}
	if err := checkDir(name, dir); err != nil {
		return "", 1, err
	}
	out, err := unlinkedTemp("kae-launch-*")
	if err != nil {
		return "", 1, err
	}
	// The program has its own descriptor of the file; kae's is closed on return,
	// also when the program is left running.
	defer func() { _ = out.Close() }()
	cmd := exec.Command(name, args...) // Stdin, Stderr nil: the null device
	cmd.Dir = dir
	cmd.Stdout = out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	setExtraEnv(cmd, extraEnv)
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

// setExtraEnv appends extraEnv to the inherited environment of cmd; the last
// entry for a key wins, as os/exec documents. A nil extraEnv leaves cmd on the
// ambient environment.
func setExtraEnv(cmd *exec.Cmd, extraEnv []string) {
	if len(extraEnv) > 0 {
		cmd.Env = os.Environ()
		for _, entry := range extraEnv {
			if strings.Contains(entry, "=") {
				cmd.Env = append(cmd.Env, entry)
			} else {
				cmd.Env = slices.DeleteFunc(cmd.Env, func(value string) bool {
					return strings.HasPrefix(value, entry+"=")
				})
			}
		}
	}
}

// checkDir is Check, also for the seams that take name and dir apart from a
// Request.
func checkDir(name, dir string) error {
	switch {
	case name == "":
		return ErrNoName
	case dir == "":
		return ErrNoDir
	case !filepath.IsAbs(dir):
		return ErrRelativeDir
	}
	return nil
}

// QueryMaxOutput caps how much of a QueryWithEnv or LaunchWithEnv program's
// stdout is read.
const QueryMaxOutput = 1 << 20

// QueryWithEnv runs a program kae reads the stdout of and that may leave a
// process running holding its stdio (a daemon a status command starts), with
// extra KEY=VALUE entries appended to the environment as LaunchWithEnv does.
// stdout is an unlinked temporary file rather than a pipe, and stdin and stderr
// the null device, so kae waits for the program only: a pipe would keep Wait
// open until whatever inherited it exits, and closing kae's end early would
// leave that process writing into a broken pipe. At most QueryMaxOutput bytes
// are read, from the start of the file without moving the offset the process
// shares with kae (readQueryOutput); what the program and anything it leaves
// running write is not capped, only kae's read of it. code is the exit status,
// -1 when ctx killed the program, and 1 when it could not be started or its
// output could not be read. Overridable in tests.
var QueryWithEnv = func(ctx context.Context, dir string, extraEnv []string, name string, args ...string) (stdout string, code int) {
	if checkDir(name, dir) != nil {
		return "", 1
	}
	out, err := unlinkedTemp("kae-query-*")
	if err != nil {
		return "", 1
	}
	defer func() { _ = out.Close() }()
	cmd := exec.CommandContext(ctx, name, args...) // Stdin, Stderr nil: the null device
	cmd.Dir = dir
	cmd.Stdout = out
	setExtraEnv(cmd, extraEnv)
	code, err = launchResult(cmd.Run())
	if err != nil {
		return "", 1
	}
	data, err := readQueryOutput(out)
	if err != nil {
		return "", 1
	}
	return data, code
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
	// Non-nil even when empty: a nil Env would inherit kae's.
	cmd.Dir, cmd.Env = req.Dir, append([]string{}, req.Env...)
	cmd.Stdin = req.Stdin
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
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
