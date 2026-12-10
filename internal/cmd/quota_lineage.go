package cmd

import (
	"encoding/json"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

// quotaLineageMax bounds account.QuotaLineage. Earlier entries are dropped
// first; retention already makes them unobservable after two weeks.
const quotaLineageMax = 16

// claudeSignInProfileBound is the remaining necessary condition for recording
// quota lineage. It may become true only after acceptance shows that the
// official sign-in kae runs writes /oauthAccount from the profile it fetched
// with the replacement credential, and leaves the record unchanged when that
// fetch fails. Until then a captured profile proves nothing: the sign-in can
// succeed with a refused profile request and leave the earlier cache, and a
// token refresh by another Claude process renews profileFetchedAt without
// rewriting the user or email (docs/ADAPTERS.md § Live auth locations). No
// route records quota lineage while it is false (docs/DATA-MODEL.md
// § Quota history).
var claudeSignInProfileBound = false

// quotaContinuation lets a named ordinary Claude relogin continue the quota
// history of the registration it replaces. Each capture keeps its own
// generation: history samples are never rewritten and the request scope,
// cache and forecast series still follow CapturedAt.
type quotaContinuation struct {
	digest  string
	lineage []time.Time
	// The captured profile must have been fetched after both of these: the
	// pre-login record's fetch time and the official login's start.
	fetchedAfter time.Time
}

// claudeQuotaContinuation reads the replaced registration, the profile record
// backed up before the login and the login's start. It returns nil when that
// registration cannot be compared: another tool or name, no recorded identity
// digest, or an unknown or future capture time.
func claudeQuotaContinuation(replaced account.Account, name string, backedUpProfile []byte, loginStarted, now time.Time) *quotaContinuation {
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
	fetchedAfter := loginStarted
	if before, ok := claudeProfileFetchedAt(backedUpProfile); ok && before.After(fetchedAfter) {
		fetchedAfter = before
	}
	return &quotaContinuation{digest: replaced.ClaudeIdentityDigest, lineage: lineage, fetchedAfter: fetchedAfter}
}

// continues reports whether the captured Claude identity record was fetched
// during this login and names the replaced registration's user and
// organization. A record without either, or one left from before the login,
// proves nothing.
func (c *quotaContinuation) continues(identityRecord []byte) bool {
	if c == nil || c.fetchedAfter.IsZero() {
		return false
	}
	fetchedAt, ok := claudeProfileFetchedAt(identityRecord)
	identity := claudeadapter.ParseOAuthAccountIdentity(identityRecord)
	return ok && fetchedAt.After(c.fetchedAfter) &&
		identity.User != "" && identity.Organization != "" && identity.Digest == c.digest
}

// claudeProfileFetchedAt reads the profile record's fetch time in Unix
// milliseconds.
func claudeProfileFetchedAt(record []byte) (time.Time, bool) {
	var profile struct {
		FetchedAt *int64 `json:"profileFetchedAt"`
	}
	if json.Unmarshal(record, &profile) != nil || profile.FetchedAt == nil || *profile.FetchedAt <= 0 {
		return time.Time{}, false
	}
	return time.UnixMilli(*profile.FetchedAt).UTC(), true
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

// currentQuotaGenerations is the single current generation of a row that
// carries no lineage.
func currentQuotaGenerations(generation string) quotaGenerations {
	capturedAt, err := time.Parse(time.RFC3339Nano, generation)
	if err != nil || capturedAt.IsZero() {
		return quotaGenerations{}
	}
	return quotaGenerations{generation: {capturedAt: capturedAt.UTC()}}
}

// admits reports a sample of one of the generations observed within its span
// and not after now. An earlier generation's response that completed after
// its successor's capture stays out, so it cannot displace a newer anchor.
func (g quotaGenerations) admits(s quotaHistorySample, now time.Time) bool {
	span, ok := g[s.AccountGeneration]
	return ok && !span.capturedAt.IsZero() && !span.capturedAt.After(now) && !s.At.Before(span.capturedAt) && !s.At.After(now) &&
		(span.successor.IsZero() || s.At.Before(span.successor))
}

// since is the earliest capture whose samples the generations admit, when it
// precedes the current capture; otherwise "".
func (g quotaGenerations) since() string {
	var earliest time.Time
	verified := false
	for _, span := range g {
		if !span.successor.IsZero() {
			verified = true
		}
		if earliest.IsZero() || span.capturedAt.Before(earliest) {
			earliest = span.capturedAt
		}
	}
	if !verified {
		return ""
	}
	return accountGeneration(earliest)
}
