// Package runnertest provides the shared test doubles of subprocess calls used
// by every package that stubs them (cmd, adapter, artifact, keychain, secret):
// the runner.Runner doubles Expect, Fake and Answer, and for a call site moved
// onto proc.Runner Proc (a runner.Runner double with the proc.Runner face),
// SecurityFake (one canned reply for security) and AnswerProc (a stateful
// simulator written as answers). Tests needing stateful command simulation
// define their own simulators and adapt them with Answer or AnswerProc.
package runnertest

import (
	"context"
	"io"
	"os"

	"github.com/webkaz-labs/kagikae/internal/extern/proc"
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
// Fake records Dir but checks no Dir or Env; a test asserts Dir itself. It is
// kept until K7 (docs/ROADMAP.md § Shared subprocess library (extern)); a new
// test uses Expect.
type Fake struct {
	Stdout string
	Stderr string
	Code   int

	Name  string
	Args  []string
	Dir   string
	Stdin string
}

func (f *Fake) Run(_ context.Context, req runner.Request) runner.Result {
	f.Name = req.Name
	f.Dir = req.Dir
	f.Args = append([]string(nil), req.Args...)
	if req.Stdin != nil {
		f.Stdin = StdinText(req)
	}
	return runner.Result{Stdout: f.Stdout, Stderr: f.Stderr, Code: f.Code}
}

// Answer runs a fake that answers a name and arguments with (stdout, stderr,
// code) as a runner.Runner: a request with Stdin goes to input with the stdin
// read whole, any other to run. A nil input sends every request to run. It
// checks no Dir or Env and is kept until K7, as Fake is; a new test uses Expect.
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

// AnswerProc is Answer for a double that is a proc.Runner, as a call site moved
// onto proc.Runner sees it: it refuses what Proc refuses (a request that
// runner.CheckProc refuses, or one with a field the doubles cannot act on)
// before run or input is asked, and checks no Env. A new test uses Expect.
func AnswerProc(ctx context.Context, req proc.Request,
	run func(ctx context.Context, name string, args ...string) (string, string, int),
	input func(ctx context.Context, stdin, name string, args ...string) (string, string, int),
) proc.Result {
	if err := refusal(req); err != nil {
		return proc.Result{Code: -1, NotStarted: true, Err: err}
	}
	var stdout, stderr string
	var code int
	if req.Stdin != nil && input != nil {
		stdout, stderr, code = input(ctx, stdinText(req.Stdin), req.Name, req.Args...)
	} else {
		stdout, stderr, code = run(ctx, req.Name, req.Args...)
	}
	return proc.Result{Stdout: stdout, Stderr: stderr, Code: code}
}

// Added is the entries of env that kae's own environment (os.Environ) lacks,
// in env's order: what runner.Environ added to or replaced in it. An entry that
// sets a key to the value kae already has is not seen.
func Added(env []string) []string {
	own := map[string]bool{}
	for _, entry := range os.Environ() {
		own[entry] = true
	}
	var added []string
	for _, entry := range env {
		if !own[entry] {
			added = append(added, entry)
		}
	}
	return added
}

// StdinText is the request's Stdin read whole, "" for none.
func StdinText(req runner.Request) string { return stdinText(req.Stdin) }

// stdinText is r read whole, "" for none.
func stdinText(r io.Reader) string {
	if r == nil {
		return ""
	}
	data, err := io.ReadAll(r)
	if err != nil {
		panic("runnertest: reading the request's stdin: " + err.Error())
	}
	return string(data)
}
