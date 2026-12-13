package runner

import (
	"errors"
	"strings"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/extern/proc"
)

// ProcFailure's reading of each fact of a proc.Result: nil for an exit the
// caller reads, else an error errors.Is reaches.
func TestProcFailureReadsEachFact(t *testing.T) {
	for _, tc := range []struct {
		name string
		res  proc.Result
		want error // nil: an exit to read
		// stderr is text the error must carry.
		stderr string
	}{
		{name: "exit", res: proc.Result{Code: 3, Stdout: "out", Stderr: "err"}},
		{name: "missing program", res: proc.Result{Code: -1, NotStarted: true, Err: proc.ErrNotFound}, want: proc.ErrNotFound},
		{name: "inherited dir", res: proc.Result{Code: -1, NotStarted: true, Err: ErrInheritedDir}, want: ErrInheritedDir},
		{name: "signaled", res: proc.Result{Code: -1, Signaled: true, Signal: 9, Stderr: "err"}, want: ErrStopped},
		{name: "timed out", res: proc.Result{Code: -1, Signaled: true, Signal: 9, Stopped: true, TimedOut: true}, want: ErrStopped},
		{name: "overflow after a clean exit", res: proc.Result{Overflow: true, Stdout: "trunc"}, want: ErrIncompleteOutput},
		{
			name: "pipes cut keep stderr", res: proc.Result{Code: 44, PipesCut: true, Stderr: "could not be found\n"},
			want: ErrIncompleteOutput, stderr: "could not be found",
		},
		{name: "stdin cut", res: proc.Result{StdinCut: true}, want: ErrIncompleteOutput},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := ProcFailure(tc.res)
			if tc.want == nil {
				if err != nil {
					t.Fatalf("ProcFailure = %v, want nil", err)
				}
				return
			}
			if !errors.Is(err, tc.want) || !strings.Contains(err.Error(), tc.stderr) {
				t.Errorf("ProcFailure = %v, want %v carrying %q", err, tc.want, tc.stderr)
			}
		})
	}
}
