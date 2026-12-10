package cmd

import (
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
	digest  string
	lineage []time.Time
}

// claudeQuotaContinuation reads the replaced registration. It returns nil when
// that registration cannot be compared: another tool or name, no recorded
// identity digest, or an unknown or future capture time.
func claudeQuotaContinuation(replaced account.Account, name string, now time.Time) *quotaContinuation {
	if replaced.Tool != constants.ToolClaude || replaced.Name != name || replaced.ClaudeIdentityDigest == "" ||
		replaced.CapturedAt.IsZero() || replaced.CapturedAt.After(now) {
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
	return &quotaContinuation{digest: replaced.ClaudeIdentityDigest, lineage: lineage}
}

// continues reports whether the captured Claude identity record names the
// replaced registration's user and organization. A record without either
// proves nothing.
func (c *quotaContinuation) continues(identityRecord []byte) bool {
	if c == nil {
		return false
	}
	identity := claudeadapter.ParseOAuthAccountIdentity(identityRecord)
	return identity.User != "" && identity.Organization != "" && identity.Digest == c.digest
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

// quotaGenerations maps each history generation of one registration to its
// capture time: the current capture and its verified earlier ones.
type quotaGenerations map[string]time.Time

func accountQuotaGenerations(acc account.Account) quotaGenerations {
	generations := quotaGenerations{}
	if acc.CapturedAt.IsZero() {
		return generations
	}
	generations[accountGeneration(acc.CapturedAt)] = acc.CapturedAt.UTC()
	for _, earlier := range quotaHistoryLineage(acc) {
		generations[accountGeneration(earlier)] = earlier
	}
	return generations
}
