package cmd

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

// Only an identity record fetched during the login and naming the replaced
// registration's user and organization continues its quota history. An
// unchanged digest from a stale profile proves nothing.
func TestClaudeQuotaContinuationRequiresAFreshProfileOfTheSameRegistration(t *testing.T) {
	now := time.Date(2026, 6, 20, 0, 0, 0, 0, time.UTC)
	loginStarted, backedUp := now.Add(-10*time.Minute), now.Add(-20*time.Minute)
	profile := func(user, org string, fetchedAt time.Time) string {
		record := fmt.Sprintf(`{"accountUuid":%q,"emailAddress":"main-uuid@example.com"`, user)
		if org != "" {
			record += fmt.Sprintf(`,"organizationUuid":%q`, org)
		}
		if !fetchedAt.IsZero() {
			record += fmt.Sprintf(`,"profileFetchedAt":%d`, fetchedAt.UnixMilli())
		}
		return record + "}"
	}
	stale := profile("main-uuid", "org-1", backedUp)
	fresh := now.Add(-5 * time.Minute)
	registration := func(record string) account.Account {
		return account.Account{
			Tool: constants.ToolClaude, Name: "main", CapturedAt: now.Add(-time.Hour),
			ClaudeIdentityDigest: claudeadapter.OAuthIdentityDigest([]byte(record)),
		}
	}
	for _, tc := range []struct {
		name       string
		replaced   account.Account
		registered string
		captured   string
		want       bool
	}{
		{name: "verified same registration", replaced: registration(stale), captured: profile("main-uuid", "org-1", fresh), want: true},
		{name: "unchanged stale profile", replaced: registration(stale), captured: stale},
		{name: "profile fetched before the login started", replaced: registration(stale), captured: profile("main-uuid", "org-1", loginStarted.Add(-time.Minute))},
		{name: "profile without a fetch time", replaced: registration(stale), captured: profile("main-uuid", "org-1", time.Time{})},
		{name: "fresh profile of another organization", replaced: registration(stale), captured: profile("main-uuid", "org-2", fresh)},
		{name: "fresh profile of another user with the same email", replaced: registration(stale), captured: profile("side-uuid", "org-1", fresh)},
		{name: "no organization on either side", replaced: registration(profile("main-uuid", "", backedUp)), captured: profile("main-uuid", "", fresh)},
		{name: "no identity record", replaced: registration(stale), captured: ""},
		{name: "no recorded digest", replaced: account.Account{Tool: constants.ToolClaude, Name: "main", CapturedAt: now.Add(-time.Hour)}, captured: profile("main-uuid", "org-1", fresh)},
		{name: "another registration name", registered: "side", replaced: registration(stale), captured: profile("main-uuid", "org-1", fresh)},
		{name: "future capture", replaced: func() account.Account { a := registration(stale); a.CapturedAt = now.Add(time.Hour); return a }(), captured: profile("main-uuid", "org-1", fresh)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name := "main"
			if tc.registered != "" {
				name = tc.registered
			}
			continuation := claudeQuotaContinuation(tc.replaced, name, []byte(stale), loginStarted, now)
			if got := continuation.continues([]byte(tc.captured)); got != tc.want {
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
	got := claudeQuotaContinuation(replaced, "main", nil, now, now)
	if want := []time.Time{now.Add(-15 * day), now.Add(-10 * day), now.Add(-day)}; got == nil || !slices.Equal(got.lineage, want) {
		t.Fatalf("lineage = %+v, want %v", got, want)
	}
	replaced.QuotaLineage = nil
	for i := range 40 {
		replaced.QuotaLineage = append(replaced.QuotaLineage, now.Add(-2*day+time.Duration(i)*time.Minute))
	}
	if got := claudeQuotaContinuation(replaced, "main", nil, now, now); len(got.lineage) != quotaLineageMax || !got.lineage[quotaLineageMax-1].Equal(replaced.CapturedAt) {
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
