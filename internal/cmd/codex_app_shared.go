package cmd

import (
	"context"
	"slices"

	"github.com/webkaz-labs/kagikae/internal/runner"
)

// sharedChatGPTProcesses is the process ids of the open ChatGPT apps that are not
// kae's: the shared ChatGPT app. known is false when macOS does not answer, and when
// an app of kae's starts, stops or cannot be identified meanwhile. kae's apps are
// read on both sides of the list, so one that quits or starts in between is not
// taken for the shared app.
func (app *App) sharedChatGPTProcesses(ctx context.Context, bundle string) (pids []int, known bool) {
	if app.codexAppLockHeld() {
		return nil, false
	}
	own := app.runningCodexApps()
	all, err := app.chatGPTInstances(ctx, bundle)
	if err != nil {
		return nil, false
	}
	own = append(own, app.runningCodexApps()...)
	if slices.Contains(own, 0) || app.codexAppLockHeld() {
		return nil, false
	}
	return slices.DeleteFunc(all, func(pid int) bool { return slices.Contains(own, pid) }), true
}

// frontSharedChatGPT brings the shared ChatGPT app to the front beside an app kae
// opened and reports whether macOS confirmed it. The start time of the process is
// the same before and after, so the process that came to the front is the one that
// was listed. Under a dry run it reports whether an open would try.
func (app *App) frontSharedChatGPT(ctx context.Context, bundle string, shared []int, dryRun bool) bool {
	if len(shared) != 1 {
		return false
	}
	pid := shared[0]
	birth, err := app.processBirth(pid)
	if err != nil || slices.Contains(app.runningCodexApps(), pid) {
		return false
	}
	if dryRun {
		return true
	}
	ctx, cancel := context.WithTimeout(ctx, app.desktopQueryLimit())
	defer cancel()
	if front, err := app.desktopController().Front(ctx, bundle, pid); err != nil || !front {
		return false
	}
	after, err := app.processBirth(pid)
	return err == nil && after == birth
}

func (app *App) processBirth(pid int) (string, error) {
	if app.processBirthForTest != nil {
		return app.processBirthForTest(pid)
	}
	return runner.ProcessBirth(pid)
}
