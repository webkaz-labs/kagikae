// Package proc is the core vocabulary for running an external program: a
// Request, the facts of its Result, and one interface per lifetime of a child.
// Local is the plain implementation; a tool's policy (environment, working
// directory, limits, what a result means) wraps a Runner behind the same
// interfaces. The package reads no environment variable and keeps no state:
// whatever runs a program is handed a Runner, and there is no default one.
package proc

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// DefaultOutputLimit is how many bytes of a captured stream a Request keeps
// when its OutputLimit is 0.
const DefaultOutputLimit = 16 << 20

// Group says which processes a stop reaches and how.
type Group int

const (
	// GroupNone gives the child no process group of its own (it is not "no
	// stop"): a stop reaches the child alone, with SIGKILL (TerminateProcess on
	// Windows), and a process it started keeps running.
	GroupNone Group = iota
	// GroupTerm starts the child in a process group of its own, which a
	// terminal's Ctrl-C does not reach, and on a stop sends the group SIGTERM
	// and then SIGKILL to what is left once the runner's wait from the stop
	// (Local's WaitDelay) runs out, even when the child ended sooner; a group
	// that empties sooner is not waited for. When Run returns with ctx
	// done (the caller's cancel, a deadline, Timeout or an overflow, even one
	// that came after the child ended by itself, while its pipes were waited
	// for) it sends the group SIGKILL too; Result is unchanged by it. A child
	// that ends by itself while ctx lives leaves what it started running. On
	// Windows it starts a new process group and stops the child alone.
	GroupTerm
	// GroupAnchor puts the child in a process group that an anchor process
	// holds for the whole call, and kills the group when the child ends or is
	// stopped, so nothing it started outlives the call and the group's id is
	// never another's. Unix only.
	GroupAnchor
)

// DirInherit selects the caller's working directory directly, even if it has
// no pathname. NUL cannot occur in a filesystem path.
const DirInherit = "\x00"

// Request is one run of a program. It has no mode: every field is plain, and
// the zero value of each is stated.
type Request struct {
	// Name is the program: a path, or a name looked up on the caller's PATH
	// (exec.LookPath), not on the PATH in Env. A policy that picks programs by
	// the child's PATH resolves the name with a Finder first.
	Name string
	Args []string
	// Dir is required. Use an absolute path or DirInherit.
	Dir string
	// Env is the child's whole environment; nil is an empty one, but for PWD:
	// on Unix with Dir a path, the child's PWD is Dir whatever Env says, and
	// with DirInherit it is Env's (Environ). FilterEnv builds one from the
	// caller's. On Windows os/exec adds the caller's SYSTEMROOT when Env has
	// none.
	Env []string
	// Stdin nil is the null device. An *os.File becomes the child's
	// descriptor; another reader is copied into a pipe the child reads, from
	// once the child started. The copy ends at the reader's end or first Read
	// error (the child's input ends there, and Result.Err says the error), or
	// once nothing holds the pipe's other end (the child and what it started
	// let go of it), which is no error.
	Stdin io.Reader
	// Stdout and Stderr nil are captured into Result, each up to OutputLimit
	// bytes. A writer given is used as it is: an *os.File becomes the child's
	// descriptor, another writer gets the bytes as they come, and Result keeps
	// none of that stream. The writer's first error closes its pipe and is
	// reported in Result.Err. For one writer shared by both streams, its
	// first error ends writes from both and closes both pipes. The child's
	// writes to closed pipes fail, and those streams are not counted in
	// Result.PipesCut.
	Stdout io.Writer
	Stderr io.Writer
	// Timeout bounds the child; 0 leaves only ctx to bound it.
	Timeout time.Duration
	// OutputLimit is the bytes kept of each captured stream; 0 is
	// DefaultOutputLimit and a negative value is refused. A child that writes
	// more is stopped, unless it already ended (its exit then stands), and
	// Result says Overflow.
	OutputLimit int
	Group       Group
	// ExtraFiles are given to the child as its descriptors from 3 on. Windows
	// has none: a start with ExtraFiles fails there.
	ExtraFiles []*os.File
}

