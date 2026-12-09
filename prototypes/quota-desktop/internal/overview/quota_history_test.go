package overview

import (
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestAccountDetailShowsSavedTrendAndDatedEstimateWithoutLiveResponse(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	last := now.Add(-90 * time.Minute)
	stamp := func(at time.Time) string { return at.Format(time.RFC3339Nano) }
	reset := last.Add(3 * time.Hour)
	latestReset := reset.Add(600 * time.Millisecond)
	raw := fmt.Sprintf(`{"schema_version":1,"accounts":[{"tool":"claude","account":"main","quota_generation":%q,"quota_history":[
		{"id":"seven_day","minutes":10080,"state":"numeric","basis":"client_response","seconds_to_limit":3600,"resets_at":%q,"latest_resets_at":%q,
		"trend":[{"observed_at":%q,"used_percent":25},{"observed_at":%q,"used_percent":50}]},
		{"id":"five_hour","minutes":300,"state":"insufficient_history","basis":"client_response","trend":[{"observed_at":%q,"used_percent":10}]}]}]}`,
		stamp(last.Add(-24*time.Hour)), stamp(reset), stamp(latestReset), stamp(last.Add(-20*time.Minute)), stamp(last), stamp(last))
	inventory, err := decodeAccountInventory([]byte(raw))
	if err != nil || len(inventory.accounts) != 1 || len(inventory.accounts[0].QuotaHistory) != 2 {
		t.Fatalf("history was dropped at account load: %+v %v", inventory, err)
	}
	a := testApp()
	a.live, a.Japanese = true, true
	row := inventory.accounts[0]
	remembered := rememberClaudePeriods(row, Account{}, now)
	if len(remembered) != 0 || !row.QuotaHistory[0].ResetsAt.Equal(reset) ||
		!row.QuotaHistory[0].latestReset().Equal(latestReset) {
		t.Fatalf("the decoder did not keep saved forecast history independent from previous-period selection: %+v", row)
	}
	view := ui.NewTesterWith(func(c *ui.Context) { a.quotaDetail(c, row, now, true) }, 320, 220,
		ui.TesterOptions{Preferences: ui.Preferences{TextScale: 1.5}})
	for _, want := range []string{"7d · 50% 使用", "5h · 10% 使用", "観測時点 · 上限目安 ~1h", "観測1件"} {
		if !view.HasText(want) {
			t.Fatalf("missing %q in saved history: %v", want, view.Texts())
		}
	}
	if got := a.remainingForecast(row, Window{ID: "seven_day", Minutes: 10080}, now); got != 0 || row.Usage != nil {
		t.Fatal("saved points became current usage or a current forecast")
	}
	writeTestPNG(t, os.Getenv("KAE_QUOTA_HISTORY_RENDER_DIR"), "saved-trend-ja-320", view.Image())
	row.Usage = &Reading{
		Source: "cache", ObservedAt: last.Add(-2 * time.Second),
		Observation: &Observation{Delivery: "cache_replay", TimeBasis: "unknown"},
		Windows:     []Window{{ID: "seven_day", Minutes: 10080, Used: 50, ResetsAt: latestReset}},
	}
	view.Frame()
	replayed, hasReplay := view.AccessByRole(ui.RoleHeading, "7d · "+a.quotaCapacity(row.Usage.Windows[0], true))
	if !hasReplay || replayed.Description != "" || !view.HasText("7d · 50% 使用") {
		t.Fatalf("show saved history without a second point at cache probe time: %+v, %v", replayed, view.Texts())
	}

	row.Usage.Windows[0].Used = 49
	remembered = rememberClaudePeriods(row, Account{}, now)
	if len(remembered) != 1 || remembered[0].Used != 50 || !remembered[0].ResetsAt.Equal(latestReset) {
		t.Fatalf("newer history did not qualify the older replay for the covered period: %+v", remembered)
	}

	a.Accounts = inventory.accounts
	a.Now = func() time.Time { return now }
	a.toggleForecast()
	view = ui.NewTester(a.View, 450, 500)
	if len(a.limitEvents(now)) != 0 || !view.HasText(a.text("forecastHistoryTitle")) || !view.HasText("7d · 50% 使用") {
		t.Fatalf("Outlook did not show recorded trends separately from the live queue: %v", view.Texts())
	}
	writeTestPNG(t, os.Getenv("KAE_QUOTA_HISTORY_RENDER_DIR"), "saved-outlook-ja-450", view.Image())
}
