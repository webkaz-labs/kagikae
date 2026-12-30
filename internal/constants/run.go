package constants

const (
	CodexTerminalAuto   = "auto"
	CodexTerminalAlways = "always"
	CodexTerminalNever  = "never"
	CodexExecutorURLEnv = "CODEX_EXEC_SERVER_URL"

	CapabilityCodexTerminalLocalV1       = "codex-terminal-local-v1"
	CapabilityCodexThreadTurnStateV1     = "codex-thread-turn-state-v1"
	CapabilityCodexTerminalQueueV1       = "codex-terminal-queue-v1"
	CapabilityCodexTerminalResumeQueueV1 = "codex-terminal-resume-queue-v1"
	CapabilityManagedHeadlessResumeV1    = "managed-headless-resume-v1"

	RunConnectionTerminalLocal = "terminal-local"
	RunConnectionShared        = "shared"
	RunConnectionDirect        = "direct"

	// The saved history a resume preview checks (docs/CLI.md § Resume a
	// conversation under another account).
	RunConversationStoreShared  = "shared"
	RunConversationStoreAccount = "account"

	RunConversationRecordPresent = "present"
	RunConversationRecordAbsent  = "absent"
	RunConversationRecordUnknown = "unknown"
)

// ResumeAction is what a launch does with the conversation it goes on with.
type ResumeAction string

func (ResumeAction) Tokens() []string { return Strings(ResumeActionResume, ResumeActionCopy) }

const (
	ResumeActionResume ResumeAction = "resume"
	// ResumeActionCopy goes on in a copy, because the tool would refuse this account
	// the conversation itself.
	ResumeActionCopy ResumeAction = "copy"
)

// RunAccountChoiceStop is whether a resume may stop at Claude's account choice.
type RunAccountChoiceStop string

func (RunAccountChoiceStop) Tokens() []string {
	return Strings(RunAccountChoicePossible, RunAccountChoiceNone, RunAccountChoiceUnknown)
}

const (
	RunAccountChoicePossible RunAccountChoiceStop = "possible"
	RunAccountChoiceNone     RunAccountChoiceStop = "none"
	RunAccountChoiceUnknown  RunAccountChoiceStop = "unknown"
)

const (
	RunReasonCodexVersionTooOld         = "codex_version_too_old"
	RunReasonCodexVersionUnknown        = "codex_version_unknown"
	RunReasonUnsupportedOption          = "unsupported_option"
	RunReasonInvalidResumeID            = "invalid_resume_id"
	RunReasonTerminalRequired           = "terminal_required"
	RunReasonConnectionModeMismatch     = "connection_mode_mismatch"
	RunReasonLaunchEnvironmentMismatch  = "launch_environment_mismatch"
	RunReasonCodexSharedRefreshConflict = "codex_shared_refresh_conflict"
	RunReasonCodexSharedLoginRequired   = "codex_shared_login_required"
	RunReasonLockBusy                   = string(CodeLockBusy)
	RunReasonKeychainUnavailable        = "keychain_unavailable"
	RunReasonCodexStartupFailed         = "codex_startup_failed"
	RunReasonCodexStartupExited         = "codex_startup_exited"
	RunReasonCodexStartupTimeout        = "codex_startup_timeout"
	RunReasonCodexStartupCanceled       = "codex_startup_canceled"

	CodexStartupSetup  = "setup"
	CodexStartupLaunch = "server_launch"
	CodexStartupReady  = "server_ready"
	CodexStartupAttach = "session_attach"

	CodexStartupDiagnosticConfig          = "configuration"
	CodexStartupDiagnosticStateDB         = "state_database"
	CodexStartupDiagnosticBackfillTimeout = "history_index_timeout"
	CodexStartupDiagnosticExecutable      = "executable_unavailable"
)
