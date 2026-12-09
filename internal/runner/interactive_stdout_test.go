package runner

import (
	"context"
	"io"
	"os"
	"testing"
)

// A JSON caller keeps stdout for its report while an interactive login child
// still shows its text on the terminal's stderr.
func TestRunInteractiveCanMoveChildStdoutToStderr(t *testing.T) {
	for _, moved := range []bool{false, true} {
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
		if moved {
			ctx = WithInteractiveStdoutOnStderr(ctx)
		}
		code, runErr := RunInteractive(ctx, nil, "/bin/sh", "-c", "printf child-line")
		os.Stdout, os.Stderr = savedOut, savedErr
		_ = stdoutWrite.Close()
		_ = stderrWrite.Close()
		stdout, _ := io.ReadAll(stdoutRead)
		stderr, _ := io.ReadAll(stderrRead)
		if runErr != nil || code != 0 {
			t.Fatalf("child failed: %d %v", code, runErr)
		}
		want := "child-line"
		if moved && (string(stdout) != "" || string(stderr) != want) || !moved && (string(stdout) != want || string(stderr) != "") {
			t.Fatalf("moved=%v: stdout %q, stderr %q", moved, stdout, stderr)
		}
	}
}
