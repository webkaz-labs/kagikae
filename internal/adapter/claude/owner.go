package claude

import "github.com/webkaz-labs/kagikae/internal/adapter"

// CompareOwner compares the account and organization ids two claude credentials
// store beside their grant (ParseOAuthCredentialAttribution; docs/ADAPTERS.md
// § Claude Code). It decides only when both payloads carry both ids: either id
// different is Different, both equal is Same. A payload without them is Unknown,
// because a sign-in that learned no account stores neither.
func (Claude) CompareOwner(recorded, live []byte) adapter.OwnerVerdict {
	a, ok := ParseOAuthCredentialAttribution(recorded)
	if !ok {
		return adapter.OwnerUnknown
	}
	b, ok := ParseOAuthCredentialAttribution(live)
	if !ok {
		return adapter.OwnerUnknown
	}
	if a.User != b.User || a.Organization != b.Organization {
		return adapter.OwnerDifferent
	}
	return adapter.OwnerSame
}

var _ adapter.OwnerComparer = Claude{}
