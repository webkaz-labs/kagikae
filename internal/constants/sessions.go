package constants

const SessionsParentThreadIDEnv = "KAE_SESSIONS_PARENT_THREAD_ID"

// Session observation vocabulary is independent of selected account state.
const (
	SessionSourceManaged   = "managed_server"
	SessionSourceHerdr     = "herdr"
	SessionScopeCallerPane = "current_caller_pane"
	SessionRefHerdrCodex   = "herdr:codex"
	SessionRefID           = "id"
	HerdrWorking           = "working"
	HerdrBlocked           = "blocked"
	HerdrDone              = "done"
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
