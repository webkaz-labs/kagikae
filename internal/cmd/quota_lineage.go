package cmd

import (
	"slices"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

// quotaLineageMax bounds account.QuotaLineage. Earlier entries are dropped
// first; retention already makes them unobservable after two weeks.
const quotaLineageMax = 16

// quotaContinuation lets a named ordinary Claude relogin continue the quota
// history of the registration it replaces. Each capture keeps its own
// generation: history samples are never rewritten and the request scope,
// cache and forecast series still follow CapturedAt.
type quotaContinuation struct {
	digest      string
	attribution claudeadapter.OAuthCredentialAttribution
	lineage     []time.Time
}

// claudeQuotaContinuation reads the replaced registration and the credential
// it captured. It returns nil when that registration cannot be compared:
// another tool or name, no recorded identity digest, an unknown or future
// capture time, or a credential that does not name its user, organization
// and inference grant.
func claudeQuotaContinuation(replaced account.Account, name string, replacedCredential []byte, now time.Time) *quotaContinuation {
	if replaced.Tool != constants.ToolClaude || replaced.Name != name || replaced.ClaudeIdentityDigest == "" ||
		replaced.CapturedAt.IsZero() || replaced.CapturedAt.After(now) {
		return nil
	}
	attribution, ok := claudeadapter.ParseOAuthCredentialAttribution(replacedCredential)
	if !ok {
		return nil
	}
	// An earlier generation's samples precede its successor's capture, so it is
	// unobservable once that successor is past the comparison retention.
	cutoff := now.Add(-quotaWeeklyComparisonRetention)
	earlier := quotaHistoryLineage(replaced)
	lineage := make([]time.Time, 0, len(earlier)+1)
	for i, generation := range earlier {
		successor := replaced.CapturedAt
		if i+1 < len(earlier) {
			successor = earlier[i+1]
		}
		if !successor.Before(cutoff) {
			lineage = append(lineage, generation)
		}
	}
	lineage = append(lineage, replaced.CapturedAt.UTC())
	if len(lineage) > quotaLineageMax {
		lineage = lineage[len(lineage)-quotaLineageMax:]
	}
	return &quotaContinuation{digest: replaced.ClaudeIdentityDigest, attribution: attribution, lineage: lineage}
}

// continues reports whether the replacement credential names the replaced
// credential's user and organization with the same scopes, and the captured
// identity record names that user and organization with the replaced
// registration's digest. The digest ties the saved profile to the same pair,
// so a cached profile cannot vouch for another account's credential.
func (c *quotaContinuation) continues(credential, identityRecord []byte) bool {
	if c == nil {
		return false
	}
	replacement, ok := claudeadapter.ParseOAuthCredentialAttribution(credential)
	identity := claudeadapter.ParseOAuthAccountIdentity(identityRecord)
	return ok && replacement.User == c.attribution.User && replacement.Organization == c.attribution.Organization &&
		slices.Equal(replacement.Scopes, c.attribution.Scopes) &&
		identity.User == replacement.User && identity.Organization == replacement.Organization && identity.Digest == c.digest
}

// quotaHistoryLineage returns the recorded earlier generations that strictly
// precede the capture and each other.
func quotaHistoryLineage(acc account.Account) []time.Time {
	var lineage []time.Time
	for _, generation := range acc.QuotaLineage {
		if generation.IsZero() || !generation.Before(acc.CapturedAt) ||
			len(lineage) > 0 && !generation.After(lineage[len(lineage)-1]) {
			continue
		}
		lineage = append(lineage, generation.UTC())
	}
	return lineage
}

// quotaGenerationSpan is when one generation's samples can belong to the
// registration: from its capture until its verified successor's capture. A
// zero successor marks the current capture.
type quotaGenerationSpan struct {
	capturedAt, successor time.Time
}

// quotaGenerations maps each history generation of one registration to its
// span: the current capture and its verified earlier ones.
type quotaGenerations map[string]quotaGenerationSpan

func accountQuotaGenerations(acc account.Account) quotaGenerations {
	generations := quotaGenerations{}
	if acc.CapturedAt.IsZero() {
		return generations
	}
	current := acc.CapturedAt.UTC()
	generations[accountGeneration(current)] = quotaGenerationSpan{capturedAt: current}
	lineage := quotaHistoryLineage(acc)
	for i, earlier := range lineage {
		successor := current
		if i+1 < len(lineage) {
			successor = lineage[i+1]
		}
		generations[accountGeneration(earlier)] = quotaGenerationSpan{capturedAt: earlier, successor: successor}
	}
	return generations
}

// admits reports a sample of one of the generations observed within its span
// and not after now. An earlier generation's response that completed after
// its successor's capture stays out, so it cannot displace a newer anchor.
func (g quotaGenerations) admits(s quotaHistorySample, now time.Time) bool {
	span, ok := g[s.AccountGeneration]
	return ok && !span.capturedAt.IsZero() && !span.capturedAt.After(now) && !s.At.Before(span.capturedAt) && !s.At.After(now) &&
		(span.successor.IsZero() || s.At.Before(span.successor))
}

// current is the current capture: observations from it on belong to the
// current generation, since every earlier generation ends at its successor.
func (g quotaGenerations) current() time.Time {
	for _, span := range g {
		if span.successor.IsZero() {
			return span.capturedAt
		}
	}
	return time.Time{}
}
