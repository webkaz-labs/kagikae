package runnertest

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/extern/proc"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

// AnswerProc sends a request with stdin to input, with the stdin read whole,
// any other to run, and refuses before either is asked.
func TestAnswerProcRoutesAndRefuses(t *testing.T) {
	ctx := context.Background()
	run := func(_ context.Context, name string, args ...string) (string, string, int) {
		return "run " + name + " " + strings.Join(args, " "), "", 0
	}
	input := func(_ context.Context, stdin, name string, args ...string) (string, string, int) {
		return "input " + stdin + " " + name, "err", 3
	}
	req := runner.ProcCommand(runner.SystemDir, "security", "find-generic-password")
	if got := AnswerProc(ctx, req, run, input); got.Stdout != "run security find-generic-password" || got.Code != 0 {
		t.Errorf("a request without stdin: %+v", got)
	}
	req.Stdin = strings.NewReader("payload")
	if got := AnswerProc(ctx, req, run, input); got.Stdout != "input payload security" || got.Stderr != "err" || got.Code != 3 {
		t.Errorf("a request with stdin: %+v", got)
	}
	if got := AnswerProc(ctx, req, run, nil); got.Stdout != "run security find-generic-password" {
		t.Errorf("a nil input sends every request to run: %+v", got)
	}
	relative := proc.Request{Name: "security", Dir: "relative"}
	unmodeled := runner.ProcCommand(runner.SystemDir, "security")
	unmodeled.Timeout = time.Second
	for name, bad := range map[string]proc.Request{"a relative Dir": relative, "a Timeout": unmodeled} {
		got := AnswerProc(ctx, bad, func(context.Context, string, ...string) (string, string, int) {
			t.Errorf("%s reached the double", name)
			return "", "", 0
		}, nil)
		if !got.NotStarted || got.Err == nil {
			t.Errorf("%s: %+v, want a refusal", name, got)
		}
	}
	if got := AnswerProc(ctx, unmodeled, run, nil); !errors.Is(got.Err, ErrUnmodeled) {
		t.Errorf("a Timeout: %v, want ErrUnmodeled", got.Err)
	}
}
