package cmd

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

// codexServerHolderEnv is the process ID that the sandboxed run of
// TestCodexReferenceWithAProcessItMayNotSignal takes for the server's.
const codexServerHolderEnv = "KAE_TEST_CODEX_SERVER_PID"

// retiresCodexServerRecord reports whether kae takes the server that recorded pid at
// written for gone, and checks that it removes everything or nothing.
func retiresCodexServerRecord(t *testing.T, pid int, written time.Time, unused bool) bool {
	t.Helper()
	app := testApp(t, nil)
	home := app.codexSharedRunHome("main")
	socket := pointOfficialQuotaFixtureAtSocket(t, home, filepath.Join(t.TempDir(), "gone"), pid, constants.RunConnectionTerminalLocal)
	if err := os.Chtimes(filepath.Join(filepath.Dir(socket), runner.CodexTUIProcessFile), written, written); err != nil {
		t.Fatal(err)
	}
	app.codexSocketUnusedForTest = func(_ context.Context, gotSocket, gotHome string) bool {
		if gotSocket != socket || filepath.Base(gotHome) != filepath.Base(home) {
			t.Errorf("probed %q and %q", gotSocket, gotHome)
		}
		return unused
	}
	fence, err := app.lockCodexStoreFence(t.Context(), "main")
	if err != nil {
		t.Fatal(err)
	}
	defer fence.close()
	defer fence.lease.Release()
	err = ensureCodexTUIStopped(t.Context(), fence)
	for _, path := range []string{filepath.Dir(socket), filepath.Join(home, codexTUIReference)} {
		if _, statErr := os.Lstat(path); errors.Is(statErr, fs.ErrNotExist) != (err == nil) {
			t.Errorf("%s: %v, but the server's end: %v", filepath.Base(path), statErr, err)
		}
	}
	return err == nil
}

func TestCodexReferenceWithAReusedProcessID(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("a process start time is not a wall-clock time here")
	}
	birth, err := runner.ProcessBirth(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	seconds, _, _ := strings.Cut(birth, ".")
	started, err := strconv.ParseInt(seconds, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		written time.Duration // after the process with the recorded ID started
		unused  bool
		want    bool
	}{
		{"the server itself", time.Second, true, false},
		{"started within the margin", -5 * time.Second, true, false},
		{"another process", -time.Hour, true, true},
		{"another process, but one still uses the socket or home", -time.Hour, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := retiresCodexServerRecord(t, os.Getpid(), time.Unix(started, 0).Add(tc.written), tc.unused); got != tc.want {
				t.Fatalf("retired = %v, want %v", got, tc.want)
			}
		})
	}
}

// The recorded process can be a wrapper that ended while the server it started runs on.
func TestCodexReferenceWithAnEndedProcess(t *testing.T) {
	ended := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^$")
	if err := ended.Run(); err != nil {
		t.Fatal(err)
	}
	for _, unused := range []bool{true, false} {
		if got := retiresCodexServerRecord(t, ended.Process.Pid, time.Now(), unused); got != unused {
			t.Errorf("retired = %v with the socket and home unused = %v", got, unused)
		}
	}
}

// A sandbox answers EPERM for a process of the same user too, so that is no evidence
// that the server ended.
func TestCodexReferenceWithAProcessItMayNotSignal(t *testing.T) {
	if holder := os.Getenv(codexServerHolderEnv); holder != "" {
		pid, err := strconv.Atoi(holder)
		if err != nil {
			t.Fatal(err)
		}
		if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.EPERM) {
			t.Fatalf("signal 0 outside the sandbox = %v", err)
		}
		if retiresCodexServerRecord(t, pid, time.Now(), true) {
			t.Fatal("the reference of a running server was removed")
		}
		return
	}
	const sandbox = "/usr/bin/sandbox-exec"
	if runtime.GOOS != "darwin" || exec.CommandContext(t.Context(), sandbox, "-p", "(version 1)(allow default)", "/usr/bin/true").Run() != nil {
		t.Skip("no sandbox can start here")
	}
	cmd := exec.CommandContext(t.Context(), sandbox, "-p", "(version 1)(allow default)(deny signal)(allow signal (target same-sandbox))",
		os.Args[0], "-test.run=^TestCodexReferenceWithAProcessItMayNotSignal$", "-test.v")
	cmd.Env = append(os.Environ(), codexServerHolderEnv+"="+strconv.Itoa(os.Getpid()))
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "--- PASS: TestCodexReferenceWithAProcessItMayNotSignal") {
		t.Fatalf("in the sandbox: %v\n%s", err, out)
	}
}
