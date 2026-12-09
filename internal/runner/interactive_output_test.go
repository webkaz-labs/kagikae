package runner

import (
	"context"
	"io"
	"os"
	"strings"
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
// the withheld command after the child exits.
func TestRunInteractiveWithheldOutputDoesNotWaitForDescendants(t *testing.T) {
	started := time.Now()
	code, err := RunInteractive(WithInteractiveOutputWithheld(t.Context()), nil, "/bin/sh", "-c", "sleep 3 & printf done")
	if err != nil || code != 0 || time.Since(started) > 2*time.Second {
		t.Fatalf("withheld command returned %d %v after %v", code, err, time.Since(started))
	}
}
