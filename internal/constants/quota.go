package constants

// ClaudeLoginReason is why a Claude login observation is unverified.
type ClaudeLoginReason string

func (ClaudeLoginReason) Tokens() []string {
	return Strings(ClaudeLoginReasonSelectionUnverified, ClaudeLoginReasonObservationUnusable,
		ClaudeLoginReasonMetadataUnavailable, ClaudeLoginReasonBindingUnverified, ClaudeLoginReasonClockReversed)
}

const (
	ClaudeLoginReasonClockReversed       ClaudeLoginReason = "clock_reversed"
	ClaudeLoginReasonSelectionUnverified ClaudeLoginReason = "shared_selection_unverified"
	ClaudeLoginReasonObservationUnusable ClaudeLoginReason = "observation_unusable"
	ClaudeLoginReasonMetadataUnavailable ClaudeLoginReason = "login_metadata_unavailable"
	ClaudeLoginReasonBindingUnverified   ClaudeLoginReason = "observation_binding_unverified"
)

const (
	ClaudeLoginObservationEnv = "KAE_CLAUDE_LOGIN_OBSERVATION"
	ClaudeLoginReasonEnv      = "KAE_CLAUDE_LOGIN_OBSERVATION_REASON"
)

// ClaudeLoginState is a Claude login observation's state.
type ClaudeLoginState string

func (ClaudeLoginState) Tokens() []string {
	return Strings(ClaudeLoginDated, ClaudeLoginDateNotReported, ClaudeLoginNotObserved, ClaudeLoginUnverified, ClaudeLoginRejected)
}

const (
	ClaudeLoginDated           ClaudeLoginState = "dated"
	ClaudeLoginDateNotReported ClaudeLoginState = "date_not_reported"
	ClaudeLoginNotObserved     ClaudeLoginState = "not_observed"
	ClaudeLoginUnverified      ClaudeLoginState = "unverified"
	// ClaudeLoginRejected: the provider rejected the selected login and it
	// has not been replaced since.
	ClaudeLoginRejected ClaudeLoginState = "rejected"
)

const (
	QuotaStatuslineConflict    = "statusline_conflict"
	QuotaEarlyResetUnconfirmed = "early_reset_unconfirmed"
	ClaudeSharedQuotaEnv       = "KAE_CLAUDE_SHARED_QUOTA"
	ClaudeStatuslineLineageEnv = "KAE_CLAUDE_STATUSLINE_LINEAGE"
	ClaudeStatuslineHistoryEnv = "KAE_CLAUDE_STATUSLINE_HISTORY"
	ClaudePreviousVerifiedEnv  = "KAE_CLAUDE_PREVIOUS_VERIFIED"
	UsageRecordedAtEnv         = "KAE_LOCAL_USAGE_RECORDED_AT"
	QuotaPastWindowsEnv        = "KAE_QUOTA_PAST_WINDOWS"
	QuotaManagedLoginEnv       = "KAE_QUOTA_MANAGED_LOGIN"
)

// QuotaManagedLogin is a watch row's managed login state.
type QuotaManagedLogin string

func (QuotaManagedLogin) Tokens() []string {
	return Strings(QuotaManagedLoginSignedIn, QuotaManagedLoginRequired)
}

const (
	QuotaManagedLoginSignedIn QuotaManagedLogin = "signed_in"
	QuotaManagedLoginRequired QuotaManagedLogin = "login_required"
)

const (
	QuotaLiveFileStatusEnv        = "KAE_QUOTA_LIVE_FILE_STATUS"
	QuotaLiveFileUsedEnv          = "KAE_QUOTA_LIVE_FILE_USED"
	QuotaForecastTrendEnv         = "KAE_QUOTA_FORECAST_TREND"
	QuotaOverviewHistoryEnv       = "KAE_QUOTA_OVERVIEW_HISTORY"
	QuotaLaunchCandidatesEnv      = "KAE_QUOTA_LAUNCH_CANDIDATES"
	QuotaClaudePlaintextMoveEnv   = "KAE_QUOTA_CLAUDE_PLAINTEXT_MOVE"
	QuotaRefreshProjectionEnv     = "KAE_QUOTA_REFRESH_PROJECTION"
	QuotaRefreshGapsEnv           = "KAE_QUOTA_REFRESH_GAPS"
	QuotaSelectedCodexFileEnv     = "KAE_QUOTA_SELECTED_CODEX_FILE"
	QuotaManagedCodexServerEnv    = "KAE_QUOTA_MANAGED_CODEX_SERVER"
	QuotaAppServerReceiptEnv      = "KAE_QUOTA_APP_SERVER_RECEIPT"
	QuotaClaudeProviderReceiptEnv = "KAE_QUOTA_CLAUDE_PROVIDER_RECEIPT"
	QuotaFreshnessEnv             = "KAE_QUOTA_FRESHNESS"
	QuotaManagedCodexFileEnv      = "KAE_QUOTA_MANAGED_CODEX_FILE"
	QuotaClaudeStoreEnv           = "KAE_QUOTA_CLAUDE_STORE"
)

