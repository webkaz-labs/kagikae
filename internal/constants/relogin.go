package constants

const (
	ReloginAutomaticUnconfigured = "unconfigured"
	ReloginAutomaticActive       = "active"
)

// ReloginAutomaticReason qualifies an automatic status report: why the job
// is unavailable, stopped or left to clean up.
type ReloginAutomaticReason string

const (
	ReloginAutomaticEnvironment         = "unsupported_environment"
	ReloginAutomaticRouteUnavailable    = "renewal_route_unavailable"
	ReloginAutomaticConfigMissing       = "config_missing"
	ReloginAutomaticConfigUnreadable    = "config_unreadable"
	ReloginAutomaticConfigWriteFailed   = "config_write_failed"
	ReloginAutomaticChoiceRestoreFailed = "choice_restore_failed"
	ReloginAutomaticExecutableUntrusted = "executable_untrusted"
	ReloginAutomaticJobNotRegistered    = "job_not_registered"
	ReloginAutomaticJobUnverified       = "job_unverified"
	ReloginAutomaticJobBindingChanged   = "job_binding_changed"
	ReloginAutomaticJobBindingMissing   = "job_binding_missing"
	ReloginAutomaticJobStartFailed      = "job_start_failed"
	ReloginAutomaticJobCleanupFailed    = "job_cleanup_failed"
	// ReloginAutomaticJobBindingStale: the executable the job was enabled
	// with is gone or no longer trusted. The job goes on by itself once its
	// tool is back; only a missing kae needs a command.
	ReloginAutomaticJobBindingStale = "job_binding_stale"
)

func (ReloginAutomaticReason) Tokens() []string {
	return []string{
		ReloginAutomaticEnvironment, ReloginAutomaticRouteUnavailable, ReloginAutomaticConfigMissing,
		ReloginAutomaticConfigUnreadable, ReloginAutomaticConfigWriteFailed, ReloginAutomaticChoiceRestoreFailed,
		ReloginAutomaticExecutableUntrusted, ReloginAutomaticJobNotRegistered, ReloginAutomaticJobUnverified,
		ReloginAutomaticJobBindingChanged, ReloginAutomaticJobBindingMissing, ReloginAutomaticJobStartFailed,
		ReloginAutomaticJobCleanupFailed, ReloginAutomaticJobBindingStale,
	}
}

// ReloginAutomaticStop is why the automatic job last stopped.
type ReloginAutomaticStop string

const ReloginAutomaticStopBindingStale ReloginAutomaticStop = ReloginAutomaticJobBindingStale

func (ReloginAutomaticStop) Tokens() []string { return Strings(ReloginAutomaticStopBindingStale) }

// ReloginAutomaticCheckReason qualifies a recorded automatic check.
type ReloginAutomaticCheckReason string

// ReloginAutomaticBrowserProfileNotReady: the login ends within the browser
// lead time, but the account has no initialized dedicated Chrome profile for
// the job to use.
const ReloginAutomaticBrowserProfileNotReady ReloginAutomaticCheckReason = "browser_profile_not_ready"

// ReloginAutomaticLoginRejected: the provider rejected the selected login
// before its deadline, so the pass treated it as due for browser re-login.
const ReloginAutomaticLoginRejected ReloginAutomaticCheckReason = "login_rejected"

// ReloginAutomaticSignedOutUnverified: official Claude Code reported the
// selected login signed out, without the evidence that records a rejection.
const ReloginAutomaticSignedOutUnverified ReloginAutomaticCheckReason = "signed_out_unverified"

// ReloginAutomaticReferenceStale: the real user settings, or kae's real-home
// binding record, still name a generation of the account's managed login
// other than the selected one.
const ReloginAutomaticReferenceStale ReloginAutomaticCheckReason = "reference_stale"

