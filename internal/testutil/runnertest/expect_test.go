package runnertest

import (
	"context"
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

func (r *recordingTB) Helper()                        {}
func (r *recordingTB) Cleanup(fn func())              { r.cleanups = append(r.cleanups, fn) }
func (r *recordingTB) Errorf(format string, _ ...any) { r.errors = append(r.errors, format) }
func (r *recordingTB) end() {
	for _, fn := range r.cleanups {
		fn()
	}
}

// Expect reports a call that differs from the next expected one (which then
// stays unused, a second report), one after the last, and one left unused.
func TestExpectReportsEachDeviation(t *testing.T) {
	ctx := context.Background()
	call := Call{Name: "git", Args: []string{"status"}, Dir: "/repo", Env: []string{"TOKEN=secret-value"}}
	reports := map[string]int{"other dir": 2, "other env": 2, "unused": 1, "after the last": 1}
	for name, run := range map[string]func(f *Expect){
		"other dir": func(f *Expect) {
			f.Run(ctx, runner.Request{Name: "git", Args: []string{"status"}, Dir: "/elsewhere", Env: []string{"TOKEN=secret-value"}})
		},
		"other env": func(f *Expect) {
			f.Run(ctx, runner.Request{Name: "git", Args: []string{"status"}, Dir: "/repo", Env: []string{"TOKEN=other"}})
		},
		"unused": func(*Expect) {},
		"after the last": func(f *Expect) {
			req := runner.Request{Name: "git", Args: []string{"status"}, Dir: "/repo", Env: []string{"TOKEN=secret-value"}}
			f.Run(ctx, req)
			f.Run(ctx, req)
		},
	} {
		tb := &recordingTB{TB: t}
		run(NewExpect(tb, call))
		tb.end()
		if len(tb.errors) != reports[name] {
			t.Errorf("%s: %d reports, want %d", name, len(tb.errors), reports[name])
		}
	}
	tb := &recordingTB{TB: t}
	f := NewExpect(tb, call)
	if res := f.Run(ctx, runner.Request{Name: "git", Args: []string{"status"}, Dir: "/repo", Env: []string{"A=1", "TOKEN=secret-value"}}); res.Code != 0 || res.NotStarted {
		t.Errorf("matching call: %+v", res)
	}
	tb.end()
	if len(tb.errors) != 0 {
		t.Errorf("matching call reported %q", tb.errors)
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
