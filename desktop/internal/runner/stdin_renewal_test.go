//go:build darwin || linux

package runner

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

const fixtureWait = 10 * time.Second

// renewalFixture prepares a child that tells the test it runs (ready), waits to
// be let go (gate) and then saves a marker, the stand-in for a saved login.
type renewalFixtureFiles struct {
	request StdinRequest
	marker  string
	pidfile string
	ready   *os.File
	gate    *os.File
	tmp     string
}

func newRenewalFixture(t *testing.T, mode string) renewalFixtureFiles {
	t.Helper()
	aux := t.TempDir()
	f := renewalFixtureFiles{marker: filepath.Join(aux, "login"), pidfile: filepath.Join(aux, "pid")}
	for name, target := range map[string]**os.File{"ready": &f.ready, "gate": &f.gate} {
		path := filepath.Join(aux, name)
		if err := syscall.Mkfifo(path, 0o600); err != nil {
			t.Fatal(err)
		}
		// Read-write keeps the child's open from blocking on either end.
		file, err := os.OpenFile(path, os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { file.Close() })
		*target = file
		t.Setenv("KAE_TEST_"+map[string]string{"ready": "READY", "gate": "GATE"}[name], path)
	}
	t.Setenv("KAE_TEST_MARKER", f.marker)
	t.Setenv("KAE_TEST_PIDFILE", f.pidfile)
	f.request = stdinFixture(t, mode)
	f.tmp = os.Getenv("TMPDIR")
	// A child still blocked when a test fails must not outlive it.
	t.Cleanup(func() { _, _ = f.gate.WriteString("1") })
	return f
}

func (f renewalFixtureFiles) release() { _, _ = f.gate.WriteString("1") }

func (f renewalFixtureFiles) awaitReady(t *testing.T) {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		var one [1]byte
		_, err := io.ReadFull(f.ready, one[:])
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(fixtureWait):
		t.Fatal("child did not report that it runs")
	}
}

func (f renewalFixtureFiles) assertNoPrivateFiles(t *testing.T) {
	t.Helper()
	if entries, err := os.ReadDir(f.tmp); err != nil || len(entries) != 0 {
		t.Fatalf("private files left behind: %v %v", entries, err)
	}
}

type renewalCall struct {
	result ReadResult
	err    error
}

func startRenewal(ctx context.Context, request StdinRequest) <-chan renewalCall {
	done := make(chan renewalCall, 1)
	go func() {
		result, err := StdinCommandRenewal(ctx, request)
		done <- renewalCall{result, err}
	}()
	return done
}

func awaitCall(t *testing.T, done <-chan renewalCall) renewalCall {
	t.Helper()
	select {
	case call := <-done:
		return call
	case <-time.After(fixtureWait):
		t.Fatal("the call did not return")
		return renewalCall{}
	}
}

func awaitSettled(t *testing.T, settled <-chan struct{}) {
	t.Helper()
	if settled == nil {
		t.Fatal("a child that outlived the call must report when it settles")
	}
	select {
	case <-settled:
	case <-time.After(fixtureWait):
		t.Fatal("child did not settle")
	}
}

func awaitFile(t *testing.T, path string) []byte {
	t.Helper()
	for deadline := time.Now().Add(fixtureWait); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if data, err := os.ReadFile(path); err == nil {
			return data
		}
	}
	t.Fatalf("%s was never written", path)
	return nil
}

func withRenewalLimit(t *testing.T, limit time.Duration) {
	t.Helper()
	previous := renewalLimit
	renewalLimit = limit
	t.Cleanup(func() { renewalLimit = previous })
}

