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

	ReloginStatusVerified = "verified"

	ReloginReasonBrowserProfileUnavailable = "browser_profile_unavailable"
	ReloginReasonBrowserVerificationFailed = "browser_verification_failed"
	ReloginReasonOwnershipUnverified       = "ownership_unverified"
	ReloginReasonOwnershipMismatch         = "ownership_mismatch"

	ReloginReasonAmbiguous   = "ambiguous_scope"
	ReloginReasonUnavailable = "scope_unavailable"
)