// Result is what a run left: facts, not their reading. Whether an exit that
// left its pipes open or a timeout counts as a failure is the caller's policy.
type Result struct {
	// Code is the exit code, or -1 when the child did not exit by itself
	// (not started, or ended by a signal).
	Code int
	// Signaled says a signal ended the child, Signal which one (never on
	// Windows).
	Signaled bool
	Signal   int
	// TimedOut says the child was stopped because its Timeout or ctx's
	// deadline passed before it ended; a deadline that passes after the child
	// ended, while its pipes are waited for, is none.
	TimedOut bool
	// Stopped says a stop (the caller's cancel, Timeout or ctx's deadline, or
	// an overflow) reached the child, whatever the child did then: a child
	// that catches SIGTERM and exits 0 is stopped all the same. A stop that
	// came after the child ended by itself reached nothing and is none; one
	// that came as it exited, before it was reaped, counts as reaching it.
	// TimedOut and Overflow say why a stop came: TimedOut always comes with
	// Stopped, Overflow unless the child had already ended. It means the same
	// on Windows, where a stop is TerminateProcess.
	Stopped bool
	// NotStarted says no child ran: the request was refused or the start
	// failed; Err says why.
	NotStarted bool
	// PipesCut says the child had ended, by itself or by a stop, but something
	// still held its output pipes when the wait for them ran out, so they were
	// closed and the output may be short.
	PipesCut bool
	// StdinCut says the child had ended, by itself or by a stop, but the copy
	// of a Stdin that is not a file had not ended when the wait for the pipes
	// ran out (something still held the child's stdin without reading it all),
	// so its pipe was closed and the child may have read less than Stdin had.
	// The copy and the output pipes share that one wait; PipesCut is about the
	// output pipes only.
	StdinCut bool
	// Overflow says a captured stream passed OutputLimit; the stream holds its
	// first OutputLimit bytes, and the child was stopped unless it had already
	// ended (then Code is its exit).
	Overflow bool
	Elapsed  time.Duration
	// Stdout and Stderr are the captured streams; empty for a stream the
	// request gave a writer.
	Stdout string
	Stderr string
	// Err is the error that is not an exit: the refusal or the start's error
	// (errors.Is(Err, ErrNotFound) for a missing program, ctx's error for a ctx
	// done before the start), or the first error of a writer the request gave,
	// or else the Read error that ended the copy of Stdin.
	Err error
}

// Runner runs a child to its end.
type Runner interface {
	Run(ctx context.Context, req Request) Result
}

// Opener starts a child and keeps its stdin and stdout open to talk with it.
type Opener interface {
	Open(ctx context.Context, req Request) (*Pipe, error)
}

// Finder resolves a program on PATH as a Runner would start it.
type Finder interface {
	LookPath(name string) (string, error)
}

// The refusals of Check, and the error of a program PATH does not have.
var (
	ErrNoName      = errors.New("proc: the request names no program")
	ErrNoDir       = errors.New("proc: the request has no working directory")
	ErrRelativeDir = errors.New("proc: the working directory is not absolute")
	ErrLimit       = errors.New("proc: the output limit is negative")
	ErrGroup       = errors.New("proc: the process group is unknown or not supported here")
	ErrNotFound    = exec.ErrNotFound
)

// Check is nil for a request a Runner may start, or the refusal. Every Runner
// refuses what Check refuses, before it starts anything.
func (r Request) Check() error {
	switch {
	case r.Name == "":
		return ErrNoName
	case r.Dir == "":
		return ErrNoDir
	case r.Dir != DirInherit && !filepath.IsAbs(r.Dir):
		return ErrRelativeDir
	case r.OutputLimit < 0:
		return ErrLimit
	case !groupSupported(r.Group):
		return ErrGroup
	}
	return nil
}

// Limit is the bytes a Runner keeps of each captured stream: OutputLimit, or
// DefaultOutputLimit for 0. It is for Runner implementations.
func (r Request) Limit() int {
	if r.OutputLimit == 0 {
		return DefaultOutputLimit
	}
	return r.OutputLimit
}

// Environ is the environment the child gets, for Runner implementations: Env
// with PWD set to Dir as given when Dir is a path (an entry PWD in Env is
// dropped, so a program that trusts PWD agrees with its real directory; on
// Unix, an absolute Dir replaces any PWD in Env with the path exactly as
// supplied), and Env as it is for
// DirInherit, whose PWD is the caller's to give. Windows, where PWD has no
// meaning (os/exec sets none there), gets Env as it is. os/exec does not
// correct a stale PWD in an explicit Env, which is why Environ replaces it.
// It is never nil, so os/exec does not read it as the caller's environment.
func (r Request) Environ() []string {
	env := make([]string, 0, len(r.Env)+1)
	if r.Dir == DirInherit || runtime.GOOS == "windows" {
		return append(env, r.Env...)
	}
	for _, entry := range r.Env {
		if !strings.HasPrefix(entry, "PWD=") {
			env = append(env, entry)
		}
	}
	return append(env, "PWD="+r.Dir)
}

// FilterEnv is env (in os.Environ's form) with the entries whose name keep
// refuses left out: the way to inherit, since Request.Env is always the whole
// environment.
func FilterEnv(env []string, keep func(name string) bool) []string {
	out := make([]string, 0, len(env))
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		if keep(name) {
			out = append(out, entry)
		}
	}
	return out
}

// notStarted is the result of a run that started no child.
func notStarted(err error) Result {
	return Result{Code: -1, NotStarted: true, Err: err}
}
