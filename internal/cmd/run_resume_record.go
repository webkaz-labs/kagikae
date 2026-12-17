package cmd

import (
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
// sharedItemReadTarget. Both launches resolve the shared home first; Claude
// then resolves its history source unless the item is denied, while Codex
// checks the source only after a local copy or a denied item has decided.
func (app *App) resumeHistory(tool, account string) (store, history string, err error) {
	item, home, err := app.resumeAccountHome(tool, account)
	if err != nil {
		return constants.RunConversationStoreShared, "", err
	}
	sharedHome, dataRoot, err := app.resumeSharedHome(tool)
	if err != nil {
		return constants.RunConversationStoreShared, "", err
	}
	destination := filepath.Join(home, item)
	info, err := os.Lstat(destination)
	dest, err := sharedDestState(info, err)
	if err != nil {
		return constants.RunConversationStoreShared, "", err
	}
	if tool == constants.ToolCodex && dest == sharedDestLocal && isCodexPlaceholder(os.DirFS(home), item) {
		dest = sharedDestPlaceholder
	}
	if tool == constants.ToolCodex && dest == sharedDestLink {
		if err := checkCodexResumeLink(destination, sharedHome); err != nil {
			return constants.RunConversationStoreShared, "", err
		}
	}
	denied := slices.Contains(app.bondDenylistItems(tool), item)
	source := sharedSourceAvailable
	if tool == constants.ToolClaude && !denied {
		if source, err = claudeSharedSourceState(filepath.Join(sharedHome, item), dataRoot); err != nil {
			return constants.RunConversationStoreShared, "", err
		}
	}
	switch sharedItemReadTarget(denied, source, dest) {
	case sharedTargetAccount:
		if tool == constants.ToolCodex {
			// The Codex launch checks a local copy before it keeps it.
			if err := checkCodexSharedEntry(destination, info, true, false); err != nil {
				return constants.RunConversationStoreAccount, "", err
			}
		}
		return constants.RunConversationStoreAccount, home, nil
	case sharedTargetNone:
		// A denied item or a private Claude source is never linked, so the
		// account's own home is written; a missing Claude history is created
		// empty in the shared home.
		if denied || source == sharedSourcePrivate {
			return constants.RunConversationStoreAccount, "", nil
		}
		return constants.RunConversationStoreShared, "", nil
	}
	if tool == constants.ToolCodex {
		if source, err = codexResumeSource(sharedHome); err != nil {
			return constants.RunConversationStoreShared, "", err
		}
		if source == sharedSourceMissing {
			// The launch creates the missing history empty.
			return constants.RunConversationStoreShared, "", nil
		}
	}
	return constants.RunConversationStoreShared, sharedHome, nil
}

// resumeSharedHome is the home the launch links the history from, with Claude's
// data root for the private-source check.
func (app *App) resumeSharedHome(tool string) (home, dataRoot string, err error) {
	if tool == constants.ToolCodex {
		home, err = app.codexSharedSourceHome()
		return home, "", err
	}
	return app.claudeSharedRoots()
}

// resumeAccountHome is the history item and the account's shared-config home
// the launch prepares, the selected Claude login home when there is one.
func (app *App) resumeAccountHome(tool, account string) (item, home string, err error) {
	if tool == constants.ToolCodex {
		return codex.HistoryItem, app.codexSharedRunHome(account), nil
	}
	home = app.Paths.ClaudeSharedRunDir(account)
	_, selected, err := app.selectedClaudeLoginHome(account)
	if selected != "" {
		home = selected
	}
	return claudeadapter.HistoryItem, home, err
}

// checkCodexResumeLink refuses, as the Codex launch does, a history link that
// points anywhere but the shared source.
func checkCodexResumeLink(destination, shared string) error {
	link, err := os.Readlink(destination)
	if err != nil {
		return err
	}
	if link != filepath.Join(shared, codex.HistoryItem) {
		return codexSharedSymlinkRefused(destination)
	}
	return nil
}

// codexResumeSource checks the shared Codex history with the launch's own entry
// check, which refuses anything but a directory owned by the user.
func codexResumeSource(shared string) (sharedSource, error) {
	path := filepath.Join(shared, codex.HistoryItem)
	info, err := os.Lstat(path)
	if adapter.MissingPath(err) {
		return sharedSourceMissing, nil
	}
	if err != nil {
		return sharedSourceMissing, err
	}
	return sharedSourceAvailable, checkCodexSharedEntry(path, info, true, false)
}
