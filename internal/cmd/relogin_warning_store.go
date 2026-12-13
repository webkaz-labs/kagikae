package cmd

import (
	"context"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

// reloginWarningStore names the store whose health decides a listing's
// re-login warning. A Claude account with a selected provider-owned login is
// judged by that login. A global isolated home reads the account's credential
// store, which the saved snapshot seeds, so the snapshot decides there.
func reloginWarningStore(tool, name string, sharedLoginAt time.Time, isolated map[string]string) constants.ReloginWarningStore {
	if tool == constants.ToolClaude && !sharedLoginAt.IsZero() && isolated[tool] != name {
		return constants.ReloginWarningStoreManaged
	}
	return constants.ReloginWarningStoreSaved
}

// managedLoginCredential names the store that decides acc's re-login warning
// and, for a managed_login store, reads the selected managed login's
// observation under observationCtx. The check finishes after now, so its time
// is compared with the clock after the check, as ls and watch do.
func (app *App) managedLoginCredential(ctx, observationCtx context.Context, acc account.Account, now time.Time, isolated map[string]string) (constants.ReloginWarningStore, *claudeLoginObservation) {
	store := reloginWarningStore(acc.Tool, acc.Name, app.claudeSharedLoginAt(ctx, acc, now), isolated)
	if store != constants.ReloginWarningStoreManaged {
		return store, nil
	}
	managed := app.readClaudeLoginObservation(observationCtx, acc, now)
	return store, managed.forReport(app.Now().UTC(), false)
}

// quotaDecisionCredential is the credential health that decides whether a quota
// row is blocked. A managed_login row is judged by its managed login's dated
// deadline; without one the decision is unknown. Other rows, including one
// whose store is unknown, use the saved credential.
func quotaDecisionCredential(saved credentialState, store constants.ReloginWarningStore, managed *claudeLoginObservation, now time.Time) credentialState {
	if store != constants.ReloginWarningStoreManaged {
		return saved
	}
	if managed == nil || managed.State != constants.ClaudeLoginDated || managed.LatestExpiresAt.IsZero() {
		return credentialState{}
	}
	return credentialStateBefore(managed.LatestExpiresAt, now)
}