// QuotaLaunchCandidatesWithAccountChoice is the QuotaLaunchCandidatesEnv value
// that adds account_choice to Claude candidates. A reader of "1" can refuse a
// report with a field it does not know, as Desktop's does.
const QuotaLaunchCandidatesWithAccountChoice = "2"

// QuotaLiveFileStatus is a watch row's live credential file outcome.
type QuotaLiveFileStatus string

func (QuotaLiveFileStatus) Tokens() []string {
	return Strings(QuotaLiveFileSampled, QuotaLiveFileNotSelected, QuotaLiveFileUnverified)
}

const (
	QuotaLiveFileSampled     QuotaLiveFileStatus = "file_login_sampled"
	QuotaLiveFileNotSelected QuotaLiveFileStatus = "outside_isolated_selection"
	QuotaLiveFileUnverified  QuotaLiveFileStatus = "file_login_unverified"
)

// QuotaPhase is a watch snapshot's phase.
type QuotaPhase string

func (QuotaPhase) Tokens() []string { return Strings(QuotaPhaseBaseline, QuotaPhaseComplete) }

const (
	QuotaPhaseBaseline QuotaPhase = "baseline"
	QuotaPhaseComplete QuotaPhase = "complete"
)

// QuotaWatchState is a watch row's acquisition state.
type QuotaWatchState string

func (QuotaWatchState) Tokens() []string {
	return Strings(QuotaPending, QuotaSampled, QuotaCacheReplay, QuotaCooldown, QuotaWatchUnavailable,
		QuotaRequestFailed, QuotaCredentialChanged, QuotaWatchClockReversed)
}

const (
	QuotaWatchUnavailable   QuotaWatchState = "unavailable"
	QuotaWatchClockReversed QuotaWatchState = "clock_reversed"
	QuotaPending            QuotaWatchState = "pending"
	QuotaSampled            QuotaWatchState = "sampled"
	QuotaCooldown           QuotaWatchState = "cooldown"
	QuotaCacheReplay        QuotaWatchState = "cache_replay"
	QuotaRequestFailed      QuotaWatchState = "request_failed"
	QuotaCredentialChanged  QuotaWatchState = "credential_changed"
)

// QuotaEvent is a watch line's event.
type QuotaEvent string

func (QuotaEvent) Tokens() []string { return Strings(QuotaEventSnapshot) }

const (
	QuotaEventSnapshot QuotaEvent = "snapshot"
)

// QuotaSelectionState says whether a watch snapshot knows the selection.
type QuotaSelectionState string

func (QuotaSelectionState) Tokens() []string {
	return Strings(QuotaSelectionKnown, QuotaSelectionUnknown)
}

const (
	QuotaSelectionKnown   QuotaSelectionState = "known"
	QuotaSelectionUnknown QuotaSelectionState = "unknown"
)

// QuotaAccountStatus is a quota row's status.
type QuotaAccountStatus string

func (QuotaAccountStatus) Tokens() []string {
	return Strings(QuotaAvailable, QuotaBlocked, QuotaStale, QuotaStatusUnavailable, QuotaStatusUnknown, QuotaStatusExhausted)
}

const (
	QuotaStatusUnavailable QuotaAccountStatus = "unavailable"
	QuotaStatusUnknown     QuotaAccountStatus = "unknown"
	QuotaAvailable         QuotaAccountStatus = "available"
	QuotaBlocked           QuotaAccountStatus = "blocked"
	QuotaStale             QuotaAccountStatus = "stale"
	// QuotaStatusExhausted is an available reading with a required window at
	// zero remaining (docs/CLI.md § kae quota Semantics).
	QuotaStatusExhausted QuotaAccountStatus = "exhausted"
)

// QuotaSavedStatus describes stored quota evidence without a login decision.
type QuotaSavedStatus string