func TestStdinCommandRenewalBoundaries(t *testing.T) {
	checkStdinBoundaries(t, StdinCommandRenewal)
	f := newRenewalFixture(t, "echo")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if got, err := StdinCommandRenewal(ctx, f.request); err != nil || got.Settled != nil {
		t.Fatalf("a child that exited reported a lingering one: %+v %v", got, err)
	}
	f.assertNoPrivateFiles(t)
	f.request.Binary = filepath.Join(t.TempDir(), "missing")
	if _, err := StdinCommandRenewal(ctx, f.request); err != ErrStdinUnavailable {
		t.Fatalf("missing helper: %v", err)
	}
	f.assertNoPrivateFiles(t)
	if _, err := StdinCommandRenewal(context.Background(), stdinFixture(t, "echo")); err != ErrStdin {
		t.Fatal("missing deadline accepted")
	}
}

// A cancel or timeout returns while the child is held, and the child is not
// ended: it saves its marker once released.
func TestStdinCommandRenewalLetsTheChildFinishAfterCancel(t *testing.T) {
	for _, mode := range []string{"timeout", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			f := newRenewalFixture(t, "renew")
			ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
			defer cancel()
			done := startRenewal(ctx, f.request)
			f.awaitReady(t)
			if mode == "cancel" {
				cancel()
			}
			call := awaitCall(t, done)
			if call.err != ErrStdin || ctx.Err() == nil || call.result.ExitCode != -1 || call.result.Stdout != nil {
				t.Fatalf("cancel not reported: %+v %v", call.result, call.err)
			}
			if _, err := os.Stat(f.marker); err == nil {
				t.Fatal("child finished while it was held")
			}
			f.assertNoPrivateFiles(t)
			f.release()
			awaitSettled(t, call.result.Settled)
			if _, err := os.Stat(f.marker); err != nil {
				t.Fatal("child was ended before it saved the login")
			}
		})
	}
}

func TestStdinCommandRenewalDoesNotStartForACanceledContext(t *testing.T) {
	f := newRenewalFixture(t, "touch")
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	cancel()
	// A canceled context and a free gate are both ready, and select picks at random.
	for range 40 {
		got, err := StdinCommandRenewal(ctx, f.request)
		if err != ErrStdin || got.ExitCode != -1 {
			t.Fatalf("%+v %v", got, err)
		}
		if got.Settled != nil {
			awaitSettled(t, got.Settled)
		}
	}
	if _, err := os.Stat(f.marker); err == nil {
		t.Fatal("a child started for a canceled request")
	}
}

func TestStdinCommandRenewalKillsTheGroupAtTheLimit(t *testing.T) {
	withRenewalLimit(t, 50*time.Millisecond)
	f := newRenewalFixture(t, "group")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctx, stop := context.WithTimeout(ctx, time.Hour)
	defer stop()
	done := startRenewal(ctx, f.request)
	f.awaitReady(t)
	cancel()
	call := awaitCall(t, done)
	awaitSettled(t, call.result.Settled)
	pid, err := strconv.Atoi(string(awaitFile(t, f.pidfile)))
	if err != nil {
		t.Fatal(err)
	}
	// A killed grandchild is reaped by init, which can take a moment.
	for deadline := time.Now().Add(fixtureWait); ; time.Sleep(10 * time.Millisecond) {
		if syscall.Kill(pid, 0) == syscall.ESRCH {
			return
		}
		if time.Now().After(deadline) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatal("a process of the child's group outlived the limit")
		}
	}
}

// The limit counts from the child's start, not from the cancel.
func TestStdinCommandRenewalCountsTheLimitFromTheStart(t *testing.T) {
	withRenewalLimit(t, time.Hour)
	var offset atomic.Int64
	asked := make(chan time.Duration, 1)
	previousNow, previousAfter := renewalNow, renewalAfter
	renewalNow = func() time.Time { return time.Now().Add(time.Duration(offset.Load())) }
	renewalAfter = func(d time.Duration) <-chan time.Time {
		asked <- d
		return make(chan time.Time)
	}
	t.Cleanup(func() { renewalNow, renewalAfter = previousNow, previousAfter })
	f := newRenewalFixture(t, "renew")
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	done := startRenewal(ctx, f.request)
	f.awaitReady(t)
	offset.Store(int64(10 * time.Minute))
	cancel()
	call := awaitCall(t, done)
	select {
	case d := <-asked:
		if want := 50 * time.Minute; d < want-time.Minute || d > want {
			t.Fatalf("kill scheduled in %v, want about %v after ten of the hour had passed", d, want)
		}
	case <-time.After(fixtureWait):
		t.Fatal("no kill was scheduled")
	}
	f.release()
	awaitSettled(t, call.result.Settled)
}

