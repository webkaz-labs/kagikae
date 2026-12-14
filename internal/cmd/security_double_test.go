package cmd

import (
	"context"
	"fmt"
	"sync"

	"github.com/webkaz-labs/kagikae/internal/extern/proc"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/testutil/runnertest"
)

// securityFake answers every call of Env.Proc with one reply and keeps the last
// call's argv and stdin and every argv, so a test asserts what kae asked of
// security. It is the proc.Runner of the calls a moved call site makes, as
// runnertest.Fake is for runner.Run. A call that is not security in
// runner.SystemDir is a failure of the test: kae runs only that program through
// Env.Proc.
type securityFake struct {
	Stdout string
	Stderr string
	Code   int

	// The last call.
	Name  string
	Args  []string
	Stdin string

	mu    sync.Mutex
	calls [][]string
}

func (f *securityFake) Run(_ context.Context, req proc.Request) proc.Result {
	if req.Name != "security" || req.Dir != runner.SystemDir {
		panic(fmt.Sprintf("kae test: securityFake answered %q in %q, want security in %q", req.Name, req.Dir, runner.SystemDir))
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Name = req.Name
	f.Args = append([]string(nil), req.Args...)
	f.Stdin = runnertest.StdinText(runner.Request{Stdin: req.Stdin})
	f.calls = append(f.calls, append([]string{req.Name}, req.Args...))
	return proc.Result{Stdout: f.Stdout, Stderr: f.Stderr, Code: f.Code}
}
