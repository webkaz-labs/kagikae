package cmd

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

// A response with an unstarted five-hour period (0%, no reset time) supersedes
// the account's older statusline record of a five-hour period that had ended
// by the response, so the refresh projection keeps the row sampled instead of
// falling back to replay. A period that ended only after the response stays.
func TestRefreshProjectionKeepsSampledBesideElapsedStatusline(t *testing.T) {
	for _, tc := range []struct {
		name string
		// resetAfterResponse is when the recorded five-hour period ends,
		// relative to the response; nil means the previous day.
		resetAfterResponse *time.Duration
		superseded         bool
	}{
		{name: "period ended before the response", superseded: true},
		{name: "period ended after the response", resetAfterResponse: ptr(time.Second)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chdirTemp(t)
			t.Setenv(constants.ClaudeSharedQuotaEnv, "1")
			t.Setenv(constants.QuotaPastWindowsEnv, "1")
			t.Setenv(constants.ClaudeStatuslineLineageEnv, "1")
			t.Setenv(constants.ClaudePreviousVerifiedEnv, "1")
			app := testApp(t, nil)
			const tool, name = constants.ToolClaude, "side"
			now := time.Date(2026, 12, 14, 4, 0, 0, 0, time.UTC)
			responseAt := now.Add(usageReadingTTL + time.Second)
			app.Now = func() time.Time { return now.Add(-72 * time.Hour) }
			quotaTestCapture(t, app, tool, name, "", credentialArtifactName(tool))
			dir := app.Paths.AccountDir(tool, name)
			acc, _, err := account.Load(dir)
			if err != nil {
				t.Fatal(err)
			}
			acc.ClaudeIdentityDigest = claudeadapter.OAuthIdentityDigest([]byte(claudeOAuthAccount("fixture-side", "you@example.com")))
			if err := account.Save(dir, acc); err != nil {
				t.Fatal(err)
			}
			// The latest callback is from the previous day and records both periods.
			recordAt := now.Add(-11 * time.Hour)
			shortReset := recordAt.Add(2 * time.Hour)
			if tc.resetAfterResponse != nil {
				shortReset = responseAt.Add(*tc.resetAfterResponse)
			}
			destination := func() claudeadapter.StatuslineDestination {
				return claudeadapter.StatuslineDestination{Dir: dir, Owner: acc.ClaudeIdentityDigest, Generation: acc.CapturedAt}
			}
			input := fmt.Sprintf(`{"rate_limits":{"five_hour":{"used_percentage":1,"resets_at":%d},"seven_day":{"used_percentage":50,"resets_at":%d}}}`, shortReset.Unix(), now.Add(24*time.Hour).Unix())
			if _, err := formatStatuslineInput(claudeadapter.ParseStatuslineInput([]byte(input)), recordAt, destination); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(filepath.Join(dir, "usage-exact.json"), recordAt, recordAt); err != nil {
				t.Fatal(err)
			}
			app.Now = func() time.Time { return now }
			weeklyReset := now.Add(24 * time.Hour)
			app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				body := fmt.Sprintf(`{"five_hour":{"utilization":0,"resets_at":null},"seven_day":{"utilization":55,"resets_at":%q}}`, weeklyReset.Format(time.RFC3339))
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}

			collector := newQuotaCollector(app)
			collector.retained = map[toolAccount]quotaSampledRow{}
			now = responseAt
			report, _, err := collector.tick(t.Context())
			if err != nil || len(report.Accounts) != 1 || report.Accounts[0].State != constants.QuotaSampled {
				t.Fatalf("tick: %+v %v", report, err)
			}
			now = responseAt.Add(2 * time.Second)
			shortWindows := func(row quotaAccount) (n int) {
				for _, w := range row.Usage.Windows {
					if w.ID == constants.UsageWindowFiveHour {
						n++
					}
				}
				return n
			}
			project := func() quotaAccount {
				t.Helper()
				projected, err := app.projectQuotaSnapshot(t.Context(), nil, collector)
				if err != nil || len(projected.Accounts) != 1 || projected.Accounts[0].Usage == nil {
					t.Fatalf("projection: %+v %v", projected, err)
				}
				return projected.Accounts[0]
			}
			row := project()
			if tc.superseded {
				if row.State != constants.QuotaSampled || row.Usage.StatuslineFallback != nil || len(row.Usage.Windows) != 2 ||
					row.Usage.Windows[0].ID != constants.UsageWindowFiveHour || row.Usage.Windows[0].UsedPercent != 0 || !row.Usage.Windows[0].ResetsAt.IsZero() ||
					row.Usage.Observation == nil || row.Usage.Observation.Delivery != constants.UsageDeliveryRemoteResponse {
					t.Fatalf("projection did not keep the provider reading: %+v %+v", row.State, row.Usage)
				}
				// Without a retained sample the replay shows the response's
				// five-hour window once, not also as the statusline fallback.
				collector.retained = map[toolAccount]quotaSampledRow{}
				row = project()
				if row.State != constants.QuotaCacheReplay || row.Usage.StatuslineFallback != nil || shortWindows(row) != 1 {
					t.Fatalf("replay shows the five-hour period twice or as sampled: %v %+v", row.State, row.Usage)
				}
				return
			}
			if row.State == constants.QuotaSampled || row.Usage.StatuslineFallback == nil || shortWindows(row) != 0 {
				t.Fatalf("a period that ended after the response was replaced: %v %+v", row.State, row.Usage)
			}
		})
	}
}

func ptr[T any](v T) *T { return &v }
