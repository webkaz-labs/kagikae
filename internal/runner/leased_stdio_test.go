package runner

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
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

// runLeasedStdioTestOwner runs the writer under a lease in dir. A completion
// limit, when given, is followed by the writer's arguments.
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
	writer := []string{leasedStdioTestWriter}
	leases := []*lock.Lock{held}
	call := func() error { return runLeasedStdio(ctx, self, dir, []string{}, writer, leases, copyOut) }
	if len(args) > 1 {
		limit, err := time.ParseDuration(args[1])
		if err != nil {
			return 1
		}
		writer = append(writer, args[2:]...)
		call = func() error {
			return runLeasedStdioToCompletion(ctx, self, dir, []string{}, writer, leases, limit, copyOut)
		}
	}
	if call() != nil {
		return 1
	}
	return 0
}

// runLeasedStdioTestWriter publishes its guard and own process IDs. Without a
// release path it waits to be stopped. With one, it waits until that file
// exists, then writes more than a pipe buffer holds to its output, whose reader
// may be gone, and creates the file's ".done" sibling. That write can only
// finish after the guard has read and relayed part of it.
func runLeasedStdioTestWriter(args []string) int {
	fmt.Println(os.Getppid(), os.Getpid())
	if len(args) == 0 {
		time.Sleep(time.Hour)
		return 1
	}
	for {
		if _, err := os.Stat(args[0]); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := os.Stdout.Write(make([]byte, 1<<18)); err != nil {
		return 1
	}
	if err := os.WriteFile(args[0]+".done", nil, 0o600); err != nil {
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

// A writer that must complete outlives its owner, keeping the lease, even
// when it writes after the owner is gone. The limit still stops one that hangs.
func TestLeasedStdioGuardLetsAWriterCompleteAfterOwnerDeath(t *testing.T) {
	for _, tc := range []struct {
		name     string
		limit    time.Duration
		complete bool // the test releases the writer once its owner is dead
	}{
		{name: "writes after its owner died and completes", limit: time.Minute, complete: true},
		{name: "stopped at the limit", limit: 300 * time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			release := filepath.Join(dir, "release")
			self, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			args := []string{leasedStdioTestOwner, dir, tc.limit.String()}
			if tc.complete {
				args = append(args, release)
			}
			owner := exec.Command(self, args...)
			owner.Dir, owner.Env = dir, []string{}
			output, err := owner.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			started := time.Now()
			if err := owner.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = owner.Process.Kill() })
			var guard, writer int
			if _, err := fmt.Fscan(bufio.NewReader(output), &guard, &writer); err != nil || guard <= 1 || writer <= 1 {
				t.Fatalf("invalid leased writer readiness: %d %d %v", guard, writer, err)
			}
			t.Cleanup(func() { _ = unix.Kill(-writer, unix.SIGKILL) })
			if err := owner.Process.Signal(syscall.SIGKILL); err != nil {
				t.Fatal(err)
			}
			_ = owner.Wait()
			if tc.complete {
				// The owner is gone and the writer has not been released, so it
				// must still be running and holding the lease.
				if err := unix.Kill(writer, 0); err != nil {
					t.Fatalf("writer stopped with its owner: %v", err)
				}
				if other, err := lock.Acquire(dir, "fixture"); !errors.Is(err, lock.ErrBusy) {
					other.Release()
					t.Fatalf("lease dropped while the writer completes: %v", err)
				}
				if err := os.WriteFile(release, nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			deadline := time.Now().Add(10 * time.Second)
			for !errors.Is(unix.Kill(writer, 0), unix.ESRCH) {
				if time.Now().After(deadline) {
					t.Fatal("the writer did not end")
				}
				time.Sleep(10 * time.Millisecond)
			}
			_, err = os.Stat(release + ".done")
			if completed := err == nil; completed != tc.complete {
				t.Fatalf("writer completed = %v, want %v", completed, tc.complete)
			}
			if !tc.complete && time.Since(started) < tc.limit {
				t.Fatal("the writer stopped before the limit")
			}
			reacquired, err := lock.Acquire(dir, "fixture")
			for err != nil && time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond)
				reacquired, err = lock.Acquire(dir, "fixture")
			}
			if err != nil {
				t.Fatalf("the guard kept the lease after its writer ended: %v", err)
			}
			reacquired.Close()
		})
	}
}

// A writer that runs to completion is not stopped when the caller's context
// ends, so its clean exit during the caller's exit wait is still success.
func TestLeasedStdioToCompletionAcceptsACleanExitAfterTheWaitEnds(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	release := filepath.Join(dir, "release")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	err = runLeasedStdioToCompletion(ctx, self, dir, []string{}, []string{leasedStdioTestWriter, release}, nil, 30*time.Second,
		func(_ io.WriteCloser, out io.Reader) error {
			if _, err := bufio.NewReader(out).ReadString('\n'); err != nil {
				return err
			}
			// The writer finishes only after the caller stopped reading.
			cancel()
			return os.WriteFile(release, nil, 0o600)
		})
	if err != nil {
		t.Fatalf("clean exit after the wait ended: %v", err)
	}
	if _, err := os.Stat(release + ".done"); err != nil {
		t.Fatal("the writer did not finish")
	}
}

func TestLeasedStdioReportsAGuardThatNeverStarted(t *testing.T) {
	t.Parallel()
	err := runLeasedStdioToCompletion(t.Context(), "relative", t.TempDir(), []string{}, nil, nil, time.Second,
		func(io.WriteCloser, io.Reader) error { return nil })
	if !errors.Is(err, ErrLeasedStdioNotStarted) {
		t.Fatalf("err = %v", err)
	}
}

// Once the guard has started, a failure no longer means the writer did not
// run: the writer may have changed what it guards.
func TestLeasedStdioReportsAStartedGuardsFailureAsStarted(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	release := filepath.Join(dir, "release")
	err = runLeasedStdioToCompletion(t.Context(), self, dir, []string{}, []string{leasedStdioTestWriter, release}, nil, 30*time.Second,
		func(_ io.WriteCloser, out io.Reader) error {
			if err := os.WriteFile(release, nil, 0o600); err != nil {
				t.Error(err)
			}
			// The writer exits once its output is read, so the guard ends
			// before the exit wait and the exchange's failure is reported.
			if _, err := io.Copy(io.Discard, out); err != nil {
				t.Error(err)
			}
			return errors.New("fixture exchange failure")
		})
	if err == nil || errors.Is(err, ErrLeasedStdioNotStarted) {
		t.Fatalf("err = %v", err)
	}
}
