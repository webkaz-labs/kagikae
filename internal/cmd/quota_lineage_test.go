package cmd

import (
	"slices"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

// Only an identity record naming the replaced registration's user and
// organization continues its quota history.
func TestClaudeQuotaContinuationRequiresTheSameUserAndOrganization(t *testing.T) {
	now := time.Date(2026, 6, 20, 0, 0, 0, 0, time.UTC)
	own := claudeOAuthAccount("main-uuid", "main-uuid@example.com")
	withoutOrganization := `{"accountUuid":"main-uuid","emailAddress":"main-uuid@example.com"}`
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
		{name: "same user and organization", replaced: registration(own), captured: own, want: true},
		{name: "another organization", replaced: registration(own), captured: `{"accountUuid":"main-uuid","emailAddress":"main-uuid@example.com","organizationUuid":"org-2"}`},
		{name: "another user with the same email", replaced: registration(own), captured: claudeOAuthAccount("side-uuid", "main-uuid@example.com")},
		{name: "no organization on either side", replaced: registration(withoutOrganization), captured: withoutOrganization},
		{name: "no identity record", replaced: registration(own), captured: ""},
		{name: "no recorded digest", replaced: account.Account{Tool: constants.ToolClaude, Name: "main", CapturedAt: now.Add(-time.Hour)}, captured: own},
		{name: "another registration name", registered: "side", replaced: registration(own), captured: own},
		{name: "future capture", replaced: func() account.Account { a := registration(own); a.CapturedAt = now.Add(time.Hour); return a }(), captured: own},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name := "main"
			if tc.registered != "" {
				name = tc.registered
			}
			if got := claudeQuotaContinuation(tc.replaced, name, now).continues([]byte(tc.captured)); got != tc.want {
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
	got := claudeQuotaContinuation(replaced, "main", now)
	if want := []time.Time{now.Add(-15 * day), now.Add(-10 * day), now.Add(-day)}; got == nil || !slices.Equal(got.lineage, want) {
		t.Fatalf("lineage = %+v, want %v", got, want)
	}
	replaced.QuotaLineage = nil
	for i := range 40 {
		replaced.QuotaLineage = append(replaced.QuotaLineage, now.Add(-2*day+time.Duration(i)*time.Minute))
	}
	if got := claudeQuotaContinuation(replaced, "main", now); len(got.lineage) != quotaLineageMax || !got.lineage[quotaLineageMax-1].Equal(replaced.CapturedAt) {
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