func (QuotaSavedStatus) Tokens() []string {
	return Strings(QuotaSavedAvailable, QuotaSavedStale, QuotaSavedUnavailable, QuotaSavedUnknown, QuotaSavedExhausted)
}

const (
	QuotaSavedAvailable   = QuotaSavedStatus(QuotaAvailable)
	QuotaSavedStale       = QuotaSavedStatus(QuotaStale)
	QuotaSavedUnavailable = QuotaSavedStatus(QuotaStatusUnavailable)
	QuotaSavedUnknown     = QuotaSavedStatus(QuotaStatusUnknown)
	QuotaSavedExhausted   = QuotaSavedStatus(QuotaStatusExhausted)
)

// QuotaCredits is a quota row's credit state (docs/CLI.md § kae quota Semantics).
type QuotaCredits string

func (QuotaCredits) Tokens() []string {
	return Strings(QuotaCreditsDepleted, QuotaCreditsNotDepleted, QuotaCreditsUnknown)
}

const (
	QuotaCreditsDepleted    QuotaCredits = "depleted"
	QuotaCreditsNotDepleted QuotaCredits = "not_depleted"
	QuotaCreditsUnknown     QuotaCredits = "unknown"
)

// QuotaStopKind is how a stopped quota row lifts (docs/CLI.md § kae quota
// Semantics).
type QuotaStopKind string

func (QuotaStopKind) Tokens() []string {
	return Strings(QuotaStopTimeBased, QuotaStopCreditsDepleted, QuotaStopUnknown)
}

const (
	QuotaStopTimeBased       QuotaStopKind = "time_based"
	QuotaStopCreditsDepleted QuotaStopKind = "credits_depleted"
	QuotaStopUnknown         QuotaStopKind = "unknown"
)

// QuotaHistoryClaudeSource is the route a Claude quota history sample was read
// through: a saved login's GET or the managed SDK.
type QuotaHistoryClaudeSource string

func (QuotaHistoryClaudeSource) Tokens() []string {
	return Strings(QuotaHistoryClaudeSaved, QuotaHistoryClaudeManaged)
}

const (
	QuotaHistoryClaudeSaved   QuotaHistoryClaudeSource = "saved_get"
	QuotaHistoryClaudeManaged QuotaHistoryClaudeSource = "managed_sdk"
)

// QuotaHistoryCodexSource is the route a Codex quota history sample was read
// through when it was not the saved login's GET, which leaves it unset.
type QuotaHistoryCodexSource string

func (QuotaHistoryCodexSource) Tokens() []string { return Strings(QuotaHistoryCodexAppServer) }

const QuotaHistoryCodexAppServer QuotaHistoryCodexSource = "app_server"

// QuotaPeriodSource is the route of a quota period segment's points, the
// sample's QuotaHistoryClaudeSource or QuotaHistoryCodexSource by its tool; a
// segment of Codex's saved login GET has none.
type QuotaPeriodSource string

func (QuotaPeriodSource) Tokens() []string {
	return append(QuotaHistoryClaudeSource("").Tokens(), QuotaHistoryCodexSource("").Tokens()...)
}

// QuotaAccountSource is where a quota row's reading came from.
type QuotaAccountSource string

func (QuotaAccountSource) Tokens() []string {
	return Strings(QuotaSourceUnknown, QuotaSourceRemote, QuotaSourceClaudeStatusline, QuotaSourceCodexRollout)
}

const (
	QuotaSourceRemote           QuotaAccountSource = UsageOriginRemote
	QuotaSourceUnknown          QuotaAccountSource = "unknown"
	QuotaSourceClaudeStatusline QuotaAccountSource = "claude_statusline"
	QuotaSourceCodexRollout     QuotaAccountSource = "codex_rollout"
)

// QuotaPickStatus is a pick's outcome.
type QuotaPickStatus string

func (QuotaPickStatus) Tokens() []string {
	return Strings(QuotaPickSelected, QuotaPickNoEligibleAccount)
}

const (
	QuotaPickSelected          QuotaPickStatus = "selected"
	QuotaPickNoEligibleAccount QuotaPickStatus = "no_eligible_account"
)

