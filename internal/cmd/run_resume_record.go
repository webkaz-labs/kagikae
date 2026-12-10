package cmd

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

// resumeRecord answers the resume preview's conversation_store and
// conversation_record (docs/CLI.md § Resume a conversation under another
// account): which saved history a shared-config resume of tool/account reads,
// and whether a record for id exists there. id is a validated UUID, already
// lowercased for Codex. Only path existence is tested (docs/SECURITY.md
// § Resume record lookup); a failure is reported as unknown.
func (app *App) resumeRecord(tool, account, id string) (store, record string) {
	store, history, err := app.resumeHistory(tool, account)
	if err != nil {
		return store, constants.RunConversationRecordUnknown
	}
	state := adapter.SavedRecordAbsent
	switch {
	case history == "":
		// The history the launch reads does not exist yet.
	case tool == constants.ToolCodex:
		state = codex.ThreadRecord(history, id)
	default:
		// The shared-config launch exports CLAUDE_CONFIG_DIR, so claude
		// honours a valid project directory override.
		project, err := claudeadapter.SessionDirName(app.Env.Getenv(claudeadapter.ProjectDirNameEnv), true, physicalWd)
		if err != nil {
			return store, constants.RunConversationRecordUnknown
		}
		state = claudeadapter.TranscriptRecord(history, project, id)
	}
	return store, string(state)
}

// resumeHistory is the history a shared-config launch of tool/account reads,
// or "" when that history is still empty. It reads the facts the launch
// decides by, in the launch's order, and applies the launch's rule,
// sharedItemReadTarget: a local copy or a denied item decides before the
// source is resolved.
func (app *App) resumeHistory(tool, account string) (store, history string, err error) {
	item, home, err := app.resumeAccountHome(tool, account)
	if err != nil {
		return constants.RunConversationStoreShared, "", err
	}
	destination := filepath.Join(home, item)
	dest, err := sharedDestState(os.Lstat(destination))
	if err != nil {
		return constants.RunConversationStoreShared, "", err
	}
	if tool == constants.ToolCodex && dest == sharedDestLink {
		if err := app.checkCodexResumeLink(destination); err != nil {
			return constants.RunConversationStoreShared, "", err
		}
	}
	denied := slices.Contains(app.bondDenylistItems(tool), item)
	switch sharedItemReadTarget(denied, sharedSourceAvailable, dest) {
	case sharedTargetAccount:
		return constants.RunConversationStoreAccount, home, nil
	case sharedTargetNone:
		return constants.RunConversationStoreAccount, "", nil
	}
	sharedHome, source, err := app.resumeSharedSource(tool)
	if err != nil {
		return constants.RunConversationStoreShared, "", err
	}
	if sharedItemReadTarget(false, source, dest) == sharedTargetShared {
		return constants.RunConversationStoreShared, sharedHome, nil
	}
	// A missing history is created empty by the launch; a private one is
	// never linked.
	return constants.RunConversationStoreShared, "", nil
}

// resumeAccountHome is the history item and the account's shared-config home
// the launch prepares, the selected Claude login home when there is one.
func (app *App) resumeAccountHome(tool, account string) (item, home string, err error) {
	if tool == constants.ToolCodex {
		return codex.HistoryItem, app.codexSharedRunHome(account), nil
	}
	home = app.Paths.ClaudeSharedRunDir(account)
	selected, err := app.selectedClaudeNativeHome(home)
	if selected != "" {
		home = selected
	}
	return claudeadapter.HistoryItem, home, err
}

// checkCodexResumeLink refuses, as the Codex launch does, a history link that
// points anywhere but the shared source.
func (app *App) checkCodexResumeLink(destination string) error {
	shared, err := app.codexSharedSourceHome()
	if err != nil {
		return err
	}
	link, err := os.Readlink(destination)
	if err != nil {
		return err
	}
	if link != filepath.Join(shared, codex.HistoryItem) {
		return codexSharedSymlinkRefused(destination)
	}
	return nil
}

// resumeSharedSource is the home the launch links the history from, with the
// state of that history there.
func (app *App) resumeSharedSource(tool string) (string, sharedSource, error) {
	if tool == constants.ToolCodex {
		return app.codexResumeSource()
	}
	realHome, dataRoot, err := app.claudeSharedRoots()
	if err != nil {
		return "", sharedSourceMissing, err
	}
	source, err := claudeSharedSourceState(filepath.Join(realHome, claudeadapter.HistoryItem), dataRoot)
	return realHome, source, err
}

// codexResumeSource checks the shared Codex history as the launch does: an
// entry that is not a directory, a symlink included, is refused.
func (app *App) codexResumeSource() (string, sharedSource, error) {
	shared, err := app.codexSharedSourceHome()
	if errors.Is(err, fs.ErrNotExist) {
		return "", sharedSourceMissing, nil
	}
	if err != nil {
		return "", sharedSourceMissing, err
	}
	path := filepath.Join(shared, codex.HistoryItem)
	info, err := os.Lstat(path)
	if adapter.MissingPath(err) {
		return shared, sharedSourceMissing, nil
	}
	if err != nil {
		return "", sharedSourceMissing, err
	}
	if !info.IsDir() {
		return "", sharedSourceMissing, codexSharedSymlinkRefused(path)
	}
	return shared, sharedSourceAvailable, nil
}
