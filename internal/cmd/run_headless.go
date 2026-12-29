package cmd

import (
	"context"
	"os"

	"golang.org/x/term"

	"github.com/webkaz-labs/kagikae/internal/constants"
)

func headlessUsage() *cmdError {
	return errf(constants.ExitUsage, "run --headless requires --resume with Claude or Codex and a prompt on non-terminal standard input").withReason(constants.RunReasonUnsupportedOption)
}

func runHeadless(ctx context.Context, opts commonOpts, app *App, tool, name string) int {
	if term.IsTerminal(int(os.Stdin.Fd())) {
		return finish(opts, headlessUsage())
	}
	id := opts.RunResume
	path, err := app.switchHistory(ctx, tool, name, id)
	if err != nil {
		return finish(opts, err)
	}
	if err := app.authorizeHeadless(ctx, tool, name, id, path); err != nil {
		return finish(opts, err)
	}
	opts.switchRecord, opts.headless = path, true
	child := []string{tool, "--no-daemon", "exec", "resume", id, "-"}
	if tool == constants.ToolClaude {
		opts.RunNoPrompt = true
		child = []string{tool, "--print", "--resume", id}
	}
	return runRun(ctx, app, opts, runModeSharedConfig, tool, name, child)
}
