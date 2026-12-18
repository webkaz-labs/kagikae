package runner

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// With WithProcessGroup, a run that outlives its context ends together with the
// programs it started, also one that holds its output open.
func TestLocalRunEndsTheProcessGroup(t *testing.T) {
	ctx, cancel := context.WithTimeout(WithProcessGroup(t.Context()), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	res := Local{}.Run(ctx, Request{Name: "sh", Args: []string{"-c", "sleep 30 & echo $!; wait"}, Dir: t.TempDir(), Env: Environ()})
	if time.Since(start) > 5*time.Second {
		t.Fatalf("the run waited for the program it started: %v", time.Since(start))
	}
	pid, err := strconv.Atoi(strings.TrimSpace(res.Stdout))
	if err != nil {
		t.Fatalf("no pid of the started program: %+v", res)
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
			return
		}
		if time.Now().After(deadline) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatalf("the program the child started (pid %d) outlived the run", pid)
		}
	}
}
