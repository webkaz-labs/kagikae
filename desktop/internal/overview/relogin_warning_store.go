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

// Discard a warning decision with the login evidence the CLI used to make it.
func storeWithoutDiscardedLogin(store string, discarded time.Time) string {
	if discarded.IsZero() {
		return store
	}
	return ""
}

func usesClaudeSharedLoginForWarning(row Account) bool {
	return row.ReloginWarningStore == reloginWarningManagedLogin && !row.SharedConfigLoginAt.IsZero()
}

func savedCredentialForReloginWarning(row Account) string {
	if row.ReloginWarningStore == reloginWarningSavedCredential {
		return row.Credential
	}
	return ""
}
