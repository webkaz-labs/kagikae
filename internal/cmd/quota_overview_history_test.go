package cmd

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

func TestCachedOverviewProjectsBoundedHistoryWithoutSampling(t *testing.T) {
	chdirTemp(t)
	app := testApp(t, map[string]string{constants.QuotaOverviewHistoryEnv: "1"})
	start := app.Now().UTC()
	quotaTestAccount(t, app, "claude", "main", "")
	quotaTestAccount(t, app, "claude", "side", "side")
	reset := start.Add(3 * time.Hour)
	now := start.Add(60 * time.Minute)
	app.Now = func() time.Time { return now }
	history := quotaHistory{SchemaVersion: constants.SchemaVersion}
	for i := range 3 {
		point := quotaHistorySample{
			Tool: "claude", Account: "main", AccountGeneration: accountGeneration(start),
			Sample: usagelimit.Sample{At: start.Add(time.Duration(1+11*i) * time.Minute), Window: usagelimit.Window{
				ID: "five_hour", Minutes: 300, UsedPercent: float64(30 + 10*i), ResetsAt: reset.Add(time.Duration(i) * 300 * time.Millisecond),
			}},
		}
		history.Samples = append(history.Samples, point)
		point.Account, point.AccountGeneration = "side", accountGeneration(start.Add(-time.Hour))
		history.Samples = append(history.Samples, point)
	}
	if err := writeQuotaHistory(app.quotaHistoryFile(), &history, now); err != nil {
		t.Fatal(err)
	}
	original := readFile(t, app.quotaHistoryFile())
	items, _, _, err := buildAccountItemsWithUsage(t.Context(), app, "claude", app.readState(), true, false)
	if err != nil || len(items) != 2 || len(items[0].QuotaHistory) != 1 || len(items[1].QuotaHistory) != 0 || items[0].Usage != nil {
		t.Fatalf("cached overview mixed observed quota, generations, or history: %+v, %v", items, err)
	}
	f := items[0].QuotaHistory[0]
	if items[0].QuotaGeneration != accountGeneration(start) || items[1].QuotaGeneration != accountGeneration(start) {
		t.Fatal("the overview needs the current registration even for an account with no history")
	}
	app.usageClient = nil
	refreshed, _, _, err := buildAccountItemsWithUsage(t.Context(), app, "claude", app.readState(), false, false)
	if err != nil || len(refreshed) != 2 || refreshed[0].QuotaGeneration != items[0].QuotaGeneration ||
		refreshed[1].QuotaGeneration != items[1].QuotaGeneration || len(refreshed[0].QuotaHistory) != 0 {
		t.Fatalf("manual refresh lost the registration or projected cached-only history: %+v, %v", refreshed, err)
	}
	if len(f.Trend) != 3 || f.State != constants.ForecastNumeric || f.SecondsToLimit == nil || !f.ResetsAt.Equal(reset) ||
		!f.LatestResetsAt.Equal(reset.Add(600*time.Millisecond)) {
		t.Fatalf("expected three dated observations and an estimate bounded by the first reset: %+v", f)
	}
	ticks := make(chan time.Time)
	close(ticks)
	code, raw := captureStdout(t, func() int {
		return runLocalQuotaWatch(t.Context(), app, commonOpts{Format: formatJSON}, ticks, nil)
	})
	var snapshot quotaSnapshot
	if code != constants.ExitOK || json.Unmarshal([]byte(raw), &snapshot) != nil || len(snapshot.Accounts) != 2 ||
		snapshot.Accounts[0].QuotaGeneration != items[0].QuotaGeneration ||
		snapshot.Accounts[1].QuotaGeneration != items[1].QuotaGeneration ||
		len(snapshot.Accounts[0].QuotaHistory) != 1 || len(snapshot.Accounts[1].QuotaHistory) != 0 || len(snapshot.Accounts[0].Forecasts) != 0 {
		t.Fatalf("local watch promoted history into a live forecast or missed it: %s", raw)
	}
	if readFile(t, app.quotaHistoryFile()) != original {
		t.Fatal("read-only projections rewrote quota history")
	}
}

func TestOverviewHistoryStartsAtTheLastResetOrDecrease(t *testing.T) {
	last := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name       string
		priorReset time.Duration
		priorUsage float64
	}{
		{"different reset", -time.Hour, 10},
		{"same reset, usage dropped", 0, 99},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := usagelimit.Window{ID: "seven_day", Minutes: 10080, UsedPercent: 20, ResetsAt: last.Add(time.Hour * 2)}
			prior := w
			prior.ResetsAt = prior.ResetsAt.Add(tc.priorReset)
			prior.UsedPercent = tc.priorUsage
			f := historicalQuotaForecast("claude", []usagelimit.Sample{{At: last.Add(-10 * time.Minute), Window: prior}, {At: last, Window: w}})
			if len(f.Trend) != 1 || f.Trend[0].UsedPercent != 20 || f.SecondsToLimit != nil {
				t.Fatalf("joined observations across a reset or usage drop: %+v", f)
			}
		})
	}
}

func TestQuotaLocalResetDistinguishesClaudePrecisionFromRollover(t *testing.T) {
	reset := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		tool    string
		shift   time.Duration
		changed bool
	}{
		{"claude", -250 * time.Millisecond, false},
		{"claude", 900 * time.Millisecond, false},
		{"claude", time.Second + time.Microsecond, true},
		{"codex", 250 * time.Millisecond, true},
	} {
		w := usagelimit.Window{ID: "seven_day", Minutes: 10080, ResetsAt: reset}
		prior := w
		prior.ResetsAt = reset.Add(tc.shift)
		local := usageView{Delivery: constants.UsageDeliveryLocalFile, Windows: []usagelimit.Window{w}}
		cached := usageEntry{Tool: tc.tool, Origin: constants.UsageOriginRemote, Windows: []usagelimit.Window{prior}}
		if got := quotaLocalResetChanged(local, cached); got != tc.changed {
			t.Errorf("%s reset shift %s changed = %t, want %t", tc.tool, tc.shift, got, tc.changed)
		}
	}
}
