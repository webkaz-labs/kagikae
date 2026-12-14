package cmd

import (
	"encoding/hex"
	"time"

	"github.com/webkaz-labs/kagikae/internal/keychain"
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

// claudeLoginRejectedMessage tells that the provider rejected the account's
// login and names the one Claude re-login.
func claudeLoginRejectedMessage(account string) message {
	return msgf("The login of claude/%s is no longer valid; %s", account, claudeReloginGuide(account))
}
