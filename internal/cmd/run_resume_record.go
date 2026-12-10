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
// or "" when that history does not exist yet. It reads the same facts the
// launch decides by and applies the launch's rule, sharedItemReadTarget.
func (app *App) resumeHistory(tool, account string) (store, history string, err error) {
	var item, home, sharedHome string
	var source sharedSource
	if tool == constants.ToolCodex {
		item, home = codex.HistoryItem, app.codexSharedRunHome(account)
		sharedHome, source, err = app.codexResumeSource()
	} else {
		item, home = claudeadapter.HistoryItem, app.Paths.ClaudeSharedRunDir(account)
		var selected string
		if selected, err = app.selectedClaudeNativeHome(home); err == nil {
			if selected != "" {
				home = selected
			}
			sharedHome, source, err = app.claudeResumeSource()
		}
	}
	if err != nil {
		return constants.RunConversationStoreShared, "", err
	}
	destination := filepath.Join(home, item)
	dest, err := lstatSharedDest(destination)
	if err != nil {
		return constants.RunConversationStoreShared, "", err
	}
	if tool == constants.ToolCodex && dest == sharedDestLink {
		// The Codex launch refuses a link to anywhere but the shared source.
		link, err := os.Readlink(destination)
		if err != nil {
			return constants.RunConversationStoreShared, "", err
		}
		if link != filepath.Join(sharedHome, item) {
			return constants.RunConversationStoreShared, "", codexSharedSymlinkRefused(destination)
		}
	}
	denied := slices.Contains(app.bondDenylistItems(tool), item)
	switch sharedItemReadTarget(denied, source, dest) {
	case sharedTargetAccount:
		return constants.RunConversationStoreAccount, home, nil
	case sharedTargetShared:
		return constants.RunConversationStoreShared, sharedHome, nil
	}
	if denied {
		return constants.RunConversationStoreAccount, "", nil
	}
	return constants.RunConversationStoreShared, "", nil
}

// claudeResumeSource is the real Claude home the launch links the history
// from, with the state of that history.
func (app *App) claudeResumeSource() (string, sharedSource, error) {
	realHome, dataRoot, err := app.claudeSharedRoots()
	if err != nil {
		return "", sharedSourceMissing, err
	}
	source, err := claudeSharedSourceState(filepath.Join(realHome, claudeadapter.HistoryItem), dataRoot)
	return realHome, source, err
}

// codexResumeSource is the shared Codex home the launch links the history
// from, with the state of that history.
func (app *App) codexResumeSource() (string, sharedSource, error) {
	shared, err := app.codexSharedSourceHome()
	if errors.Is(err, fs.ErrNotExist) {
		return "", sharedSourceMissing, nil
	}
	if err != nil {
		return "", sharedSourceMissing, err
	}
	_, err = os.Stat(filepath.Join(shared, codex.HistoryItem))
	if adapter.MissingPath(err) {
		return shared, sharedSourceMissing, nil
	}
	return shared, sharedSourceAvailable, err
}
