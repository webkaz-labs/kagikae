package cmd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAwaitClaudeUpstreamRefresh(t *testing.T) {
	for _, tc := range []struct {
		name      string
		lock      bool
		releaseAt int // poll that removes the lock; 0 never
		cancelAt  int // poll that cancels the context; 0 never
		want      error
		polls     int
	}{
		{name: "no lock", want: nil, polls: 0},
		{name: "released during the wait", lock: true, releaseAt: 3, want: nil, polls: 3},
		{name: "held past the limit", lock: true, want: errClaudeUpstreamRefresh, polls: int(claudeUpstreamRefreshLimit / claudeUpstreamRefreshPoll)},
		{name: "cancelled while waiting", lock: true, cancelAt: 2, want: context.Canceled, polls: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			dir := t.TempDir()
			lock := filepath.Join(dir, ".oauth_refresh.lock")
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
			if err := app.awaitClaudeUpstreamRefresh(ctx, dir); !errors.Is(err, tc.want) || polls != tc.polls {
				t.Fatalf("got %v after %d polls, want %v after %d", err, polls, tc.want, tc.polls)
			}
		})
	}
}
