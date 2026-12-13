package runner

import (
	"testing"

	"github.com/webkaz-labs/kagikae/internal/extern/proc"
)

// RunProc's reading of each fact of a proc.Result that kae's own Local never
// produced, and of the ones it did, in Run's (stdout, stderr, code) form.
func TestProcAnswerReadsEachFact(t *testing.T) {
	for _, tc := range []struct {
		name       string
		res        proc.Result
		stderr     string
		code       int
		wantStdout string
	}{
		{"exit", proc.Result{Code: 3, Stdout: "out", Stderr: "err"}, "err", 3, "out"},
		{"missing program", proc.Result{Code: -1, NotStarted: true, Err: proc.ErrNotFound}, proc.ErrNotFound.Error(), 1, ""},
		{"signaled", proc.Result{Code: -1, Signaled: true, Signal: 9, Stopped: true, Stderr: "err"}, "err", -1, ""},
		{"timed out", proc.Result{Code: -1, Signaled: true, Signal: 9, Stopped: true, TimedOut: true}, "", -1, ""},
		{"overflow after a clean exit", proc.Result{Code: 0, Overflow: true, Stdout: "trunc"}, ErrIncompleteOutput.Error(), 1, "trunc"},
		{"pipes cut", proc.Result{Code: 0, PipesCut: true, Stdout: "part"}, ErrIncompleteOutput.Error(), 1, "part"},
		{"stdin cut", proc.Result{Code: 0, StdinCut: true}, ErrIncompleteOutput.Error(), 1, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stdout, stderr, code := procAnswer(tc.res)
			if stdout != tc.wantStdout || stderr != tc.stderr || code != tc.code {
				t.Errorf("procAnswer = (%q, %q, %d), want (%q, %q, %d)", stdout, stderr, code, tc.wantStdout, tc.stderr, tc.code)
			}
		})
	}
}
