package cmd

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
)

func TestAwaitClaudeUpstreamRefresh(t *testing.T) {
	for _, tc := range []struct {
		name      string
		lock      bool
		releaseAt int  // poll that removes the lock; 0 never
		cancelAt  int  // poll that cancels the context; 0 never
		want      bool // the lock was released
		polls     int
	}{
		{name: "no lock", want: true, polls: 0},
		{name: "released during the wait", lock: true, releaseAt: 3, want: true, polls: 3},
		{name: "held past the limit", lock: true, want: false, polls: int(claudeUpstreamRefreshLimit / claudeUpstreamRefreshPoll)},
		{name: "cancelled while waiting", lock: true, cancelAt: 2, want: false, polls: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			dir := t.TempDir()
			lock := filepath.Join(dir, claude.UpstreamRefreshLock)
			if tc.lock {
				if err := os.Mkdir(lock, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			polls := 0
			app.sleepForTest = func(time.Duration) {
				polls++
				if polls == tc.releaseAt {
					if err := os.Remove(lock); err != nil {
						t.Fatal(err)
					}
				}
				if polls == tc.cancelAt {
					cancel()
				}
			}
			if got := app.awaitClaudeUpstreamRefresh(ctx, dir); got != tc.want || polls != tc.polls {
				t.Fatalf("released = %v after %d polls, want %v after %d", got, polls, tc.want, tc.polls)
			}
		})
	}
}
