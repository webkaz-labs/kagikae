package constants

// Each enumerated field of a JSON report (docs/CLI.md § kae schema Semantics)
// has a named type here: a producer can write only that type's constants, or a
// value it converts explicitly at the boundary, and Tokens lists exactly what
// the report's schema enum holds. Tokens that are also command words or config
// values (tools, place groups, modes) keep their untyped constants, so for those
// the explicit conversion is the boundary.

// Enum is a report token type: Tokens lists its every value.
type Enum interface{ Tokens() []string }

// TokenStrings is a list of tokens as plain strings.
func TokenStrings[T ~string](all []T) []string { return tokens(all...) }

func tokens[T ~string](all ...T) []string {
	out := make([]string, len(all))
	for i, value := range all {
		out[i] = string(value)
	}
	return out
}

// ReportErrorCode is an error report's error_code.
type ReportErrorCode string

func (ReportErrorCode) Tokens() []string {
	return tokens[ReportErrorCode](CodeOK, CodeError, CodeInvalidConfig, CodeAuthMissing, CodeLockBusy, CodeUnsupported,
		CodeCLIMissing, CodeNotFound, CodePermission, CodeSecretStore, CodeUnsafeRefused, CodeAuthUnchanged, CodeUsage, CodeCancelled)
}

// ToolName is a report's tool.
type ToolName string

func (ToolName) Tokens() []string {
	return tokens[ToolName](ToolClaude, ToolCodex, ToolAgy, ToolOpencode, ToolCursor, ToolCopilot)
}

// QuotaTool is a quota report's tool: the tools with a quota reader.
type QuotaTool string

func (QuotaTool) Tokens() []string { return tokens[QuotaTool](ToolClaude, ToolCodex) }

// CredentialState is a saved credential's freshness.
type CredentialState string

func (CredentialState) Tokens() []string {
	return tokens(CredentialOK, CredentialExpiring, CredentialStale)
}

// QuotaCredential is a quota row's credential: a CredentialState, or unknown.
type QuotaCredential string

const QuotaCredentialUnknown QuotaCredential = "unknown"

func (QuotaCredential) Tokens() []string {
	return append(CredentialState("").Tokens(), string(QuotaCredentialUnknown))
}

// ReloginWarningStore names the store whose credential decides a warning.
type ReloginWarningStore string

func (ReloginWarningStore) Tokens() []string {
	return tokens(ReloginWarningStoreSaved, ReloginWarningStoreManaged)
}

// UsageTimeBasis is the clock a usage reading's time is measured by.
type UsageTimeBasis string

func (UsageTimeBasis) Tokens() []string {
	return tokens(UsageTimeBasisUnknown, UsageTimeBasisClientResponse)
}

// UsageDelivery is how a usage reading reached kae.
type UsageDelivery string

func (UsageDelivery) Tokens() []string {
	return tokens(UsageDeliveryLocalFile, UsageDeliveryCacheReplay, UsageDeliveryRemoteResponse)
}

// UsageSource is where a listing's usage reading came from.
type UsageSource string

func (UsageSource) Tokens() []string {
	return tokens(UsageSourceLocal, UsageSourceCache, UsageSourceAppServer)
}

// GlobalSelectionMode is how a tool is selected globally.
type GlobalSelectionMode string

func (GlobalSelectionMode) Tokens() []string {
	return tokens(GlobalSelectionShared, GlobalSelectionIsolated, GlobalSelectionUnknown)
}

// ClaudeLoginState is a Claude login observation's state.
type ClaudeLoginState string

func (ClaudeLoginState) Tokens() []string {
	return tokens(ClaudeLoginDated, ClaudeLoginDateNotReported, ClaudeLoginNotObserved, ClaudeLoginUnverified)
}

// ClaudeLoginReason is why a Claude login observation is unverified.
type ClaudeLoginReason string

const ClaudeLoginReasonClockReversed ClaudeLoginReason = "clock_reversed"

func (ClaudeLoginReason) Tokens() []string {
	return tokens(ClaudeLoginReasonSelectionUnverified, ClaudeLoginReasonObservationUnusable,
		ClaudeLoginReasonMetadataUnavailable, ClaudeLoginReasonBindingUnverified, ClaudeLoginReasonClockReversed)
}

// ForecastState is a quota window forecast's state.
type ForecastState string

func (ForecastState) Tokens() []string {
	return tokens(ForecastNumeric, ForecastReached, ForecastInsufficientHistory, ForecastFlat, ForecastStale,
		ForecastMissingReset, ForecastResetContinuityUnknown, ForecastResetFirst, ForecastUnstable, ForecastClockReversed)
}

// QuotaAccountStatus is a quota row's status.
type QuotaAccountStatus string

const (
	QuotaStatusUnavailable QuotaAccountStatus = "unavailable"
	QuotaStatusUnknown     QuotaAccountStatus = "unknown"
)

func (QuotaAccountStatus) Tokens() []string {
	return tokens(QuotaAvailable, QuotaBlocked, QuotaStale, QuotaStatusUnavailable, QuotaStatusUnknown)
}

// QuotaAccountSource is where a quota row's reading came from.
type QuotaAccountSource string

const (
	QuotaSourceRemote  QuotaAccountSource = UsageOriginRemote
	QuotaSourceUnknown QuotaAccountSource = "unknown"
)

