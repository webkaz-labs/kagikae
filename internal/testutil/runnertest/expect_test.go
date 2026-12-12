package runnertest

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/runner"
)

// recordingTB keeps what Expect reports, and runs cleanups on demand.
type recordingTB struct {
	testing.TB
	errors   []string
	cleanups []func()
}

func (r *recordingTB) Helper()           {}
func (r *recordingTB) Cleanup(fn func()) { r.cleanups = append(r.cleanups, fn) }
func (r *recordingTB) Errorf(format string, args ...any) {
	r.errors = append(r.errors, fmt.Sprintf(format, args...))
}

func (r *recordingTB) end() {
	for _, fn := range r.cleanups {
		fn()
	}
}

// Expect reports each deviation from the expected calls, and never the value of
// an argument or an environment entry, either of which may be a secret.
func TestExpectReportsEachDeviation(t *testing.T) {
	ctx := context.Background()
	repo, elsewhere := t.TempDir(), t.TempDir()
	const secret = "secret-value"
	call := Call{Name: "git", Args: []string{"status", secret}, Dir: repo, Env: []string{"TOKEN=" + secret}}
	request := func(dir string, env ...string) runner.Request {
		return runner.Request{Name: "git", Args: []string{"status", secret}, Dir: dir, Env: env}
	}
	for _, tc := range []struct {
		name string
		run  func(f *Expect)
		// reports counts the test errors: a call that differs from the next
		// expected one is one, and leaves that call unused, a second.
		reports int
	}{
		{name: "matching call", run: func(f *Expect) { f.Run(ctx, request(repo, "A=1", "TOKEN="+secret)) }, reports: 0},
		{name: "other dir", run: func(f *Expect) { f.Run(ctx, request(elsewhere, "TOKEN="+secret)) }, reports: 2},
		{name: "other env", run: func(f *Expect) { f.Run(ctx, request(repo, "TOKEN=other")) }, reports: 2},
		{name: "unused", run: func(*Expect) {}, reports: 1},
		{name: "after the last", run: func(f *Expect) {
			f.Run(ctx, request(repo, "TOKEN="+secret))
			f.Run(ctx, request(repo, "TOKEN="+secret))
		}, reports: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tb := &recordingTB{TB: t}
			tc.run(NewExpect(tb, call))
			tb.end()
			if len(tb.errors) != tc.reports {
				t.Errorf("reports %q, want %d", tb.errors, tc.reports)
			}
			for _, report := range tb.errors {
				if strings.Contains(report, secret) {
					t.Errorf("report %q prints a value", report)
				}
			}
		})
	}
}

// A mismatch names the environment key, not its value.
func TestExpectKeepsEnvironmentValuesOutOfReports(t *testing.T) {
	want := Call{Name: "gh", Dir: "/", Env: []string{"GH_TOKEN=secret-value"}}
	why := mismatch(want, runner.Request{Name: "gh", Dir: "/"}, "")
	if !strings.Contains(why, "GH_TOKEN") || strings.Contains(why, "secret-value") {
		t.Errorf("mismatch = %q, want the key and not the value", why)
	}
}