const (
	// Watch unavailable reasons (docs/CLI.md § Watch stream).
	QuotaSavedAccessExpired            = "saved_access_token_expired"
	QuotaSavedCredentialUnreadable     = "saved_credential_unreadable"
	QuotaClaudeCredentialFallback      = "claude_store_credential_fallback"
	QuotaClaudeRevisionChanged         = "claude_store_revision_changed"
	QuotaClaudeWorkerWaitEnded         = "claude_store_worker_wait_ended"
	QuotaSavedCredentialMissing        = "saved_credential_missing"
	QuotaSavedCredentialUnusable       = "saved_credential_unusable"
	QuotaCaptureUnverified             = "capture_unverified"
	QuotaUsageCacheUnreadable          = "usage_cache_unreadable"
	QuotaSourceUnsupported             = "quota_source_unsupported"
	QuotaNoWindows                     = "no_quota_windows"
	QuotaClaudeStoreDisabled           = "claude_store_disabled"
	QuotaClaudeStoreLoginUnavailable   = "claude_store_login_unavailable"
	QuotaClaudeStoreReadBusy           = "claude_store_read_busy"
	QuotaClaudeStoreLoginBusy          = "claude_store_login_busy"
	QuotaClaudeStoreOwnerMismatch      = "claude_store_owner_mismatch"
	QuotaClaudeStoreKeychainUnverified = "claude_store_keychain_unverified"
	QuotaClaudeStoreClientUnavailable  = "claude_store_client_unavailable"
	QuotaClaudeStoreClientTimeout      = "claude_store_client_timeout"
	QuotaClaudeStoreDeferred           = "claude_store_deferred"
	QuotaClaudeStoreNotStarted         = "claude_store_not_started"
)

// QuotaRequestAuthentication is a watch row's request authentication outcome.
type QuotaRequestAuthentication string

func (QuotaRequestAuthentication) Tokens() []string { return Strings(QuotaRequestAuthRejected) }

const (
	QuotaRequestAuthRejected QuotaRequestAuthentication = "rejected"
)

// ForecastState is a quota window forecast's state.
type ForecastState string

func (ForecastState) Tokens() []string {
	return Strings(ForecastNumeric, ForecastReached, ForecastInsufficientHistory, ForecastFlat, ForecastStale,
		ForecastMissingReset, ForecastResetContinuityUnknown, ForecastResetFirst, ForecastUnstable, ForecastClockReversed)
}

const (
	ForecastNumeric                ForecastState = "numeric"
	ForecastReached                ForecastState = "reached"
	ForecastInsufficientHistory    ForecastState = "insufficient_history"
	ForecastFlat                   ForecastState = "flat"
	ForecastStale                  ForecastState = "stale"
	ForecastMissingReset           ForecastState = "missing_reset"
	ForecastResetContinuityUnknown ForecastState = "reset_continuity_unknown"
	ForecastResetFirst             ForecastState = "reset_first"
	ForecastUnstable               ForecastState = "unstable"
	ForecastClockReversed          ForecastState = "clock_reversed"
)

const (
	QuotaPickInvalidRequiredWindow = "invalid_required_window"
	QuotaPickMissingRequiredWindow = "missing_required_window"
	QuotaPickMissingReset          = "missing_reset"
	QuotaPickExhausted             = "exhausted"
	QuotaPickOrdinaryUsageDenied   = "ordinary_usage_denied"
	QuotaPickAccountNameTiebreak   = "account_name_tiebreak"
	QuotaPickLowerHeadroom         = "lower_headroom"
)

// QuotaRecheckTiming says whether a pick's recheck time is complete.
type QuotaRecheckTiming string

func (QuotaRecheckTiming) Tokens() []string {
	return Strings(QuotaPickRecheckKnown, QuotaPickRecheckIncomplete)
}

const (
	QuotaPickRecheckKnown      QuotaRecheckTiming = "known"
	QuotaPickRecheckIncomplete QuotaRecheckTiming = "incomplete"
)

const (
	QuotaCodexExclusivityUnverified = "codex_store_exclusivity_unverified"
	QuotaCodexServerUnverified      = "codex_app_server_unverified"
	QuotaCodexReadingUnverified     = "codex_quota_unverified"
)

const (
	QuotaClaudeClientUnavailable  = "claude_quota_client_unavailable"
	QuotaClaudeVersionUnsupported = "claude_quota_client_version_unsupported"
	QuotaClaudeLoginUnavailable   = "claude_quota_login_unavailable"
	QuotaClaudeReadingUnavailable = "claude_quota_reading_unavailable"
	QuotaClaudeSetupFailed        = "claude_quota_setup_failed"
)
