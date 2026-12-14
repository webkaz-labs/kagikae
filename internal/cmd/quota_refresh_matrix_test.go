package cmd

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/state"
)

// Contract: docs/PRODUCT.md § Target behavior for account quota refresh. Every
// trigger yields one row per registered account, active or not, and none of
// them starts a provider request inside an account's cooldown; a read-only
// refresh never starts one. The active registration and the inactive one are
// held to the same rule, for each tool.
func TestQuotaRefreshTriggersHonorCooldownForActiveAndInactiveAccounts(t *testing.T) {
	type trigger struct {
		name string
		run  func(*testing.T, *App, *quotaCollector) quotaSnapshot
	}
	triggers := []trigger{
		{"scheduled tick", func(t *testing.T, _ *App, c *quotaCollector) quotaSnapshot {
			report, _, err := c.collectUsage(t.Context(), true, false, nil)
			if err != nil {
				t.Fatal(err)
			}
			return report
		}},
		{"gap refresh", func(t *testing.T, _ *App, c *quotaCollector) quotaSnapshot {
			report, _, err := c.collectUsage(t.Context(), true, true, nil)
			if err != nil {
				t.Fatal(err)
			}
			return report
		}},
		{"read-only refresh", func(t *testing.T, app *App, c *quotaCollector) quotaSnapshot {
			report, err := app.projectQuotaSnapshot(t.Context(), new(sharedUsageOwners), c)
			if err != nil {
				t.Fatal(err)
			}
			return report
		}},
	}
	for _, tool := range []string{constants.ToolClaude, constants.ToolCodex} {
		for _, trig := range triggers {
			for _, cooling := range []bool{true, false} {
				name := tool + "/" + trig.name + "/past cooldown"
				if cooling {
					name = tool + "/" + trig.name + "/within cooldown"
				}
				t.Run(name, func(t *testing.T) {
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
					first, _, err := collector.collectUsage(context.Background(), true, false, nil)
					if err != nil || len(first.Accounts) != 2 || hits["main"] != 1 || hits["side"] != 1 {
						t.Fatalf("first tick: rows=%d hits=%v err=%v", len(first.Accounts), hits, err)
					}
					if cooling {
						now = now.Add(time.Minute)
					} else {
						now = now.Add(usageReadingTTL + time.Minute)
					}
					report := trig.run(t, app, collector)
					if len(report.Accounts) != 2 || report.Accounts[0].Account != "main" || report.Accounts[1].Account != "side" {
						t.Fatalf("rows = %+v, want one per registered account", report.Accounts)
					}
					if active := report.Accounts[0].Active; active == nil || !*active {
						t.Fatalf("main is not reported active: %+v", report.Accounts[0])
					}
					if active := report.Accounts[1].Active; active == nil || *active {
						t.Fatalf("side is not reported inactive: %+v", report.Accounts[1])
					}
					for _, row := range report.Accounts {
						if row.Usage == nil || len(row.Usage.Windows) == 0 {
							t.Errorf("%s lost its reading: %+v", row.Account, row)
						}
						// A refresh projects the retained sample; only a scheduled
						// tick reports a new state, and none samples in a cooldown.
						if cooling && trig.name == "scheduled tick" && row.State == constants.QuotaSampled {
							t.Errorf("%s sampled inside its cooldown", row.Account)
						}
					}
					for _, who := range []string{"main", "side"} {
						extra := hits[who] - 1
						switch {
						case trig.name == "read-only refresh" || cooling:
							if extra != 0 {
								t.Errorf("%s: %d provider requests, want none", who, extra)
							}
						case trig.name == "scheduled tick":
							if extra != 1 {
								t.Errorf("%s: %d provider requests after the cooldown, want 1", who, extra)
							}
						}
					}
				})
			}
		}
	}
}
