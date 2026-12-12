package runner

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestQueryBoundedCaptureAndFailures(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("KAE_BOUNDED_TEST", "main")
	for _, tc := range []struct {
		name, script, want string
		code               int
	}{
		{"stdio", `read line; printf '%s' "$KAE_BOUNDED_TEST"; echo PRIVATE >&2`, "main", 0},
		{"failed", `echo PRIVATE; exit 3`, "", 3},
		{"at limit", `head -c 1048576 /dev/zero`, strings.Repeat("\x00", QueryMaxOutput), 0},
		{"over limit", `head -c 1048577 /dev/zero`, "", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			out, code := QueryBounded(ctx, testWorkingDir(t), "/bin/sh", "-c", tc.script)
			if out != tc.want || (tc.name == "over limit" && code == 0) || (tc.name != "over limit" && code != tc.code) {
				t.Fatalf("output length %d, code %d; want length %d, code %d", len(out), code, len(tc.want), tc.code)
			}
		})
	}
	if out, code := QueryBounded(t.Context(), testWorkingDir(t), filepath.Join(t.TempDir(), "missing")); out != "" || code == 0 {
		t.Fatal("launch failure retained output or succeeded")
	}
}

func TestQueryBoundedCancellationAndInheritedPipe(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir := t.TempDir()
	marker := filepath.Join(dir, "ran")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if out, code := QueryBounded(ctx, testWorkingDir(t), "/bin/sh", "-c", `echo ran > "$1"`, "query", marker); out != "" || code == 0 {
		t.Fatal("canceled query succeeded")
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("canceled query started")
	}
	for _, inherited := range []bool{false, true} {
		t.Run(strconv.FormatBool(inherited), func(t *testing.T) {
			pidFile := filepath.Join(t.TempDir(), "pid")
			t.Cleanup(func() { killPidFile(pidFile) })
			script := `echo $$ > "$1"; exec sleep 10`
			if inherited {
				script = `sleep 10 & echo $! > "$1"; echo PRIVATE; exit 0`
			}
			ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
			defer cancel()
			start := time.Now()
			out, code := QueryBounded(ctx, testWorkingDir(t), "/bin/sh", "-c", script, "query", pidFile)
			if elapsed := time.Since(start); elapsed > time.Second {
				t.Fatalf("query ignored deadline/pipe cleanup: %v", elapsed)
			}
			if code == 0 || out != "" {
				t.Fatal("interrupted or undrained query retained output")
			}
			data, err := os.ReadFile(pidFile)
			if err != nil {
				t.Fatal("helper did not run; deadline check proves nothing", err)
			}
			pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
			if err != nil {
				t.Fatal(err)
			}
			if !inherited {
				if err := syscall.Kill(pid, 0); err == nil {
					t.Fatal("own query child survived cancellation")
				}
			} else if err := syscall.Kill(pid, 0); err != nil {
				t.Fatal("query killed a descendant instead of only its child", err)
			}
		})
	}
}

func TestQueryBoundedDoesNotCreateFiles(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Fatal(err)
	}
	if out, code := QueryBounded(t.Context(), testWorkingDir(t), sh, "-c", "printf main"); out != "main" || code != 0 {
		t.Fatal("query failed")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatal("query wrote files", entries, err)
	}
}
