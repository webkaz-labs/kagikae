package cmd

import (
	"context"
	"slices"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/state"
)

// selectedClaudeLoginOwner reports whose credential home, the selected generation
// of account's managed login, holds (docs/CLI.md § Claude login of another account).
// The generation's own identity file cannot tell: a /login writes the credential
// there while the file may keep the account it was enrolled for. The read is the one
// docs/SECURITY.md § Unattended Keychain reads allows, and the whole check ends after
// its limit. Anything it cannot read is unknown.
func (app *App) selectedClaudeLoginOwner(ctx context.Context, account, home string) adapter.OwnerVerdict {
	// Every App outside tests has the reader. A test App without one stops here,
	// before the store check that asks the Keychain for the item.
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
// An owner kae cannot read is the unconfirmed warning, which the caller gives once;
// empty means confirmed. The caller holds the account's native lease.
func (app *App) confirmClaudeLoginOwner(ctx context.Context, account, home string) (unconfirmed message, err error) {
	owner := app.selectedClaudeLoginOwner(ctx, account, home)
	if err := ctx.Err(); err != nil {
		return message{}, err
	}
	switch owner {
	case adapter.OwnerSame:
		return message{}, nil
	case adapter.OwnerDifferent:
		return message{}, claudeLoginOfAnotherAccount(account)
	default:
		return msgf("kae could not confirm that the managed login of claude/%s belongs to that account, and goes on; if Claude shows another account, run: %s",
			account, claudeReloginCommand(account)), nil
	}
}

type claudeOwnerUncheckedKey struct{}

// withClaudeOwnerUnchecked makes a switch take the owner of a claude login as
// unconfirmed without reading the credential or warning: a switch no person started,
// which must not raise a Keychain dialog, and one that follows the re-login that wrote
// the credential.
func withClaudeOwnerUnchecked(ctx context.Context) context.Context {
	return context.WithValue(ctx, claudeOwnerUncheckedKey{}, true)
}

func claudeOwnerUnchecked(ctx context.Context) bool {
	return ctx.Value(claudeOwnerUncheckedKey{}) != nil
}

// currentManagedClaudeLogin is the managed login generation the user settings name,
// while it is that of kae's current Claude account; ok is false otherwise.
func (app *App) currentManagedClaudeLogin() (st *state.State, home string, ok bool) {
	st, err := app.loadState()
	if err != nil {
		return nil, "", false
	}
	current := st.Active[constants.ToolClaude]
	ref, err := app.readClaudeUserSettingsRef()
	if err != nil || current == "" || app.claudeManagedLineAccount(ref.Value) != current {
		return nil, "", false
	}
	return st, ref.Value, true
}

// onlyTraceOfAnotherClaudeLogin reports whether ~/.claude.json names another account
// than account, kae's current one, while the user settings already name account's own
// managed login: writing account's identity there would then hide a /login that kae
// could not confirm or rule out.
func (app *App) onlyTraceOfAnotherClaudeLogin(account string) bool {
	st, _, ok := app.currentManagedClaudeLogin()
	if !ok || st.Active[constants.ToolClaude] != account {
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
// credential itself, for kae's current account while Claude is enabled and the user
// settings name its managed login; ok is false when the owner is the account or cannot
// be read.
func (app *App) currentClaudeLoginCheck(ctx context.Context) (check adapter.Check, ok bool) {
	if !slices.Contains(app.enabledTools(), constants.ToolClaude) || !app.claudeManagedLoginPlatform() {
		return adapter.Check{}, false
	}
	st, home, ok := app.currentManagedClaudeLogin()
	if !ok || st.Synced[constants.ToolClaude] != "" {
		return adapter.Check{}, false
	}
	current := st.Active[constants.ToolClaude]
	if app.selectedClaudeLoginOwner(ctx, current, home) != adapter.OwnerDifferent {
		return adapter.Check{}, false
	}
	m := claudeLoginMismatch{Tool: constants.ToolClaude, Account: current, ReloginCommand: claudeReloginArgv(current)}
	return m.check(), true
}
