package cmd

import (
	"context"
	"os"
	"strings"

	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

// cmdEdit opens the config file in the user's editor and re-validates it:
//
//	kae edit
//
// Editor resolution: $VISUAL, then $EDITOR, then vi. A missing config is
// pointed at kae init instead of editing an empty file; an invalid result
// exits 2 with the parse error so the mistake is visible immediately.
func cmdEdit(ctx context.Context, args []string, newApp func(string) *App) int {
	flags, positionals := splitArgs(args)
	opts, ok := parseCommon("edit", flags, false, nil)
	if !ok {
		return constants.ExitUsage
	}
	if len(positionals) != 0 {
		return usageLine("edit")
	}
	app := newApp(opts.ConfigPath)
	return runEdit(ctx, app, opts)
}

func runEdit(ctx context.Context, app *App, opts commonOpts) int {
	if _, err := os.Stat(app.ConfigPath); os.IsNotExist(err) {
		return finish(opts, app.errConfigNotFound())
	}
	held, err := app.acquireConfigLock()
	if err != nil {
		return finish(opts, err)
	}
	defer held.Release()
	editor := app.Env.Getenv("VISUAL")
	if editor == "" {
		editor = app.Env.Getenv("EDITOR")
	}
	if editor == "" {
		editor = "vi"
	}
	// $VISUAL/$EDITOR may carry arguments ("code --wait"); split on spaces.
	parts := strings.Fields(editor)
	code, err := runner.RunInteractive(ctx, runner.Request{Name: parts[0], Args: append(parts[1:], app.ConfigPath), Dir: callerDir(), Env: runner.Environ(keepClaudeRun(ctx, nil, false)...)})
	if err != nil {
		return finish(opts, l10n.Errorf("launch editor %s: %w", parts[0], err))
	}
	if code != 0 {
		return finish(opts, errf(constants.ExitError,
			"editor %s exited with %d; the config is left as the editor last saved it; nothing is rolled back", parts[0], code))
	}
	_, warnings, err := config.Load(app.ConfigPath)
	if err != nil {
		return finish(opts, errf(constants.ExitInvalidConfig,
			"config %s is invalid after editing: %v; run: kae edit",
			app.displayPath(app.ConfigPath), err))
	}
	for _, warning := range warnings {
		warnMessage(warning)
	}
	reportf("Config OK: %s", app.displayPath(app.ConfigPath))
	return constants.ExitOK
}
