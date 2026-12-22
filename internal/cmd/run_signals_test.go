//go:build darwin || linux

package cmd

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

// runSignalsHang ends a launcher or a child that nothing stopped.
const runSignalsHang = 30 * time.Second

const runSignalsRefreshed = "rt-main-REFRESHED-IN-CHILD"

// A signal that reaches kae while kae run -s has another account applied or the login
// flow of kae add runs, or the terminal that closes under it, ends the child and not
// the capture and the restore. The launcher and the child are this test binary; both
// report on descriptor 3.
func TestPreviousLoginReturnsAfterASignal(t *testing.T) {
	switch flag.Arg(0) {
	case "launcher":
		os.Exit(runSignalsLauncher(t, flag.Arg(1), flag.Arg(2), flag.Arg(3)))
	case "child":
		os.Exit(runSignalsChild(flag.Arg(1), flag.Arg(2)))
	}
	const ( // which terminal kae has
		none   = ""       // none
		leader = "leader" // one whose session it leads
		job    = "job"    // one as the job of a shell that leads the session
		passes = "passes" // the same, and the shell passes a hangup on and stays
	)
	stopIgnoringSignals(t)
	const childExit = 7
	for _, tc := range []struct {
		name, terminal string
		command        string // "" is kae run -s; else kae add, with its --restore or without
		// moment is when the launcher signals itself: "early" just before the child
		// starts, "late" as it has ended. The test signals it otherwise, with "wait"
		// while it waits for a busy lock.
		moment string
		// child is what the child does: "stay" until SIGTERM, "apart" the same in a
		// process group of its own, "end" on any signal,
		// "logout" as end without its login, "plain" the default action, "exit" at once,
		// "login" the same with its login.
		child string
		nohup bool
		// closeOutput closes the reader of kae's stdout and stderr.
		closeOutput bool
		// send goes to kae alone, each once the one before it was seen; "^C" and
		// "close" act on the terminal.
		send []string
		want []string // what the child saw
		exit int      // -1: not read; the shell's, or either of two
	}{
		{name: "terminated", child: "end", send: []string{"terminated"}, want: []string{"terminated"}, exit: childExit},
		{name: "interrupted without a terminal", child: "end", send: []string{"interrupt"}, want: []string{"interrupt"}, exit: childExit},
		{name: "hung up without a terminal", child: "end", send: []string{"hangup"}, want: []string{"hangup"}, exit: childExit},
		{name: "child ended by the signal", child: "plain", send: []string{"terminated"}, exit: 128 + int(syscall.SIGTERM)},
		{name: "closed output", child: "logout", closeOutput: true, send: []string{"terminated"}, want: []string{"terminated"}, exit: childExit},
		{name: "ignored hangup", child: "end", nohup: true, send: []string{"hangup", "terminated"}, want: []string{"terminated"}, exit: childExit},
		{name: "before the child", moment: "early", child: "exit", exit: 128 + int(syscall.SIGINT)},
		// The signal can arrive after the hold has ended, and then it ends kae.
		{name: "after the child", moment: "late", child: "exit", exit: -1},
		{name: "waiting for a lock", moment: "wait", child: "exit", send: []string{"interrupt"}, exit: -1},
		{name: "Ctrl-C", terminal: leader, child: "stay", send: []string{"^C", "terminated"}, want: []string{"interrupt", "terminated"}, exit: childExit},
		{name: "Ctrl-C with the child in its own group", terminal: leader, child: "apart", send: []string{"^C", "terminated"}, want: []string{"interrupt", "terminated"}, exit: childExit},
		{name: "terminal closed with the child in its own group", terminal: job, child: "apart", send: []string{"close", "terminated"}, want: []string{"hangup", "terminated"}, exit: -1},
		{name: "hung up with its terminal open", terminal: job, child: "stay", send: []string{"hangup", "terminated"}, want: []string{"hangup", "terminated"}, exit: -1},
		{name: "terminal closed under its shell", terminal: job, child: "stay", send: []string{"close", "terminated"}, want: []string{"hangup", "terminated"}, exit: -1},
		{name: "terminal closed and passed on by its shell", terminal: passes, child: "stay", send: []string{"close", "terminated"}, want: []string{"hangup", "terminated"}, exit: -1},
		{name: "terminal closed", terminal: leader, child: "end", send: []string{"close"}, want: []string{"hangup"}, exit: childExit},
		{name: "login terminated", command: "add --restore", child: "end", send: []string{"terminated"}, want: []string{"terminated"}, exit: constants.ExitOK},
		{name: "login hung up without a terminal", command: "add --restore", child: "end", send: []string{"hangup"}, want: []string{"hangup"}, exit: constants.ExitOK},
		{name: "Ctrl-C in a login", command: "add --restore", terminal: leader, child: "stay", send: []string{"^C", "terminated"}, want: []string{"interrupt", "terminated"}, exit: constants.ExitOK},
		{name: "terminal closed in a login", command: "add --restore", terminal: leader, child: "end", send: []string{"close"}, want: []string{"hangup"}, exit: -1},
		{name: "interrupted login that had logged out", command: "add --restore", child: "logout", send: []string{"interrupt"}, want: []string{"interrupt"}, exit: constants.ExitAuthMissing},
		{name: "the same without --restore", command: "add", child: "logout", send: []string{"interrupt"}, want: []string{"interrupt"}, exit: constants.ExitAuthMissing},
		{name: "before the login", command: "add --restore", moment: "early", child: "exit", exit: 128 + int(syscall.SIGINT)},
		{name: "after the login", command: "add --restore", moment: "late", child: "login", exit: -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), runSignalsHang)
			defer cancel()
			home := t.TempDir()
			argv := []string{os.Args[0], "-test.run=^TestPreviousLoginReturnsAfterASignal$", "--", "launcher", tc.command, tc.moment, tc.child}
			if tc.nohup {
				argv = append([]string{"/bin/sh", "-c", `trap "" HUP; exec "$0" "$@"`}, argv...)
			}
			switch tc.terminal {
			case job:
				argv = append([]string{"/bin/sh", "-c", `"$0" "$@"; exit`}, argv...)
			case passes:
				argv = append([]string{"/bin/sh", "-c", `trap 'trap "" HUP; kill -HUP 0' HUP; "$0" "$@" & wait; wait`}, argv...)
			}
			cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
			cmd.Dir = home
			cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin", "TMPDIR=" + t.TempDir()}
			reports, report := testPipe(t)
			cmd.ExtraFiles = []*os.File{report}
			var terminal *os.File
			if tc.terminal == none {
				output, write := testPipe(t)
				cmd.Stdout, cmd.Stderr = write, write
				if tc.closeOutput {
					_ = output.Close()
				}
				cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
			} else {
				var side *os.File
				terminal, side = openTestTerminal(t)
				cmd.Stdin, cmd.Stdout, cmd.Stderr = side, side, side
				cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
				defer side.Close()
				if !slices.Contains(tc.send, "close") {
					// macOS keeps an exiting process until its output is read.
					go func() { _, _ = io.Copy(io.Discard, terminal) }()
				}
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			_ = report.Close()
			if side, ok := cmd.Stdin.(*os.File); ok {
				_ = side.Close()
			}
			deadline, _ := ctx.Deadline()
			if err := reports.SetReadDeadline(deadline); err != nil {
				t.Fatal(err)
			}
			lines := bufio.NewReader(reports)
			next := func() string {
				line, err := lines.ReadString('\n')
				if err != nil && !errors.Is(err, io.EOF) {
					t.Fatalf("waiting for a report: %v", err)
				}
				return strings.TrimSpace(line)
			}
			kae, err := strconv.Atoi(next())
			if err != nil {
				t.Fatalf("the launcher did not start: %v", err)
			}
			t.Cleanup(func() { _ = syscall.Kill(kae, syscall.SIGKILL) })
			var saw []string
			if tc.moment == "" || tc.moment == "wait" {
				if line := next(); line != "ready" {
					t.Fatalf("the child did not start: %q", line)
				}
				for i, send := range tc.send {
					switch send {
					case "^C":
						_, err = terminal.WriteString("\x03")
					case "close":
						err = terminal.Close()
					default:
						err = syscall.Kill(kae, runSignalsNamed(send))
					}
					if err != nil {
						t.Fatal(err)
					}
					// An ignored signal is never seen.
					if i+1 < len(tc.send) && !tc.nohup {
						saw = append(saw, next())
					}
				}
			}
			// The pipe ends once kae and its child have.
			for line := next(); line != ""; line = next() {
				saw = append(saw, line)
			}
			_ = cmd.Wait()
			if status := cmd.ProcessState.Sys().(syscall.WaitStatus); tc.moment == "wait" && (!status.Signaled() || status.Signal() != syscall.SIGINT) {
				t.Errorf("kae ended with %v, want the interrupt", cmd.ProcessState)
			}
			if !slices.Equal(saw, tc.want) {
				t.Errorf("the child saw %q, want %q", saw, tc.want)
			}
			if got := cmd.ProcessState.ExitCode(); tc.exit >= 0 && got != tc.exit {
				t.Errorf("kae ended with %v, want exit %d", cmd.ProcessState, tc.exit)
			}
			app := testAppAtHome(home, nil)
			if live := readFile(t, codexAuthFile(app)); !strings.Contains(live, "rt-side") {
				t.Errorf("the previous login was not restored: %s", live)
			}
			refreshes := slices.Contains([]string{"stay", "apart", "end", "login"}, tc.child)
			if saved := snapshotPayload(t, app, testBackend(t, app), constants.ToolCodex, "main"); strings.Contains(saved, runSignalsRefreshed) != refreshes {
				t.Errorf("refreshed login in the snapshot: want %v: %s", refreshes, saved)
			}
		})
	}
}

