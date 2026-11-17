package constants

const (
	QuotaEventSnapshot             = "snapshot"
	QuotaSelectionKnown            = "known"
	QuotaSelectionUnknown          = "unknown"
	QuotaSampled                   = "sampled"
	QuotaCooldown                  = "cooldown"
	QuotaCacheReplay               = "cache_replay"
	QuotaUnavailable               = "unavailable"
	QuotaRequestFailed             = "request_failed"
	QuotaCredentialChanged         = "credential_changed"
	ForecastNumeric                = "numeric"
	ForecastReached                = "reached"
	ForecastInsufficientHistory    = "insufficient_history"
	ForecastFlat                   = "flat"
	ForecastStale                  = "stale"
	ForecastMissingReset           = "missing_reset"
	ForecastResetContinuityUnknown = "reset_continuity_unknown"
	ForecastResetFirst             = "reset_first"
	ForecastUnstable               = "unstable"
	ForecastClockReversed          = "clock_reversed"
)
