package constants

const (
	CodexTerminalAuto   = "auto"
	CodexTerminalAlways = "always"
	CodexTerminalNever  = "never"
	CodexExecutorURLEnv = "CODEX_EXEC_SERVER_URL"

	CapabilityCodexTerminalLocalV1   = "codex-terminal-local-v1"
	CapabilityCodexThreadTurnStateV1 = "codex-thread-turn-state-v1"

	RunConnectionTerminalLocal = "terminal-local"
	RunConnectionShared        = "shared"
	RunConnectionDirect        = "direct"

	RunReasonCodexVersionTooOld         = "codex_version_too_old"
	RunReasonCodexVersionUnknown        = "codex_version_unknown"
	RunReasonUnsupportedOption          = "unsupported_option"
	RunReasonInvalidResumeID            = "invalid_resume_id"
	RunReasonTerminalRequired           = "terminal_required"
	RunReasonConnectionModeMismatch     = "connection_mode_mismatch"
	RunReasonLaunchEnvironmentMismatch  = "launch_environment_mismatch"
	RunReasonCodexSharedRefreshConflict = "codex_shared_refresh_conflict"
	RunReasonCodexSharedLoginRequired   = "codex_shared_login_required"
	RunReasonLockBusy                   = CodeLockBusy
)
