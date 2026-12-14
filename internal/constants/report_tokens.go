package constants

import (
	"fmt"
	"slices"
)

// Each enumerated field of a JSON report (docs/CLI.md § kae schema Semantics)
// has a named token type, declared beside its constants, whose Tokens list
// exactly the report schema's enum. A typed constant and a value from Parse or
// Must are bound by the type. An untyped constant or a literal still converts
// implicitly, so producers write the type's own constants; that rule is review's,
// not the compiler's. Tokens that are also command words or config values (tools,
// place groups, modes) keep untyped constants, and a computed value reaches a
// report only through Parse or Must.

// Enum is a report token type: Tokens lists its every value.
type Enum interface{ Tokens() []string }

// Parse returns s as a T when it is one of T's tokens.
func Parse[T interface {
	~string
	Enum
}](s string) (T, bool) {
	var zero T
	if !slices.Contains(zero.Tokens(), s) {
		return zero, false
	}
	return T(s), true
}

// Must converts s, which the caller has already validated, to T; "" stays the
// zero value, a field left unset. Anything else is a programming error, so it
// panics rather than publish a token outside the report's contract.
func Must[T interface {
	~string
	Enum
}](s string) T {
	value, ok := Parse[T](s)
	if !ok && s != "" {
		panic(fmt.Sprintf("internal error: %q is not a %T token", s, value))
	}
	return value
}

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

const (
	QuotaCredentialStale                   = QuotaCredential(CredentialStale)
	QuotaCredentialUnknown QuotaCredential = "unknown"
)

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

// Place is the place row mode of a binding's mode.
func (m PinMode) Place() PlaceMode { return Must[PlaceMode](string(m)) }

// AccountStoreState is a switch result's account_store.state: what a claude switch
// found in the target account's own credential store (docs/CLI.md § kae use Semantics).
type AccountStoreState string

const (
	// AccountStoreNewer: the store holds a later login of the account than its snapshot.
	AccountStoreNewer AccountStoreState = "newer"
	// AccountStoreSameLogin: the store holds the snapshot's own login, one refresh token.
	AccountStoreSameLogin AccountStoreState = "same_login"
	// AccountStoreUnattributed: the store holds a later login kae cannot attribute.
	AccountStoreUnattributed AccountStoreState = "unattributed"
	// AccountStoreUnknown: kae could not enumerate the store's readers or read its copy.
	AccountStoreUnknown AccountStoreState = "unknown"
)

func (AccountStoreState) Tokens() []string {
	return Strings(AccountStoreNewer, AccountStoreSameLogin, AccountStoreUnattributed, AccountStoreUnknown)
}

// SwitchReasonAccountStoreNewer is the error reason of a claude switch refused because
// the target account's credential store holds a later login than its snapshot.
const SwitchReasonAccountStoreNewer = "account_store_newer"
