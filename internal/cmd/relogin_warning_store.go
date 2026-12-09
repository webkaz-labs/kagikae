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
