package constants

// Session observation vocabulary is independent of selected account state.
const (
	SessionSourceManaged   = "managed_server"
	SessionScopeRealHome   = "real_home_managed"
	SessionAvailable       = "available"
	SessionPartial         = "partial"
	SessionUnavailable     = "unavailable"
	SessionUnsupported     = "unsupported"
	SessionUnknown         = "unknown"
	SessionIdle            = "idle"
	SessionActive          = "active"
	SessionNotLoaded       = "not_loaded"
	SessionSystemError     = "system_error"
	SessionWaitingApproval = "waiting_on_approval"
	SessionWaitingInput    = "waiting_on_user_input"
)
