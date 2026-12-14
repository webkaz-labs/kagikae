package cmd

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"

	"github.com/webkaz-labs/kagikae/internal/constants"
)

func runCurrentArgs(ctx context.Context, opts commonOpts, flags runFlagValues, mode string, positionals, args []string, newApp func(string) *App) int {
	if len(positionals) != 1 || (positionals[0] != constants.ToolClaude && positionals[0] != constants.ToolCodex) ||
		mode != runModeDefault || opts.DryRun || flags.profile != "" || flags.resume != nil || flags.replace ||
		flags.status || flags.pid != nil || flags.thread != nil || flags.noPrompt || flags.terminalLocal || len(flags.passEnv) != 0 {
		return finish(opts, errf(constants.ExitUsage, "run --current takes claude or codex and optional tool arguments after --").
			withReason(constants.RunReasonUnsupportedOption))
	}
	tool := positionals[0]
	app := newApp(opts.ConfigPath)
	if mark := inheritedClaudeRun(ctx); tool == constants.ToolClaude && mark.active() {
		// Inside a claude kae run -s child: start claude as kae's entry does.
		return finish(opts, startClaudeThroughEntry(app.Paths.ClaudeRunEntryDir(), args, mark, app.Env.Getenv, app.isKaeManagedHomeOverride))
	}
	name, err := app.currentRunAccount(ctx, tool)
	if err != nil {
		return finish(opts, err)
	}
	child := append([]string{tool}, args...)
	if name == "" {
		// A named launch asks in runRun; this one starts the tool directly.
		if err := app.prepareClaudeLaunch(ctx, tool); err != nil {
			return finish(opts, err)
		}
		return launchSharedConfigChild(ctx, opts, tool, nil, nil, child)
	}
	opts.RunExistingLogin = true
	return runRun(ctx, app, opts, runModeSharedConfig, tool, name, child)
}

func (app *App) currentRunAccount(ctx context.Context, tool string) (string, error) {
	// Preserve activated pins and explicit upstream homes without bypassing managed leases.
	if tool == constants.ToolCodex && app.Env.Getenv(isolationEnvVar(tool)) != "" {
		selection, err := app.selectCodexRunHome()
		if selection.dir != nil {
			selection.dir.Close()
		}
		if selection.name != "" {
			return "", errf(constants.ExitUnsafeRefused, "start another managed %s session from an ordinary shell", "Codex")
		}
		return "", err
	}
	home := app.Env.Getenv(isolationEnvVar(tool))
	credential := app.Env.Getenv(credentialEnvVar(tool))
	if tool == constants.ToolClaude && home == "" && claudeRealHomeRefLine(app.Paths, app.Env.Home, credential) {
		// A shell inside an ordinary Claude inherits kae's user settings
		// reference; it is the global Claude, not a bound shell.
		credential = ""
	}
	// A generation of an account's managed login in the credential variable is
	// the managed line an opted-in binding exports, not a managed launch path
	// (docs/ADAPTERS.md § Managed login source), unless kae launched this
	// process as a managed child.
	managedLine := tool == constants.ToolClaude && claudeManagedLinePlace(app.Paths, credential) != "" &&
		claudeRunChild(app.Env.Getenv) == ""
	if tool == constants.ToolClaude && (app.isClaudeSharedLaunchPath(home) || (!managedLine && app.isClaudeSharedLaunchPath(credential))) {
		return "", errf(constants.ExitUnsafeRefused, "start another managed %s session from an ordinary shell", "Claude")
	}
	if home != "" || credential != "" {
		return "", nil
	}
	if err := app.requireConfig(); err != nil {
		return "", err
	}
	st, err := app.loadState()
	if err != nil {
		return "", err
	}
	if st.Synced[tool] != "" {
		return "", errf(constants.ExitUnsafeRefused, "activate the isolated shell for %s before launching it", tool)
	}
	cwd, err := cwdAbs()
	if err != nil {
		return "", err
	}
	cwd, err = filepath.EvalSymlinks(cwd)
	if err != nil {
		return "", err
	}
	global := app.Paths.MiseGlobalFragmentFile()
	for dir := cwd; ; dir = filepath.Dir(dir) {
		candidate := filepath.Join(dir, fragmentRelPath)
		if !samePath(candidate, global) {
			file := quotaSourceFile{allowMissingParent: true, allowUnownedAbsence: true}
			content, err := file.read(ctx, candidate, false)
			switch {
			case errors.Is(err, fs.ErrNotExist):
			case err != nil:
				return "", errf(constants.ExitUnsafeRefused, "cannot verify the directory binding for %s", tool)
			default:
				bound, err := parseRebindPreviewBinding(string(content))
				if err != nil {
					return "", err
				}
				if bound.Accounts[tool] != "" {
					return "", errf(constants.ExitUnsafeRefused, "activate the pinned shell for %s before launching it", tool)
				}
			}
		}
		if dir == filepath.Dir(dir) {
			break
		}
	}
	return st.Active[tool], nil
}

func (app *App) isClaudeSharedLaunchPath(home string) bool {
	if home == "" {
		return false
	}
	absolute, err := filepath.Abs(home)
	if err != nil {
		return true
	}
	root := app.Paths.GlobalIsolatedHomeDir(constants.ToolClaude, "")
	store := filepath.Base(app.Paths.ClaudeSharedRunDir(""))
	return sharedRunHomeCandidate(root, absolute, store) ||
		sharedRunHomeCandidate(runHomeClassificationPath(root), runHomeClassificationPath(absolute), store)
}

func sharedLoginRequired(tool, account string) error {
	if tool == constants.ToolClaude {
		return claudeManagedLoginMissing(constants.ExitAuthMissing, account)
	}
	err := errf(constants.ExitAuthMissing, "set up the managed login first: kae relogin %s %s --scope shared-config", tool, account)
	if tool == constants.ToolCodex {
		err.withReason(constants.RunReasonCodexSharedLoginRequired)
	}
	return err
}
