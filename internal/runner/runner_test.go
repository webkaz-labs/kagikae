package runner

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

type fakeRunner struct {
	stdout string
	stderr string
	code   int
	name   string
	args   []string
	stdin  string
}

func (f *fakeRunner) Run(_ context.Context, req Request) Result {
	f.name = req.Name
	f.args = append([]string(nil), req.Args...)
	if req.Stdin != nil {
		data, _ := io.ReadAll(req.Stdin)
		f.stdin = string(data)
	}
	return Result{Stdout: f.stdout, Stderr: f.stderr, Code: f.code}
}

func TestWithReplacesRunner(t *testing.T) {
	fake := &fakeRunner{stdout: "ok\n"}
	With(fake, func() {
		stdout, stderr, code := Run(context.Background(), Command(WorkingDir(), "tool", "arg"))
		if stdout != "ok\n" || stderr != "" || code != 0 {
			t.Fatalf("unexpected result: stdout=%q stderr=%q code=%d", stdout, stderr, code)
		}
		req := Command(WorkingDir(), "tool2", "a")
		req.Stdin = strings.NewReader("secret")
		Run(context.Background(), req)
	})
	if fake.name != "tool2" || !reflect.DeepEqual(fake.args, []string{"a"}) {
		t.Fatalf("unexpected command: name=%q args=%v", fake.name, fake.args)
	}
	if fake.stdin != "secret" {
		t.Fatalf("stdin not passed: %q", fake.stdin)
	}
}

func TestLocalRunInput(t *testing.T) {
	req := Command(WorkingDir(), "cat")
	req.Stdin = strings.NewReader("hello\n")
	res := Local{}.Run(context.Background(), req)
	if res.Code != 0 || res.Stdout != "hello\n" {
		t.Fatalf("unexpected: stdout=%q stderr=%q code=%d", res.Stdout, res.Stderr, res.Code)
	}
}

func TestLocalExitCode(t *testing.T) {
	if res := (Local{}).Run(context.Background(), Command(WorkingDir(), "false")); res.Code != 1 {
		t.Fatalf("expected exit 1, got %d", res.Code)
	}
}

// Launch does not wait for what the program leaves running: a child holding a
// captured pipe would keep Run waiting for it, and here it holds only files.
func TestLocalLaunchWaitsForTheProgramOnly(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	start := time.Now()
	// The child keeps the stdout Launch gave it; its stderr is redirected only so
	// the test binary's own stderr pipe is not held after the test ends.
	if code, err := (Local{}).Launch(context.Background(), Command(WorkingDir(), sh, "-c", "sleep 5 2>/dev/null & exit 0")); code != 0 || err != nil {
		t.Fatalf("code = %d, err = %v", code, err)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("Launch waited %v for the program's background child", elapsed)
	}
	// Control: Run captures the output, so the same program keeps it waiting.
	start = time.Now()
	(Local{}).Run(context.Background(), Command(WorkingDir(), sh, "-c", "sleep 1 & exit 0"))
	if time.Since(start) < 900*time.Millisecond {
		t.Fatalf("control: Run returned before the child exited, so the Launch check proves nothing")
	}
	if code, err := (Local{}).Launch(context.Background(), Command(WorkingDir(), sh, "-c", "exit 3")); code != 3 || err != nil {
		t.Fatalf("exit code = %d (%v), want 3", code, err)
	}
	// A program that cannot start is an error, not an exit code, and prints
	// nothing itself: the caller reports it once.
	if code, err := (Local{}).Launch(context.Background(), Command(WorkingDir(), "/nonexistent/kae-opener")); code == 0 || err == nil {
		t.Fatalf("an unstartable program = %d %v", code, err)
	}
}