// ignoredSignals are the signals this process was started with ignored, as in the
// background or under nohup. signal.Ignored forgets one that any test has read since,
// although it is ignored again.
var ignoredSignals = slices.DeleteFunc([]os.Signal{syscall.SIGINT, syscall.SIGHUP},
	func(sig os.Signal) bool { return !signal.Ignored(sig) })

// stopIgnoringSignals gives what t starts the default action of ignoredSignals: a signal
// that t reads is back to it there.
func stopIgnoringSignals(t *testing.T) {
	t.Helper()
	for _, sig := range ignoredSignals {
		signal.Notify(make(chan os.Signal, 1), sig)
		t.Cleanup(func() { signal.Ignore(sig) })
	}
}

func openTestTerminalEnd(t *testing.T, path string) *os.File {
	t.Helper()
	file, err := os.OpenFile(path, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	return file
}

func runSignalsNamed(name string) syscall.Signal {
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP} {
		if sig.String() == name {
			return sig
		}
	}
	panic("unknown signal " + name)
}

// runSignalsLauncher is kae run -s codex main, or kae add codex main, with side live.
func runSignalsLauncher(t *testing.T, command, moment, child string) int {
	app := testAppAtHome(os.Getenv("HOME"), nil)
	seedCodexAccounts(t, app) // side is live
	childCmd := []string{os.Args[0], "-test.run=^TestPreviousLoginReturnsAfterASignal$", "--", "child", child, codexAuthFile(app)}
	runner.RunInteractive = func(ctx context.Context, req runner.Request) (int, error) {
		req.Name, req.Args = childCmd[0], childCmd[1:] // in place of codex login
		if moment == "early" {
			// The second one is seen here only after the first has reached every reader.
			seen := make(chan os.Signal, 1)
			signal.Notify(seen, syscall.SIGINT)
			for range 2 {
				_ = syscall.Kill(os.Getpid(), syscall.SIGINT)
				<-seen
			}
		}
		code, err := osRunInteractive(ctx, req)
		if moment == "late" {
			_ = syscall.Kill(os.Getpid(), syscall.SIGINT)
		}
		return code, err
	}
	reports := os.NewFile(3, "reports")
	defer runtime.KeepAlive(reports) // open until kae is done, for the test to see its end
	if moment == "wait" {
		held, err := lock.Acquire(app.Paths.LocksDir(), constants.ToolCodex)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(held.Release) // a lock that nothing refers to is released
		app.sleepForTest = func(time.Duration) {
			fmt.Fprintln(reports, "ready")
			time.Sleep(runSignalsHang)
		}
	}
	fmt.Fprintln(reports, os.Getpid())
	if command != "" {
		return runLogin(context.Background(), app, commonOpts{Format: formatText}, constants.ToolCodex, "main", command == "add --restore")
	}
	return runRun(context.Background(), app, commonOpts{Format: formatText}, runModeShared, constants.ToolCodex, "main", childCmd)
}

func runSignalsChild(does, login string) int {
	reports := os.NewFile(3, "reports")
	refresh := func() error {
		return os.WriteFile(login, []byte(consistentLogin(conflictAcctMain, runSignalsRefreshed)), 0o600)
	}
	switch does {
	case "exit":
		return 7
	case "login":
		if err := refresh(); err != nil {
			fmt.Fprintln(reports, err)
		}
		return 0
	}
	time.AfterFunc(runSignalsHang, func() { os.Exit(1) })
	if does == "apart" {
		if err := syscall.Setpgid(0, 0); err != nil {
			fmt.Fprintln(reports, err)
			return 1
		}
		does = "stay"
	}
	received := make(chan os.Signal, 8)
	for _, sig := range []os.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP} {
		if does != "plain" && !signal.Ignored(sig) {
			signal.Notify(received, sig)
		}
	}
	fmt.Fprintln(reports, "ready")
	for sig := range received {
		fmt.Fprintln(reports, sig)
		if does == "stay" && sig != syscall.SIGTERM {
			continue
		}
		var err error
		if does == "logout" {
			err = os.Remove(login)
		} else {
			err = refresh()
		}
		if err != nil {
			fmt.Fprintln(reports, err)
		}
		return 7
	}
	return 1
}
