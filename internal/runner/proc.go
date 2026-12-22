package runner

import (
	"context"

	"github.com/webkaz-labs/kagikae/internal/extern/proc"
	"github.com/webkaz-labs/kagikae/internal/l10n"
)

// This file is kae's policy over extern's proc for the call sites that have
// moved onto proc.Runner (docs/ROADMAP.md § Shared subprocess library
// (extern)): the request they build, the runner production hands them, and the
// failures they read from its Result.

// ErrInheritedDir refuses a proc request for proc.DirInherit: kae names every
// child's working directory and inherits none.
var ErrInheritedDir = l10n.Errorf("the subprocess request inherits kae's working directory")

// ErrIncompleteOutput is ProcFailure's error for a child whose captured output or
// input was cut short: past the output limit, or pipes still held when the
// wait for them ran out.
var ErrIncompleteOutput = l10n.Errorf("the subprocess output or input was cut short")

// ErrStopped is ProcFailure's error for a child that a signal, a stop or a
// timeout ended before it exited by itself.
var ErrStopped = l10n.Errorf("the subprocess was stopped before it exited")

// CheckProc is nil for a proc request kae starts, or the refusal: proc's
// Check, and ErrInheritedDir.
func CheckProc(req proc.Request) error {
	if err := req.Check(); err != nil {
		return err
	}
	if req.Dir == proc.DirInherit {
		return ErrInheritedDir
	}
	return nil
}

// ProcCommand is Command's proc.Request: name with args, run in dir with kae's
// whole environment and the null device as stdin.
func ProcCommand(dir, name string, args ...string) proc.Request {
	return proc.Request{Name: name, Args: args, Dir: dir, Env: Environ()}
}

// ProcLocal is the proc.Runner production hands a moved call site: proc.Local
// behind kae's policy. It refuses what CheckProc refuses and gives a request
// under WithProcessGroup a group of its own; proc.Local itself gives the child
// PWD=Dir whatever Env says.
type ProcLocal struct{}

var _ proc.Runner = ProcLocal{}

// Run runs req to its end through proc.Local.
func (ProcLocal) Run(ctx context.Context, req proc.Request) proc.Result {
	if err := CheckProc(req); err != nil {
		return proc.Result{Code: -1, NotStarted: true, Err: err}
	}
	if inProcessGroup(ctx) && req.Group == proc.GroupNone {
		req.Group = proc.GroupTerm
	}
	return proc.Local{}.Run(ctx, req)
}

// ProcFailure is nil for a run whose child exited by itself with its streams
// whole, whatever its exit code: the caller reads Code, Stdout and Stderr. It is
// otherwise why the run gives no exit to read, wrapped so errors.Is reaches it:
//
//   - Err (a refusal such as ErrInheritedDir, a start that failed with
//     proc.ErrNotFound among others, a ctx done before the start, a failed
//     stdin read), as it is.
//   - ErrIncompleteOutput for output or input cut short (Overflow, PipesCut,
//     StdinCut), with the captured stderr: a truncated stdout must not read as
//     a whole one, nor a child that may have read part of its input as done.
//   - ErrStopped for a child a signal, a stop or a timeout ended.
func ProcFailure(res proc.Result) error {
	switch {
	case res.Err != nil:
		return res.Err
	case res.Overflow, res.PipesCut, res.StdinCut:
		if stderr := Snippet(res.Stderr); stderr != "" {
			return l10n.Errorf("%w; its stderr: %s", ErrIncompleteOutput, stderr)
		}
		return ErrIncompleteOutput
	case res.Signaled, res.Stopped:
		return ErrStopped
	}
	return nil
}