// A runner without Launch still answers through Run.
func TestLaunchFallsBackToRun(t *testing.T) {
	fake := &fakeRunner{code: 4}
	var code int
	With(fake, func() { code, _ = Launch(context.Background(), Command(WorkingDir(), "opener", "/p")) })
	if code != 4 || fake.name != "opener" || !reflect.DeepEqual(fake.args, []string{"/p"}) {
		t.Fatalf("code %d, ran %s %v", code, fake.name, fake.args)
	}
}

// LaunchWithEnv sets its entries over the inherited environment, waits for the
// program only, and returns what it printed on stdout once it has exited.
func TestLaunchWithEnv(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	t.Setenv("KAE_LAUNCH_TEST", "inherited")
	ctx := context.Background()
	if _, code, err := LaunchWithEnv(ctx, WorkingDir(), []string{"KAE_LAUNCH_TEST=set"}, sh, "-c", `test "$KAE_LAUNCH_TEST" = set`); code != 0 || err != nil {
		t.Fatalf("the extra entry did not win over the inherited one: %d %v", code, err)
	}
	if out, code, err := LaunchWithEnv(ctx, WorkingDir(), nil, sh, "-c", "echo partial; exit 3"); code != 3 || err != nil || out != "partial\n" {
		t.Fatalf("exit = %q %d (%v), want the output and 3", out, code, err)
	}
	if out, code, err := LaunchWithEnv(ctx, WorkingDir(), nil, sh, "-c", "echo report; echo noise >&2"); code != 0 || err != nil || out != "report\n" {
		t.Fatalf("stdout = %q %d %v, want only the report", out, code, err)
	}
	// The background child keeps the stdout file open and writes into it after
	// the program has exited: kae waits for neither, so the output read holds
	// the program's line and not the child's later one.
	if out, code, err := LaunchWithEnv(ctx, WorkingDir(), nil, sh, "-c", "(sleep 1; echo late) & echo first; exit 0"); code != 0 || err != nil || out != "first\n" {
		t.Fatalf("stdout = %q, code = %d, err = %v", out, code, err)
	}
	if out, code, err := LaunchWithEnv(ctx, WorkingDir(), nil, "/nonexistent/kae-restart"); code == 0 || err == nil || errors.Is(err, ErrStillRunning) || out != "" {
		t.Fatalf("an unstartable program = %q %d %v", out, code, err)
	}
}

// At most QueryMaxOutput bytes of the program's stdout are read.
func TestLaunchWithEnvCapsTheOutput(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	out, code, err := LaunchWithEnv(context.Background(), WorkingDir(), nil, sh, "-c", "head -c 1200000 /dev/zero")
	if code != 0 || err != nil || len(out) != QueryMaxOutput {
		t.Fatalf("read %d bytes (%d %v), want %d", len(out), code, err, QueryMaxOutput)
	}
}

// At ctx's deadline LaunchWithEnv returns ErrStillRunning and leaves the program
// running rather than killing it, in a session of its own so that the interrupt
// and hangup of kae's terminal do not reach it, under sh and dash alike: the
// program finishes its work after LaunchWithEnv has returned.
func TestLaunchWithEnvLeavesTheProgramRunningPastItsContext(t *testing.T) {
	for _, shell := range []string{"/bin/sh", "/bin/dash"} {
		t.Run(filepath.Base(shell), func(t *testing.T) {
			t.Parallel() // no global is swapped: LaunchWithEnv itself is not stubbed here
			if _, err := os.Stat(shell); err != nil {
				t.Skipf("no %s", shell)
			}
			dir := t.TempDir()
			pidFile, marker := filepath.Join(dir, "pid"), filepath.Join(dir, "done")
			script := `echo $$ > "$1.tmp" && mv "$1.tmp" "$1"; sleep 0.6; echo done > "$2.tmp" && mv "$2.tmp" "$2"`
			// The bound on the return stays below the program's 0.6 s sleep, so a
			// return within it always finds the program still running.
			ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
			defer cancel()
			start := time.Now()
			out, code, err := LaunchWithEnv(ctx, WorkingDir(), nil, shell, "-c", script, shell, pidFile, marker)
			if elapsed := time.Since(start); elapsed > 450*time.Millisecond {
				t.Fatalf("LaunchWithEnv returned %v after a 50ms deadline", elapsed)
			}
			if code != -1 || !errors.Is(err, ErrStillRunning) || out != "" {
				t.Fatalf("at the deadline = %q %d %v, want no output, -1 and ErrStillRunning", out, code, err)
			}
			if _, err := os.Stat(marker); err == nil {
				t.Fatal("the program finished before the deadline; the test proves nothing")
			}
			pid := waitForFile(t, pidFile)
			n, err := strconv.Atoi(strings.TrimSpace(pid))
			if err != nil {
				t.Fatalf("pid file %q: %v", pid, err)
			}
			// It sleeps for 0.6 s after writing its pid, so it is still there.
			if sid, err := sessionOf(n); err != nil || sid != n {
				t.Errorf("the program's session = %d (%v), want its own (%d)", sid, err, n)
			}
			if got := waitForFile(t, marker); got != "done\n" {
				t.Errorf("marker = %q", got)
			}
		})
	}
}

