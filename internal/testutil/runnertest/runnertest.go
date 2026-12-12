// Package runnertest provides the shared runner.Runner test double used by every
// package that stubs subprocess output (cmd, adapter, keychain, secret). Tests
// needing stateful command simulation define their own fakes instead.
package runnertest

import (
	"context"
	"io"

	"github.com/webkaz-labs/kagikae/internal/runner"
)

// Fake is a canned-response runner.Runner. It records the last invocation.
//
// **When the argv is part of the contract, assert Args — not only the reply.** A
// test that fabricates a subprocess's output is, by construction, blind to what
// was asked: it will keep passing after a flag is dropped from the command,
// because the fake answers the same either way. This shipped: removing
// `--show-prefix` from `ensureGitExcluded`'s `git rev-parse` left every stubbed
// case green (internal/cmd/fragment_test.go). Two habits follow — check Args
// whenever a flag or subcommand carries meaning, and put any accompanying
// real-tool case where the value under test is **non-empty**, since a case that
// exercises the empty value cannot tell a missing flag from a present one.
//
// Fake checks no Dir or Env.
type Fake struct {
	Stdout string
	Stderr string
	Code   int

	Name  string
	Args  []string
	Stdin string
}

func (f *Fake) Run(_ context.Context, req runner.Request) runner.Result {
	f.Name = req.Name
	f.Args = append([]string(nil), req.Args...)
	if req.Stdin != nil {
		f.Stdin = StdinText(req)
	}
	return runner.Result{Stdout: f.Stdout, Stderr: f.Stderr, Code: f.Code}
}

// Answer adapts a fake written as (stdout, stderr, code) answers to a name and
// arguments — the shape before runner.Request — to runner.Runner: a request
// with Stdin goes to input with the stdin read whole, any other to run. A nil
// input sends every request to run.
func Answer(ctx context.Context, req runner.Request,
	run func(ctx context.Context, name string, args ...string) (string, string, int),
	input func(ctx context.Context, stdin, name string, args ...string) (string, string, int),
) runner.Result {
	var stdout, stderr string
	var code int
	if req.Stdin != nil && input != nil {
		stdout, stderr, code = input(ctx, StdinText(req), req.Name, req.Args...)
	} else {
		stdout, stderr, code = run(ctx, req.Name, req.Args...)
	}
	return runner.Result{Stdout: stdout, Stderr: stderr, Code: code}
}

// StdinText is the request's Stdin read whole, "" for none.
func StdinText(req runner.Request) string {
	if req.Stdin == nil {
		return ""
	}
	data, err := io.ReadAll(req.Stdin)
	if err != nil {
		panic("runnertest: reading the request's stdin: " + err.Error())
	}
	return string(data)
}