// Why an unavailable Codex check did not renew the login.
const (
	// ReloginAutomaticOwnershipUnverified: kae cannot tell the login apart from
	// the saved login or the ordinary one, or cannot read whose it is.
	ReloginAutomaticOwnershipUnverified ReloginAutomaticCheckReason = ReloginReasonOwnershipUnverified
	// ReloginAutomaticStoreInUse: a client, a daemon or an earlier server that
	// is not confirmed gone can still use the login.
	ReloginAutomaticStoreInUse ReloginAutomaticCheckReason = "store_in_use"
	// ReloginAutomaticStoreUnverified: kae could not verify the store, its
	// login or the Codex executable. A Claude check uses it too.
	ReloginAutomaticStoreUnverified ReloginAutomaticCheckReason = "store_unverified"
	// ReloginAutomaticRetryRecordUnusable: the record that spaces renewal
	// attempts cannot be read or written.
	ReloginAutomaticRetryRecordUnusable ReloginAutomaticCheckReason = "retry_record_unusable"
)

// ReloginAutomaticManagedLoginMissing: the Claude account has no managed login,
// which is what the job renews.
const ReloginAutomaticManagedLoginMissing ReloginAutomaticCheckReason = "managed_login_missing"

// Why a Claude check failed, beside ReloginAutomaticStoreUnverified.
const (
	// ReloginAutomaticIdentityMissing: the saved account lacks the email address
	// or the identity the check compares the login with.
	ReloginAutomaticIdentityMissing ReloginAutomaticCheckReason = "identity_missing"
	// ReloginAutomaticClientMissing: kae found no Claude Code to ask.
	ReloginAutomaticClientMissing ReloginAutomaticCheckReason = "client_missing"
	// ReloginAutomaticKeychainItemUnverified: the version of the login's Keychain
	// item could not be read, or it changed during the check.
	ReloginAutomaticKeychainItemUnverified ReloginAutomaticCheckReason = "keychain_item_unverified"
	// ReloginAutomaticCheckTimedOut: Claude Code or the check took too long.
	ReloginAutomaticCheckTimedOut ReloginAutomaticCheckReason = "check_timed_out"
	// ReloginAutomaticStatusFailed: claude auth status gave no usable answer.
	ReloginAutomaticStatusFailed ReloginAutomaticCheckReason = "status_failed"
	// ReloginAutomaticBrowserLoginFailed: the login was read, and the browser
	// login that followed failed.
	ReloginAutomaticBrowserLoginFailed ReloginAutomaticCheckReason = "browser_login_failed"
)

func (ReloginAutomaticCheckReason) Tokens() []string {
	return Strings(ReloginAutomaticBrowserProfileNotReady, ReloginAutomaticLoginRejected,
		ReloginAutomaticSignedOutUnverified, ReloginAutomaticReferenceStale,
		ReloginAutomaticOwnershipUnverified, ReloginAutomaticStoreInUse,
		ReloginAutomaticStoreUnverified, ReloginAutomaticRetryRecordUnusable,
		ReloginAutomaticManagedLoginMissing, ReloginAutomaticIdentityMissing,
		ReloginAutomaticClientMissing, ReloginAutomaticKeychainItemUnverified,
		ReloginAutomaticCheckTimedOut, ReloginAutomaticStatusFailed,
		ReloginAutomaticBrowserLoginFailed)
}

// ReloginAutomaticCheckResult is the watch status a scheduled pass recorded
// for an account.
type ReloginAutomaticCheckResult string

func (ReloginAutomaticCheckResult) Tokens() []string {
	return []string{
		ReloginWatchNotDue, ReloginWatchRefreshed, ReloginWatchRefreshUnconfirmed, ReloginWatchRenewalDue,
		ReloginWatchRetryLater, ReloginWatchReloginSoon, ReloginWatchReloginNeeded, ReloginWatchUnavailable,
		ReloginWatchNotCovered,
	}
}