// A ctx that has already ended starts nothing: LaunchWithEnv returns 1 and ctx's
// error, not ErrStillRunning, and the program never runs.
func TestLaunchWithEnvStartsNothingOnAnEndedContext(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	marker := filepath.Join(t.TempDir(), "ran")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, code, err := LaunchWithEnv(ctx, WorkingDir(), nil, sh, "-c", `echo ran > "$1"`, sh, marker)
	if code != 1 || !errors.Is(err, context.Canceled) {
		t.Fatalf("on an ended ctx = %d %v, want 1 and context.Canceled", code, err)
	}
	time.Sleep(200 * time.Millisecond)
	if _, err := os.Stat(marker); err == nil {
		t.Error("the program ran although ctx had ended before the start")
	}
}

// waitForFile polls for path to appear, for at most 5 s, and returns its content.
// The programs write path through a temporary name and rename it, so it never
// appears partly written.
func waitForFile(t *testing.T, path string) string {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if data, err := os.ReadFile(path); err == nil {
			return string(data)
		}
	}
	t.Fatalf("%s did not appear within 5s: the program did not keep running", filepath.Base(path))
	return ""
}

// QueryWithEnv reads the program's stdout, sets its entries over the inherited
// environment, and waits for the program only — not for a child it leaves
// holding that stdout — under sh and dash alike, and returns at ctx's deadline.
func TestQueryWithEnv(t *testing.T) {
	for _, shell := range []string{"/bin/sh", "/bin/dash"} {
		t.Run(filepath.Base(shell), func(t *testing.T) {
			if _, err := os.Stat(shell); err != nil {
				t.Skipf("no %s", shell)
			}
			t.Setenv("KAE_QUERY_TEST", "inherited")
			ctx := context.Background()
			if out, code := QueryWithEnv(ctx, WorkingDir(), []string{"KAE_QUERY_TEST=set"}, shell, "-c", `printf '%s' "$KAE_QUERY_TEST"`); out != "set" || code != 0 {
				t.Fatalf("out = %q, code = %d; want the extra entry over the inherited one", out, code)
			}
			if out, code := QueryWithEnv(ctx, WorkingDir(), nil, shell, "-c", "echo partial; exit 3"); out != "partial\n" || code != 3 {
				t.Fatalf("out = %q, code = %d, want partial and 3", out, code)
			}

			// The background child keeps the stdout it inherited; the pid file lets
			// the test stop it instead of leaving it running.
			pidFile := filepath.Join(t.TempDir(), "pid")
			t.Cleanup(func() { killPidFile(pidFile) })
			start := time.Now()
			out, code := QueryWithEnv(ctx, WorkingDir(), nil, shell, "-c", `sleep 10 & echo $! > "$1"; echo '{"status":"running"}'`, "query", pidFile)
			if elapsed := time.Since(start); elapsed > 3*time.Second {
				t.Fatalf("QueryWithEnv waited %v for the program's background child", elapsed)
			}
			if out != "{\"status\":\"running\"}\n" || code != 0 {
				t.Fatalf("out = %q, code = %d", out, code)
			}
			if _, err := os.Stat(pidFile); err != nil {
				t.Fatalf("the background child was never started, so the check proves nothing: %v", err)
			}

			deadline, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
			defer cancel()
			start = time.Now()
			if _, code := QueryWithEnv(deadline, WorkingDir(), nil, shell, "-c", "exec sleep 5"); code == 0 {
				t.Fatal("a program killed at the deadline reported success")
			}
			if elapsed := time.Since(start); elapsed > 3*time.Second {
				t.Fatalf("QueryWithEnv returned %v after a 200ms deadline", elapsed)
			}
		})
	}
	if out, code := QueryWithEnv(context.Background(), WorkingDir(), nil, "/nonexistent/kae-status"); code == 0 || out != "" {
		t.Fatalf("an unstartable program = %q %d", out, code)
	}
}

