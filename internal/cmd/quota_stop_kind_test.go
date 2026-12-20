package cmd

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

func TestManagedCodexReceiptRateLimitState(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	capturedAt := now.Add(-time.Hour)
	windows := []usagelimit.Window{{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 100, ResetsAt: now.Add(time.Hour)}}
	for _, tc := range []struct {
		name     string
		quota    codex.OfficialQuota
		stop     constants.QuotaStopKind
		credits  constants.QuotaCredits
		stopKind constants.QuotaStopKind
	}{
		{"older server", codex.OfficialQuota{Windows: windows}, "", constants.QuotaCreditsUnknown, constants.QuotaStopUnknown},
		{"rate limit reached", codex.OfficialQuota{Windows: windows, Stop: codex.RateLimitStopTime}, constants.QuotaStopTimeBased, constants.QuotaCreditsUnknown, constants.QuotaStopTimeBased},
		{"credits depleted", codex.OfficialQuota{Windows: windows, Stop: codex.RateLimitStopCredits, CreditsAvailable: true}, constants.QuotaStopCreditsDepleted, constants.QuotaCreditsDepleted, constants.QuotaStopCreditsDepleted},
		{"usage limit or a later value", codex.OfficialQuota{Windows: windows, Stop: codex.RateLimitStopOther}, "", constants.QuotaCreditsUnknown, constants.QuotaStopUnknown},
		{"credits available", codex.OfficialQuota{Windows: windows, CreditsAvailable: true}, "", constants.QuotaCreditsNotDepleted, constants.QuotaStopUnknown},
		{"credits available beside a usage limit", codex.OfficialQuota{Windows: windows, Stop: codex.RateLimitStopOther, CreditsAvailable: true}, "", constants.QuotaCreditsNotDepleted, constants.QuotaStopUnknown},
		{"no windows keeps no statement", codex.OfficialQuota{Stop: codex.RateLimitStopCredits, OrdinaryUsage: codex.OrdinaryUsageDenied}, "", constants.QuotaCreditsUnknown, constants.QuotaStopUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newManagedCodexReceipt(capturedAt, now, tc.quota)
			state := r.rateLimit()
			if r.StopKind != tc.stop || state.credits() != tc.credits || state.stopKindFor(true, time.Time{}) != tc.stopKind {
				t.Fatalf("receipt %+v: credits %s stop %s", r, state.credits(), state.stopKindFor(true, time.Time{}))
			}
		})
	}
	depleted := newManagedCodexReceipt(capturedAt, now.Add(-time.Minute), codex.OfficialQuota{Windows: windows, Stop: codex.RateLimitStopCredits})
	later := depleted.merge(newManagedCodexReceipt(capturedAt, now, codex.OfficialQuota{Windows: windows, CreditsAvailable: true}), now)
	if later.StopKind != "" || !later.CreditsAvailable {
		t.Fatalf("a newer reading kept the older statement: %+v", later)
	}
	permissionOnly := depleted.merge(newManagedCodexReceipt(capturedAt, now, codex.OfficialQuota{OrdinaryUsage: codex.OrdinaryUsageDenied}), now)
	if permissionOnly.StopKind != constants.QuotaStopCreditsDepleted || !permissionOnly.ReceivedAt.Equal(depleted.ReceivedAt) {
		t.Fatalf("a permission-only response replaced the windows' statement: %+v", permissionOnly)
	}
	if (managedCodexReceipt{StopKind: "weekly_cap"}).rateLimit().stopKindFor(true, time.Time{}) != constants.QuotaStopUnknown {
		t.Fatal("an unknown stored stop kind was reported")
	}
}

