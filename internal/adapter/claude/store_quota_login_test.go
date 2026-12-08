package claude

import (
	"io/fs"
	"math"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/runner"
)

// No test reaches the real login Keychain: every read in this package's test
// binary, including the worker processes it starts, sees a present item.
func init() {
	storeQuotaLoginHome = func(string, []string) bool { return true }
	storeLoginItemPresent = func(string, string, string) (bool, error) { return true, nil }
}

func stubStoreLoginHome(t *testing.T, ok bool) {
	t.Helper()
	previous := storeQuotaLoginHome
	t.Cleanup(func() { storeQuotaLoginHome = previous })
	storeQuotaLoginHome = func(string, []string) bool { return ok }
}

func TestLoginHomeMatchesTheLoginUser(t *testing.T) {
	login := &user.User{Uid: "501", Username: "main", HomeDir: "/Users/main"}
	for _, tc := range []struct {
		name, uid, home string
		session         []string
		want            bool
	}{
		{name: "own home", uid: "501", home: "/Users/main", session: []string{"USER=main", "LOGNAME=main"}, want: true},
		{name: "no session names", uid: "501", home: "/Users/main", want: true},
		{name: "other home", uid: "501", home: "/Users/side"},
		{name: "unclean home", uid: "501", home: "/Users/main/"},
		{name: "other user record", uid: "502", home: "/Users/main"},
		{name: "session names another user", uid: "501", home: "/Users/main", session: []string{"USER=side"}},
		{name: "login name names another user", uid: "501", home: "/Users/main", session: []string{"LOGNAME=side"}},
	} {
		if got := loginHomeMatches(login, tc.uid, tc.home, tc.session); got != tc.want {
			t.Errorf("%s: got %v", tc.name, got)
		}
	}
	if loginHomeMatches(&user.User{Uid: "501", Username: "main", HomeDir: "/"}, "501", "/", nil) || loginHomeMatches(nil, "501", "/Users/main", nil) {
		t.Fatal("accepted the root home or a missing record")
	}
}

// stubStoreLoginItem records the exact addresses the worker verifies.
func stubStoreLoginItem(t *testing.T, present func(call int) bool) *[]string {
	t.Helper()
	previous := storeLoginItemPresent
	t.Cleanup(func() { storeLoginItemPresent = previous })
	var seen []string
	storeLoginItemPresent = func(path, service, account string) (bool, error) {
		seen = append(seen, path+"|"+service+"|"+account)
		return present(len(seen)), nil
	}
	return &seen
}

func TestStoreQuotaHomeLinksOnlyTheLoginKeychain(t *testing.T) {
	work := t.TempDir()
	login := filepath.Join(t.TempDir(), "Library", "Keychains", "login.keychain-db")
	home, err := prepareStoreQuotaHome(work, login)
	if err != nil || home != filepath.Join(work, "home") || !storeQuotaHomeIntact(home, login) {
		t.Fatalf("home %q, %v", home, err)
	}
	if storeQuotaHomeIntact(home, login+"x") {
		t.Fatal("a different login path counted as the link's target")
	}
	assertStoreQuotaHomeEntries(t, home, login)
	empty, err := prepareStoreQuotaHome(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	assertStoreQuotaHomeEntries(t, empty, "")
}

// assertStoreQuotaHomeEntries checks that home holds only the login link to
// login, or nothing when login is empty.
func assertStoreQuotaHomeEntries(t *testing.T, home, login string) {
	t.Helper()
	var entries []string
	err := filepath.WalkDir(home, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(home, path)
		if d.Type()&fs.ModeSymlink != 0 {
			target, _ := os.Readlink(path)
			rel += " -> " + target
		}
		entries = append(entries, rel)
		return nil
	})
	want := []string{"."}
	if login != "" {
		want = append(want, "Library", filepath.Join("Library", "Keychains"), filepath.Join("Library", "Keychains", "login.keychain-db")+" -> "+login)
	}
	if err != nil || !slices.Equal(entries, want) {
		t.Fatalf("client HOME entries = %q, %v; want %q", entries, err, want)
	}
}

