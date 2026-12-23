package cmd

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
	"github.com/webkaz-labs/kagikae/internal/secret"
)

// resumeRecord answers the resume preview's conversation_store and
// conversation_record (docs/CLI.md § Resume a conversation under another
// account): which saved history a shared-config resume of tool/account reads,
// and whether a record for id exists there. id is a validated UUID, already
// lowercased for Codex. Only path existence is tested (docs/SECURITY.md
// § Resume record lookup); a failure is reported as unknown.
//
// transcript is the record's path when it is present.
func (app *App) resumeRecord(tool, account, id string) (store, record, transcript string) {
	store, history, err := app.resumeHistory(tool, account)
	if err != nil {
		return store, constants.RunConversationRecordUnknown, ""
	}
	state := adapter.SavedRecordAbsent
	switch {
	case history == "":
		// The history the launch reads does not exist yet.
	case tool == constants.ToolCodex:
		state, transcript = codex.ThreadRecord(history, id)
	default:
		// The shared-config launch exports CLAUDE_CONFIG_DIR, so claude
		// honours a valid project directory override.
		project, err := claudeadapter.SessionDirName(app.Env.Getenv(claudeadapter.ProjectDirNameEnv), true, physicalWd)
		if err != nil {
			return store, constants.RunConversationRecordUnknown, ""
		}
		state = claudeadapter.TranscriptRecord(history, project, id)
		if state == adapter.SavedRecordPresent {
			transcript = claudeadapter.TranscriptPath(history, project, id)
		}
	}
	if tool == constants.ToolCodex && store == constants.RunConversationStoreShared && state == adapter.SavedRecordAbsent {
		// The launch moves what the account's own home still has.
		if home := app.codexSharedRunHome(account); codexHasConversationDir(home) {
			state, transcript = codex.ThreadRecord(home, id)
		}
	}
	return store, string(state), transcript
}

// claudeResumeChoice is the resume preview's account_choice: whether the
// conversation may stop at Claude's account choice under the target account.
type claudeResumeChoice struct {
	Stop           constants.RunAccountChoiceStop       `json:"stop"`
	Pairs          reportschema.List[accountChoicePair] `json:"pairs"`
	ApproveCommand []string                             `json:"approve_command,omitempty"`
}

// resumeAccountChoice judges a resume of the conversation at transcript under
// the account name as a switch to it is judged, against the approvals the
// launch would see. "" is a transcript kae did not find.
func (app *App) resumeAccountChoice(ctx context.Context, name, transcript string) claudeResumeChoice {
	unknown := claudeResumeChoice{Stop: constants.RunAccountChoiceUnknown, Pairs: []accountChoicePair{}}
	if transcript == "" {
		return unknown
	}
	_, home, err := app.resumeAccountHome(constants.ToolClaude, name)
	be, beErr := app.secretBackend()
	if err != nil || beErr != nil {
		return unknown
	}
	owner, ok := claudeTranscriptOwner(transcript)
	if !ok {
		return unknown
	}
	// The labels of the owners read the target's record again.
	ctx = secret.EnsureReadCache(ctx)
	be = secret.Cached(be)
	owners := claudeConversationOwners{known: map[claudeadapter.AccountParty]int{owner: 1}}
	in, _ := newClaudeChoiceInput(name, app.claudeAccountIdentity(ctx, be, name), owners)
	choice := judgeClaudeAccountChoice(in,
		func() claudeadapter.AccountMoveApprovals { return app.claudeRunApprovals(ctx, home) },
		func() []claudeAccountParty {
			parties, _, _ := app.claudeAccountParties(ctx)
			return parties
		})
	out := claudeResumeChoice{Stop: constants.RunAccountChoiceNone, Pairs: choice.Pairs, ApproveCommand: choice.ApproveCommand}
	switch {
	case choice.Unknown > 0:
		out.Stop = constants.RunAccountChoiceUnknown
	case choice.Conversations > 0:
		out.Stop = constants.RunAccountChoicePossible
		if !app.claudeRunApprovalHelps(ctx, home, choice.Pairs[0].move) {
			out.ApproveCommand = nil
		}
	case owner.Organization != in.to.Organization:
		// Approved, but no resume across organizations was seen to honor it.
		out.Stop = constants.RunAccountChoiceUnknown
	}
	return out
}

// print says the answer when the resume may stop or kae cannot tell.
func (choice claudeResumeChoice) print() {
	command := strings.Join(choice.ApproveCommand, " ")
	cross := slices.ContainsFunc(choice.Pairs, func(p accountChoicePair) bool { return p.CrossOrganization })
	switch {
	case choice.Stop == constants.RunAccountChoiceUnknown:
		reportf("Could not check whether this conversation stops at Claude's account choice.")
	case choice.Stop == constants.RunAccountChoicePossible && cross && command != "":
		reportf("This conversation may stop at Claude's account choice (different organizations; approvals: %s).", command)
	case choice.Stop == constants.RunAccountChoicePossible && cross:
		reportf("This conversation may stop at Claude's account choice (different organizations).")
	case choice.Stop == constants.RunAccountChoicePossible && command != "":
		reportf("This conversation may stop at Claude's account choice (approvals: %s).", command)
	case choice.Stop == constants.RunAccountChoicePossible:
		reportf("This conversation may stop at Claude's account choice.")
	}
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
	if tool == constants.ToolCodex {
		dest = codexDestState(dest, os.DirFS(home), item)
	}
	if tool == constants.ToolCodex && dest == sharedDestLink {
		if err := checkCodexResumeLink(destination, sharedHome); err != nil {
			return constants.RunConversationStoreShared, "", err
		}
	}
	deniedItems := app.bondDenylistItems(tool)
	if tool == constants.ToolCodex {
		deniedItems = app.codexDeniedItems()
	}
	denied := slices.Contains(deniedItems, item)
	source := sharedSourceAvailable
	if tool == constants.ToolClaude && !denied {
		if source, err = claudeSharedSourceState(filepath.Join(sharedHome, item), dataRoot); err != nil {
			return constants.RunConversationStoreShared, "", err
		}
	}
	target := sharedItemReadTarget(denied, source, dest)
	if tool == constants.ToolCodex && target == sharedTargetAccount {
		// The Codex launch checks a local copy before it keeps or moves it.
		store = constants.RunConversationStoreAccount
		if !denied {
			store, target = constants.RunConversationStoreShared, sharedTargetShared
		}
		if err := checkCodexSharedEntry(destination, info, true, false); err != nil {
			return store, "", err
		}
	}
	switch target {
	case sharedTargetAccount:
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
