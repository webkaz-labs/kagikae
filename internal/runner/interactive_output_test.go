package runner

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A machine caller withholds the official login's output on both streams; the
// terminal command keeps the child's output inherited.
func TestRunInteractiveCanWithholdChildOutput(t *testing.T) {
	for _, withheld := range []bool{false, true} {
		stdoutRead, stdoutWrite, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		stderrRead, stderrWrite, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		savedOut, savedErr := os.Stdout, os.Stderr
		os.Stdout, os.Stderr = stdoutWrite, stderrWrite
		ctx := context.Background()
		if withheld {
			ctx = WithInteractiveOutputWithheld(ctx)
		}
		code, runErr := RunInteractive(ctx, nil, "/bin/sh", "-c", "printf stdout-sentinel; printf stderr-sentinel >&2")
		os.Stdout, os.Stderr = savedOut, savedErr
		_ = stdoutWrite.Close()
		_ = stderrWrite.Close()
		stdout, _ := io.ReadAll(stdoutRead)
		stderr, _ := io.ReadAll(stderrRead)
		if runErr != nil || code != 0 {
			t.Fatalf("child failed: %d %v", code, runErr)
		}
		shown := string(stdout) == "stdout-sentinel" && string(stderr) == "stderr-sentinel"
		if withheld && strings.Contains(string(stdout)+string(stderr), "sentinel") || !withheld && !shown {
			t.Fatalf("withheld=%v: stdout %q, stderr %q", withheld, stdout, stderr)
		}
	}
}

// A descendant that keeps the child's output descriptors open must not hold
// the withheld command after the child exits. The descendant reports its pid on
// a FIFO once it holds both descriptors, then blocks until the test releases
// it, so it is still live when the command returns. Every FIFO exchange and the
// command are bounded, and cleanup kills the descendant on every path.
func TestRunInteractiveWithheldOutputDoesNotWaitForDescendants(t *testing.T) {
	const bound = 10 * time.Second
	dir := t.TempDir()
	ready, release := filepath.Join(dir, "ready"), filepath.Join(dir, "release")
	for _, fifo := range []string{ready, release} {
		if err := syscall.Mkfifo(fifo, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Opening each FIFO read-write never blocks and lets a blocked peer finish;
	// the test reads the pid through the ready keeper.
	keepers := map[string]*os.File{}
	for _, fifo := range []string{ready, release} {
		keeper, err := os.OpenFile(fifo, os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		keepers[fifo] = keeper
		t.Cleanup(func() { _ = keeper.Close() })
	}
	holder := `exec /bin/sh -c 'echo $$ > "$1"; read _ < "$2"' kae-runner-fixture-holder "$1" "$2"`
	returned := make(chan error, 1)
	go func() {
		code, err := RunInteractive(WithInteractiveOutputWithheld(context.Background()), nil, "/bin/sh", "-c",
			"("+holder+") & printf child-exited; printf child-exited >&2", "sh", ready, release)
		if err == nil && code != 0 {
			err = fmt.Errorf("exit %d", code)
		}
		returned <- err
	}()
	pid := make(chan int, 1)
	go func() {
		line, err := bufio.NewReader(keepers[ready]).ReadString('\n')
		n, convErr := strconv.Atoi(strings.TrimSpace(line))
		if err == nil && convErr == nil {
			pid <- n
		}
	}()
	var holderPID int
	select {
	case holderPID = <-pid:
	case <-time.After(bound):
		t.Fatal("the descendant did not report that it holds the output")
	}
	t.Cleanup(func() { _ = syscall.Kill(holderPID, syscall.SIGKILL) })
	select {
	case err := <-returned:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(bound):
		t.Fatal("the withheld command waited for a descendant holding its output")
	}
	if err := syscall.Kill(holderPID, 0); err != nil {
		t.Fatalf("the descendant was not live when the command returned: %v", err)
	}
	written := make(chan error, 1)
	go func() {
		_, err := keepers[release].WriteString("go\n")
		written <- err
	}()
	select {
	case err := <-written:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(bound):
		t.Fatal("could not release the descendant")
	}
}