// TestStoreRenewalWaitHoldsTheCloseOnlyForARunningGroup drives the supervise
// loop with a fake clock and fake group liveness. A renewal lock of the
// client's own or an unattributed one that appeared during the read holds the
// input open past every time limit while the group may be running, and lets
// it close once the client's positive group has no running member.
func TestStoreRenewalWaitHoldsTheCloseOnlyForARunningGroup(t *testing.T) {
	const forever = math.MaxInt
	// release is a tick past the reply, settle and exit limits.
	release := 3 * int(storeQuotaReplyLimit/storeRefreshPoll)
	for _, tc := range []struct {
		name  string
		group int
		mine  bool
		// lockUntil and runUntil are the ticks at which the lock goes away
		// and the group stops having a running member. A running group also
		// stands for a failed enumeration, which reports the group running.
		lockUntil, runUntil, wantClose int
	}{
		{name: "own lock, idle group", group: 4242, mine: true, lockUntil: forever, runUntil: 0, wantClose: 0},
		{name: "unattributed lock, idle group", group: 4242, lockUntil: forever, runUntil: 0, wantClose: 0},
		{name: "own lock, running group", group: 4242, mine: true, lockUntil: forever, runUntil: release, wantClose: release},
		{name: "unattributed lock, running group", group: 4242, lockUntil: forever, runUntil: release, wantClose: release},
		{name: "own lock, no group", group: 0, mine: true, lockUntil: release, runUntil: forever, wantClose: release},
		{name: "own lock, group one", group: 1, mine: true, lockUntil: release, runUntil: forever, wantClose: release},
		{name: "unattributed lock, no group", group: 0, lockUntil: release, runUntil: forever, wantClose: release},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := t.TempDir()
			before := snapshotStoreLock(store)
			lockPath := filepath.Join(store, storeRefreshLock)
			if err := os.WriteFile(lockPath, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			replied, ended := make(chan struct{}), make(chan struct{})
			close(replied)
			clock, tick, closedAt, stopped := time.Unix(0, 0), 0, -1, false
			storeRenewalWait{
				store: store, group: tc.group, before: before,
				owner: func(string, runner.ClaudeRefreshSelf) (runner.ClaudeRefreshLockOwner, string) {
					if tc.mine && tick < tc.lockUntil {
						return runner.ClaudeRefreshLockSelf, ""
					}
					return runner.ClaudeRefreshLockUnknown, ""
				},
				// The contract of the runner's check: no positive group is
				// never running.
				running: func(group int) bool {
					if group != tc.group {
						t.Fatalf("checked group %d", group)
					}
					return group > 1 && tick < tc.runUntil
				},
				// The client is not captured: only its closed input ends it.
				exited: func() bool { return closedAt >= 0 },
				tick: func() <-chan time.Time {
					if tick++; tick > 2*release {
						t.Fatalf("the loop neither closed nor returned by tick %d", tick)
					}
					if tick == tc.lockUntil {
						if err := os.Remove(lockPath); err != nil {
							t.Fatal(err)
						}
					}
					clock = clock.Add(storeRefreshPoll)
					c := make(chan time.Time, 1)
					c <- clock
					return c
				},
				now: func() time.Time { return clock },
			}.supervise(replied, ended, func() {
				if closedAt >= 0 {
					t.Fatal("closable ran twice")
				}
				closedAt = tick
				// The exchange ends once its input closes.
				close(ended)
			}, func() { stopped = true })
			if closedAt != tc.wantClose || stopped {
				t.Fatalf("closed at tick %d, stopped %v; want close at %d without a stop", closedAt, stopped, tc.wantClose)
			}
			if _, err := os.Lstat(lockPath); (tc.lockUntil == forever) != (err == nil) {
				t.Fatalf("lock entry: %v", err)
			}
		})
	}
}