func (QuotaAccountSource) Tokens() []string {
	return tokens(QuotaSourceUnknown, QuotaSourceRemote, QuotaSourceClaudeStatusline, QuotaSourceCodexRollout)
}

// QuotaPickStatus is a pick's outcome.
type QuotaPickStatus string

func (QuotaPickStatus) Tokens() []string {
	return tokens(QuotaPickSelected, QuotaPickNoEligibleAccount)
}

// QuotaRecheckTiming says whether a pick's recheck time is complete.
type QuotaRecheckTiming string

func (QuotaRecheckTiming) Tokens() []string {
	return tokens(QuotaPickRecheckKnown, QuotaPickRecheckIncomplete)
}

// QuotaEvent is a watch line's event.
type QuotaEvent string

func (QuotaEvent) Tokens() []string { return tokens(QuotaEventSnapshot) }

// QuotaPhase is a watch snapshot's phase.
type QuotaPhase string

func (QuotaPhase) Tokens() []string { return tokens(QuotaPhaseBaseline, QuotaPhaseComplete) }

// QuotaSelectionState says whether a watch snapshot knows the selection.
type QuotaSelectionState string

func (QuotaSelectionState) Tokens() []string {
	return tokens(QuotaSelectionKnown, QuotaSelectionUnknown)
}

// QuotaWatchState is a watch row's acquisition state.
type QuotaWatchState string

const (
	QuotaWatchUnavailable   QuotaWatchState = "unavailable"
	QuotaWatchClockReversed QuotaWatchState = "clock_reversed"
)

func (QuotaWatchState) Tokens() []string {
	return tokens(QuotaPending, QuotaSampled, QuotaCacheReplay, QuotaCooldown, QuotaWatchUnavailable,
		QuotaRequestFailed, QuotaCredentialChanged, QuotaWatchClockReversed)
}

// QuotaRequestAuthentication is a watch row's request authentication outcome.
type QuotaRequestAuthentication string

func (QuotaRequestAuthentication) Tokens() []string { return tokens(QuotaRequestAuthRejected) }

// QuotaManagedLogin is a watch row's managed login state.
type QuotaManagedLogin string

func (QuotaManagedLogin) Tokens() []string {
	return tokens(QuotaManagedLoginSignedIn, QuotaManagedLoginRequired)
}

// QuotaLiveFileStatus is a watch row's live credential file outcome.
type QuotaLiveFileStatus string

func (QuotaLiveFileStatus) Tokens() []string {
	return tokens(QuotaLiveFileSampled, QuotaLiveFileNotSelected, QuotaLiveFileUnverified)
}

// ClaudePlaintextMoveOutcome is what a plaintext Claude credential move did.
type ClaudePlaintextMoveOutcome string

func (ClaudePlaintextMoveOutcome) Tokens() []string {
	return tokens(ClaudePlaintextMoveMoved, ClaudePlaintextMoveKeptNewer, ClaudePlaintextMoveChanged,
		ClaudePlaintextMoveRenewing, ClaudePlaintextMoveFailed, ClaudePlaintextMoveLeftoverKept)
}

// PlaceGroup is a place row's group: a fixed group or a tool.
type PlaceGroup string

func (PlaceGroup) Tokens() []string {
	return tokens[PlaceGroup](PlaceGroupPin, PlaceGroupRepo, PlaceGroupKae, ToolClaude, ToolCodex, ToolAgy, ToolOpencode, ToolCursor, ToolCopilot)
}

// LsGroup is the group of kae ls repo or kae ls kae.
type LsGroup string

func (LsGroup) Tokens() []string { return tokens[LsGroup](PlaceGroupRepo, PlaceGroupKae) }

// PlaceKind is a place row's kind.
type PlaceKind string

func (PlaceKind) Tokens() []string {
	return tokens(PlaceKindUser, PlaceKindProject, PlaceKindBelow, PlaceKindHome, PlaceKindSession,
		PlaceKindBoundDirectory, PlaceKindRepositoryRoot, PlaceKindKaeConfig, PlaceKindKaeData, PlaceKindKaeState)
}

// PlaceSource is what decides a user level.
type PlaceSource string

func (PlaceSource) Tokens() []string {
	return tokens(PlaceSourcePin, PlaceSourceGlobal, PlaceSourceExplicit)
}

// PlaceApplies is what claude reads at a project level.
type PlaceApplies string

func (PlaceApplies) Tokens() []string {
	return tokens(PlaceAppliesSettings, PlaceAppliesLocalSettings, PlaceAppliesSkillsAgents, PlaceAppliesInstructions)
}

// PlaceMode is a place row's mode.
type PlaceMode string

func (PlaceMode) Tokens() []string {
	return tokens[PlaceMode](ModeShared, ModeIsolated, ModeTree, ModeSync, ModeAuth)
}

// PinMode is a binding's recorded mode as a report publishes it.
type PinMode string

const (
	PinModeShared   PinMode = ModeShared
	PinModeIsolated PinMode = ModeIsolated
	PinModeTree     PinMode = ModeTree
)

func (PinMode) Tokens() []string { return tokens(PinModeShared, PinModeIsolated, PinModeTree) }

// Place is the place row mode of a binding's mode; every PinMode is one.
func (m PinMode) Place() PlaceMode { return PlaceMode(m) }
