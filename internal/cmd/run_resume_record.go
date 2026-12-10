package cmd

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"syscall"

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
	return store, app.lookupResumeRecord(tool, history, id)
}

// resumeHistory is the history a shared-config launch of tool/account reads.
// The launch links the item from the real home unless shared_denylist_extra
// names it or the account's home already holds a local override of it
// (docs/ADAPTERS.md); in those two cases the account's own copy is read.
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
	if slices.Contains(app.bondDenylistItems(tool), item) {
		return constants.RunConversationStoreAccount, home, nil
	}
	info, err := os.Lstat(filepath.Join(home, item))
	if err == nil && info.Mode()&os.ModeSymlink == 0 {
		return constants.RunConversationStoreAccount, home, nil
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
		return constants.RunConversationStoreShared, "", err
	}
	shared, err := filepath.EvalSymlinks(app.realToolHome(tool))
	if errors.Is(err, fs.ErrNotExist) {
		return constants.RunConversationStoreShared, "", nil
	}
	return constants.RunConversationStoreShared, shared, err
}

// lookupResumeRecord tests whether history holds the record of id. An empty
// history means the real home does not exist, so it holds no record.
func (app *App) lookupResumeRecord(tool, history, id string) string {
	if history == "" {
		return constants.RunConversationRecordAbsent
	}
	if tool == constants.ToolCodex {
		switch codex.ThreadRecord(history, id) {
		case codex.ThreadRecordPresent:
			return constants.RunConversationRecordPresent
		case codex.ThreadRecordAbsent:
			return constants.RunConversationRecordAbsent
		default:
			return constants.RunConversationRecordUnknown
		}
	}
	// The shared-config launch exports CLAUDE_CONFIG_DIR, so claude honours a
	// valid project directory override.
	project, err := claude.SessionDirName(app.Env.Getenv(claude.ProjectDirNameEnv), true, physicalWd)
	if err != nil {
		return constants.RunConversationRecordUnknown
	}
	info, err := os.Lstat(claude.SessionRecordPath(history, project, id))
	switch {
	case errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR):
		return constants.RunConversationRecordAbsent
	case err != nil || !info.Mode().IsRegular():
		return constants.RunConversationRecordUnknown
	default:
		return constants.RunConversationRecordPresent
	}
}
