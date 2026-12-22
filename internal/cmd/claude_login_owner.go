package cmd

import (
	"context"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/keychain"
)

// selectedClaudeLoginOwner reports whose credential home, the selected generation
// of account's managed login, holds (docs/CLI.md § Claude login of another account).
// The generation's own identity file cannot tell: a /login writes the credential
// there while the file may keep the account it was enrolled for. The read is the one
// docs/SECURITY.md § Unattended Keychain reads allows, and the whole check ends after
// its limit. Anything it cannot read is unknown.
func (app *App) selectedClaudeLoginOwner(ctx context.Context, account, home string) adapter.OwnerVerdict {
	if app.Env.GOOS == "darwin" && app.claudeRenewal == nil {
		return adapter.OwnerUnknown
	}
	ctx, stop := context.WithTimeout(ctx, keychain.SecurityReadLimit)
	defer stop()
	native, err := app.canonicalClaudeApp(ctx)
	if err != nil {
		return adapter.OwnerUnknown
	}
	shared, generation, err := native.selectedClaudeLoginGeneration(account)
	if err != nil || generation.path != home {
		return adapter.OwnerUnknown
	}
	expected, _ := app.savedClaudeIdentity(ctx, account, claudeIdentityWithBackend)
	managed := claudeManagedCredential{native: native, sharedRunDir: shared, generation: generation, dir: home, expected: expected}
	return managed.owner(ctx, app)
}

// confirmClaudeLoginOwner refuses a switch or a launch onto home, the selected
// generation of account's managed login, when it holds another account's credential.
// An owner kae cannot read is one warning and confirmed=false. The caller holds the
// account's native lease.
func (app *App) confirmClaudeLoginOwner(ctx context.Context, account, home string) (confirmed bool, err error) {
	owner := app.selectedClaudeLoginOwner(ctx, account, home)
	if err := ctx.Err(); err != nil {
		return false, err
	}
	switch owner {
	case adapter.OwnerSame:
		return true, nil
	case adapter.OwnerDifferent:
		return false, claudeLoginOfAnotherAccount(account)
	default:
		warnf("kae could not confirm that the managed login of claude/%s belongs to that account, and goes on; if Claude shows another account, run: %s",
			account, claudeReloginCommand(account))
		return false, nil
	}
}

// onlyTraceOfAnotherClaudeLogin reports whether ~/.claude.json names another account
// than account, kae's current one, while the user settings already name account's own
// managed login: writing account's identity there would then hide a /login that kae
// could not confirm or rule out.
func (app *App) onlyTraceOfAnotherClaudeLogin(account string) bool {
	st, err := app.loadState()
	if err != nil || st.Active[constants.ToolClaude] != account {
		return false
	}
	ref, err := app.readClaudeUserSettingsRef()
	if err != nil || app.claudeManagedLineAccount(ref.Value) != account {
		return false
	}
	// A global isolated selection that this switch is about to end hides the
	// finding, not the record.
	shared := *st
	shared.Synced = nil
	_, found := claudeCurrentLoginMismatch(app.Paths, app.Env.Home, &shared)
	return found
}

// currentClaudeLoginCheck is doctor's current_login_other_account finding from the
// credential itself, for kae's current account while the user settings name its
// managed login; ok is false when the owner is the account or cannot be read.
func (app *App) currentClaudeLoginCheck(ctx context.Context) (check adapter.Check, ok bool) {
	st, err := app.loadState()
	if err != nil || st.Synced[constants.ToolClaude] != "" || !app.claudeManagedLoginPlatform() {
		return adapter.Check{}, false
	}
	current := st.Active[constants.ToolClaude]
	ref, err := app.readClaudeUserSettingsRef()
	if err != nil || current == "" || app.claudeManagedLineAccount(ref.Value) != current ||
		app.selectedClaudeLoginOwner(ctx, current, ref.Value) != adapter.OwnerDifferent {
		return adapter.Check{}, false
	}
	m := claudeLoginMismatch{Tool: constants.ToolClaude, Account: current, ReloginCommand: claudeReloginArgv(current)}
	return m.check(), true
}
