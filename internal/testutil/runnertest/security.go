package runnertest

import (
	"context"
	"fmt"
	"sync"

	"github.com/webkaz-labs/kagikae/internal/extern/proc"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

// SecurityFake is the proc.Runner double of a call site moved onto proc.Runner
// that asks macOS's security CLI: it answers every call with one reply and
// records every call, so a test asserts what kae asked. A test whose security
// calls depend on earlier ones writes a stateful double (AnswerProc); one that
// names every call uses Expect. It refuses a request that runner.CheckProc or
// Proc refuses, and panics on a call that is not security in runner.SystemDir:
// keychain and secret's OS-store backend give that directory, so a call that
// differs is a call site the double was not written for.
type SecurityFake struct {
	Stdout string
	Stderr string
	Code   int

	// Stdin is the last call's stdin, read whole.
	Stdin string

	mu sync.Mutex
	// Calls is every call's name followed by its arguments, in order. Read it
	// when no call is running.
	Calls [][]string
}

// Args is the last call's arguments, nil before the first call.
func (f *SecurityFake) Args() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.Calls) == 0 {
		return nil
	}
	return f.Calls[len(f.Calls)-1][1:]
}

var _ proc.Runner = (*SecurityFake)(nil)

// Run records req and answers it with f's reply.
func (f *SecurityFake) Run(_ context.Context, req proc.Request) proc.Result {
	if err := refusal(req); err != nil {
		return proc.Result{Code: -1, NotStarted: true, Err: err}
	}
	if req.Name != "security" || req.Dir != runner.SystemDir {
		panic(fmt.Sprintf("runnertest: SecurityFake answered %q in %q, want security in %q", req.Name, req.Dir, runner.SystemDir))
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Stdin = stdinText(req.Stdin)
	f.Calls = append(f.Calls, append([]string{req.Name}, req.Args...))
	return proc.Result{Stdout: f.Stdout, Stderr: f.Stderr, Code: f.Code}
}