const (
	ReloginScopeDirectory = "directory"
	ReloginScopeGlobal    = "global"
	ReloginScopeIsolated  = "isolated"
	ReloginScopeSharedRun = "shared-config"

	ReloginOccupancyInUse   = "in_use"
	ReloginOccupancyUnknown = "unknown"

	ReloginEvidenceLock       = "kae_lock"
	ReloginEvidenceConnection = "codex_connection"

	ReloginChromeDedicated        = "dedicated"
	ReloginChromeDirectoryPresent = "directory_present"
	ReloginChromeDirectoryMissing = "directory_missing"
	ReloginChromeUnverified       = "unverified"
	ReloginChromeUnsupported      = "unsupported"

	ReloginMethodAppServerRefresh = "app_server_refresh"
	ReloginMethodAppServerReauth  = "app_server_reauth"
	ReloginMethodDeviceCode       = "device_code"

	ReloginPrepare = "prepare"
	ReloginApply   = "apply"
	ReloginDiscard = "discard"

	ReloginStatusPrepared  = "prepared"
	ReloginStatusApplied   = "applied"
	ReloginStatusDiscarded = "discarded"

	ReloginStatusBrowserSetupOpened  = "browser_setup_opened"
	ReloginStatusBrowserSetupPlanned = "browser_setup_planned"

	ReloginStatusVerified     = "verified"
	ReloginStatusEmailMatched = "email_matched"

	ReloginReasonBrowserProfileConfigured     = "browser_profile_configured"
	ReloginReasonBrowserProfileChanged        = "browser_profile_changed"
	ReloginReasonBrowserProfileUnavailable    = "browser_profile_unavailable"
	ReloginReasonBrowserVerificationFailed    = "browser_verification_failed"
	ReloginReasonBrowserCleanupFailed         = "browser_cleanup_failed"
	ReloginReasonBrowserVersionUnsupported    = "browser_version_unsupported"
	ReloginReasonClaudeSettingsConflict       = "claude_settings_conflict"
	ReloginReasonDeviceCodeRequired           = "device_code_required"
	ReloginReasonDeviceCodeTerminalRequired   = "device_code_terminal_required"
	ReloginReasonDeviceCodeVerificationFailed = "device_code_verification_failed"
	ReloginReasonOwnershipUnverified          = "ownership_unverified"
	ReloginReasonOwnershipMismatch            = "ownership_mismatch"

	ReloginReasonPreparedUnavailable       = "prepared_login_unavailable"
	ReloginReasonPreparedChanged           = "prepared_login_changed"
	ReloginReasonPreparedRetryable         = "prepared_login_retryable"
	ReloginReasonManagedRefreshUnconfirmed = "managed_refresh_unconfirmed"
	ReloginReasonManagedReauthUnconfirmed  = "managed_reauth_unconfirmed"
	ReloginReasonManagedLoginRequired      = "managed_login_required"
	// ReloginReasonOrdinaryUsesManagedLogin: a login into the global Claude
	// item while the real user settings name a managed login, which the
	// ordinary terminal reads instead.
	ReloginReasonOrdinaryUsesManagedLogin   = "ordinary_uses_managed_login"
	ReloginReasonManagedKeychainUnverified  = "managed_keychain_unverified"
	ReloginReasonManagedNamespaceUnverified = "managed_namespace_unverified"

	ReloginReasonOrdinaryApplyPending           = "ordinary_login_awaiting_safe_application"
	ReloginReasonOrdinaryPreparationUnconfirmed = "ordinary_login_preparation_unconfirmed"

	ReloginReasonAmbiguous    = "ambiguous_scope"
	ReloginReasonUnavailable  = "scope_unavailable"
	ReloginReasonToolRequired = "relogin_tool_required"

	ReloginDueScopeResolved   = "resolved"
	ReloginDueScopeAmbiguous  = "ambiguous"
	ReloginDueScopeAbsent     = "absent"
	ReloginDueScopeUnverified = "unverified"
	ReloginDueUnknown         = "unknown"
)

const (
	ReloginWatchNotDue             = "not_due"
	ReloginWatchAutomatic          = "automatic"
	ReloginWatchUnavailable        = "unavailable"
	ReloginWatchRefreshed          = "refreshed"
	ReloginWatchRenewalDue         = "renewal_due"
	ReloginWatchRefreshUnconfirmed = "refresh_unconfirmed"
	ReloginWatchRetryLater         = "retry_later"
	ReloginWatchReloginSoon        = "relogin_soon"
	ReloginWatchReloginNeeded      = "relogin_needed"
	// ReloginWatchNotCovered: the job does not renew this account's login.
	ReloginWatchNotCovered = "not_covered"
)

