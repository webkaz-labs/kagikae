package runnertest

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/runner"
)

// ErrUnexpected is the Err of a Result for a call Expect did not expect next.
var ErrUnexpected = errors.New("runnertest: unexpected call")

// Call is one call Expect expects, and its answer.
type Call struct {
	Name string
	Args []string
	// Dir must equal the request's; every request carries one.
	Dir string
	// Env lists entries the request's whole environment must contain; the
	// rest of it is not compared.
	Env []string
	// Stdin is the input the request must deliver, read whole; "" for none.
	Stdin string
	Reply Reply
}

// Reply is what the program does.
type Reply struct {
	Stdout string
	Stderr string
	Code   int
	// StartErr, when set, is the start's error: the program does not run and
	// the Result is NotStarted, as Local's for a missing program.
	StartErr error
}

// Expect is a runner.Runner that answers the calls given to NewExpect in that
// order. It refuses as Local does, without taking a call: what Check refuses,
// and a Dir that does not exist (Local's start cannot enter it). A call other
// than the next expected one, a call after the last, and a call left unused
// when the test ends are errors of the test.
type Expect struct {
	t     testing.TB
	mu    sync.Mutex
	calls []Call
	next  int
}

var _ runner.Runner = (*Expect)(nil)

// NewExpect is an Expect for calls; t's cleanup reports the unused ones.
func NewExpect(t testing.TB, calls ...Call) *Expect {
	t.Helper()
	f := &Expect{t: t, calls: calls}
	t.Cleanup(func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		for _, c := range f.calls[f.next:] {
			f.t.Errorf("runnertest: expected call not made: %s", describe(c.Name, c.Args, c.Dir))
		}
	})
	return f
}

// Run answers req from the next expected call.
func (f *Expect) Run(ctx context.Context, req runner.Request) runner.Result {
	if err := req.Check(); err != nil {
		return runner.NotStartedResult(err)
	}
	if _, err := os.Stat(req.Dir); err != nil {
		return runner.NotStartedResult(err)
	}
	if err := ctx.Err(); err != nil {
		return runner.NotStartedResult(err) // Local's start fails on a done ctx
	}
	stdin := StdinText(req)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.next >= len(f.calls) {
		f.t.Errorf("runnertest: unexpected call %s after the last expected one", describe(req.Name, req.Args, req.Dir))
		return runner.NotStartedResult(ErrUnexpected)
	}
	want := f.calls[f.next]
	if why := mismatch(want, req, stdin); why != "" {
		f.t.Errorf("runnertest: call %d is %s, want %s: %s", f.next+1,
			describe(req.Name, req.Args, req.Dir), describe(want.Name, want.Args, want.Dir), why)
		return runner.NotStartedResult(ErrUnexpected)
	}
	f.next++
	if want.Reply.StartErr != nil {
		return runner.NotStartedResult(want.Reply.StartErr)
	}
	return runner.Result{Stdout: want.Reply.Stdout, Stderr: want.Reply.Stderr, Code: want.Reply.Code}
}

// mismatch says how req differs from want, "" when it does not. An
// environment entry is named by its key only: its value may be a secret.
func mismatch(want Call, req runner.Request, stdin string) string {
	switch {
	case req.Name != want.Name:
		return "another program"
	case !slices.Equal(req.Args, want.Args):
		return "other arguments"
	case req.Dir != want.Dir:
		return "another working directory"
	case stdin != want.Stdin:
		return "other stdin"
	}
	for _, entry := range want.Env {
		if !slices.Contains(req.Env, entry) {
			key, _, _ := strings.Cut(entry, "=")
			return "environment lacks the expected " + key
		}
	}
	return ""
}

// describe names a call by its program, how many arguments it has and its
// directory; an argument's value may be a secret, so it is not printed.
func describe(name string, args []string, dir string) string {
	return fmt.Sprintf("%q with %d argument(s) in %q", name, len(args), dir)
}
