package cmd

import (
	"context"
	"os"
	"path/filepath"
	"slices"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

const (
	codexResumeCommand = "resume"
	codexForkCommand   = "fork"
)

// codexRefusesResume reports whether a Codex with login does not resume the
// conversation id, whose file is at path, if it checks accounts.
func codexRefusesResume(path, id string, login []byte) bool {
	if path == "" {
		return false
	}
	owner, ok := codex.ReadLoginIdentity(login)
	if !ok {
		return false
	}
	creator, err := codex.ReadConversationCreator(path, id)
	return err == nil && creator.DiffersFrom(owner)
}

// codexResumeAction is how a Codex with login goes on with the conversation id, whose file
// is at path: in a copy where it would refuse to resume one of another account. binary and
// env are those of that Codex. Any doubt is resume, so that the user sees what Codex says.
func codexResumeAction(ctx context.Context, binary, path, id string, login []byte, env []string) constants.ResumeAction {
	if codexRefusesResume(path, id, login) && codex.ChecksResumeAccount(ctx, binary, callerDir(), env) {
		return constants.ResumeActionCopy
	}
	return constants.ResumeActionResume
}

// codexRunResumeAction is codexResumeAction for the short form kae run --resume on home, and
// resume for every other launch.
func codexRunResumeAction(ctx context.Context, opts commonOpts, binary, home string, env []string) constants.ResumeAction {
	if opts.RunResume == "" {
		return constants.ResumeActionResume
	}
	_, path := codex.ThreadRecord(home, opts.RunResume)
	return codexResumeAction(ctx, binary, path, opts.RunResume, readCodexHomeLogin(ctx, home), env)
}

// noteResumeInCopy says that a launch goes on in a copy, before Codex starts.
func (app *App) noteResumeInCopy() {
	app.resumedInCopy = true
	notef("This conversation belongs to another account, so kae continues it in a copy. The original conversation stays.")
}

// codexChildFor is child, a codex resume, as action has it: for a copy it says so and
// returns a codex fork.
func (app *App) codexChildFor(action constants.ResumeAction, child []string) []string {
	if action != constants.ResumeActionCopy {
		return child
	}
	app.noteResumeInCopy()
	child = slices.Clone(child)
	child[slices.Index(child, codexResumeCommand)] = codexForkCommand
	return child
}

// previewCodexAction is what codexRunResumeAction would decide for registered. It leaves the
// home of the account alone, where Codex writes files as it starts: Codex answers on an
// empty home with the same settings. So it does not see the policies of a managed
// workspace, which come with the login.
func (app *App) previewCodexAction(ctx context.Context, registered account.Account, path, id string) constants.ResumeAction {
	login := app.readCodexSharedRunLogin(ctx, registered.Name)
	if login == nil {
		for _, payload := range app.capturedPayloads(ctx, []account.Account{registered}, constants.ToolCodex) {
			login = payload
		}
	}
	if !codexRefusesResume(path, id, login) {
		return constants.ResumeActionResume // without a home to ask on
	}
	home, err := os.MkdirTemp("", "kae-codex-preview-")
	if err != nil {
		return constants.ResumeActionResume
	}
	defer os.RemoveAll(home)
	settings, err := app.codexRunConfig(registered.Name)
	if err == nil && settings != "" {
		err = os.Symlink(settings, filepath.Join(home, codexSharedConfigFile))
	}
	if err != nil || !codex.ChecksResumeAccount(ctx, constants.ToolCodex, callerDir(), codexOwnLoginEnv(home)) {
		return constants.ResumeActionResume
	}
	return constants.ResumeActionCopy
}
