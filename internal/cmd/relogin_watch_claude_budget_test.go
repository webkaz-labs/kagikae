package cmd

import (
	"context"
	"io"
	"os"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

// Only the scheduled pass gives the revision worker its own limit.
func TestScheduledClaudePassHasItsOwnRevisionBudget(t *testing.T) {
	app, capture, home := selectedClaudeDeadlineFixture(t)
	holdClaudeRevisionBudget(t, time.Minute)
	original := runner.RunOwnedProtocolPipeGroup
	t.Cleanup(func() { runner.RunOwnedProtocolPipeGroup = original })
	var left time.Duration
	runner.RunOwnedProtocolPipeGroup = func(ctx context.Context, _, _ string, _, _ []string, _ func(io.WriteCloser, io.Reader) error) error {
		deadline, ok := ctx.Deadline()
		if !ok {
			t.Fatal("the worker has no limit")
		}
		left = time.Until(deadline)
		return os.ErrInvalid
	}
	read := func(ctx context.Context, app *App) time.Duration {
		left = 0
		_, _ = app.boundedClaudeLoginRevision(ctx, app.Paths.DataDir, capture.Name, app.claudeDeadlineOwner(ctx, capture, home))
		return left
	}
	if got := read(t.Context(), app); got <= claudeScheduledRevisionBudget {
		t.Fatalf("a command waits %v", got)
	}
	ran := false
	if _, err := app.scheduledClaudeAccountPass(t.Context(), func(context.Context) bool { return true },
		func(ctx context.Context, pinned *App, _ paths.Paths, _ account.Account, _ func(context.Context) bool) reloginWatchRow {
			ran = true
			if got := read(ctx, pinned); got <= 0 || got > claudeScheduledRevisionBudget {
				t.Errorf("the pass waits %v", got)
			}
			return reloginWatchRow{}
		}); err != nil || !ran {
		t.Fatalf("pass ran %t, %v", ran, err)
	}
}
