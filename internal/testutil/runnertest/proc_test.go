package runnertest

import (
	"context"
	"errors"
	"io"
	"os"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/extern/proc"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

// Proc accounts for every field of proc.Request: it forwards each one a
// runner.Runner double can act on and refuses a request that sets any other.
// A field proc gains fails this test until Proc forwards or refuses it.
func TestProcAccountsForEveryRequestField(t *testing.T) {
	forwarded := []string{"Name", "Args", "Dir", "Env", "Stdin"}
	refused := map[string]func(*proc.Request){
		"Stdout":      func(r *proc.Request) { r.Stdout = io.Discard },
		"Stderr":      func(r *proc.Request) { r.Stderr = io.Discard },
		"Timeout":     func(r *proc.Request) { r.Timeout = time.Second },
		"OutputLimit": func(r *proc.Request) { r.OutputLimit = 1 },
		"Group":       func(r *proc.Request) { r.Group = proc.GroupTerm },
		"ExtraFiles":  func(r *proc.Request) { r.ExtraFiles = []*os.File{os.Stdin} },
	}
	var fields []string
	for f := range reflect.TypeFor[proc.Request]().Fields() {
		fields = append(fields, f.Name)
	}
	accounted := slices.Clone(forwarded)
	for name := range refused {
		accounted = append(accounted, name)
	}
	slices.Sort(fields)
	slices.Sort(accounted)
	if !slices.Equal(fields, accounted) {
		t.Fatalf("proc.Request has fields %v; Proc accounts for %v", fields, accounted)
	}
	for name, set := range refused {
		req := runner.ProcCommand(runner.SystemDir, "true")
		set(&req)
		// No call is expected: the refusal comes before the double.
		res := Proc(NewExpect(t)).Run(context.Background(), req)
		if !res.NotStarted || !errors.Is(res.Err, ErrUnmodeled) {
			t.Errorf("a request setting %s: %+v, want ErrUnmodeled", name, res)
		}
	}
}
