//go:build darwin

package claude

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/runner"
)

// The worker's single supervision loop. A fake clock advances one poll per
// tick; the reply arrives at replyAt ticks (never when negative), a lock of
// this process appears at appearAt ticks and the lock is removed at releaseAt
// ticks, as a finished renewal would. The exchange never ends here, so every
// case ends with a stop. Limits: settle 10 polls, reply 500, exit 20; each
// counts from the last poll that saw the renewal.
func TestStoreRenewalWaitSupervisesTheClient(t *testing.T) {
	shortStoreRefreshWait(t)
	group := unix.Getpgrp()
	mine, foreign := runner.ClaudeRefreshSelf{Group: group}, runner.ClaudeRefreshSelf{Group: -1}
	const never = -1
	for _, tc := range []struct {
		name string
		// "child" is a renewal held by a live member of the client's group.
		lock                         string // "", "self", "other", "unknown", "leftover", "child"
		self                         runner.ClaudeRefreshSelf
		exited                       bool
		replyAt, appearAt, releaseAt int
		foreignAt                    int
		wantClose, wantStop          int
	}{
		{name: "no lock after the reply waits the settle period, which is not proof", self: foreign, wantClose: 10, wantStop: 30},
		{name: "own renewal keeps the input open until it ends", lock: "self", self: mine, releaseAt: 500, wantClose: 500, wantStop: 520},
		{name: "unattributed new lock keeps the input open", lock: "unknown", self: foreign, releaseAt: 500, wantClose: 500, wantStop: 520},
		{name: "another live client's renewal does not block", lock: "other", self: foreign, wantClose: 0, wantStop: 20},
		{name: "a foreign renewal replaces a lock seen during the read", lock: "unknown", self: foreign, foreignAt: 5, wantClose: 5, wantStop: 25},
		{name: "leftover from before the read ends after settle", lock: "leftover", self: foreign, wantClose: 10, wantStop: 30},
		{name: "exited client with an unattributed lock is closed and stopped", lock: "unknown", self: foreign, exited: true, wantClose: 0, wantStop: 20},
		{name: "exited client whose group still renews is not stopped", lock: "child", exited: true, releaseAt: 300, wantClose: 300, wantStop: 320},
		{name: "unresponsive client without a lock is stopped", self: foreign, replyAt: never, wantClose: never, wantStop: 500},
		{name: "renewal before the reply is not stopped and a stall after it is", lock: "self", self: mine, replyAt: never, releaseAt: 800, wantClose: never, wantStop: 1299},
		{name: "unattributed lock before the reply is not stopped", lock: "unknown", self: foreign, replyAt: never, releaseAt: 900, wantClose: never, wantStop: 1399},
		{name: "a reply after the renewal closes once the lock is gone", lock: "self", self: mine, replyAt: 300, releaseAt: 600, wantClose: 600, wantStop: 620},
		{name: "a renewal after the close is not stopped and an EOF stall after it is", self: mine, appearAt: 15, releaseAt: 200, wantClose: 10, wantStop: 219},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if tc.lock == "leftover" {
				if err := os.WriteFile(filepath.Join(store, storeRefreshLockOwner), []byte("{}"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			before := snapshotStoreLock(store)
			self := tc.self
			switch tc.lock {
			case "child":
				member := exec.Command("/bin/sleep", "30")
				member.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
				if err := member.Start(); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = member.Process.Kill(); _, _ = member.Process.Wait() })
				var ok bool
				if self, ok = runner.CaptureClaudeRefreshSelf(member.Process.Pid); !ok {
					t.Fatal("the group member was not captured")
				}
				if err := writeStoreOwner(store, member.Process.Pid, os.Getpid()); err != nil {
					t.Fatal(err)
				}
			case "self", "other":
				if err := writeStoreOwner(store, os.Getpid(), os.Getppid()); err != nil {
					t.Fatal(err)
				}
			case "unknown":
				if err := os.Mkdir(filepath.Join(store, storeRefreshLock), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			replied, ended := make(chan struct{}), make(chan struct{})
			if tc.replyAt == 0 {
				close(replied)
			}
			clock, ticks, closedAt, stoppedAt := time.Unix(0, 0), 0, never, never
			storeRenewalWait{
				store: store, before: before,
				owner: func() (bool, bool) {
					owner, _ := runner.ClassifyClaudeRefreshLock(store, self)
					return owner == runner.ClaudeRefreshLockSelf, owner == runner.ClaudeRefreshLockOther
				},
				running: runner.ClaudeRefreshGroupMayBeRunning,
				exited:  func() bool { return tc.exited },
				now:     func() time.Time { return clock },
				tick: func() <-chan time.Time {
					ticks++
					clock = clock.Add(storeRefreshPoll)
					if ticks == tc.replyAt {
						close(replied)
					}
					if ticks == tc.appearAt {
						if err := writeStoreOwner(store, os.Getpid(), os.Getppid()); err != nil {
							t.Fatal(err)
						}
					}
					if ticks == tc.foreignAt {
						if err := os.Remove(filepath.Join(store, storeRefreshLock)); err != nil {
							t.Fatal(err)
						}
						if err := writeStoreOwner(store, os.Getpid(), os.Getppid()); err != nil {
							t.Fatal(err)
						}
						if owner, why := runner.ClassifyClaudeRefreshLock(store, self); owner != runner.ClaudeRefreshLockOther {
							t.Fatalf("replacement holder is not foreign: %v (%s)", owner, why)
						}
					}
					if ticks == tc.releaseAt {
						_ = os.Remove(filepath.Join(store, storeRefreshLockOwner))
						_ = os.Remove(filepath.Join(store, storeRefreshLock))
					}
					if ticks > 5000 {
						t.Fatal("the loop did not end")
					}
					ch := make(chan time.Time, 1)
					ch <- clock
					return ch
				},
			}.supervise(replied, ended, func() {
				if closedAt == never {
					closedAt = ticks
				}
			}, func() { stoppedAt = ticks })
			if closedAt != tc.wantClose || stoppedAt != tc.wantStop {
				t.Fatalf("closed at %d, stopped at %d; want %d, %d", closedAt, stoppedAt, tc.wantClose, tc.wantStop)
			}
		})
	}
}
