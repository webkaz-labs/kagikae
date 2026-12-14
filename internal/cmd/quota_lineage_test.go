package cmd

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

// claudeLineageCredential is a fictional stored Claude credential carrying the
// provider identifiers the official sign-in saves beside its grant. Empty
// identifiers are omitted, as when the sign-in learned no account.
func claudeLineageCredential(wrapped bool, user, org string, scopes ...string) string {
	fields := `"accessToken":"at-fixture","refreshToken":"rt-fixture","expiresAt":1796889466733`
	if len(scopes) == 0 {
		scopes = []string{"user:inference", "user:profile", "user:sessions:claude_code"}
	}
	encoded, _ := json.Marshal(scopes)
	fields += `,"scopes":` + string(encoded)
	if user != "" {
		fields += fmt.Sprintf(`,"accountUuid":%q`, user)
	}
	if org != "" {
		fields += fmt.Sprintf(`,"organizationUuid":%q`, org)
	}
	if wrapped {
		return `{"claudeAiOauth":{` + fields + `}}`
	}
	return "{" + fields + "}"
}

// Only a replacement credential naming the replaced credential's user and
// organization with the same scopes, captured with a profile of that pair and
// the registration's digest, continues the quota history. A cached profile
// cannot vouch for another account's credential, and a credential without
// identifiers proves nothing.
func TestClaudeQuotaContinuationRequiresTheSameCredentialAccount(t *testing.T) {
	now := time.Date(2026, 6, 20, 0, 0, 0, 0, time.UTC)
	profile := func(user, org string) string {
		return fmt.Sprintf(`{"accountUuid":%q,"emailAddress":"you@example.com","organizationUuid":%q,"profileFetchedAt":1}`, user, org)
	}
	cached := profile("main-uuid", "org-1")
	registration := account.Account{
		Tool: constants.ToolClaude, Name: "main", CapturedAt: now.Add(-time.Hour),
		ClaudeIdentityDigest: claudeadapter.OAuthIdentityDigest([]byte(cached)),
	}
	same := claudeLineageCredential(false, "main-uuid", "org-1")
	for _, tc := range []struct {
		name                 string
		replaced             account.Account
		registered           string
		replacedCredential   string
		credential, captured string
		want                 bool
	}{
		{name: "verified same registration", credential: same, captured: cached, want: true},
		{name: "wrapped replacement of an inner credential", credential: claudeLineageCredential(true, "main-uuid", "org-1"), captured: cached, want: true},
		{name: "inner replacement of a wrapped credential", replacedCredential: claudeLineageCredential(true, "main-uuid", "org-1"), credential: same, captured: cached, want: true},
		{name: "scopes in another order", credential: claudeLineageCredential(false, "main-uuid", "org-1", "user:sessions:claude_code", "user:profile", "user:inference"), captured: cached, want: true},
		{name: "another account's credential despite the cached profile", credential: claudeLineageCredential(false, "side-uuid", "org-2"), captured: cached},
		{name: "another user's credential in the organization", credential: claudeLineageCredential(false, "side-uuid", "org-1"), captured: cached},
		{name: "another organization's credential", credential: claudeLineageCredential(false, "main-uuid", "org-2"), captured: cached},
		{name: "replacement without identifiers", credential: claudeLineageCredential(false, "", ""), captured: cached},
		{name: "replacement without an organization", credential: claudeLineageCredential(false, "main-uuid", ""), captured: cached},
		{name: "replaced credential without identifiers", replacedCredential: claudeLineageCredential(false, "", ""), credential: same, captured: cached},
		{name: "other scopes", credential: claudeLineageCredential(false, "main-uuid", "org-1", "user:inference"), captured: cached},
		{name: "no inference scope", replacedCredential: claudeLineageCredential(false, "main-uuid", "org-1", "user:profile"), credential: claudeLineageCredential(false, "main-uuid", "org-1", "user:profile"), captured: cached},
		{name: "profile of another organization", credential: same, captured: profile("main-uuid", "org-2")},
		{name: "same user and organization with a different profile", credential: same, captured: strings.Replace(cached, "you@example.com", "you+side@example.com", 1)},
		{name: "no identity record", credential: same},
		{name: "no replacement credential", captured: cached},
		{name: "no recorded digest", replaced: account.Account{Tool: constants.ToolClaude, Name: "main", CapturedAt: now.Add(-time.Hour)}, credential: same, captured: cached},
		{name: "another registration name", registered: "side", credential: same, captured: cached},
		{name: "future capture", replaced: func() account.Account { a := registration; a.CapturedAt = now.Add(time.Hour); return a }(), credential: same, captured: cached},
	} {
		t.Run(tc.name, func(t *testing.T) {
			replaced, name, replacedCredential := registration, "main", same
			if tc.replaced.Tool != "" {
				replaced = tc.replaced
			}
			if tc.registered != "" {
				name = tc.registered
			}
			if tc.replacedCredential != "" {
				replacedCredential = tc.replacedCredential
			}
			continuation := claudeQuotaContinuation(replaced, name, []byte(replacedCredential), now)
			if got := continuation.continues([]byte(tc.credential), []byte(tc.captured)); got != tc.want {
				t.Fatalf("continues = %v, want %v", got, tc.want)
			}
		})
	}
}

