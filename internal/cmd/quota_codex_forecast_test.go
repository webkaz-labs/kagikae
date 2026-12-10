package cmd

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

// A verified App Server response is a forecast sample once. Re-projections,
// failed retries and GET history add or bridge nothing.
func TestQuotaWatchManagedCodexAdmitsEachResponseOnce(t *testing.T) {
	app := testApp(t, nil)
	writeFile(t, app.ConfigPath, "version = 1\nautomatic_login_maintenance = true\n")
	captureOfficialQuotaFixture(t, app, "main", officialQuotaFixtureUser)
	const label = "main"
	key := toolAccount{constants.ToolCodex, label}
	start := app.Now().Add(time.Hour).Truncate(time.Second)
	clock := start
	app.Now = func() time.Time { return clock }
	home := app.codexSharedRunHome(label)
	payload, _ := quotaLiveLogin(officialQuotaFixtureUser, officialQuotaFixtureUser, officialQuotaFixtureWorkspace, start.Add(time.Hour))
	if err := testBackend(t, app).Set(t.Context(), account.SecretRef(constants.ToolCodex, label, "auth"), payload); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(home, "auth.json"), string(payload))
	holdQuotaFixtureLease(t, app, "codex-shared-run-main")
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Error("a saved GET followed a managed quota request")
		return nil, os.ErrInvalid
	})}
	reset := start.Add(5 * 24 * time.Hour)
	reply := func(used int) string {
		return fmt.Sprintf(`{"accountId":%q,"rateLimits":{"primary":null,"secondary":{"usedPercent":%d,"windowDurationMins":10080,"resetsAt":%d}}}`, officialQuotaFixtureWorkspace, used, reset.Unix())
	}
	newCollector := func(history []quotaHistorySample) *quotaCollector {
		c := newQuotaCollectorWithHistory(app, history)
		c.reportForecastTrend = true
		c.managedCodexReadings = make(map[string]managedCodexQuotaReading)
		return c
	}
	collect := func(c *quotaCollector, at time.Time, body string, mayCloseEarly bool) (quotaAccount, []quotaHistorySample) {
		t.Helper()
		clock = at
		var done <-chan error
		if body != "" {
			const mode = constants.RunConnectionTerminalLocal
			var socket string
			socket, done = serveManagedCodexWatch(t, officialQuotaFixturePrincipal(officialQuotaFixtureUser), body, mayCloseEarly)
			current := pointOfficialQuotaFixtureAtSocket(t, home, socket, os.Getpid(), mode)
			observeOfficialQuotaFixtureTerminal(t, app, mode, runner.CodexAppServerGeneration(current, os.Getpid()))
		}
		report, samples, err := c.collectUsage(t.Context(), true, false, nil)
		if err != nil || len(report.Accounts) != 1 {
			t.Fatalf("watch at %s: %+v, %v", at, report, err)
		}
		if done != nil {
			requireManagedCodexWatchExchange(t, done)
		}
		return report.Accounts[0], samples
	}
	trendTimes := func(row quotaAccount) []time.Time {
		t.Helper()
		if len(row.Forecasts) != 1 || row.Forecasts[0].ID != constants.UsageWindowSevenDay || !row.Forecasts[0].ResetsAt.Equal(reset) ||
			row.Forecasts[0].Basis != constants.UsageTimeBasisClientResponse {
			t.Fatalf("weekly forecast: %+v", row.Forecasts)
		}
		times := []time.Time{}
		for _, point := range row.Forecasts[0].Trend {
			times = append(times, point.ObservedAt)
		}
		return times
	}
	requireSample := func(samples []quotaHistorySample, at time.Time, used float64) {
		t.Helper()
		if len(samples) != 1 || !samples[0].At.Equal(at) || samples[0].Window.UsedPercent != used ||
			samples[0].CodexSource != constants.QuotaHistoryCodexAppServer || !samples[0].canSeedCodexAppServer() || samples[0].canSeed() {
			t.Fatalf("want one App Server sample at %s: %+v", at, samples)
		}
	}

	watch := newCollector(nil)
	first, samples := collect(watch, start, reply(40), false)
	if first.State != constants.QuotaSampled || first.Usage.Source != constants.UsageSourceAppServer ||
		first.Forecasts[0].State != constants.ForecastInsufficientHistory || len(trendTimes(first)) != 0 {
		t.Fatalf("first response: %+v", first)
	}
	requireSample(samples, start, 40)
	history := slices.Clone(samples)

	second := start.Add(usageReadingTTL)
	row, samples := collect(watch, second, reply(42), false)
	if got := trendTimes(row); !slices.Equal(got, []time.Time{start, second}) {
		t.Fatalf("second response trend %v", got)
	}
	requireSample(samples, second, 42)
	history = append(history, samples...)
	forecast := row.Forecasts[0]

	// A tick before the next check shows the same response and adds no point.
	row, samples = collect(watch, second.Add(time.Minute), "", false)
	if len(samples) != 0 || row.State != constants.QuotaSampled || len(row.Forecasts) != 1 ||
		row.Forecasts[0].State != forecast.State || !slices.Equal(trendTimes(row), []time.Time{start, second}) {
		t.Fatalf("re-projection changed the series: %+v, samples %+v", row, samples)
	}
	// A failed retry adds neither a forecast nor a point.
	row, samples = collect(watch, second.Add(usageReadingTTL), `{}`, true)
	if len(samples) != 0 || row.State != constants.QuotaRequestFailed || len(row.Forecasts) != 0 {
		t.Fatalf("failed retry: %+v, samples %+v", row, samples)
	}

	// After a restart, saved App Server samples continue the same reset period.
	third := second.Add(quotaForecastMaxGap)
	row, samples = collect(newCollector(history), third, reply(45), false)
	if got := trendTimes(row); !slices.Equal(got, []time.Time{start, second, third}) {
		t.Fatalf("restart did not reuse the saved series: %v", got)
	}
	requireSample(samples, third, 45)

	// A newer GET sample for the same window ends the App Server chain.
	get := quotaHistorySample{
		Tool: constants.ToolCodex, Account: label, AccountGeneration: history[0].AccountGeneration,
		Sample: usagelimit.Sample{At: second.Add(15 * time.Minute), Window: history[1].Window},
	}
	if !get.canSeed() || get.canSeedCodexAppServer() {
		t.Fatal("an unmarked Codex sample must belong to the GET series")
	}
	row, samples = collect(newCollector(append(slices.Clone(history), get)), third.Add(time.Second), reply(46), false)
	if len(trendTimes(row)) != 0 || row.Forecasts[0].State != constants.ForecastInsufficientHistory {
		t.Fatalf("GET history bridged the App Server series: %+v", row.Forecasts)
	}
	requireSample(samples, third.Add(time.Second), 46)
	// App Server samples never seed the GET series.
	if got := recentQuotaSamples(history, key, history[0].AccountGeneration, quotaWindowKey{constants.UsageWindowSevenDay, 10080}, reset, third, time.Time{}); len(got) != 0 {
		t.Fatalf("GET series seeded from App Server samples: %+v", got)
	}
}
