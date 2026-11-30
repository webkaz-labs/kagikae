package constants

const (
	ReloginScopeDirectory = "directory"
	ReloginScopeGlobal    = "global"
	ReloginScopeIsolated  = "isolated"
	ReloginScopeSharedRun = "shared-config"

	ReloginOccupancyInUse   = "in_use"
	ReloginOccupancyUnknown = "unknown"

	ReloginEvidenceLock       = "kae_lock"
	ReloginEvidenceConnection = "codex_connection"

	ReloginChromeDirectoryPresent = "directory_present"
	ReloginChromeDirectoryMissing = "directory_missing"
	ReloginChromeUnverified       = "unverified"
	ReloginChromeUnsupported      = "unsupported"

	ReloginMethodAppServerRefresh = "app_server_refresh"

	ReloginStatusVerified     = "verified"
	ReloginStatusEmailMatched = "email_matched"

	ReloginReasonBrowserProfileUnavailable = "browser_profile_unavailable"
	ReloginReasonBrowserVerificationFailed = "browser_verification_failed"
	ReloginReasonBrowserCleanupFailed      = "browser_cleanup_failed"
	ReloginReasonBrowserVersionUnsupported = "browser_version_unsupported"
	ReloginReasonOwnershipUnverified       = "ownership_unverified"
	ReloginReasonOwnershipMismatch         = "ownership_mismatch"

	ReloginReasonManagedRefreshUnconfirmed = "managed_refresh_unconfirmed"

	ReloginReasonAmbiguous   = "ambiguous_scope"
	ReloginReasonUnavailable = "scope_unavailable"

	ReloginDueScopeResolved   = "resolved"
	ReloginDueScopeAmbiguous  = "ambiguous"
	ReloginDueScopeAbsent     = "absent"
	ReloginDueScopeUnverified = "unverified"
	ReloginDueUnknown         = "unknown"
)
