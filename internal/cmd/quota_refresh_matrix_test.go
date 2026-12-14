package cmd

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/state"
)

// Contract: docs/PRODUCT.md § Target behavior for account quota refresh. Every
// trigger yields one row per registered account, active or not, keeps the
// reading, and starts the provider requests its table row names: a scheduled
// tick asks again only once the reading is older than the cooldown; a gap
// refresh asks only for a reading that is no longer current; a read-only
// refresh never asks. The active and the inactive registration follow the same
// rule, for each tool.
//
// A gap refresh does not ask inside the cooldown of a failed request: that row
// is TestQuotaGapRefreshKeepsFreshRowsAndProviderBackoff, and the missing
// window it repairs is TestQuotaGapRefreshRepairsPartialInactiveReadings.
func TestQuotaRefreshTriggersByActiveAndInactiveAccount(t *testing.T) {
	scheduled := func(t *testing.T, _ *App, c *quotaCollector) quotaSnapshot {
		report, _, err := c.collectUsage(t.Context(), true, false, nil)
		if err != nil {
			t.Fatal(err)
		}
		return report
	}
	gap := func(t *testing.T, _ *App, c *quotaCollector) quotaSnapshot {
		report, _, err := c.collectUsage(t.Context(), true, true, nil)
		if err != nil {
			t.Fatal(err)
		}
		return report
	}
	readOnly := func(t *testing.T, app *App, c *quotaCollector) quotaSnapshot {
		report, err := app.projectQuotaSnapshot(t.Context(), new(sharedUsageOwners), c)
		if err != nil {
			t.Fatal(err)
		}
		return report
	}
	for _, tc := range []struct {
		trigger string
		run     func(*testing.T, *App, *quotaCollector) quotaSnapshot
		// after is how long after the first tick the trigger runs, and want
		// the provider requests each account then receives.
		after time.Duration
		want  int
		// notSampled expects no new sample in the row.
		notSampled bool
	}{
		{"scheduled tick within the cooldown", scheduled, time.Minute, 0, true},
		{"scheduled tick past the cooldown", scheduled, usageReadingTTL + time.Minute, 1, false},
		{"gap refresh with a current reading", gap, time.Minute, 0, false},
		{"gap refresh with an old reading", gap, usageReadingTTL + time.Minute, 1, false},
		{"read-only refresh", readOnly, usageReadingTTL + time.Minute, 0, false},
	} {
		for _, tool := range []string{constants.ToolClaude, constants.ToolCodex} {
			t.Run(tool+"/"+tc.trigger, func(t *testing.T) {
				app := testApp(t, nil)
				now := app.Now().UTC()
				app.Now = func() time.Time { return now }
				quotaTestAccount(t, app, tool, "main", "-main")
				quotaTestAccount(t, app, tool, "side", "-side")
				if _, err := app.mutateState(func(st *state.State) { st.Active[tool] = "main" }); err != nil {
					t.Fatal(err)
				}
				hits := map[string]int{}
				app.usageClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
					who := "main"
					if strings.HasSuffix(req.Header.Get("Authorization"), "-side") || strings.HasSuffix(req.Header.Get("ChatGPT-Account-Id"), "-side") {
						who = "side"
					}
					hits[who]++
					body := quotaResponse(tool, 30, now.Add(4*time.Hour), false)
					return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
				})}
				collector := newQuotaCollector(app)
				first, _, err := collector.collectUsage(t.Context(), true, false, nil)
				if err != nil || len(first.Accounts) != 2 || hits["main"] != 1 || hits["side"] != 1 {
					t.Fatalf("first tick: rows=%d hits=%v err=%v", len(first.Accounts), hits, err)
				}
				now = now.Add(tc.after)
				report := tc.run(t, app, collector)
				if len(report.Accounts) != 2 || report.Accounts[0].Account != "main" || report.Accounts[1].Account != "side" {
					t.Fatalf("rows = %+v, want one per registered account", report.Accounts)
				}
				for i, active := range []bool{true, false} {
					row := report.Accounts[i]
					if row.Active == nil || *row.Active != active {
						t.Errorf("%s active = %v, want %t", row.Account, row.Active, active)
					}
					if row.Usage == nil || len(row.Usage.Windows) == 0 {
						t.Errorf("%s lost its reading: %+v", row.Account, row)
					}
					if got := hits[row.Account] - 1; got != tc.want {
						t.Errorf("%s: %d provider requests, want %d", row.Account, got, tc.want)
					}
					if tc.notSampled && row.State == constants.QuotaSampled {
						t.Errorf("%s sampled inside its cooldown", row.Account)
					}
				}
			})
		}
	}
}
