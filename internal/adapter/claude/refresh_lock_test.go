package claude

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestUpstreamRefreshHeld(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		name   string
		lock   time.Duration // age of the lock directory; negative is in the future
		owner  time.Duration
		hasDir bool
		hasRec bool
		closed bool // the credential directory cannot be searched
		want   bool
	}{
		{name: "no lock", want: false},
		{name: "fresh lock", hasDir: true, lock: time.Second, want: true},
		{name: "lock past the client's stale age", hasDir: true, lock: upstreamRefreshStale + time.Second, want: false},
		{name: "lock touched in the future", hasDir: true, lock: -time.Minute, want: true},
		{name: "fresh owner record alone", hasRec: true, owner: time.Second, want: true},
		{name: "stale owner record alone", hasRec: true, owner: 2 * upstreamRefreshStale, want: false},
		{name: "stale owner of a fresh lock", hasDir: true, lock: time.Second, hasRec: true, owner: 2 * upstreamRefreshStale, want: true},
		{name: "unreadable entries count as held", closed: true, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.hasDir {
				path := filepath.Join(dir, storeRefreshLock)
				if err := os.Mkdir(path, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Chtimes(path, now.Add(-tc.lock), now.Add(-tc.lock)); err != nil {
					t.Fatal(err)
				}
			}
			if tc.hasRec {
				path := filepath.Join(dir, storeRefreshLockOwner)
				if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Chtimes(path, now.Add(-tc.owner), now.Add(-tc.owner)); err != nil {
					t.Fatal(err)
				}
			}
			if tc.closed {
				if err := os.Chmod(dir, 0); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
			}
			if got := UpstreamRefreshHeld(dir, now); got != tc.want {
				t.Fatalf("held = %v, want %v", got, tc.want)
			}
			if tc.closed {
				return
			}
			// Observation leaves the entries as they were.
			var staged, present []string
			for name, has := range map[string]bool{storeRefreshLock: tc.hasDir, storeRefreshLockOwner: tc.hasRec} {
				if has {
					staged = append(staged, name)
				}
				if _, err := os.Lstat(filepath.Join(dir, name)); err == nil {
					present = append(present, name)
				}
			}
			slices.Sort(staged)
			slices.Sort(present)
			if !slices.Equal(present, staged) {
				t.Fatalf("entries changed to %v, staged %v", present, staged)
			}
		})
	}
}
