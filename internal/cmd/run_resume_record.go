package cmd

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"syscall"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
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
		project, err := claude.SessionDirName(app.Env.Getenv(claude.ProjectDirNameEnv), true, physicalWd)
		if err != nil {
			return store, constants.RunConversationRecordUnknown
		}
		state = claude.TranscriptRecord(history, project, id)
	}
	return store, savedRecordTokens[state]
}

var savedRecordTokens = map[adapter.SavedRecordState]string{
	adapter.SavedRecordAbsent:  constants.RunConversationRecordAbsent,
	adapter.SavedRecordPresent: constants.RunConversationRecordPresent,
	adapter.SavedRecordUnknown: constants.RunConversationRecordUnknown,
}

// resumeHistory is the history a shared-config launch of tool/account reads,
// or "" when that history does not exist yet. The launch links the item from
// the shared source unless shared_denylist_extra names it or the account's
// home already holds a local copy in its place (docs/ADAPTERS.md); in those two
// cases the account's own copy is read. A denied item's existing link is
// removed by the launch, so the account starts with no history.
func (app *App) resumeHistory(tool, account string) (store, history string, err error) {
	item := "projects"
	home := app.Paths.ClaudeSharedRunDir(account)
	if tool == constants.ToolCodex {
		item, home = "sessions", app.codexSharedRunHome(account)
	} else {
		selected, err := app.selectedClaudeNativeHome(home)
		if err != nil {
			return constants.RunConversationStoreShared, "", err
		}
		if selected != "" {
			home = selected
		}
	}
	denied := slices.Contains(app.bondDenylistItems(tool), item)
	info, err := os.Lstat(filepath.Join(home, item))
	switch {
	case err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR):
		return constants.RunConversationStoreShared, "", err
	case denied && err == nil && info.Mode()&os.ModeSymlink != 0:
		return constants.RunConversationStoreAccount, "", nil
	case denied || err == nil && info.Mode()&os.ModeSymlink == 0:
		return constants.RunConversationStoreAccount, home, nil
	}
	shared, err := app.resumeSharedSource(tool)
	if errors.Is(err, fs.ErrNotExist) {
		return constants.RunConversationStoreShared, "", nil
	}
	return constants.RunConversationStoreShared, shared, err
}

// resumeSharedSource is the home the launch links the shared history from.
func (app *App) resumeSharedSource(tool string) (string, error) {
	if tool == constants.ToolCodex {
		return app.codexSharedSourceHome()
	}
	realHome, _, err := app.claudeSharedRoots()
	return realHome, err
}
