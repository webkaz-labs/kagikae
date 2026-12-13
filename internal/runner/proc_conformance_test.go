package runner_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/extern/proc"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/testutil/runnertest"
)

// procRow is one request of kae's policy over proc that runner.ProcLocal and
// the double behind runnertest.Proc answer alike; proc's own refusals and
// streams are extern's contract, not repeated here. call is what the double is
// told the program does; a refused row has none, since no program runs.
type procRow struct {
	name  string
	req   proc.Request
	call  *runnertest.Call
	check func(t *testing.T, res proc.Result)
}

func procRows() []procRow {
	// A bare name, so the start looks it up on PATH and fails with ErrNotFound.
	const missing = "kae-conformance-no-such-program"
	// The program reads an argument, an environment entry and stdin, and
	// answers on both streams with an exit code. Its environment names a PATH
	// for cat rather than leave it to the shell's built-in default.
	const script = `printf "$1$KAE_CONFORMANCE"; cat; printf err >&2; exit 3`
	return []procRow{
		{
			// Both refuse kae's inherited directory before anything starts.
			name: "inherited dir",
			req:  runner.ProcCommand(proc.DirInherit, "/bin/sh", "-c", "exit 0"),
			check: func(t *testing.T, res proc.Result) {
				if !res.NotStarted || !errors.Is(res.Err, runner.ErrInheritedDir) {
					t.Errorf("result %+v, want NotStarted with ErrInheritedDir", res)
				}
			},
		},
		{
			// Both report a program PATH lacks as proc.ErrNotFound.
			name: "missing program",
			req:  runner.ProcCommand(runner.SystemDir, missing),
			call: &runnertest.Call{Name: missing, Dir: runner.SystemDir, Reply: runnertest.Reply{StartErr: proc.ErrNotFound}},
			check: func(t *testing.T, res proc.Result) {
				if !res.NotStarted || !errors.Is(res.Err, proc.ErrNotFound) {
					t.Errorf("result %+v, want NotStarted with ErrNotFound", res)
				}
			},
		},
		{
			// Both hand the program the request's name, arguments, directory,
			// environment and stdin, and give back its streams and exit code: the
			// real child reads them, the double checks them against call.
			name: "fields reach the program",
			req: proc.Request{
				Name: "/bin/sh", Args: []string{"-c", script, "sh", "arg-"}, Dir: runner.SystemDir,
				Env: []string{"KAE_CONFORMANCE=env-", "PATH=/usr/bin:/bin"}, Stdin: strings.NewReader("stdin"),
			},
			call: &runnertest.Call{
				Name: "/bin/sh", Args: []string{"-c", script, "sh", "arg-"}, Dir: runner.SystemDir,
				Env: []string{"KAE_CONFORMANCE=env-", "PATH=/usr/bin:/bin"}, Stdin: "stdin",
				Reply: runnertest.Reply{Stdout: "arg-env-stdin", Stderr: "err", Code: 3},
			},
			check: func(t *testing.T, res proc.Result) {
				if res.NotStarted || res.Err != nil || res.Code != 3 || res.Stdout != "arg-env-stdin" || res.Stderr != "err" {
					t.Errorf("result %+v, want exit 3 with arg-env-stdin and err", res)
				}
			},
		},
	}
}

// TestProcRunnerConformance applies the table to kae's proc runner and to the
// double a moved call site's tests use.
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
				row.check(t, r.new(t, row).Run(context.Background(), row.req))
			})
		}
	}
}

// ProcLocal's child gets exactly the request's environment and PWD=Dir,
// nothing of kae's own: the policy the double cannot show, since it runs
// nothing.
func TestProcLocalGivesExactlyTheEnvironmentAndPWD(t *testing.T) {
	t.Setenv("KAE_CONFORMANCE_AMBIENT", "leaked")
	res := runner.ProcLocal{}.Run(context.Background(), proc.Request{
		Name: "/usr/bin/env", Dir: runner.SystemDir, Env: []string{"KAE_CONFORMANCE=1", "PWD=/elsewhere"},
	})
	if res.Code != 0 || res.Stdout != "KAE_CONFORMANCE=1\nPWD=/\n" {
		t.Errorf("result %+v, want only the request's environment with PWD=/", res)
	}
}
