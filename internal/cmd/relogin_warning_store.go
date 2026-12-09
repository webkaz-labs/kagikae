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

func (app *App) reportsReloginWarningStore(opts commonOpts) bool {
	return opts.Format == formatJSON && app.Env.Getenv(constants.EnvKaeReloginWarningStore) == "1"
}

// An unreadable recorded selection leaves the field absent.
func setAccountReloginWarningStores(items []accountItem, loaded loadedState) {
	if loaded.err != nil || loaded.st == nil {
		return
	}
	for i := range items {
		item := &items[i]
		item.ReloginWarningStore = reloginWarningStore(item.Tool, item.Account, item.SharedConfigLoginAt, loaded.st.Synced)
	}
}

// A baseline precedes the managed-login lookup, so it leaves the field absent.
func (report *quotaSnapshot) setReloginWarningStores() {
	if report.SelectionState != constants.QuotaSelectionKnown || report.GlobalIsolated == nil ||
		report.Phase == constants.QuotaPhaseBaseline {
		return
	}
	isolated := make(map[string]string, len(*report.GlobalIsolated))
	for _, selection := range *report.GlobalIsolated {
		isolated[selection.Tool] = selection.Account
	}
	for i := range report.Accounts {
		row := &report.Accounts[i]
		row.ReloginWarningStore = reloginWarningStore(row.Tool, row.Account, row.SharedConfigLoginAt, isolated)
	}
}
