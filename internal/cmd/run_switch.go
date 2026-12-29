package cmd

import (
	"bufio"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

func switchOnExitUsage() *cmdError {
	return errf(constants.ExitUsage, "run --switch-on-exit requires an interactive --resume with Claude or --terminal-local Codex").withReason(constants.RunReasonUnsupportedOption)
}

func switchHistoryError() *cmdError {
	return errf(constants.ExitUnsafeRefused, "could not confirm that the original shared conversation can be resumed safely")
}

// A normal resume can import an account-local record or fork a Codex thread.
// An unattended launch or a second login must use the existing shared record.
func (app *App) switchHistory(ctx context.Context, tool, name, id string) (string, error) {
	registered, err := app.resumeAccount(ctx, tool, name)
	if err != nil {
		return "", err
	}
	path, err := app.sharedResumePath(tool, name, id)
	if err != nil {
		return "", err
	}
	if tool == constants.ToolCodex && app.previewCodexAction(ctx, registered, path, id) != constants.ResumeActionResume {
		return "", switchHistoryError()
	}
	return path, nil
}

func (app *App) sharedResumePath(tool, name, id string) (string, error) {
	store, state, path := app.resumeRecord(tool, name, id)
	if store != constants.RunConversationStoreShared || state != constants.RunConversationRecordPresent || path == "" {
		return "", switchHistoryError()
	}
	if tool == constants.ToolCodex {
		root, err := app.codexSharedSourceHome()
		if err != nil || !pathWithin(path, filepath.Join(root, codex.HistoryItem)) {
			return "", switchHistoryError()
		}
	}
	return path, nil
}

func (app *App) originalCodexRecord(ctx context.Context, opts commonOpts, name, home string) bool {
	root, err := app.codexSharedSourceHome()
	if err != nil || checkCodexResumeLink(filepath.Join(home, codex.HistoryItem), root) != nil {
		return false
	}
	path, err := app.sharedResumePath(constants.ToolCodex, name, opts.RunResume)
	if err != nil || path != opts.switchRecord {
		return false
	}
	registered, err := app.resumeAccount(ctx, constants.ToolCodex, name)
	if err != nil {
		return false
	}
	effective, ok := codex.ReadLoginIdentity(readCodexHomeLogin(ctx, home))
	if !ok {
		return false
	}
	for _, data := range app.capturedPayloads(ctx, []account.Account{registered}, constants.ToolCodex) {
		saved, known := codex.ReadLoginIdentity(data)
		if known && effective == saved {
			return true
		}
	}
	return false
}

// Check again under the launch leases, after home preparation and any approval.
func (app *App) checkClaudeResumeLaunch(ctx context.Context, opts commonOpts, name string) error {
	if opts.switchRecord == "" {
		return nil
	}
	path, err := app.sharedResumePath(constants.ToolClaude, name, opts.RunResume)
	if err != nil || path != opts.switchRecord || app.resumeAccountChoice(ctx, name, path).Stop != constants.RunAccountChoiceNone {
		return switchHistoryError()
	}
	item, home, err := app.resumeAccountHome(constants.ToolClaude, name)
	if err != nil {
		return switchHistoryError()
	}
	shared, _, err := app.claudeSharedRoots()
	if err != nil || !samePath(filepath.Join(home, item), filepath.Join(shared, item)) {
		return switchHistoryError()
	}
	if opts.headless {
		return app.authorizeHeadless(ctx, constants.ToolClaude, name, opts.RunResume, path)
	}
	return nil
}

func (app *App) nestedRun() bool {
	for _, key := range []string{
		constants.EnvKaeAccount, constants.EnvKaeClaudeRunAccount,
		"ORCH_CHILD", "ORCH_SESSION", "ORCH_PARENT", "ORCH_STATE_ROOT",
		"CODEX_THREAD_ID", "CODEX_SESSION_ID", "CODEX_SANDBOX", "CODEX_TOOL_CALL_ID",
		"CLAUDECODE", "CLAUDE_CODE_ENTRYPOINT", "CLAUDE_CODE_SESSION_ID", "CLAUDE_CODE_CHILD_SESSION",
	} {
		if app.Env.Getenv(key) != "" {
			return true
		}
	}
	return false
}

func runSwitchOnExit(ctx context.Context, opts commonOpts, newApp func(string) *App, source string, child []string) int {
	app := newApp(opts.ConfigPath)
	if app.nestedRun() {
		return finish(opts, errf(constants.ExitUnsafeRefused, "run --switch-on-exit cannot run inside another agent or kae run"))
	}
	tty, ok := app.terminal()
	if ok {
		defer tty.Close()
	}
	if !ok || tty.TTY != nil && (!term.IsTerminal(int(os.Stdout.Fd())) || !term.IsTerminal(int(os.Stderr.Fd()))) {
		return finish(opts, errf(constants.ExitUnsupported, "run --switch-on-exit requires an interactive terminal").withReason(constants.RunReasonTerminalRequired))
	}
	rw, ok := app.terminalIO(tty)
	if !ok {
		return finish(opts, switchOnExitUsage())
	}
	tool, id := child[0], opts.RunResume
	path, err := app.switchHistory(ctx, tool, source, id)
	if err != nil {
		return finish(opts, err)
	}
	opts.switchRecord = path
	code := runRun(ctx, app, opts, runModeSharedConfig, tool, source, child)
	if code != 0 || ctx.Err() != nil {
		return code
	}
	label := "Codex"
	if tool == constants.ToolClaude {
		label = "Claude"
	}
	next := switchAnswer(rw, l10n.Sprintf("Next %s account (Enter to finish): ", label))
	if next == "" || ctx.Err() != nil {
		return code
	}
	if !config.ValidFileName(next) || next == source {
		return finish(opts, errf(constants.ExitUsage, "enter the name of a different registered account"))
	}
	destination := newApp(opts.ConfigPath)
	nextPath, err := destination.switchHistory(ctx, tool, next, id)
	if err != nil {
		return finish(opts, err)
	}
	if nextPath != path {
		return finish(opts, switchHistoryError())
	}
	question := l10n.Sprintf("Share the history of thread %s from codex/%s with codex/%s and reopen it here? [y/N]: ", id, source, next)
	if tool == constants.ToolClaude {
		question = l10n.Sprintf("Share the history of session %s from claude/%s with claude/%s and reopen it here? [y/N]: ", id, source, next)
	}
	if !isYes(switchAnswer(rw, question)) || ctx.Err() != nil {
		return code
	}
	if tool == constants.ToolCodex && !app.waitCodexRelease(ctx, source, id) {
		return finish(opts, switchHistoryError())
	}
	return runRun(ctx, destination, opts, runModeSharedConfig, tool, next, child)
}

// Require a complete line for each question, even on EOF.
func switchAnswer(rw io.ReadWriter, question string) string {
	if _, err := io.WriteString(rw, question); err != nil {
		return ""
	}
	reader := bufio.NewReader(rw)
	line, err := reader.ReadSlice('\n')
	if err != nil || reader.Buffered() != 0 {
		return ""
	}
	return strings.TrimSpace(string(line))
}

func (app *App) waitCodexRelease(ctx context.Context, source, id string) bool {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		if free, err := app.codexConversationFree(id); err == nil && free && app.codexThreadFree(ctx, source, id) {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-tick.C:
		}
	}
}

func (app *App) codexThreadFree(ctx context.Context, name, id string) bool {
	scope := app.codexConnectionScope(name)
	loaded := app.observeCodexConnectionThread(ctx, scope, id).Loaded
	if loaded == nil || *loaded {
		return false
	}
	for _, s := range []runner.CodexConnectionScope{scope, app.codexRunCopyScope(name)} {
		rows, err := observeCodexConnections(s, 0)
		if err != nil {
			return false
		}
		for _, row := range rows {
			if row.ThreadID == id && row.Controller {
				return false
			}
		}
	}
	return ctx.Err() == nil
}
