package runner

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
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
		code, runErr := RunInteractive(ctx, Request{Name: "/bin/sh", Args: []string{"-c", "printf stdout-sentinel; printf stderr-sentinel >&2"}, Dir: testWorkingDir(t), Env: Environ()})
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

const (
	withheldOutputLauncher = "withheld-output-launcher-fixture"
	withheldOutputHolder   = "withheld-output-holder-fixture"
)

// runWithheldOutputLauncher starts the holder with both output descriptors
// inherited and exits without waiting for it.
func runWithheldOutputLauncher(control string) int {
	self, err := os.Executable()
	if err != nil {
		return 1
	}
	holder := exec.Command(self, withheldOutputHolder, control)
	holder.Stdout, holder.Stderr = os.Stdout, os.Stderr
	if holder.Start() != nil {
		return 1
	}
	return 0
}

// runWithheldOutputHolder reports READY on the control connection while it
// holds both output descriptors. On exactly RELEASE it closes them and then
// acknowledges RELEASED. Any other line, a closed connection, or its read
// deadline also ends the holder.
func runWithheldOutputHolder(control string) int {
	conn, err := net.DialTimeout("unix", control, 10*time.Second)
	if err != nil {
		return 1
	}
	defer conn.Close()
	if conn.SetDeadline(time.Now().Add(60*time.Second)) != nil {
		return 1
	}
	if _, err := io.WriteString(conn, "READY\n"); err != nil {
		return 1
	}
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil || line != "RELEASE\n" {
		return 1
	}
	if os.Stdout.Close() != nil || os.Stderr.Close() != nil {
		return 1
	}
	if _, err := io.WriteString(conn, "RELEASED\n"); err != nil {
		return 1
	}
	return 0
}

// A descendant that keeps the child's output descriptors open must not hold
// the withheld command after the child exits. The test owns the only control
// connection: the holder reports READY while holding both descriptors, the
// test confirms the launcher's command returned, and only then releases the
// holder. Cleanup closes the connection and listener on every path, which ends
// a holder that is waiting or that connects late, and every wait is bounded.
func TestRunInteractiveWithheldOutputDoesNotWaitForDescendants(t *testing.T) {
	const bound = 10 * time.Second
	dir, err := os.MkdirTemp("/tmp", "kae-runner-out-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	control := filepath.Join(dir, "control.sock")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: control, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	returned := make(chan error, 1)
	go func() {
		code, err := RunInteractive(WithInteractiveOutputWithheld(context.Background()), Request{Name: os.Args[0], Args: []string{withheldOutputLauncher, control}, Dir: testWorkingDir(t), Env: Environ()})
		if err == nil && code != 0 {
			err = fmt.Errorf("exit %d", code)
		}
		returned <- err
	}()
	var conn *net.UnixConn
	commandReturned := false
	t.Cleanup(func() {
		_ = listener.Close()
		if conn != nil {
			_ = conn.Close()
		}
		if !commandReturned {
			select {
			case <-returned:
			case <-time.After(bound):
				t.Error("the command did not return after the holder was ended")
			}
		}
	})
	if err := listener.SetDeadline(time.Now().Add(bound)); err != nil {
		t.Fatal(err)
	}
	if conn, err = listener.AcceptUnix(); err != nil {
		t.Fatalf("the holder did not connect: %v", err)
	}
	if err := conn.SetDeadline(time.Now().Add(3 * bound)); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(conn)
	if line, err := reader.ReadString('\n'); err != nil || line != "READY\n" {
		t.Fatalf("the holder did not report that it holds the output: %q, %v", line, err)
	}
	select {
	case err := <-returned:
		commandReturned = true
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(bound):
		t.Fatal("the withheld command waited for a descendant holding its output")
	}
	if _, err := io.WriteString(conn, "RELEASE\n"); err != nil {
		t.Fatal(err)
	}
	if line, err := reader.ReadString('\n'); err != nil || line != "RELEASED\n" {
		t.Fatalf("the holder was not live to release its output after the command returned: %q, %v", line, err)
	}
}