const (
	ClaudeOrdinaryStoreDeadlineEnv        = "KAE_CLAUDE_ORDINARY_STORE_DEADLINE"
	ClaudeOrdinaryObservationConsent      = "consent_required"
	ClaudeOrdinaryObservationRoute        = "ordinary_route_unverified"
	ClaudeOrdinaryObservationItem         = "keychain_item_unverified"
	ClaudeOrdinaryObservationSnapshot     = "registered_credential_unavailable"
	ClaudeOrdinaryObservationKeychainRead = "keychain_read_unavailable"
	ClaudeOrdinaryObservationGrant        = "credential_unmatched"
	ClaudeOrdinaryObservationChanged      = "observation_changed"
	ClaudeOrdinaryObservationChild        = "observation_unavailable"
	ClaudeOrdinaryObservationNoDate       = "deadline_not_reported"
	ClaudeOrdinaryObservationNoReceipt    = "deadline_not_published"
	ClaudeOrdinaryObservationVerified     = "verified"
)

// Deadline readback after a named global Claude relogin.
const (
	ReloginDeadlineExtended    = "extended"
	ReloginDeadlineNotExtended = "not_extended"
	ReloginDeadlineUnverified  = "unverified"
	ReloginDeadlineUnknown     = "unknown"
)

const (
	ClaudeOrdinaryStoreDeadlineEligibility = "eligibility"
	ClaudeOrdinaryStoreDeadlineWithAccount = "2"
	ClaudeOrdinaryReloginWithGeneration    = "3"
)

// ReloginConflictKind is the kind of a Claude relogin settings conflict. kae carries
// settings into the new store and no longer reports private_setting,
// inherited_setting and removed_inherited_setting; schema kae-1 keeps the tokens.
type ReloginConflictKind string

const (
	ReloginConflictSharedLink       ReloginConflictKind = "shared_link"
	ReloginConflictSharedSource     ReloginConflictKind = "shared_source"
	ReloginConflictPrivateSetting   ReloginConflictKind = "private_setting"
	ReloginConflictInherited        ReloginConflictKind = "inherited_setting"
	ReloginConflictRemovedInherited ReloginConflictKind = "removed_inherited_setting"
	ReloginConflictUnreadableConfig ReloginConflictKind = "unreadable_config"
)

func (ReloginConflictKind) Tokens() []string {
	return Strings(ReloginConflictSharedLink, ReloginConflictSharedSource, ReloginConflictPrivateSetting, ReloginConflictInherited, ReloginConflictRemovedInherited, ReloginConflictUnreadableConfig)
}

// ReloginSettingKind is the kind of a Claude setting that a relogin does not carry
// from the outgoing store into the new one.
type ReloginSettingKind string

const (
	ReloginSettingTheme             ReloginSettingKind = "theme"
	ReloginSettingOnboarding        ReloginSettingKind = "onboarding"
	ReloginSettingOnboardingVersion ReloginSettingKind = "onboarding_version"
	ReloginSettingMCPServers        ReloginSettingKind = "mcp_servers"
	ReloginSettingDisabledServers   ReloginSettingKind = "disabled_mcp_servers"
	ReloginSettingWorkspaceTrust    ReloginSettingKind = "workspace_trust"
	ReloginSettingApprovals         ReloginSettingKind = "account_move_approvals"
)

func (ReloginSettingKind) Tokens() []string {
	return Strings(ReloginSettingTheme, ReloginSettingOnboarding, ReloginSettingOnboardingVersion, ReloginSettingMCPServers, ReloginSettingDisabledServers, ReloginSettingWorkspaceTrust, ReloginSettingApprovals)
}

// ReloginSettingOutcome is what becomes of a Claude setting a relogin does not carry.
type ReloginSettingOutcome string

const (
	// ReloginSettingLeftBehind stays in the outgoing store alone.
	ReloginSettingLeftBehind ReloginSettingOutcome = "left_behind"
	// ReloginSettingNotInherited is a consent the account has to give again.
	ReloginSettingNotInherited ReloginSettingOutcome = "not_inherited"
	// ReloginSettingFollowsShared takes the real home's value.
	ReloginSettingFollowsShared ReloginSettingOutcome = "follows_shared"
)

func (ReloginSettingOutcome) Tokens() []string {
	return Strings(ReloginSettingLeftBehind, ReloginSettingNotInherited, ReloginSettingFollowsShared)
}
