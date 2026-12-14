package runnertest

import (
	"context"
	"errors"

	"github.com/webkaz-labs/kagikae/internal/extern/proc"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

// ErrUnmodeled is the Err of a Result for a proc request with a field the
// runner.Runner doubles cannot act on: an output writer, a Timeout, an
// OutputLimit, a process Group or ExtraFiles. TestProcAccountsForEveryRequestField
// fails when proc.Request gains a field Proc neither forwards nor refuses.
var ErrUnmodeled = errors.New("runnertest: the proc request uses a field the fake does not model")

// procFace is a runner.Runner with the face of a proc.Runner.
type procFace struct{ runner func() runner.Runner }

// Proc gives r, an Expect or any other runner.Runner double, the face of a
// proc.Runner, for a call site that has moved onto proc.Runner. It refuses as
// runner.ProcLocal does (runner.CheckProc), and ErrUnmodeled, before r sees
// the call; r gets the request's name, arguments, directory, environment and
// stdin. Its Result carries r's code, streams, NotStarted and Err.
func Proc(r runner.Runner) proc.Runner {
	return procFace{runner: func() runner.Runner { return r }}
}

// DefaultProc is Proc over runner.Default as it is at each call, so a test
// that installs a runner with runner.With, and a TestMain's guard, answer
// moved and unmoved call sites alike.
func DefaultProc() proc.Runner {
	return procFace{runner: func() runner.Runner { return runner.Default }}
}

// refusal is what Proc and AnswerProc refuse before a double sees req: what
// runner.CheckProc refuses, and a field the doubles cannot act on.
func refusal(req proc.Request) error {
	if err := runner.CheckProc(req); err != nil {
		return err
	}
	if req.Stdout != nil || req.Stderr != nil || req.Timeout != 0 || req.OutputLimit != 0 ||
		req.Group != proc.GroupNone || len(req.ExtraFiles) > 0 {
		return ErrUnmodeled
	}
	return nil
}

func (p procFace) Run(ctx context.Context, req proc.Request) proc.Result {
	if err := refusal(req); err != nil {
		return proc.Result{Code: -1, NotStarted: true, Err: err}
	}
	res := p.runner().Run(ctx, runner.Request{Name: req.Name, Args: req.Args, Dir: req.Dir, Env: req.Env, Stdin: req.Stdin})
	return proc.Result{Code: res.Code, NotStarted: res.NotStarted, Err: res.Err, Stdout: res.Stdout, Stderr: res.Stderr}
}
