package overview

import "time"

// Values of the CLI's relogin_warning_store.
const (
	reloginWarningSavedCredential = "saved_credential"
	reloginWarningManagedLogin    = "managed_login"
)

func validReloginWarningStore(tool, store string) bool {
	return store == "" || store == reloginWarningSavedCredential || store == reloginWarningManagedLogin && tool == "claude"
}

// The CLI judged the store with this row's managed login. Discarding that
// login leaves the choice to the fallback below.
func storeWithoutDiscardedLogin(store string, discarded time.Time) string {
	if discarded.IsZero() {
		return store
	}
	return ""
}

// The CLI names the store whose health decides the warning. Older CLIs omit
// it, and the recorded managed login and global isolated selection decide.
func usesClaudeSharedLoginForWarning(row Account) bool {
	switch row.ReloginWarningStore {
	case reloginWarningManagedLogin:
		return !row.SharedConfigLoginAt.IsZero()
	case reloginWarningSavedCredential:
		return false
	}
	return row.Tool == "claude" && !row.SharedConfigLoginAt.IsZero() &&
		(row.GlobalMode != "isolated" || row.IsolatedAccount != row.Name)
}

func savedCredentialForReloginWarning(row Account) string {
	if usesClaudeSharedLoginForWarning(row) {
		return ""
	}
	return row.Credential
}
