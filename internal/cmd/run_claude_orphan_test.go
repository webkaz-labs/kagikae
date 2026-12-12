//go:build darwin || linux

package cmd

import (
	"bufio"
	"context"
	"errors"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

func TestRunClaudeKeepsLeasesAfterLauncherExit(t *testing.T) {
	const (
		homeEnv = "KAE_TEST_CLAUDE_ORPHAN_HOME"
		modeEnv = "KAE_TEST_CLAUDE_ORPHAN_MODE"
	)
	if home := os.Getenv(homeEnv); home != "" {
		app := testAppAtHome(home, nil)
		ctx := t.Context()
		opts := commonOpts{Format: formatText}
		seedClaude(t, app, mainToken, "main")
		code, out := captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "main") })
		mustExit(t, constants.ExitOK, code, out)
		withInteractive(t, func(ctx context.Context, extraEnv []string, name string, args ...string) (int, error) {
			return osRunInteractive(ctx, runner.Request{Name: name, Args: args, Dir: runner.WorkingDir(), Env: runner.Environ(extraEnv...)})
		})
		child := []string{"/bin/sh", "-c", `echo ready; read -r release`}
		code = runRun(ctx, app, opts, os.Getenv(modeEnv), "claude", "main", child)
		t.Fatalf("launcher returned before being killed with exit %d", code)
	}
	for _, mode := range []string{runModeSharedConfig, runModeIsolated} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
			defer cancel()
			home := t.TempDir()
			input, release := claudeOrphanFixturePipe(t)
			ready, output := claudeOrphanFixturePipe(t)
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRunClaudeKeepsLeasesAfterLauncherExit$")
			cmd.Dir = home
			cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin", homeEnv + "=" + home, modeEnv + "=" + mode}
			cmd.Stdin, cmd.Stdout, cmd.Stderr = input, output, os.Stderr
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				_ = release.Close()
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
			})
			_ = input.Close()
			_ = output.Close()
			deadline, _ := ctx.Deadline()
			if err := ready.SetReadDeadline(deadline); err != nil {
				t.Fatal(err)
			}
			if line, err := bufio.NewReader(ready).ReadString('\n'); err != nil || line != "ready\n" {
				t.Fatalf("child did not start: %q (%v)", line, err)
			}
			if err := cmd.Process.Kill(); err != nil {
				t.Fatal(err)
			}
			if err := cmd.Wait(); err == nil {
				t.Fatal("launcher exited successfully after being killed")
			}
			lockDir := paths.Resolve(func(string) string { return "" }, home).LocksDir()
			lockNames := []string{isolationLifecycleLockName(constants.ToolClaude), claudeSharedRunLockName("main")}
			for _, name := range lockNames {
				if held, err := lock.Acquire(lockDir, name); !errors.Is(err, lock.ErrBusy) {
					held.Release()
					t.Fatalf("orphaned child does not hold %s: %v", name, err)
				}
			}
			if err := release.Close(); err != nil {
				t.Fatal(err)
			}
			for _, name := range lockNames {
				file, err := os.OpenFile(lock.Path(lockDir, name), os.O_RDWR, 0)
				if err != nil {
					t.Fatal(err)
				}
				defer file.Close()
				unlocked := make(chan error, 1)
				go func() { unlocked <- syscall.Flock(int(file.Fd()), syscall.LOCK_EX) }()
				select {
				case err := <-unlocked:
					if err != nil {
						t.Fatal(err)
					}
				case <-ctx.Done():
					t.Fatalf("child exited without releasing %s", name)
				}
			}
		})
	}
}

func claudeOrphanFixturePipe(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = read.Close()
		_ = write.Close()
	})
	return read, write
}
