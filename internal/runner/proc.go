package runner

import (
	"context"

	"github.com/webkaz-labs/kagikae/internal/extern/proc"
	"github.com/webkaz-labs/kagikae/internal/l10n"
)

// This file is kae's policy over extern's proc for the call sites that have
// moved onto proc.Runner (docs/ROADMAP.md § Shared subprocess library
// (extern)): the request they build, the runner production hands them, and how
// they read its Result.

// ErrInheritedDir refuses a proc request for proc.DirInherit: kae names every
// child's working directory and inherits none.
var ErrInheritedDir = l10n.Errorf("the subprocess request inherits kae's working directory")

// ErrIncompleteOutput is RunProc's error for a child whose captured output or
// input was cut short: past the output limit, or pipes still held when the
// wait for them ran out.
var ErrIncompleteOutput = l10n.Errorf("the subprocess output or input was cut short")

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
// behind kae's policy. It refuses what CheckProc refuses and, as Local, gives
// the child PWD=Dir whatever Env says.
type ProcLocal struct{}

var _ proc.Runner = ProcLocal{}

// Run runs req to its end through proc.Local.
func (ProcLocal) Run(ctx context.Context, req proc.Request) proc.Result {
	if err := CheckProc(req); err != nil {
		return proc.Result{Code: -1, NotStarted: true, Err: err}
	}
	req.Env = withPWD(req.Env, req.Dir)
	return proc.Local{}.Run(ctx, req)
}

// RunProc runs req through r and answers in Run's (stdout, stderr, code) form,
// so a moved call site reads its result as before:
//
//   - Err set (a refusal, a start that failed, proc.ErrNotFound among them, a
//     ctx done before the start, a failed stdin read): code 1, Err as stderr.
//   - Output or input cut short (Overflow, PipesCut, StdinCut): code 1,
//     ErrIncompleteOutput as stderr. A truncated stdout must not read as a
//     whole one, nor a child that may have read part of its input as done.
//   - Otherwise Code with the captured streams; a child ended by a signal, a
//     stop or a timeout has Code -1, as Local's.
func RunProc(ctx context.Context, r proc.Runner, req proc.Request) (stdout, stderr string, code int) {
	return procAnswer(r.Run(ctx, req))
}

func procAnswer(res proc.Result) (string, string, int) {
	switch {
	case res.Err != nil:
		return res.Stdout, res.Err.Error(), 1
	case res.Overflow, res.PipesCut, res.StdinCut:
		return res.Stdout, ErrIncompleteOutput.Error(), 1
	}
	return res.Stdout, res.Stderr, res.Code
}
