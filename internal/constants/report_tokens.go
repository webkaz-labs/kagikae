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

// PinCreateOutcome is how a guarded first binding of a directory ended
// (docs/CLI.md § kae pin and mise init Semantics).
type PinCreateOutcome string

const (
	PinCreateApplied       PinCreateOutcome = "applied"
	PinCreateRefused       PinCreateOutcome = "refused"
	PinCreateNotBound      PinCreateOutcome = "not_bound"
	PinCreateIndeterminate PinCreateOutcome = "indeterminate"
)

func (PinCreateOutcome) Tokens() []string {
	return Strings(PinCreateApplied, PinCreateRefused, PinCreateNotBound, PinCreateIndeterminate)
}

// PinToolResult is what a previewed first binding does for one tool.
type PinToolResult string

const (
	PinToolBind         PinToolResult = "bind"
	PinToolNoSavedLogin PinToolResult = "no_saved_login"
	PinToolNotSupported PinToolResult = "not_supported"
	PinToolKeptAbove    PinToolResult = "kept_above"
)

func (PinToolResult) Tokens() []string {
	return Strings(PinToolBind, PinToolNoSavedLogin, PinToolNotSupported, PinToolKeptAbove)
}

// PinToolSource is what applies to a tool in a directory: a bound directory's
// account, or the tool's usual home.
type PinToolSource string

const (
	PinToolSourceBinding PinToolSource = "binding"
	PinToolSourceHome    PinToolSource = "home"
)

func (PinToolSource) Tokens() []string { return Strings(PinToolSourceBinding, PinToolSourceHome) }

// PinWriteKind is one kind of path a first binding writes, as its preview lists them.
type PinWriteKind string

const (
	PinWriteRecord          PinWriteKind = "record"
	PinWriteStore           PinWriteKind = "store"
	PinWriteCredentialStore PinWriteKind = "credential_store"
	PinWriteCompanionConfig PinWriteKind = "companion_config"
	PinWriteFragment        PinWriteKind = "fragment"
	PinWriteStoreLink       PinWriteKind = "store_link"
)

func (PinWriteKind) Tokens() []string {
	return Strings(PinWriteRecord, PinWriteStore, PinWriteCredentialStore, PinWriteCompanionConfig,
		PinWriteFragment, PinWriteStoreLink)
}

// PinStoreState says whether a previewed first binding creates a tool's store or
// finds the one an earlier binding of the directory left.
type PinStoreState string

const (
	PinStoreNew      PinStoreState = "new"
	PinStoreExisting PinStoreState = "existing"
)

func (PinStoreState) Tokens() []string { return Strings(PinStoreNew, PinStoreExisting) }

// PinGitExcludePlan is where a previewed first binding records its Git ignore rule.
type PinGitExcludePlan string

const (
	PinGitExcludeWillRecord   PinGitExcludePlan = "will_record"
	PinGitExcludeNoRepository PinGitExcludePlan = "no_repository"
	PinGitExcludeUnknown      PinGitExcludePlan = "unknown"
)

func (PinGitExcludePlan) Tokens() []string {
	return Strings(PinGitExcludeWillRecord, PinGitExcludeNoRepository, PinGitExcludeUnknown)
}

// PinGitExcludeResult is whether an applied first binding recorded its Git ignore rule.
type PinGitExcludeResult string

const (
	PinGitExcludeRecorded           PinGitExcludeResult = "recorded"
	PinGitExcludeNotRecorded        PinGitExcludeResult = "not_recorded"
	PinGitExcludeResultNoRepository PinGitExcludeResult = "no_repository"
)

func (PinGitExcludeResult) Tokens() []string {
	return Strings(PinGitExcludeRecorded, PinGitExcludeNotRecorded, PinGitExcludeResultNoRepository)
}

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

// CompanionSource is where a value in `kae companion show` comes from
// (docs/ADAPTERS-COMPANION.md § Effective identity (`kae companion show`)).
type CompanionSource string

const (
	CompanionSourceKae   CompanionSource = "kae"   // kae's companion binding supplies it
	CompanionSourceOther CompanionSource = "other" // something kae does not write supplies it
	CompanionSourceUnset CompanionSource = "unset" // nothing supplies it
)

func (CompanionSource) Tokens() []string {
	return Strings(CompanionSourceKae, CompanionSourceOther, CompanionSourceUnset)
}

// CompanionMiseState is whether `kae companion show` judged a directory with the
// environment mise gives it.
type CompanionMiseState string

const (
	CompanionMiseApplied   CompanionMiseState = "applied"
	CompanionMiseUntrusted CompanionMiseState = "untrusted"
	CompanionMiseMissing   CompanionMiseState = "missing"
	CompanionMiseFailed    CompanionMiseState = "failed"
)

func (CompanionMiseState) Tokens() []string {
	return Strings(CompanionMiseApplied, CompanionMiseUntrusted, CompanionMiseMissing, CompanionMiseFailed)
}

// CompanionGitState is whether `kae companion show` could read a directory's git
// identity.
type CompanionGitState string

const (
	CompanionGitRead     CompanionGitState = "read"
	CompanionGitNoBinary CompanionGitState = "no_binary"
	CompanionGitFailed   CompanionGitState = "failed"
)

func (CompanionGitState) Tokens() []string {
	return Strings(CompanionGitRead, CompanionGitNoBinary, CompanionGitFailed)
}
