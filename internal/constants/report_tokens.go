package constants

// Each enumerated field of a JSON report (docs/CLI.md § kae schema Semantics)
// has a named type here: a producer can write only that type's constants, or a
// value it converts explicitly at the boundary, and Tokens lists exactly what
// the report's schema enum holds. Tokens that are also command words or config
// values (tools, place groups, modes) keep their untyped constants, so for those
// the explicit conversion is the boundary.

// Enum is a report token type: Tokens lists its every value.
type Enum interface{ Tokens() []string }

// Strings lists tokens as plain strings.
func Strings[T ~string](all ...T) []string {
	out := make([]string, len(all))
	for i, value := range all {
		out[i] = string(value)
	}
	return out
}

// ToolName is a report's tool.
type ToolName string

func (ToolName) Tokens() []string {
	return Strings[ToolName](ToolClaude, ToolCodex, ToolAgy, ToolOpencode, ToolCursor, ToolCopilot)
}

// QuotaTool is a quota report's tool: the tools with a quota reader.
type QuotaTool string

func (QuotaTool) Tokens() []string { return Strings[QuotaTool](ToolClaude, ToolCodex) }

// QuotaCredential is a quota row's credential: a CredentialState, or unknown.
type QuotaCredential string

const QuotaCredentialUnknown QuotaCredential = "unknown"

func (QuotaCredential) Tokens() []string {
	return append(CredentialState("").Tokens(), string(QuotaCredentialUnknown))
}

// PlaceGroup is a place row's group: a fixed group or a tool.
type PlaceGroup string

func (PlaceGroup) Tokens() []string {
	return Strings[PlaceGroup](PlaceGroupPin, PlaceGroupRepo, PlaceGroupKae, ToolClaude, ToolCodex, ToolAgy, ToolOpencode, ToolCursor, ToolCopilot)
}

// LsGroup is the group of kae ls repo or kae ls kae.
type LsGroup string

func (LsGroup) Tokens() []string { return Strings[LsGroup](PlaceGroupRepo, PlaceGroupKae) }

// PlaceMode is a place row's mode.
type PlaceMode string

func (PlaceMode) Tokens() []string {
	return Strings[PlaceMode](ModeShared, ModeIsolated, ModeTree, ModeSync, ModeAuth)
}

// PinMode is a binding's recorded mode as a report publishes it.
type PinMode string

const (
	PinModeShared   PinMode = ModeShared
	PinModeIsolated PinMode = ModeIsolated
	PinModeTree     PinMode = ModeTree
)

func (PinMode) Tokens() []string { return Strings(PinModeShared, PinModeIsolated, PinModeTree) }

// Place is the place row mode of a binding's mode; every PinMode is one.
func (m PinMode) Place() PlaceMode { return PlaceMode(m) }
