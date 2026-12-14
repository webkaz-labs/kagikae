package runnertest

import (
	"context"
	"fmt"
	"sync"

	"github.com/webkaz-labs/kagikae/internal/extern/proc"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

// SecurityFake is the proc.Runner double of a call site moved onto proc.Runner
// that asks macOS's security CLI: it answers every call with one reply and keeps
// the last call's argv and stdin and every argv, so a test asserts what kae asked.
// A test whose security calls depend on earlier ones writes a stateful double
// (AnswerProc); one that names every call uses Expect. A call that is not
// security in runner.SystemDir panics, as that is the only program such a call
// site runs and the only directory it gives.
type SecurityFake struct {
	Stdout string
	Stderr string
	Code   int

	// The last call.
	Name  string
	Args  []string
	Stdin string

	mu sync.Mutex
	// Calls is every call's name followed by its arguments, in order. Read it
	// when no call is running.
	Calls [][]string
}

var _ proc.Runner = (*SecurityFake)(nil)

// Run records req and answers it with f's reply.
func (f *SecurityFake) Run(_ context.Context, req proc.Request) proc.Result {
	if req.Name != "security" || req.Dir != runner.SystemDir {
		panic(fmt.Sprintf("runnertest: SecurityFake answered %q in %q, want security in %q", req.Name, req.Dir, runner.SystemDir))
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Name = req.Name
	f.Args = append([]string(nil), req.Args...)
	f.Stdin = stdinText(req.Stdin)
	f.Calls = append(f.Calls, append([]string{req.Name}, req.Args...))
	return proc.Result{Stdout: f.Stdout, Stderr: f.Stderr, Code: f.Code}
}
