package cmd

import (
	"context"
	"io"
	"os"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

func TestClaudeBrowserPassStatusBesideOpenConversations(t *testing.T) {
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	busy := errf(constants.ExitLockBusy, "in use")
	far, near := now.Add(reloginLeadTime+time.Hour), now.Add(time.Hour)
	for _, tc := range []struct {
		name string
		err  error
		seen scheduledClaudeDeadline
		want string
	}{
		{"not due", busy, scheduledClaudeDeadline{latest: far}, constants.ReloginWatchNotDue},
		{"due", busy, scheduledClaudeDeadline{latest: near}, constants.ReloginWatchRetryLater},
		{"unread", busy, scheduledClaudeDeadline{}, constants.ReloginWatchRetryLater},
		{"rejected", busy, scheduledClaudeDeadline{latest: far, rejected: true}, constants.ReloginWatchRetryLater},
		{"signed out", busy, scheduledClaudeDeadline{latest: far, signedOutUnverified: true}, constants.ReloginWatchRetryLater},
		{"another failure", os.ErrInvalid, scheduledClaudeDeadline{latest: far}, constants.ReloginWatchUnavailable},
	} {
		if got := claudeBrowserPassStatus(tc.err, tc.seen, now); got != tc.want {
			t.Errorf("%s: status %s, want %s", tc.name, got, tc.want)
		}
	}
}

// The scheduled pass runs at a low priority and gives the revision worker longer than
// a command that somebody waits for.
func TestScheduledClaudePassWaitsLongerForTheRevisionWorker(t *testing.T) {
	app, capture, home := selectedClaudeDeadlineFixture(t)
	original := runner.RunOwnedProtocolPipeGroup
	t.Cleanup(func() { runner.RunOwnedProtocolPipeGroup = original })
	var limit time.Duration
	runner.RunOwnedProtocolPipeGroup = func(ctx context.Context, _, _ string, _, _ []string, _ func(io.WriteCloser, io.Reader) error) error {
		deadline, ok := ctx.Deadline()
		if !ok {
			t.Fatal("the worker has no limit")
		}
		limit = time.Until(deadline)
		return os.ErrInvalid
	}
	read := func(ctx context.Context, app *App) time.Duration {
		limit = 0
		_, _ = app.boundedClaudeLoginRevision(ctx, app.Paths.DataDir, capture.Name, app.claudeDeadlineOwner(ctx, capture, home))
		return limit
	}
	if got := read(t.Context(), app); got <= 0 || got > claudeDeadlineRevisionBudget {
		t.Fatalf("a command waits %v", got)
	}
	ran := false
	if _, err := app.scheduledClaudeAccountPass(t.Context(), func(context.Context) bool { return true },
		func(ctx context.Context, pinned *App, _ paths.Paths, _ account.Account, _ func(context.Context) bool) reloginWatchRow {
			ran = true
			if got := read(ctx, pinned); got <= claudeScheduledRevisionLimit/2 || got > claudeScheduledRevisionLimit {
				t.Errorf("the pass waits %v", got)
			}
			return reloginWatchRow{}
		}); err != nil || !ran {
		t.Fatalf("pass ran %t, %v", ran, err)
	}
}
