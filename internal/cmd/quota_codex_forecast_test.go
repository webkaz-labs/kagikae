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
	// A GET response between them neither ends nor joins that chain.
	get := quotaHistorySample{
		Tool: constants.ToolCodex, Account: label, AccountGeneration: history[0].AccountGeneration,
		Sample: usagelimit.Sample{At: second.Add(5 * time.Minute), Window: history[1].Window},
	}
	if !get.canSeed() || get.canSeedCodexAppServer() {
		t.Fatal("an unmarked Codex sample must belong to the GET series")
	}
	third := second.Add(quotaForecastMaxGap)
	row, samples = collect(newCollector(append(slices.Clone(history), get)), third, reply(45), false)
	if got := trendTimes(row); !slices.Equal(got, []time.Time{start, second, third}) {
		t.Fatalf("restart did not reuse the saved App Server series: %v", got)
	}
	requireSample(samples, third, 45)
	// App Server samples never seed the GET series.
	if got := recentQuotaSamples(history, key, history[0].AccountGeneration, quotaWindowKey{constants.UsageWindowSevenDay, 10080}, reset, third, time.Time{}); len(got) != 0 {
		t.Fatalf("GET series seeded from App Server samples: %+v", got)
	}
}

// Each Codex route's restart chain ignores the other route's records, while
// its own unusable records still end it.
func TestComparableQuotaSamplesFollowOneCodexRoute(t *testing.T) {
	base := time.Date(2026, 6, 11, 1, 0, 0, 0, time.UTC)
	reset := base.Add(5 * 24 * time.Hour)
	const generation = "2026-06-10T00:00:00Z"
	key := toolAccount{constants.ToolCodex, "main"}
	weekly := quotaWindowKey{constants.UsageWindowSevenDay, 10080}
	point := func(minute int, source string, id string, revoked bool) quotaHistorySample {
		w := usagelimit.Window{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: float64(40 + minute/5), ResetsAt: reset}
		if id == constants.UsageWindowFiveHour {
			w = usagelimit.Window{ID: id, Minutes: 300, UsedPercent: 10, ResetsAt: base.Add(time.Hour)}
		}
		s := quotaHistorySample{
			Tool: constants.ToolCodex, Account: "main", AccountGeneration: generation, CodexSource: source,
			Sample: usagelimit.Sample{At: base.Add(time.Duration(minute) * time.Minute), Window: w},
		}
		if revoked {
			s.AccountGeneration = ""
		}
		return s
	}
	const as, get = constants.QuotaHistoryCodexAppServer, ""
	seven, five := constants.UsageWindowSevenDay, constants.UsageWindowFiveHour
	for _, tc := range []struct {
		name    string
		source  string
		history []quotaHistorySample
		want    []int
	}{
		{"GET between App Server responses", as, []quotaHistorySample{point(0, as, seven, false), point(5, get, seven, false), point(10, as, seven, false)}, []int{0, 10}},
		{"App Server between GET responses", get, []quotaHistorySample{point(0, get, seven, false), point(5, as, seven, false), point(10, get, seven, false)}, []int{0, 10}},
		{"GET response without the window", as, []quotaHistorySample{point(0, as, seven, false), point(5, get, five, false), point(10, as, seven, false)}, []int{0, 10}},
		{"App Server response without the window", get, []quotaHistorySample{point(0, get, seven, false), point(5, as, five, false), point(10, get, seven, false)}, []int{0, 10}},
		{"own response without the window", as, []quotaHistorySample{point(0, as, seven, false), point(5, as, five, false), point(10, as, seven, false)}, []int{10}},
		{"own revoked GET record", get, []quotaHistorySample{point(0, get, seven, false), point(5, get, seven, true), point(10, get, seven, false)}, []int{10}},
		{"own gap beyond the limit", as, []quotaHistorySample{point(0, as, seven, false), point(21, get, seven, false), point(25, as, seven, false)}, []int{25}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			allows := quotaHistorySample.canSeed
			if tc.source == as {
				allows = quotaHistorySample.canSeedCodexAppServer
			}
			got := comparableQuotaSamples(tc.history, key, generation, weekly, reset, base.Add(20*time.Minute), time.Time{}, tc.source, allows, 0)
			if tc.name == "own gap beyond the limit" {
				got = comparableQuotaSamples(tc.history, key, generation, weekly, reset, base.Add(30*time.Minute), time.Time{}, tc.source, allows, 0)
			}
			minutes := []int{}
			for _, sample := range got {
				minutes = append(minutes, int(sample.At.Sub(base)/time.Minute))
			}
			if !slices.Equal(minutes, tc.want) {
				t.Fatalf("chain %v, want %v", minutes, tc.want)
			}
		})
	}
}

// A historical estimate uses the newest consecutive records of one Codex route.
func TestOverviewHistoryKeepsOneCodexRoute(t *testing.T) {
	base := time.Date(2026, 6, 11, 1, 0, 0, 0, time.UTC)
	reset := base.Add(5 * 24 * time.Hour)
	owner := quotaHistoryOwner{toolAccount{constants.ToolCodex, "main"}, "2026-06-10T00:00:00Z"}
	sample := func(minute int, used float64, source string) quotaHistorySample {
		return quotaHistorySample{
			Tool: owner.tool, Account: owner.account, AccountGeneration: owner.generation, CodexSource: source,
			Sample: usagelimit.Sample{At: base.Add(time.Duration(minute) * time.Minute), Window: usagelimit.Window{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: used, ResetsAt: reset}},
		}
	}
	const as = constants.QuotaHistoryCodexAppServer
	for _, tc := range []struct {
		name    string
		history []quotaHistorySample
		want    []int
	}{
		{"App Server after GET", []quotaHistorySample{sample(0, 10, ""), sample(10, 20, ""), sample(20, 22, as), sample(30, 25, as)}, []int{20, 30}},
		{"GET after App Server", []quotaHistorySample{sample(30, 25, ""), sample(0, 10, as), sample(10, 20, as), sample(20, 22, "")}, []int{20, 30}},
		{"one route", []quotaHistorySample{sample(0, 10, as), sample(10, 20, as)}, []int{0, 10}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			forecasts := overviewQuotaHistory(tc.history, base.Add(time.Hour))[owner]
			if len(forecasts) != 1 {
				t.Fatalf("forecasts %+v", forecasts)
			}
			minutes := []int{}
			for _, p := range forecasts[0].Trend {
				minutes = append(minutes, int(p.ObservedAt.Sub(base)/time.Minute))
			}
			if !slices.Equal(minutes, tc.want) {
				t.Fatalf("trend %v, want %v", minutes, tc.want)
			}
		})
	}
}
