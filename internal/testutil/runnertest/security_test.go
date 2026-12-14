package runnertest

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/runner"
)

// SecurityFake keeps each call and refuses to answer any program but security
// in runner.SystemDir.
func TestSecurityFakeRecordsCallsAndRefusesOtherPrograms(t *testing.T) {
	fake := &SecurityFake{Stdout: "out", Stderr: "err", Code: 44}
	req := runner.ProcCommand(runner.SystemDir, "security", "find-generic-password", "-s", "svc")
	req.Stdin = strings.NewReader("in")
	got := fake.Run(context.Background(), req)
	if got.Stdout != "out" || got.Stderr != "err" || got.Code != 44 {
		t.Errorf("reply = %+v", got)
	}
	if strings.Join(fake.Args(), " ") != "find-generic-password -s svc" || fake.Stdin != "in" ||
		len(fake.Calls) != 1 || fake.Calls[0][0] != "security" {
		t.Errorf("recorded %q %q %q", fake.Args(), fake.Stdin, fake.Calls)
	}
	unmodeled := runner.ProcCommand(runner.SystemDir, "security")
	unmodeled.Timeout = time.Second
	if got := fake.Run(context.Background(), unmodeled); !got.NotStarted || !errors.Is(got.Err, ErrUnmodeled) {
		t.Errorf("a request with a Timeout: %+v, want a refusal", got)
	}
	for name, bad := range map[string]func(){
		"another program":   func() { fake.Run(context.Background(), runner.ProcCommand(runner.SystemDir, "git", "status")) },
		"another directory": func() { fake.Run(context.Background(), runner.ProcCommand(t.TempDir(), "security")) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s was answered", name)
				}
			}()
			bad()
		}()
	}
	if len(fake.Calls) != 1 {
		t.Errorf("a refused call was recorded: %q", fake.Calls)
	}
}
