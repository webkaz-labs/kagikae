package runner

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/lock"
)

const (
	leasedStdioTestOwner   = "leased-stdio-owner-fixture"
	leasedStdioTestWriter  = "leased-stdio-writer-fixture"
	leasedStdioTestWrapper = "leased-stdio-wrapper-fixture"
)

func runLeasedStdioTestOwner(args []string) int {
	dir := args[0]
	held, err := lock.Acquire(dir, "fixture")
	if err != nil {
		return 1
	}
	defer held.Close()
	self, err := os.Executable()
	if err != nil {
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	copyOut := func(_ io.WriteCloser, out io.Reader) error {
		_, err := io.Copy(os.Stdout, out)
		return err
	}
	if len(args) > 1 {
		limit, err := time.ParseDuration(args[1])
		if err != nil {
			return 1
		}
		err = runLeasedStdioToCompletion(ctx, self, dir, []string{}, []string{leasedStdioTestWriter}, []*lock.Lock{held}, limit, copyOut)
		if err != nil {
			return 1
		}
		return 0
	}
	err = runLeasedStdio(ctx, self, dir, []string{}, []string{leasedStdioTestWriter}, []*lock.Lock{held}, copyOut)
	if err != nil {
		return 1
	}
	return 0
}

func TestLeasedStdioGuardRetainsLeaseAfterOwnerDeath(t *testing.T) {
	dir := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	owner := exec.Command(self, leasedStdioTestOwner, dir)
	owner.Dir, owner.Env = dir, []string{}
	output, err := owner.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := owner.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	t.Cleanup(func() { _ = owner.Process.Kill() })

	type processes struct {
		guard, writer int
		err           error
	}
	ready := make(chan processes, 1)
	go func() {
		var status processes
		_, status.err = fmt.Fscan(bufio.NewReader(output), &status.guard, &status.writer)
		ready <- status
	}()
	var status processes
	select {
	case status = <-ready:
	case <-time.After(10 * time.Second):
		t.Fatal("owned writer did not publish readiness")
	}
	if status.err != nil || status.guard <= 1 || status.writer <= 1 {
		t.Fatalf("invalid leased writer readiness: %+v", status)
	}
	if err := unix.Kill(status.guard, unix.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = unix.Kill(status.guard, unix.SIGCONT) })
	if err := owner.Process.Signal(syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	go func() { done <- owner.Wait() }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("launcher did not terminate via signal")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("launcher did not exit")
	}
	if err := unix.Kill(status.writer, 0); err != nil {
		t.Fatalf("writer exited before its guard could clean up: %v", err)
	}
	if other, err := lock.Acquire(dir, "fixture"); !errors.Is(err, lock.ErrBusy) {
		other.Release()
		t.Fatalf("writer lease dropped with the dead launcher: %v", err)
	}
	if err := unix.Kill(status.guard, unix.SIGCONT); err != nil {
		t.Fatal(err)
	}

	available := make(chan error, 1)
	go func() {
		file, err := os.Open(lock.Path(dir, "fixture"))
		if err != nil {
			available <- err
			return
		}
		defer file.Close()
		available <- unix.Flock(int(file.Fd()), unix.LOCK_EX)
	}()
	select {
	case err := <-available:
		if err != nil {
			t.Fatal(err)
		}
		if err := unix.Kill(status.writer, 0); !errors.Is(err, unix.ESRCH) {
			t.Fatalf("guard released its lease before reaping the writer: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the guard did not terminate the writer and release the lease")
	}
}

func runLeasedStdioTestWrapper() int {
	self, err := os.Executable()
	if err != nil {
		return 1
	}
	child := exec.Command(self, leasedStdioTestWriter)
	child.Stdout = os.Stdout
	if err := child.Start(); err != nil {
		return 1
	}
	return 0
}

func TestLeasedStdioGuardStopsDescendantAfterWriterLeaderExits(t *testing.T) {
	dir := t.TempDir()
	held, err := lock.Acquire(dir, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	err = runLeasedStdio(ctx, self, dir, []string{}, []string{leasedStdioTestWrapper}, []*lock.Lock{held}, func(_ io.WriteCloser, out io.Reader) error {
		_, err := io.Copy(io.Discard, out)
		return err
	})
	if err != nil {
		t.Fatalf("an exited leader left a descendant blocking the exchange and its lease: %v", err)
	}
	held.Close()
	reacquired, err := lock.Acquire(dir, "fixture")
	if err != nil {
		t.Fatalf("the guard kept the lease after its writer exited: %v", err)
	}
	reacquired.Close()
}

// A writer that must complete outlives its owner until the limit, keeping the
// lease, and is then stopped.
func TestLeasedStdioGuardLetsAWriterCompleteAfterOwnerDeath(t *testing.T) {
	const limit = 2 * time.Second
	dir := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	owner := exec.Command(self, leasedStdioTestOwner, dir, limit.String())
	owner.Dir, owner.Env = dir, []string{}
	output, err := owner.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := owner.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = owner.Process.Kill() })
	started := time.Now()
	var guard, writer int
	if _, err := fmt.Fscan(bufio.NewReader(output), &guard, &writer); err != nil || guard <= 1 || writer <= 1 {
		t.Fatalf("invalid leased writer readiness: %d %d %v", guard, writer, err)
	}
	if err := owner.Process.Signal(syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	_ = owner.Wait()
	time.Sleep(limit / 4)
	if time.Since(started) < limit*3/4 {
		if err := unix.Kill(writer, 0); err != nil {
			t.Fatalf("writer stopped with its owner before the limit: %v", err)
		}
		if other, err := lock.Acquire(dir, "fixture"); !errors.Is(err, lock.ErrBusy) {
			other.Release()
			t.Fatalf("lease dropped while the writer completes: %v", err)
		}
	}
	deadline := time.Now().Add(limit + 10*time.Second)
	for !errors.Is(unix.Kill(writer, 0), unix.ESRCH) {
		if time.Now().After(deadline) {
			t.Fatal("the guard did not stop the writer after the limit")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if time.Since(started) < limit {
		t.Fatal("the writer stopped before the limit")
	}
}
