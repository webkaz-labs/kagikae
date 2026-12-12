package runner_test

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/testutil/runnertest"
)

// conformanceRow is one request every Runner answers alike. call is what the
// fake is told the program does; a refused row has none, since no program runs.
type conformanceRow struct {
	name  string
	req   func(t *testing.T) runner.Request
	call  *runnertest.Call
	check func(t *testing.T, res runner.Result)
}

func conformanceRows() []conformanceRow {
	sh := func(dir, script string) runner.Request {
		return runner.Request{Name: "/bin/sh", Args: []string{"-c", script}, Dir: dir, Env: runner.Environ()}
	}
	refused := func(want error) func(*testing.T, runner.Result) {
		return func(t *testing.T, res runner.Result) {
			if !res.NotStarted || res.Code != -1 || !errors.Is(res.Err, want) {
				t.Errorf("result %+v, want NotStarted with %v", res, want)
			}
		}
	}
	missing := filepath.Join(runner.SystemDir, "kae-conformance-no-such-program")
	return []conformanceRow{
		{
			name:  "empty dir",
			req:   func(*testing.T) runner.Request { return sh("", "exit 0") },
			check: refused(runner.ErrNoDir),
		},
		{
			name:  "relative dir",
			req:   func(*testing.T) runner.Request { return sh("relative", "exit 0") },
			check: refused(runner.ErrRelativeDir),
		},
		{
			// Local's start cannot enter it; no program runs.
			name: "missing dir",
			req: func(t *testing.T) runner.Request {
				return sh(filepath.Join(t.TempDir(), "gone"), "exit 0")
			},
			check: func(t *testing.T, res runner.Result) {
				if !res.NotStarted || res.Code != -1 || res.Err == nil {
					t.Errorf("result %+v, want NotStarted with the start's error", res)
				}
			},
		},
		{
			name: "exit code",
			req:  func(*testing.T) runner.Request { return sh(runner.SystemDir, "printf out; printf err >&2; exit 3") },
			call: &runnertest.Call{
				Name: "/bin/sh", Args: []string{"-c", "printf out; printf err >&2; exit 3"}, Dir: runner.SystemDir,
				Reply: runnertest.Reply{Stdout: "out", Stderr: "err", Code: 3},
			},
			check: func(t *testing.T, res runner.Result) {
				if res.NotStarted || res.Err != nil || res.Code != 3 || res.Stdout != "out" || res.Stderr != "err" {
					t.Errorf("result %+v, want exit 3 with both streams", res)
				}
			},
		},
		{
			name: "stdin delivery",
			req: func(*testing.T) runner.Request {
				req := runner.Request{Name: "/bin/cat", Dir: runner.SystemDir, Env: runner.Environ(), Stdin: strings.NewReader("input\n")}
				return req
			},
			call: &runnertest.Call{Name: "/bin/cat", Dir: runner.SystemDir, Stdin: "input\n", Reply: runnertest.Reply{Stdout: "input\n"}},
			check: func(t *testing.T, res runner.Result) {
				if res.Code != 0 || res.Stdout != "input\n" {
					t.Errorf("result %+v, want stdin echoed", res)
				}
			},
		},
		{
			name: "missing program",
			req: func(*testing.T) runner.Request {
				return runner.Request{Name: missing, Dir: runner.SystemDir, Env: runner.Environ()}
			},
			call: &runnertest.Call{Name: missing, Dir: runner.SystemDir, Reply: runnertest.Reply{StartErr: exec.ErrNotFound}},
			check: func(t *testing.T, res runner.Result) {
				if !res.NotStarted || res.Code != -1 || res.Err == nil {
					t.Errorf("result %+v, want NotStarted with the start's error", res)
				}
			},
		},
		{
			// The child gets exactly Env and PWD=Dir: nothing of kae's own
			// environment.
			name: "full env",
			req: func(t *testing.T) runner.Request {
				t.Setenv("KAE_CONFORMANCE_AMBIENT", "leaked")
				return runner.Request{Name: "/usr/bin/env", Dir: runner.SystemDir, Env: []string{"KAE_CONFORMANCE=1"}}
			},
			call: &runnertest.Call{
				Name: "/usr/bin/env", Dir: runner.SystemDir, Env: []string{"KAE_CONFORMANCE=1"},
				Reply: runnertest.Reply{Stdout: "KAE_CONFORMANCE=1\nPWD=/\n"},
			},
			check: func(t *testing.T, res runner.Result) {
				if res.Code != 0 || res.Stdout != "KAE_CONFORMANCE=1\nPWD=/\n" {
					t.Errorf("result %+v, want only the request's environment", res)
				}
			},
		},
	}
}

// TestRunnerConformance applies the table to the real runner and to the fake.
func TestRunnerConformance(t *testing.T) {
	runners := []struct {
		kind string
		new  func(t *testing.T, row conformanceRow) runner.Runner
	}{
		{"Local", func(*testing.T, conformanceRow) runner.Runner { return runner.Local{} }},
		{"Expect", func(t *testing.T, row conformanceRow) runner.Runner {
			if row.call == nil {
				return runnertest.NewExpect(t)
			}
			return runnertest.NewExpect(t, *row.call)
		}},
	}
	for _, r := range runners {
		for _, row := range conformanceRows() {
			t.Run(r.kind+"/"+row.name, func(t *testing.T) {
				req := row.req(t)
				row.check(t, r.new(t, row).Run(context.Background(), req))
			})
		}
	}
}
