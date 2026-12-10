package cmd

import (
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
)

// reloginWarningStore names the store whose health decides a listing's
// re-login warning. A Claude account with a selected provider-owned login is
// judged by that login. A global isolated home reads the account's credential
// store, which the saved snapshot seeds, so the snapshot decides there.
func reloginWarningStore(tool, name string, sharedLoginAt time.Time, isolated map[string]string) string {
	if tool == constants.ToolClaude && !sharedLoginAt.IsZero() && isolated[tool] != name {
		return constants.ReloginWarningStoreManaged
	}
	return constants.ReloginWarningStoreSaved
}

// quotaDecisionCredential is the credential health that decides whether a quota
// row is blocked. A managed_login row is judged by its managed login's dated
// deadline; without one the decision is unknown. Other rows, including one
// whose store is unknown, use the saved credential.
func quotaDecisionCredential(saved credentialState, store string, managed *claudeLoginObservation, now time.Time) credentialState {
	if store != constants.ReloginWarningStoreManaged {
		return saved
	}
	if managed == nil || managed.State != constants.ClaudeLoginDated || managed.LatestExpiresAt.IsZero() {
		return credentialState{}
	}
	return credentialStateBefore(managed.LatestExpiresAt, now)
}
