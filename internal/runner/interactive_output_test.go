package runner

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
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
// the withheld command after the child exits. The descendant blocks on a FIFO
// until the test releases it, so it still holds both descriptors when the
// command returns; time only bounds a hang.
func TestRunInteractiveWithheldOutputDoesNotWaitForDescendants(t *testing.T) {
	dir := t.TempDir()
	release, released := filepath.Join(dir, "release"), filepath.Join(dir, "released")
	for _, fifo := range []string{release, released} {
		if err := syscall.Mkfifo(fifo, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	returned := make(chan error, 1)
	go func() {
		code, err := RunInteractive(WithInteractiveOutputWithheld(t.Context()), nil, "/bin/sh", "-c",
			`(read _ < "$1"; echo done > "$2") & printf child-exited; printf child-exited >&2`, "sh", release, released)
		if err == nil && code != 0 {
			err = fmt.Errorf("exit %d", code)
		}
		returned <- err
	}()
	select {
	case err := <-returned:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the withheld command waited for a descendant holding its output")
	}
	// The descendant is still blocked on the release FIFO here; release it and
	// wait for its acknowledgement so it does not outlive the test.
	if err := os.WriteFile(release, []byte("go\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile(released); err != nil {
		t.Fatal(err)
	}
}