// The list, the pick and the one-account report read credits and the stop
// kind from the App Server response that supplied the row's windows.
func TestCodexQuotaRowsReportCreditsAndStopKind(t *testing.T) {
	app := testApp(t, nil)
	const name = "main"
	capturedAt := app.Now().UTC()
	quotaTestAccount(t, app, constants.ToolCodex, name, "")
	now := capturedAt.Add(2 * time.Minute)
	app.Now = func() time.Time { return now }
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("the report made a provider request")
		return nil, nil
	})}
	weekly := func(used float64) []usagelimit.Window {
		return []usagelimit.Window{{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: used, ResetsAt: now.Add(24 * time.Hour)}}
	}
	type response struct {
		ago   time.Duration
		quota codex.OfficialQuota
	}
	for _, tc := range []struct {
		name      string
		responses []response
		status    constants.QuotaAccountStatus
		credits   constants.QuotaCredits
		listStop  constants.QuotaStopKind
		reason    string
		pickStop  constants.QuotaStopKind
	}{
		{
			"credits depleted",
			[]response{{time.Minute, codex.OfficialQuota{Windows: weekly(100), Stop: codex.RateLimitStopCredits}}},
			constants.QuotaStatusExhausted, constants.QuotaCreditsDepleted, constants.QuotaStopCreditsDepleted, constants.QuotaPickExhausted, constants.QuotaStopCreditsDepleted,
		},
		{
			"time-based stop",
			[]response{{time.Minute, codex.OfficialQuota{Windows: weekly(100), Stop: codex.RateLimitStopTime, CreditsAvailable: true}}},
			constants.QuotaStatusExhausted, constants.QuotaCreditsNotDepleted, constants.QuotaStopTimeBased, constants.QuotaPickExhausted, constants.QuotaStopTimeBased,
		},
		{
			"workspace usage limit",
			[]response{{time.Minute, codex.OfficialQuota{Windows: weekly(100), Stop: codex.RateLimitStopOther}}},
			constants.QuotaStatusExhausted, constants.QuotaCreditsUnknown, constants.QuotaStopUnknown, constants.QuotaPickExhausted, constants.QuotaStopUnknown,
		},
		{
			"headroom with credits",
			[]response{{time.Minute, codex.OfficialQuota{Windows: weekly(40), CreditsAvailable: true}}},
			constants.QuotaAvailable, constants.QuotaCreditsNotDepleted, "", string(constants.QuotaPickSelected), "",
		},
		{
			"denied in the windows' response",
			[]response{{time.Minute, codex.OfficialQuota{Windows: weekly(40), Stop: codex.RateLimitStopTime, OrdinaryUsage: codex.OrdinaryUsageDenied}}},
			constants.QuotaAvailable, constants.QuotaCreditsUnknown, "", constants.QuotaPickOrdinaryUsageDenied, constants.QuotaStopTimeBased,
		},
		{
			"denied in an earlier response",
			[]response{
				{2 * time.Minute, codex.OfficialQuota{Windows: weekly(40), OrdinaryUsage: codex.OrdinaryUsageDenied}},
				{time.Minute, codex.OfficialQuota{Windows: weekly(40), Stop: codex.RateLimitStopCredits}},
			},
			constants.QuotaAvailable, constants.QuotaCreditsDepleted, "", constants.QuotaPickOrdinaryUsageDenied, constants.QuotaStopUnknown,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeFile(t, app.Paths.ManagedCodexUsageFile(), `{"schema_version":1,"accounts":{}}`)
			for _, r := range tc.responses {
				app.rememberManagedCodexReceipts(t.Context(), map[string]managedCodexReceipt{
					name: newManagedCodexReceipt(capturedAt, now.Add(-r.ago), r.quota),
				}, now)
			}
			report, err := app.listQuotaAccounts(t.Context(), constants.ToolCodex, false)
			if err != nil {
				t.Fatal(err)
			}
			row := report.Accounts[0]
			if row.Status != tc.status || row.Credits != tc.credits || row.StopKind != tc.listStop {
				t.Fatalf("list row: status %s credits %s stop %q", row.Status, row.Credits, row.StopKind)
			}
			picked, err := app.listQuotaAccounts(t.Context(), constants.ToolCodex, true)
			if err != nil {
				t.Fatal(err)
			}
			explained := picked.pick(true).Explanations[0]
			if explained.Reason != tc.reason || explained.StopKind != tc.pickStop || explained.Credits != tc.credits {
				t.Fatalf("pick row: reason %s stop %q credits %s", explained.Reason, explained.StopKind, explained.Credits)
			}
			saved, err := app.savedAccountQuota(t.Context(), constants.ToolCodex, name)
			if err != nil {
				t.Fatal(err)
			}
			if string(saved.Status) != string(tc.status) || saved.Credits != tc.credits || saved.StopKind != tc.listStop {
				t.Fatalf("saved report: status %s credits %s stop %q", saved.Status, saved.Credits, saved.StopKind)
			}
			for _, args := range [][]string{
				{"quota", "list", "--tool", "codex", "--json"},
				{"quota", "pick", "--tool", "codex", "--json", "--explain"},
				{"quota", "list", "--account", "codex/main", "--json"},
			} {
				code, out := captureStdout(t, func() int {
					return root(args, func(string) *App { return app })
				})
				mustExit(t, constants.ExitOK, code, out)
				for _, value := range []string{quotaIdentityCanary, quotaTokenCanary, app.Env.Home} {
					if strings.Contains(out, value) {
						t.Fatalf("%v leaked %q: %s", args, value, out)
					}
				}
				if !strings.Contains(out, `"credits":`) {
					t.Fatalf("%v omitted credits: %s", args, out)
				}
			}
		})
	}
}
