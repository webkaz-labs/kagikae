//go:build darwin || linux

package cmd

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/secret"
)

// beforeSet calls do before a payload whose key begins with prefix is stored.
type beforeSet struct {
	secret.Backend
	prefix string
	do     func()
}

func (b *beforeSet) Set(ctx context.Context, key string, value []byte) error {
	if strings.HasPrefix(key, b.prefix) {
		b.do()
	}
	return b.Backend.Set(ctx, key, value)
}

// A signal does not part a login that a switch, a rollback or the login flow of kae add
// has written from its record. Before the first write and after the record it ends kae as usual. The launcher is this
// test binary, which signals itself.
func TestSwitchIsRecordedDespiteASignal(t *testing.T) {
	if flag.Arg(0) == "launcher" {
		os.Exit(switchSignalsLauncher(t, flag.Arg(1), flag.Arg(2)))
	}
	stopIgnoringSignals(t)
	for _, tc := range []struct {
		command, moment string
		left            string // the account that is live and recorded afterwards
	}{
		{"use", "lock", "side"},
		{"use", "record", "main"},
		{"use", "restart", "main"},
		{"rollback", "lock", "main"},
		{"rollback", "record", "side"},
		{"rollback", "restart", "side"},
		{"add", "capture", "main"},
		{"add", "restart", "main"},
	} {
		t.Run(tc.command+"/"+tc.moment, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), runSignalsHang)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestSwitchIsRecordedDespiteASignal$", "--", "launcher", tc.command, tc.moment)
			cmd.Dir = t.TempDir()
			cmd.Env = []string{"HOME=" + cmd.Dir, "PATH=/usr/bin:/bin", "TMPDIR=" + t.TempDir()}
			cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
			reports, report := testPipe(t)
			cmd.ExtraFiles = []*os.File{report}
			var output strings.Builder
			cmd.Stdout, cmd.Stderr = &output, &output
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			_ = report.Close()
			said, err := io.ReadAll(reports)
			if err != nil {
				t.Fatal(err)
			}
			_ = cmd.Wait()
			home, moment, _ := strings.Cut(strings.TrimSpace(string(said)), "\n")
			if moment != tc.moment {
				t.Fatalf("reported %q; %v:\n%s", said, cmd.ProcessState, output.String())
			}
			// A signal can arrive after the hold has ended, and then it ends kae.
			status := cmd.ProcessState.Sys().(syscall.WaitStatus)
			if tc.moment != "record" && tc.moment != "capture" && (!status.Signaled() || status.Signal() != syscall.SIGINT) {
				t.Errorf("kae ended with %v, want the interrupt", cmd.ProcessState)
			}
			app := testAppAtHome(home, nil)
			st, err := app.loadState()
			if err != nil {
				t.Fatal(err)
			}
			live := (&residentFixture{app: app}).liveAccountID(t)
			if want := map[string]string{"main": residentMain, "side": residentSide}[tc.left]; live != want || st.Active[constants.ToolCodex] != tc.left {
				t.Errorf("live %s, recorded %s, want %s; %v:\n%s", live, st.Active[constants.ToolCodex], tc.left, cmd.ProcessState, output.String())
			}
		})
	}
}

// switchSignalsLauncher is kae use codex main or kae add codex main with side live, or
// kae rollback of that switch, which signals itself at moment.
func switchSignalsLauncher(t *testing.T, command, moment string) int {
	reports := os.NewFile(3, "reports")
	f := newResidentFixture(t)
	fmt.Fprintln(reports, f.app.Env.Home)
	run, holder := func() int {
		return runSwitch(context.Background(), f.app, commonOpts{Format: formatText}, constants.ToolCodex, "main")
	}, residentSide
	if command == "add" {
		login := snapshotPayload(t, f.app, testBackend(t, f.app), constants.ToolCodex, "main")
		runner.RunInteractive = func(context.Context, runner.Request) (int, error) {
			return 0, os.WriteFile(codexAuthFile(f.app), []byte(login), 0o600)
		}
		run = func() int {
			return runLogin(context.Background(), f.app, commonOpts{Format: formatText}, constants.ToolCodex, "main", false)
		}
	}
	if command == "rollback" {
		mustExit(t, constants.ExitOK, run(), "the switch to roll back")
		run, holder = func() int {
			return runRollback(context.Background(), f.app, commonOpts{Format: formatText}, "")
		}, residentMain
	}
	signalled := false
	signalSelf := func(sigs ...syscall.Signal) {
		if signalled {
			return
		}
		signalled = true
		fmt.Fprintln(reports, moment)
		for _, sig := range sigs {
			_ = syscall.Kill(os.Getpid(), sig)
		}
	}
	take := func(name string) *lock.Lock {
		held, err := lock.Acquire(f.app.Paths.LocksDir(), name)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(held.Release) // a lock that nothing refers to is released
		f.app.lockWaitForTest = nil
		return held
	}
	switch moment {
	case "lock":
		take(constants.ToolCodex)
		f.app.sleepForTest = func(time.Duration) {
			signalSelf(syscall.SIGINT)
			time.Sleep(runSignalsHang)
		}
	case "capture":
		f.app.backendForTest = &beforeSet{testBackend(t, f.app), constants.ToolCodex + "/", func() {
			signalSelf(syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
		}}
	case "record":
		// The state lock is busy once the backup is being written, so the record that
		// follows the live write waits for it.
		var held *lock.Lock
		f.app.backendForTest = &beforeSet{testBackend(t, f.app), secret.NSBackup, func() {
			if held == nil {
				held = take(lockNameState)
			}
		}}
		f.app.sleepForTest = func(time.Duration) {
			signalSelf(syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
			held.Release()
		}
	case "restart":
		f.withDaemon(t, holder)
		f.stubRestart(t, func(*restartCall) int {
			signalSelf(syscall.SIGINT)
			time.Sleep(runSignalsHang)
			return 1
		})
	}
	defer runtime.KeepAlive(reports)
	return run()
}