// The lineage keeps earlier generations whose samples retention can still
// hold, and stays bounded.
func TestClaudeQuotaContinuationBoundsTheLineage(t *testing.T) {
	now := time.Date(2026, 6, 30, 0, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	replaced := account.Account{
		Tool: constants.ToolClaude, Name: "main", ClaudeIdentityDigest: "digest", CapturedAt: now.Add(-day),
		// The first is unobservable: its successor is older than two weeks.
		QuotaLineage: []time.Time{now.Add(-20 * day), now.Add(-15 * day), now.Add(-10 * day)},
	}
	got := claudeQuotaContinuation(replaced, "main", []byte(claudeLineageCredential(false, "main-uuid", "org-1")), now)
	if want := []time.Time{now.Add(-15 * day), now.Add(-10 * day), now.Add(-day)}; got == nil || !slices.Equal(got.lineage, want) {
		t.Fatalf("lineage = %+v, want %v", got, want)
	}
	replaced.QuotaLineage = nil
	// Frequent switching inside the comparison window keeps every capture.
	for i := range 100 {
		replaced.QuotaLineage = append(replaced.QuotaLineage, now.Add(-13*day+time.Duration(i)*time.Hour))
	}
	if got := claudeQuotaContinuation(replaced, "main", []byte(claudeLineageCredential(false, "main-uuid", "org-1")), now); len(got.lineage) != 101 {
		t.Fatalf("lineage dropped captures within the comparison window: %d entries", len(got.lineage))
	}
	replaced.QuotaLineage = nil
	for i := range quotaLineageMax + 8 {
		replaced.QuotaLineage = append(replaced.QuotaLineage, now.Add(-2*day+time.Duration(i)*time.Minute))
	}
	if got := claudeQuotaContinuation(replaced, "main", []byte(claudeLineageCredential(false, "main-uuid", "org-1")), now); len(got.lineage) != quotaLineageMax || !got.lineage[quotaLineageMax-1].Equal(replaced.CapturedAt) {
		t.Fatalf("lineage = %d entries", len(got.lineage))
	}
}

// A harvest moves the capture time without proving an identity, so the
// harvested capture starts a new quota series.
func TestRecordHarvestTimeEndsTheQuotaLineage(t *testing.T) {
	app := testApp(t, nil)
	captureClaudeAt(t, app, "main", mainToken, app.Now().Add(time.Hour))
	dir := app.Paths.AccountDir(constants.ToolClaude, "main")
	acc, _, err := account.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	acc.QuotaLineage = []time.Time{acc.CapturedAt.Add(-time.Hour)}
	if err := account.Save(dir, acc); err != nil {
		t.Fatal(err)
	}
	app.recordHarvestTime(constants.ToolClaude, "main")
	if acc, _, err := account.Load(dir); err != nil || acc.QuotaLineage != nil {
		t.Fatalf("harvested capture kept its lineage: %+v %v", acc.QuotaLineage, err)
	}
}

// An earlier capture's samples count only before its successor capture, and
// the previous-period scenario anchors only at an observation of the current
// capture.
func TestVerifiedHistoryStopsAtTheSuccessorCapture(t *testing.T) {
	now := time.Date(2026, 6, 20, 12, 0, 0, 0, time.UTC)
	relogin := now.Add(-10 * time.Minute)
	earlier := now.Add(-48 * time.Hour)
	acc := account.Account{Tool: constants.ToolClaude, Name: "main", CapturedAt: relogin, QuotaLineage: []time.Time{earlier}}
	old, current := accountGeneration(earlier), accountGeneration(relogin)
	const saved = constants.QuotaHistoryClaudeSaved
	five := constants.UsageWindowFiveHour
	reset, previousReset := now.Add(2*time.Hour), now.Add(-3*time.Hour)
	// The previous period, observed by the earlier capture.
	var previous []quotaHistorySample
	for i := range 19 {
		previous = append(previous, periodSample(constants.ToolClaude, old, saved, five, now.Add(-7*time.Hour+time.Duration(i)*10*time.Minute), previousReset, float64(5+i)))
	}
	samples := []quotaHistorySample{
		// The current period before and after the re-login.
		periodSample(constants.ToolClaude, old, saved, five, relogin.Add(-6*time.Minute), reset, 20),
		periodSample(constants.ToolClaude, old, saved, five, relogin.Add(-3*time.Minute), reset, 22),
		periodSample(constants.ToolClaude, current, saved, five, relogin.Add(5*time.Minute), reset, 24),
		// The earlier capture's response that completed after the re-login.
		periodSample(constants.ToolClaude, old, saved, five, relogin.Add(8*time.Minute), reset, 90),
		// A revoked record and another registration's capture.
		periodSample(constants.ToolClaude, "", saved, five, relogin.Add(7*time.Minute), reset, 91),
		periodSample(constants.ToolClaude, accountGeneration(earlier.Add(-time.Hour)), saved, five, relogin.Add(9*time.Minute), reset, 92),
	}
	samples = append(samples, previous...)
	key := toolAccount{constants.ToolClaude, "main"}
	periods := quotaPeriodWindows(samples, key, accountQuotaGenerations(acc), now)
	if len(periods) != 1 || !slices.Equal(periodSegmentSizes(periods[0].Current), []int{3}) ||
		periods[0].Previous == nil || !slices.Equal(periodSegmentSizes(*periods[0].Previous), []int{19}) {
		t.Fatalf("periods = %+v", periods)
	}
	if points := periods[0].Current.Segments[0].Points; points[len(points)-1].UsedPercent != 24 {
		t.Fatalf("a late earlier response displaced the anchor: %+v", points)
	}
	if s := periods[0].IfPreviousRepeats; s == nil || !s.AnchorAt.Equal(samples[2].At) || s.AnchorUsedPercent != 24 {
		t.Fatalf("scenario = %+v", s)
	}
	// Without an observation of the current capture the earlier readings stay
	// visible and imply no new prediction.
	withoutCurrent := slices.Delete(slices.Clone(samples), 2, 3)
	periods = quotaPeriodWindows(withoutCurrent, key, accountQuotaGenerations(acc), now)
	if len(periods) != 1 || !slices.Equal(periodSegmentSizes(periods[0].Current), []int{2}) || periods[0].Previous == nil ||
		periods[0].IfPreviousRepeats != nil {
		t.Fatalf("earlier readings alone = %+v", periods)
	}
}
