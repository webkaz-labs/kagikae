package runner_test

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/extern/proc"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/testutil/runnertest"
)

// procRow is one proc request that runner.ProcLocal and the fake behind
// runnertest.Proc answer alike. call is what the fake is told the program does;
// a refused row has none, since no program runs.
type procRow struct {
	name  string
	req   func(t *testing.T) proc.Request
	call  *runnertest.Call
	check func(t *testing.T, res proc.Result)
}

func procRows() []procRow {
	sh := func(dir, script string) proc.Request {
		return proc.Request{Name: "/bin/sh", Args: []string{"-c", script}, Dir: dir, Env: runner.Environ()}
	}
	notStarted := func(want error) func(*testing.T, proc.Result) {
		return func(t *testing.T, res proc.Result) {
			if !res.NotStarted || res.Code != -1 || !errors.Is(res.Err, want) {
				t.Errorf("result %+v, want NotStarted with %v", res, want)
			}
		}
	}
	// A bare name, so the start looks it up on PATH and fails with ErrNotFound.
	const missing = "kae-conformance-no-such-program"
	return []procRow{
		{name: "empty dir", req: func(*testing.T) proc.Request { return sh("", "exit 0") }, check: notStarted(proc.ErrNoDir)},
		{name: "relative dir", req: func(*testing.T) proc.Request { return sh("relative", "exit 0") }, check: notStarted(proc.ErrRelativeDir)},
		{name: "inherited dir", req: func(*testing.T) proc.Request { return sh(proc.DirInherit, "exit 0") }, check: notStarted(runner.ErrInheritedDir)},
		{
			name: "missing dir",
			req:  func(t *testing.T) proc.Request { return sh(filepath.Join(t.TempDir(), "gone"), "exit 0") },
			check: func(t *testing.T, res proc.Result) {
				if !res.NotStarted || res.Code != -1 || res.Err == nil {
					t.Errorf("result %+v, want NotStarted with the start's error", res)
				}
			},
		},
		{
			name: "exit code",
			req:  func(*testing.T) proc.Request { return sh(runner.SystemDir, "printf out; printf err >&2; exit 3") },
			call: &runnertest.Call{
				Name: "/bin/sh", Args: []string{"-c", "printf out; printf err >&2; exit 3"}, Dir: runner.SystemDir,
				Reply: runnertest.Reply{Stdout: "out", Stderr: "err", Code: 3},
			},
			check: func(t *testing.T, res proc.Result) {
				if res.NotStarted || res.Err != nil || res.Code != 3 || res.Stdout != "out" || res.Stderr != "err" {
					t.Errorf("result %+v, want exit 3 with both streams", res)
				}
			},
		},
		{
			name: "stdin delivery",
			req: func(*testing.T) proc.Request {
				return proc.Request{Name: "/bin/cat", Dir: runner.SystemDir, Env: runner.Environ(), Stdin: strings.NewReader("input\n")}
			},
			call: &runnertest.Call{Name: "/bin/cat", Dir: runner.SystemDir, Stdin: "input\n", Reply: runnertest.Reply{Stdout: "input\n"}},
			check: func(t *testing.T, res proc.Result) {
				if res.Code != 0 || res.Stdout != "input\n" {
					t.Errorf("result %+v, want stdin echoed", res)
				}
			},
		},
		{
			name:  "missing program",
			req:   func(*testing.T) proc.Request { return runner.ProcCommand(runner.SystemDir, missing) },
			call:  &runnertest.Call{Name: missing, Dir: runner.SystemDir, Reply: runnertest.Reply{StartErr: proc.ErrNotFound}},
			check: notStarted(proc.ErrNotFound),
		},
		{
			// The child gets exactly Env and PWD=Dir: nothing of kae's own
			// environment.
			name: "full env",
			req: func(t *testing.T) proc.Request {
				t.Setenv("KAE_CONFORMANCE_AMBIENT", "leaked")
				return proc.Request{Name: "/usr/bin/env", Dir: runner.SystemDir, Env: []string{"KAE_CONFORMANCE=1"}}
			},
			call: &runnertest.Call{
				Name: "/usr/bin/env", Dir: runner.SystemDir, Env: []string{"KAE_CONFORMANCE=1"},
				Reply: runnertest.Reply{Stdout: "KAE_CONFORMANCE=1\nPWD=/\n"},
			},
			check: func(t *testing.T, res proc.Result) {
				if res.Code != 0 || res.Stdout != "KAE_CONFORMANCE=1\nPWD=/\n" {
					t.Errorf("result %+v, want only the request's environment", res)
				}
			},
		},
	}
}

// TestProcRunnerConformance applies the table to kae's proc runner and to the
// fake a moved call site's tests use.
func TestProcRunnerConformance(t *testing.T) {
	runners := []struct {
		kind string
		new  func(t *testing.T, row procRow) proc.Runner
	}{
		{"ProcLocal", func(*testing.T, procRow) proc.Runner { return runner.ProcLocal{} }},
		{"Proc(Expect)", func(t *testing.T, row procRow) proc.Runner {
			if row.call == nil {
				return runnertest.Proc(runnertest.NewExpect(t))
			}
			return runnertest.Proc(runnertest.NewExpect(t, *row.call))
		}},
	}
	for _, r := range runners {
		for _, row := range procRows() {
			t.Run(r.kind+"/"+row.name, func(t *testing.T) {
				req := row.req(t)
				row.check(t, r.new(t, row).Run(context.Background(), req))
			})
		}
	}
}
