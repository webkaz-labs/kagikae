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

	// Three responses ten minutes apart, rising 2 points each, leave 56 points
	// at 4 points per 20 minutes: 280 minutes to the limit.
	last := second.Add(usageReadingTTL)
	row, samples = collect(watch, last, reply(44), false)
	requireSample(samples, last, 44)
	history = append(history, samples...)
	forecast := row.Forecasts[0]
	if forecast.State != constants.ForecastNumeric || forecast.SecondsToLimit == nil || *forecast.SecondsToLimit != int64(280*time.Minute/time.Second) ||
		!slices.Equal(trendTimes(row), []time.Time{start, second, last}) {
		t.Fatalf("three rising responses gave no exact estimate: %+v", forecast)
	}

	// A tick before the next check shows the same response and adds no point.
	row, samples = collect(watch, last.Add(time.Minute), "", false)
	if len(samples) != 0 || row.State != constants.QuotaSampled || len(row.Forecasts) != 1 ||
		row.Forecasts[0].State != forecast.State || *row.Forecasts[0].SecondsToLimit != *forecast.SecondsToLimit {
		t.Fatalf("re-projection changed the series: %+v, samples %+v", row, samples)
	}
	// A failed retry adds neither a forecast nor a point.
	row, samples = collect(watch, last.Add(usageReadingTTL), `{}`, true)
	if len(samples) != 0 || row.State != constants.QuotaRequestFailed || len(row.Forecasts) != 0 {
		t.Fatalf("failed retry: %+v, samples %+v", row, samples)
	}

	// After a restart, saved App Server samples continue the same reset period.
	// A GET response between them neither ends nor joins that chain.
	get := quotaHistorySample{
		Tool: constants.ToolCodex, Account: label, AccountGeneration: history[0].AccountGeneration,
		Sample: usagelimit.Sample{At: last.Add(5 * time.Minute), Window: history[2].Window},
	}
	if !get.canSeed() || get.canSeedCodexAppServer() {
		t.Fatal("an unmarked Codex sample must belong to the GET series")
	}
	third := last.Add(quotaForecastMaxGap)
	row, samples = collect(newCollector(append(slices.Clone(history), get)), third, reply(48), false)
	if got := trendTimes(row); !slices.Equal(got, []time.Time{second, last, third}) {
		t.Fatalf("restart did not reuse the saved App Server series: %v", got)
	}
	requireSample(samples, third, 48)
	// App Server samples never seed the GET series.
	if got := recentQuotaSamples(history, key, history[0].AccountGeneration, nil, quotaWindowKey{constants.UsageWindowSevenDay, 10080}, reset, third, time.Time{}); len(got) != 0 {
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
	point := func(minute int, source constants.QuotaHistoryCodexSource, id string, revoked bool) quotaHistorySample {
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
		source  constants.QuotaHistoryCodexSource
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
			got := comparableQuotaSamples(tc.history, key, generation, nil, weekly, reset, base.Add(20*time.Minute), time.Time{}, tc.source, allows, 0)
			if tc.name == "own gap beyond the limit" {
				got = comparableQuotaSamples(tc.history, key, generation, nil, weekly, reset, base.Add(30*time.Minute), time.Time{}, tc.source, allows, 0)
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
	sample := func(minute int, used float64, source constants.QuotaHistoryCodexSource) quotaHistorySample {
		return quotaHistorySample{
			Tool: constants.QuotaTool(owner.tool), Account: owner.account, AccountGeneration: owner.generation, CodexSource: source,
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
			forecasts := overviewQuotaHistory(tc.history, base.Add(time.Hour), nil)[owner]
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

// The admitted point keeps the windows open at receipt; the completed snapshot
// shows and forecasts only those still open. A later clock rollback drops the
// point and the forecasts, and a refresh after it shows no retained forecast.
func TestManagedCodexReceiptRolloverAndRollback(t *testing.T) {
	app := testApp(t, nil)
	receivedAt := time.Date(2026, 6, 11, 1, 0, 0, 0, time.UTC)
	const generation = "2026-06-10T00:00:00Z"
	five, seven := constants.UsageWindowFiveHour, constants.UsageWindowSevenDay
	reading := managedCodexQuotaReading{generation: generation, view: usageView{
		Source: constants.UsageSourceAppServer, Delivery: constants.UsageDeliveryRemoteResponse,
		ObservedAt: receivedAt, ResponseAt: receivedAt, Windows: []usagelimit.Window{
			{ID: five, Minutes: 300, UsedPercent: 70, ResetsAt: receivedAt.Add(30 * time.Second)},
			{ID: seven, Minutes: 10080, UsedPercent: 40, ResetsAt: receivedAt.Add(5 * 24 * time.Hour)},
		},
	}}
	newRow := func(attempted bool) quotaAccount {
		return quotaAccount{
			Tool: constants.ToolCodex, Account: "main", State: constants.QuotaWatchUnavailable, Forecasts: []usagelimit.Forecast{},
			generation: generation, managedQuotaAttempted: attempted,
		}
	}
	ids := func(windows []usagelimit.Window, forecasts []usagelimit.Forecast) ([]string, []string) {
		var w, f []string
		for _, window := range windows {
			w = append(w, window.ID)
		}
		for _, forecast := range forecasts {
			f = append(f, forecast.ID)
		}
		return w, f
	}
	c := newQuotaCollector(app)
	c.managedCodexReadings = map[string]managedCodexQuotaReading{"main": reading}
	// A later account delayed the snapshot past the five-hour reset.
	completed := receivedAt.Add(time.Minute)
	row := newRow(true)
	samples := c.applyManagedCodexReading(&row, receivedAt, completed, nil)
	var sampled []string
	for _, sample := range samples {
		if !sample.At.Equal(receivedAt) || sample.CodexSource != constants.QuotaHistoryCodexAppServer {
			t.Fatalf("sample lost its receipt time or source: %+v", sample)
		}
		sampled = append(sampled, sample.Window.ID)
	}
	shown, forecast := ids(row.Usage.Windows, row.Forecasts)
	if !slices.Equal(sampled, []string{five, seven}) || !slices.Equal(shown, []string{seven}) || !slices.Equal(forecast, []string{seven}) ||
		row.State != constants.QuotaSampled {
		t.Fatalf("history %v, shown %v, forecasts %v, state %s", sampled, shown, forecast, row.State)
	}
	retained := c.managedCodexReadings["main"]
	// The history clock moved back between the receipt and the snapshot.
	report := quotaSnapshot{ObservedAt: receivedAt, Accounts: []quotaAccount{row}}
	if kept := c.discardQuotaClockEvidence(&report, samples); len(kept) != 0 {
		t.Fatalf("rollback kept App Server samples: %+v", kept)
	}
	if got := report.Accounts[0]; got.Usage != nil || len(got.Forecasts) != 0 {
		t.Fatalf("rollback left forecasts without their windows: %+v", got)
	}
	for _, tc := range []struct {
		name          string
		clockReversed bool
		want          []string
	}{
		{"refresh", false, []string{seven}},
		{"refresh after a detected rollback", true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c.managedCodexReadings = map[string]managedCodexQuotaReading{"main": retained}
			refresh := quotaSnapshot{ObservedAt: completed, clockReversed: tc.clockReversed, Accounts: []quotaAccount{newRow(false)}}
			c.projectManagedCodexRefresh(&refresh)
			got := refresh.Accounts[0]
			_, forecasts := ids(nil, got.Forecasts)
			if got.Usage == nil || got.Usage.Source != constants.UsageSourceAppServer || !slices.Equal(forecasts, tc.want) {
				t.Fatalf("refresh forecasts %v, want %v: %+v", forecasts, tc.want, got)
			}
		})
	}
}