func TestStdinCommandRenewalRunsOneChildAtATime(t *testing.T) {
	f := newRenewalFixture(t, "renew")
	ctx, cancel := context.WithCancel(context.Background())
	ctx, stop := context.WithTimeout(ctx, time.Hour)
	defer stop()
	first := startRenewal(ctx, f.request)
	f.awaitReady(t)
	cancel()
	lingering := awaitCall(t, first).result
	// The second child fails unless the first has saved its login.
	second := f.request
	second.Args = append(append([]string{}, f.request.Args[:len(f.request.Args)-1]...), "needmarker")
	later, laterStop := context.WithTimeout(context.Background(), fixtureWait)
	defer laterStop()
	secondDone := startRenewal(later, second)
	select {
	case <-time.After(300 * time.Millisecond):
	case call := <-secondDone:
		t.Fatalf("second child ran beside the first: %+v %v", call.result, call.err)
	}
	f.release()
	got := awaitCall(t, secondDone)
	if got.err != nil || string(got.result.Stdout) != "after the renewal" {
		t.Fatalf("second child: %+v %v", got.result, got.err)
	}
	awaitSettled(t, lingering.Settled)
	// A request whose own deadline ends while it waits starts nothing.
	held := newRenewalFixture(t, "renew")
	heldCtx, heldCancel := context.WithCancel(context.Background())
	heldCtx, heldStop := context.WithTimeout(heldCtx, time.Hour)
	defer heldStop()
	blocker := startRenewal(heldCtx, held.request)
	held.awaitReady(t)
	heldCancel()
	blocked := awaitCall(t, blocker).result
	short, shortStop := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer shortStop()
	if got, err := StdinCommandRenewal(short, stdinFixture(t, "touch")); err != ErrStdin || got.ExitCode != -1 || got.Settled != nil {
		t.Fatalf("waiting request: %+v %v", got, err)
	}
	held.release()
	awaitSettled(t, blocked.Settled)
}

// When the app exits, the child must still finish and save, and leave no file.
func TestStdinCommandRenewalSurvivesTheCallerExiting(t *testing.T) {
	f := newRenewalFixture(t, "renew")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	parent := exec.Command(exe, "-test.run=^TestStdinRenewalParentHelper$")
	parent.Env = append(os.Environ(), "KAE_TEST_PARENT=1", "KAE_TEST_PARENT_MODE=renew")
	if err := parent.Run(); err != nil {
		t.Fatalf("parent: %v", err)
	}
	if _, err := os.Stat(f.marker); err == nil {
		t.Fatal("child finished while it was held")
	}
	f.assertNoPrivateFiles(t)
	f.release()
	awaitFile(t, f.marker)
}

// TestStdinRenewalParentHelper is the app that quits while its child runs.
func TestStdinRenewalParentHelper(t *testing.T) {
	if os.Getenv("KAE_TEST_PARENT") == "" {
		return
	}
	exe, _ := os.Executable()
	request := StdinRequest{Binary: exe, Args: []string{"-test.run=^TestStdinHelperProcess$", "--", "topic-stdin", os.Getenv("KAE_TEST_PARENT_MODE")}, Input: []byte("safe descriptor")}
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	go func() { _, _ = StdinCommandRenewal(ctx, request) }()
	ready, err := os.OpenFile(os.Getenv("KAE_TEST_READY"), os.O_RDONLY, 0)
	if err != nil {
		os.Exit(2)
	}
	var one [1]byte
	if _, err := io.ReadFull(ready, one[:]); err != nil {
		os.Exit(2)
	}
	os.Exit(0)
}
