package constants

const (
	ClaudeLaunchStatusMatched     = "matched"
	ClaudeLaunchStatusUnavailable = "unavailable"

	ClaudeLaunchScopeAccountStore    = "account_store"
	ClaudeLaunchScopeManagedLogin    = "managed_login"
	ClaudeLaunchScopeTemporaryShared = "temporary_shared"
	ClaudeLaunchScopeDirectShared    = "direct_shared"
	ClaudeLaunchScopeUnmanaged       = "unmanaged_store"
	ClaudeLaunchScopeUnknown         = "unknown"

	ClaudeLaunchReasonOverride             = "authentication_override"
	ClaudeLaunchReasonUnmanagedStore       = "unmanaged_credential_store"
	ClaudeLaunchReasonSelectionUnavailable = "shared_selection_unavailable"
	ClaudeLaunchReasonStartUnverified      = "launch_start_unverified"
	ClaudeLaunchReasonSnapshotMissing      = "saved_identity_unavailable"
	ClaudeLaunchReasonLiveIdentityMissing  = "local_identity_unavailable"
	ClaudeLaunchReasonIdentityMismatch     = "identity_mismatch"
	ClaudeLaunchReasonIdentityMatches      = "identity_matches"
	ClaudeLaunchReasonPlaintextCredential  = "plaintext_credential_present"
)

// ClaudeManagedBindingGlobal is the state.json claude_managed_bindings key of
// the global isolated binding (kae use -i). A bound directory's key is its pin
// id, which never takes this value.
const ClaudeManagedBindingGlobal = "global"

// ClaudeManagedBindingRealHome is the claude_managed_bindings key of the
// reference kae writes into the real Claude home's user settings: the env entry
// that points an ordinary claude at a managed login. Neither a pin id nor
// ClaudeManagedBindingGlobal takes this value.
const ClaudeManagedBindingRealHome = "real-home"

// The kae routes that record a managed login item's revision in
// claude-login-revisions.json when they publish its deadline observation
// (docs/DATA-MODEL.md § Claude login revisions).
const (
	ClaudeRevisionObserverRelogin = "relogin"
	ClaudeRevisionObserverWatch   = "relogin_watch"
	ClaudeRevisionObserverLaunch  = "launch"
	ClaudeRevisionObserverUse     = "use"
)
