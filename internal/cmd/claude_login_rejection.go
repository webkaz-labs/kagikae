package cmd

import (
	"context"
	"encoding/hex"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/state"
)

// claudeLoginRejectedBinding binds a provider rejection to the selected
// managed login's owner (account, selected generation and selector
// publication) and its Keychain item revision. Selecting another generation,
// or a new sign-in that rewrites the same item, leaves the rejection without
// effect.
func claudeLoginRejectedBinding(owner string, revision keychain.LoginItemRevision) string {
	return reloginReviewDigest("claude-login-rejected-v1", owner, hex.EncodeToString(revision.Identity[:]),
		revision.Modified.UTC().Format(time.RFC3339Nano))
}

// claudeRejectionBinding is the binding of name's recorded rejection, "" when
// none is recorded, before a caller spends a revision lookup on checking it.
func (app *App) claudeRejectionBinding(name string) string {
	st, err := app.loadState()
	if err != nil || st == nil {
		return ""
	}
	return st.ClaudeRenewalRejections[name].Binding
}

// claudeLoginRejected reports whether the recorded rejection of name applies
// to the selected login owner at revision.
func (app *App) claudeLoginRejected(name, owner string, revision keychain.LoginItemRevision) bool {
	if owner == "" || revision.Modified.IsZero() {
		return false
	}
	st, err := app.loadState()
	if err != nil || st == nil {
		return false
	}
	binding := st.ClaudeRenewalRejections[name].Binding
	return binding != "" && binding == claudeLoginRejectedBinding(owner, revision)
}

// claudeRejectionFromStatus reports whether name's recorded rejection was read
// from a signed-out official status, which a later check reads again.
func (app *App) claudeRejectionFromStatus(name string) bool {
	st, err := app.loadState()
	return err == nil && st != nil && st.ClaudeRenewalRejections[name].FromStatus
}

// withdrawClaudeStatusRejection drops name's rejection when it was read from
// a status and still has binding: a signed-in status for the same login and
// item revision showed that status wrong.
func (app *App) withdrawClaudeStatusRejection(name, binding string) {
	_, err := app.mutateState(func(st *state.State) {
		if rejection, ok := st.ClaudeRenewalRejections[name]; ok && rejection.FromStatus && rejection.Binding == binding {
			delete(st.ClaudeRenewalRejections, name)
		}
	})
	if err != nil {
		warnf("could not withdraw the rejected Claude login of claude/%s in the state file", name)
	}
}

// claudeLoginRejectedMessage tells that the provider rejected the account's
// login and names the one Claude re-login.
func claudeLoginRejectedMessage(name string) message {
	return msgf("The login of claude/%s is no longer valid; %s", name, claudeReloginGuide(name))
}

// rejectedClaudeLogins names the registered Claude accounts whose selected
// managed login kae recorded as rejected (selectedClaudeLoginRejected).
func (app *App) rejectedClaudeLogins(ctx context.Context) []string {
	accounts, err := account.List(app.Paths.AccountsDir())
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, app.residentProbeLimit())
	defer cancel()
	var rejected []string
	for _, acc := range accounts {
		if acc.Tool == constants.ToolClaude && app.selectedClaudeLoginRejected(ctx, acc) {
			rejected = append(rejected, acc.Name)
		}
	}
	return rejected
}

// managedLoginRejectedChecks is doctor's managed_login_rejected finding per
// account, whether or not a directory is bound to the login.
func (app *App) managedLoginRejectedChecks(ctx context.Context, toolFilter string) []adapter.Check {
	if toolFilter != "" && toolFilter != constants.ToolClaude {
		return nil
	}
	var checks []adapter.Check
	for _, name := range app.rejectedClaudeLogins(ctx) {
		checks = append(checks, adapter.Check{
			Tool: constants.ToolClaude, Code: constants.CheckManagedLoginRejected, Status: constants.StatusWarn,
			Message: claudeLoginRejectedMessage(name), ReloginCommand: claudeReloginArgv(name),
		})
	}
	return checks
}
