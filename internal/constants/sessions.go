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

// Claude session vocabulary (docs/CLI.md § Claude sessions).
const (
	SessionSourceStatusline    = "statusline"
	SessionScopeRealHomeShared = "real_home_shared"
	SessionBusy                = "busy"
)

// Per-conversation adoption after a shared switch (docs/CLI.md § Session
// adoption after a switch). The report-level state adds
// SwitchSessionAdoptionUnverified for no covered rows.
const (
	AdoptionPending    = "pending"
	AdoptionAdopted    = "adopted"
	AdoptionNotAdopted = "not_adopted"
	AdoptionUnknown    = "unknown"

	AdoptionReasonIndistinguishable = "indistinguishable"
	AdoptionReasonNoWindow          = "no_window"
	AdoptionReasonServerReplaced    = "server_replaced"
	AdoptionReasonLoginMoved        = "login_moved"
	AdoptionReasonProbeFailed       = "probe_failed"
	// AdoptionReasonAccountChoice accompanies a Claude pending row whose
	// conversation may be stopped at Claude's account choice.
	AdoptionReasonAccountChoice = "account_choice"
)