// QueryWithEnv reads at most QueryMaxOutput bytes.
func TestQueryWithEnvCapsTheOutput(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	out, code := QueryWithEnv(context.Background(), WorkingDir(), nil, sh, "-c", "head -c 1100000 /dev/zero")
	if code != 0 || len(out) != QueryMaxOutput {
		t.Fatalf("read %d bytes (code %d), want %d", len(out), code, QueryMaxOutput)
	}
}

func killPidFile(path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		return
	}
	if p, err := os.FindProcess(pid); err == nil {
		_ = p.Kill()
	}
}

// readQueryOutput reads from the start without moving the offset a process left
// running shares with kae: a seek back would make that process's next write
// land over the start of the output.
func TestReadQueryOutputLeavesTheSharedOffset(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "query")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, err := f.WriteString(`{"status":"running"}` + "\n"); err != nil {
		t.Fatal(err)
	}
	// The writer's offset need not be the end while kae reads: it is mid-write.
	before, err := f.Seek(5, io.SeekStart)
	if err != nil {
		t.Fatal(err)
	}
	got, err := readQueryOutput(f)
	if err != nil || got != `{"status":"running"}`+"\n" {
		t.Fatalf("read %q, %v", got, err)
	}
	if after, _ := f.Seek(0, io.SeekCurrent); after != before {
		t.Fatalf("offset moved from %d to %d", before, after)
	}
}

// The end to end form of the same property: a background child that keeps
// writing to the stdout it inherited never overwrites the start of the output.
// It depends on timing, so it repeats; readQueryOutput's test above is the
// deterministic one.
func TestQueryWithEnvKeepsTheStartWhileAChildWrites(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	const first = `{"status":"running"}`
	for i := range 20 {
		pidFile := filepath.Join(t.TempDir(), "pid")
		out, code := QueryWithEnv(context.Background(), WorkingDir(), nil, sh, "-c",
			`echo '`+first+`'; (while :; do echo log; done) & echo $! > "$1"`, "query", pidFile)
		killPidFile(pidFile)
		if code != 0 || !strings.HasPrefix(out, first+"\n") {
			t.Fatalf("run %d: code %d, output starts %q", i, code, out[:min(len(out), 40)])
		}
	}
}

// The stdout file is unlinked before any program runs, so nothing is left on disk
// whatever the program leaves running, and it stays writable and readable.
func TestUnlinkedTempLeavesNothingOnDisk(t *testing.T) {
	f, err := unlinkedTemp("kae-test-*")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, err := os.Stat(f.Name()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("%s is still on disk (%v)", f.Name(), err)
	}
	if _, err := f.WriteString("report"); err != nil {
		t.Fatal(err)
	}
	if got, err := readQueryOutput(f); err != nil || got != "report" {
		t.Errorf("read back %q, %v", got, err)
	}
}
