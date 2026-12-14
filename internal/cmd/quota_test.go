package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/state"
	"github.com/webkaz-labs/kagikae/internal/testutil/l10ntest"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

const (
	quotaTokenCanary    = "sk-ant-oat01-QUOTA-TOKEN-CANARY"
	quotaIdentityCanary = "QUOTA-IDENTITY-CANARY"
)

func quotaTestAccount(t *testing.T, app *App, tool, name, suffix string) {
	t.Helper()
	quotaTestCapture(t, app, tool, name, suffix, "auth")
}

func quotaTestCapture(t *testing.T, app *App, tool, name, suffix, artifact string) {
	t.Helper()
	ref := account.SecretRef(tool, name, artifact)
	payload := `{"claudeAiOauth":{"accessToken":"` + quotaTokenCanary + suffix + `","expiresAt":1800000000000}}`
	if tool == constants.ToolCodex {
		payload = codexChatGPTAuth(quotaIdentityCanary+suffix, jwtWithExp(app.Now().Add(24*time.Hour)))
	}
	be, err := app.secretBackend()
	if err != nil {
		t.Fatal(err)
	}
	if err := be.Set(t.Context(), ref, []byte(payload)); err != nil {
		t.Fatal(err)
	}
	acc := account.Account{Version: 1, Tool: tool, Name: name, Identity: quotaIdentityCanary, CapturedAt: app.Now().UTC(), Artifacts: map[string]account.Artifact{artifact: {Kind: "file", SecretRef: ref, Present: true}}}
	if err := account.Save(app.Paths.AccountDir(tool, name), acc); err != nil {
		t.Fatal(err)
	}
}

func quotaResponse(tool string, percent float64, reset time.Time, relative bool) string {
	if tool == constants.ToolClaude {
		return fmt.Sprintf(`{"five_hour":{"utilization":%g,"resets_at":%q}}`, percent, reset.Format(time.RFC3339Nano))
	}
	if relative {
		return fmt.Sprintf(`{"rate_limit":{"primary_window":{"used_percent":%g,"limit_window_seconds":18000,"reset_after_seconds":18000}}}`, percent)
	}
	return fmt.Sprintf(`{"rate_limit":{"primary_window":{"used_percent":%g,"limit_window_seconds":18000,"reset_at":%d}}}`, percent, reset.Unix())
}

func TestQuotaWatchReportsUnreadableUsageCache(t *testing.T) {
	app := testApp(t, nil)
	quotaTestAccount(t, app, constants.ToolClaude, "main", "")
	cache := app.Paths.UsageCacheFile()
	const damaged = "PRIVATE-CACHE-CANARY"
	writeFile(t, cache, damaged)
	hits := 0
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		hits++
		body := quotaResponse(constants.ToolClaude, 30, app.Now().Add(time.Hour), false)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}

	collector := newQuotaCollector(app)
	report, samples, err := collector.tick(t.Context())
	if err != nil || len(samples) != 0 || hits != 0 || report.Accounts[0].State != constants.QuotaWatchUnavailable || readFile(t, cache) != damaged {
		t.Fatalf("watch used or modified an unreadable cache: state=%s calls=%d samples=%d err=%v", report.Accounts[0].State, hits, len(samples), err)
	}
	l10ntest.UseJapanese(t)
	const notice = "利用枠のキャッシュを読み取れないため、定期取得を保留しています"
	_, output := captureStdout(t, func() int { printQuotaSnapshot(report); return 0 })
	data, err := json.Marshal(report)
	if err != nil || !strings.Contains(output, notice) || strings.Contains(output, cache) || strings.Contains(output, damaged) ||
		strings.Contains(string(data), notice) || strings.Contains(string(data), damaged) ||
		!strings.Contains(string(data), `"state":"unavailable"`) {
		t.Fatal("human or JSON output mishandled the cache diagnostic")
	}

	writeFile(t, cache, `{"schema_version":1,"entries":[]}`)
	report, samples, err = collector.tick(t.Context())
	_, output = captureStdout(t, func() int { printQuotaSnapshot(report); return 0 })
	if err != nil || len(samples) != 1 || hits != 1 || strings.Contains(output, notice) {
		t.Fatalf("watch did not resume when the cache became readable: calls=%d samples=%d err=%v", hits, len(samples), err)
	}
}

func TestQuotaCollectorAbsoluteResetNumericAndRedaction(t *testing.T) {
	for _, tool := range []string{constants.ToolClaude, constants.ToolCodex} {
		t.Run(tool, func(t *testing.T) {
			app := testApp(t, nil)
			start := app.Now().Add(123 * time.Nanosecond).In(time.FixedZone("fixture", 9*60*60))
			clock := start
			app.Now = func() time.Time { return clock }
			if tool == constants.ToolClaude {
				ref := account.SecretRef(tool, "main", credentialArtifactName(tool))
				saveQuotaWatchClaudeCapture(t, app, "main", ref)
				payload := endOfLifeClaudeCred(start, 24*time.Hour, quotaTokenCanary)
				if err := testBackend(t, app).Set(t.Context(), ref, []byte(payload)); err != nil {
					t.Fatal(err)
				}
			} else {
				quotaTestAccount(t, app, tool, "main", "")
			}
			st := state.New()
			st.Active[tool] = "main"
			if err := state.Save(app.Paths.StateFile(), st); err != nil {
				t.Fatal(err)
			}
			// A local reading is deliberately present; watch must use GET.
			writeFile(t, filepath.Join(app.Env.Home, ".claude", "usage-exact.json"), refetchBody)
			var rollout string
			if tool == constants.ToolCodex {
				rollout = writeRollout(t, sharedCodexHome(app), quotaIdentityCanary)
			}
			hits := 0
			app.usageClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				hits++
				if req.Method != http.MethodGet || req.Header.Get("Authorization") == "" || !usageRequestAllowed(req) {
					t.Fatal("wrong GET boundary")
				}
				if tool == constants.ToolCodex && req.Header.Get("ChatGPT-Account-Id") != quotaIdentityCanary {
					t.Fatal("missing Codex account header")
				}
				if hits == 4 {
					clock = clock.Add(2 * time.Second)
				}
				body := quotaResponse(tool, float64(hits*10), start.Add(5*time.Hour), false)
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			collector := newQuotaCollector(app)
			history := quotaHistory{SchemaVersion: constants.SchemaVersion, Samples: []quotaHistorySample{}}
			var report quotaSnapshot
			for i := 0; i < 3; i++ {
				clock = start.Add(time.Duration(i) * 10 * time.Minute)
				var samples []quotaHistorySample
				var err error
				report, samples, err = collector.tick(t.Context())
				if err != nil || len(samples) != 1 {
					t.Fatalf("tick %d samples=%d err=%v", i, len(samples), err)
				}
				history.Samples = append(history.Samples, samples...)
				if got := report.Accounts[0].Usage.ObservedAt; got != clock.UTC().Format(time.RFC3339) {
					t.Fatalf("legacy observed_at changed: %s", got)
				}
				if got := report.Accounts[0].Usage.Observation.At; got != clock.UTC().Format(time.RFC3339Nano) || !samples[0].At.Equal(clock) {
					t.Fatalf("client response time lost precision: %s", got)
				}
			}
			f := report.Accounts[0].Forecasts[0]
			if hits != 3 || f.State != constants.ForecastNumeric || f.SecondsToLimit == nil || *f.SecondsToLimit != 4200 {
				t.Fatalf("hits=%d forecast=%+v", hits, f)
			}
			if err := writeQuotaHistory(app.quotaHistoryFile(), &history, clock); err != nil {
				t.Fatal(err)
			}
			b, _ := json.Marshal(report)
			disk, err := os.ReadFile(app.quotaHistoryFile())
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(disk), `"account_generation":"`+accountGeneration(start)+`"`) {
				t.Fatalf("history omitted account snapshot generation: %s", disk)
			}
			if strings.Contains(string(disk), "\n") {
				t.Fatal("history is not compact JSON")
			}
			for _, field := range []string{`"active"`, `"selection_state"`, `"global_isolated"`, `"home"`, `"credential"`, `"relogin_by"`} {
				if strings.Contains(string(disk), field) {
					t.Fatalf("stream metadata persisted in history: %s", disk)
				}
			}
			_, human := captureStdout(t, func() int { printQuotaSnapshot(report); return 0 })
			for _, output := range []string{string(b), string(disk), human} {
				for _, canary := range []string{quotaTokenCanary, quotaIdentityCanary, app.Env.Home, "Authorization", "secret_ref", "source_path", "request_scope", "anchor"} {
					if strings.Contains(output, canary) {
						t.Fatalf("new output leaked %q", canary)
					}
				}
			}
			// Replay reads the three responses from history with their original times.
			replayCollector := newQuotaCollectorWithHistory(app, history.Samples)
			replay, samples, err := replayCollector.tick(t.Context())
			if err != nil || len(samples) != 0 || hits != 3 || replay.Accounts[0].State != constants.QuotaCacheReplay || replay.Accounts[0].Forecasts[0].State != constants.ForecastNumeric || replay.Accounts[0].Usage.Observation.At != "" {
				t.Fatalf("cache replay used as a history confirmation: %+v samples=%d hits=%d err=%v", replay, len(samples), hits, err)
			}
			if rollout != "" {
				if err := os.Remove(rollout); err != nil {
					t.Fatal(err)
				}
			}
			projecting := newQuotaCollectorWithHistory(app, history.Samples)
			projecting.reportForecastTrend = true
			projection, samples, err := projecting.tickWithUsage(t.Context(), true, nil)
			projected := projection.Accounts[0]
			if err != nil || len(samples) != 0 || hits != 3 || projected.SampledSnapshotAt != clock.UTC().Format(time.RFC3339Nano) ||
				projected.Usage.Observation.At != report.Accounts[0].Usage.Observation.At || len(projected.Forecasts[0].Trend) != 3 {
				t.Fatalf("the overview lost verified original evidence: %+v samples=%d hits=%d err=%v", projected, len(samples), hits, err)
			}
			wantReceipt := ""
			if tool == constants.ToolClaude {
				wantReceipt = report.Accounts[0].Usage.Observation.At
			}
			if got := projected.Usage.Observation.ClaudeProviderReceivedAt; got != wantReceipt {
				t.Fatalf("restored provider receipt = %q, want %q", got, wantReceipt)
			}
			extra := history.Samples[len(history.Samples)-1]
			extra.Window.ID, extra.Window.Minutes = constants.UsageWindowSevenDay, 10080
			mismatched := newQuotaCollectorWithHistory(app, append(slices.Clone(history.Samples), extra))
			report, samples, err = mismatched.tickWithUsage(t.Context(), true, nil)
			if err != nil || len(samples) != 0 || hits != 3 || report.Accounts[0].State != constants.QuotaCacheReplay ||
				len(report.Accounts[0].Forecasts) != 0 {
				t.Fatalf("a cache that omits a recorded window supplied a forecast: %+v samples=%d hits=%d error=%v", report.Accounts, len(samples), hits, err)
			}
			cachePath := app.Paths.UsageCacheFile()
			cache, _ := loadUsageCache(cachePath)
			entry, _ := cache.byAccount(tool, "main")
			duplicate := entry
			duplicate.Windows = append(slices.Clone(entry.Windows), entry.Windows[0])
			cache.upsert(duplicate)
			saveUsageCache(cachePath, cache)
			mismatched = newQuotaCollectorWithHistory(app, append(slices.Clone(history.Samples), extra))
			report, samples, err = mismatched.tickWithUsage(t.Context(), true, nil)
			if err != nil || len(samples) != 0 || hits != 3 || report.Accounts[0].State != constants.QuotaCacheReplay ||
				len(report.Accounts[0].Forecasts) != 0 {
				t.Fatalf("a duplicate window stood in for a missing window: %+v samples=%d hits=%d error=%v", report.Accounts, len(samples), hits, err)
			}
			cache.upsert(entry)
			saveUsageCache(cachePath, cache)
			clock = start.Add(30 * time.Minute)
			resumed, newSamples, err := replayCollector.tick(t.Context())
			if err != nil || len(newSamples) != 1 || hits != 4 || resumed.Accounts[0].State != constants.QuotaSampled || resumed.Accounts[0].Forecasts[0].State != constants.ForecastNumeric {
				t.Fatalf("restart did not reuse the recent matching chain: %+v samples=%d hits=%d err=%v", resumed, len(newSamples), hits, err)
			}
			reset := resumed.Accounts[0].Forecasts[0].ResetsAt
			for _, tc := range []struct {
				name              string
				at                time.Duration
				percent           float64
				reset             time.Time
				want              string
				rollbackAtPublish bool
			}{
				{"clock before last response and different percentage", 30*time.Minute + time.Second, 70, reset, string(constants.ForecastClockReversed), false},
				{"same reading", 31 * time.Minute, 40, reset, string(constants.ForecastNumeric), false},
				{"different percentage", 31 * time.Minute, 70, reset, string(constants.ForecastInsufficientHistory), false},
				{"different reset", 31 * time.Minute, 40, reset.Add(time.Hour), string(constants.ForecastInsufficientHistory), false},
				{"same reading with rollback after estimating", 32 * time.Minute, 40, reset, string(constants.ForecastClockReversed), true},
			} {
				t.Run(tc.name, func(t *testing.T) {
					path := app.Paths.UsageCacheFile()
					cache, ok := loadUsageCache(path)
					entry, found := cache.byAccount(tool, "main")
					if !ok || !found || len(entry.Windows) != 1 {
						t.Fatal("missing fixture cache window")
					}
					entry.Windows[0].UsedPercent, entry.Windows[0].ResetsAt = tc.percent, tc.reset
					cache.upsert(entry)
					saveUsageCache(path, cache)
					clock = start.Add(tc.at)
					if tc.rollbackAtPublish {
						// Advance for estimation only, then return to the tick's start for publication.
						reads := 0
						steadyClock := app.Now
						app.Now = func() time.Time {
							reads++
							// Tick start, saved freshness, request preparation and cache eligibility precede estimation.
							if reads == 5 {
								return clock.Add(time.Second)
							}
							return clock
						}
						t.Cleanup(func() { app.Now = steadyClock })
					}
					snapshot, samples, err := replayCollector.tick(t.Context())
					if err != nil || len(samples) != 0 || hits != 4 || len(snapshot.Accounts) != 1 {
						t.Fatalf("expected replay without sampling: %+v samples=%d hits=%d err=%v", snapshot, len(samples), hits, err)
					}
					row := snapshot.Accounts[0]
					if row.State != constants.QuotaCacheReplay || len(row.Forecasts) != 1 || row.Forecasts[0].State != constants.ForecastState(tc.want) ||
						(constants.ForecastState(tc.want) != constants.ForecastNumeric && (row.Forecasts[0].SecondsToLimit != nil || row.Forecasts[0].Basis != constants.UsageTimeBasisUnknown)) {
						t.Fatalf("unexpected forecast for replay: %+v", row.Forecasts)
					}
					if tc.rollbackAtPublish {
						clock = start.Add(40 * time.Minute)
						snapshot, samples, err = replayCollector.tick(t.Context())
						if err != nil || len(samples) != 1 || hits != 5 || snapshot.Accounts[0].State != constants.QuotaSampled ||
							len(snapshot.Accounts[0].Forecasts) != 1 || snapshot.Accounts[0].Forecasts[0].State != constants.ForecastInsufficientHistory {
							t.Fatalf("new sample reused pre-rollback evidence: %+v samples=%d hits=%d err=%v", snapshot, len(samples), hits, err)
						}
					}
				})
			}
		})
	}
}

func TestRecentQuotaSamplesRequiresContinuousMatchingGenerationAndReset(t *testing.T) {
	base := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	reset := base.Add(5 * time.Hour)
	window := quotaWindowKey{id: constants.UsageWindowFiveHour, minutes: 300}
	key := toolAccount{tool: constants.ToolClaude, account: "main"}
	sample := func(at time.Time, generation string, deadline time.Time) quotaHistorySample {
		return quotaHistorySample{
			Tool: constants.QuotaTool(key.tool), Account: key.account, AccountGeneration: generation, ClaudeSource: constants.QuotaHistoryClaudeSaved,
			Sample: usagelimit.Sample{At: at, Window: usagelimit.Window{ID: window.id, Minutes: window.minutes, UsedPercent: 20, ResetsAt: deadline}},
		}
	}
	generation := base.Add(-time.Hour).Format(time.RFC3339Nano)
	otherGeneration := base.Add(-30 * time.Minute).Format(time.RFC3339Nano)
	history := []quotaHistorySample{
		sample(base.Add(10*time.Minute), generation, reset),
		sample(base, generation, reset),
		sample(base.Add(20*time.Minute), generation, reset),
		sample(base.Add(25*time.Minute), generation, reset),
	}
	got := recentQuotaSamples(history, key, generation, nil, window, reset, base.Add(30*time.Minute), time.Time{})
	if len(got) != 4 || !got[0].At.Equal(base) || !got[3].At.Equal(base.Add(25*time.Minute)) {
		t.Fatalf("matching continuous history = %+v", got)
	}
	for _, tc := range []struct {
		name       string
		generation string
		deadline   time.Time
		before     time.Time
	}{
		{"account snapshot replaced", otherGeneration, reset, base.Add(30 * time.Minute)},
		{"quota reset rotated", generation, reset.Add(time.Second), base.Add(30 * time.Minute)},
		{"latest response time reused", generation, reset, base.Add(25 * time.Minute)},
		{"latest historical response is in the future", generation, reset, base.Add(21 * time.Minute)},
		{"watch gap exceeded", generation, reset, base.Add(50 * time.Minute)},
		{"legacy record has no generation", "", reset, base.Add(30 * time.Minute)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := recentQuotaSamples(history, key, tc.generation, nil, window, tc.deadline, tc.before, time.Time{}); len(got) != 0 {
				t.Fatalf("ineligible history joined a series: %+v", got)
			}
		})
	}
	legacy := sample(base.Add(15*time.Minute), generation, reset)
	legacy.ClaudeSource = ""
	managed := legacy
	managed.ClaudeSource = constants.QuotaHistoryClaudeManaged
	for _, tc := range []struct {
		name    string
		barrier quotaHistorySample
	}{
		{"intervening reset", sample(base.Add(15*time.Minute), generation, reset.Add(time.Second))},
		{"intervening generation", sample(base.Add(15*time.Minute), otherGeneration, reset)},
		{"legacy Claude response with unknown source", legacy},
		{"managed Claude SDK response", managed},
		{"ambiguous response time", sample(base.Add(10*time.Minute), generation, reset)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			interrupted := append([]quotaHistorySample{tc.barrier}, history...)
			got := recentQuotaSamples(interrupted, key, generation, nil, window, reset, base.Add(30*time.Minute), time.Time{})
			if len(got) != 2 || !got[0].At.Equal(base.Add(20*time.Minute)) || !got[1].At.Equal(base.Add(25*time.Minute)) {
				t.Fatalf("history crossed a continuity break: %+v", got)
			}
		})
	}
	weeklyOnly := sample(base.Add(15*time.Minute), generation, reset)
	weeklyOnly.Window.ID, weeklyOnly.Window.Minutes = constants.UsageWindowSevenDay, 7*24*60
	bothWindows := weeklyOnly
	bothWindows.At = base.Add(20 * time.Minute).In(time.FixedZone("fixture", 9*60*60))
	otherAccount := weeklyOnly
	otherAccount.Account = "side"
	for _, tc := range []struct {
		name  string
		extra quotaHistorySample
		want  int
	}{
		{"successful response omitted the five-hour window", weeklyOnly, 2},
		{"same response included both windows", bothWindows, 4},
		{"different account omitted the five-hour window", otherAccount, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			points := append([]quotaHistorySample{tc.extra}, history...)
			if got := recentQuotaSamples(points, key, generation, nil, window, reset, base.Add(30*time.Minute), time.Time{}); len(got) != tc.want {
				t.Fatalf("restored %d samples; want %d", len(got), tc.want)
			}
		})
	}
}

func TestQuotaCollectorDoesNotSeedAWindowMissingFromItsFirstResponse(t *testing.T) {
	app := testApp(t, nil)
	start := app.Now()
	clock := start.Add(-time.Hour)
	app.Now = func() time.Time { return clock }
	const tool, accountName = constants.ToolClaude, "main"
	quotaTestCapture(t, app, tool, accountName, "", credentialArtifactName(constants.ToolClaude))
	reset := start.Add(5 * time.Hour)
	history := []quotaHistorySample{}
	for i := 1; i <= 2; i++ {
		history = append(history, quotaHistorySample{
			Tool: tool, Account: accountName, AccountGeneration: accountGeneration(clock), ClaudeSource: constants.QuotaHistoryClaudeSaved,
			Sample: usagelimit.Sample{
				At:     start.Add(time.Duration(i-3)*10*time.Minute + time.Second),
				Window: usagelimit.Window{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: float64(10 * i), ResetsAt: reset},
			},
		})
	}
	collector := newQuotaCollectorWithHistory(app, history)
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		body := fmt.Sprintf(`{"seven_day":{"utilization":30,"resets_at":%q}}`, reset.Format(time.RFC3339Nano))
		if clock.After(start) {
			body = quotaResponse(tool, 40, reset, false)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	clock = start
	_, samples, err := collector.tick(t.Context())
	if err != nil || len(samples) != 1 || samples[0].Window.ID != constants.UsageWindowSevenDay {
		t.Fatalf("first response did not record only the weekly window: %v, %v", samples, err)
	}
	clock = start.Add(10 * time.Minute)
	report, _, err := collector.tick(t.Context())
	if err != nil || len(report.Accounts) != 1 || len(report.Accounts[0].Forecasts) != 1 {
		t.Fatalf("second response did not carry one forecast state: %+v, %v", report, err)
	}
	if f := report.Accounts[0].Forecasts[0]; f.ID != constants.UsageWindowFiveHour || f.State != constants.ForecastInsufficientHistory {
		t.Fatalf("restored a forecast across the omitted five-hour window: %+v", f)
	}
}

func TestQuotaCollectorPreservesWeeklyForecastAcrossFiveHourReset(t *testing.T) {
	app := testApp(t, nil)
	start := app.Now().UTC().Truncate(time.Second)
	now := start
	app.Now = func() time.Time { return now }
	quotaTestAccount(t, app, constants.ToolCodex, "main", "")
	firstReset, weekReset := start.Add(25*time.Minute), start.Add(7*24*time.Hour)
	var body string
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	collector := newQuotaCollector(app)
	for i, tc := range []struct {
		fiveHour, weekly int
		fiveHourState    string
		weeklyETA        int64
	}{
		{80, 70, string(constants.ForecastInsufficientHistory), 0},
		{85, 75, string(constants.ForecastInsufficientHistory), 0},
		{90, 80, string(constants.ForecastResetFirst), 40 * 60},
		{10, 85, string(constants.ForecastResetContinuityUnknown), 30 * 60},
		{15, 90, string(constants.ForecastInsufficientHistory), 20 * 60},
	} {
		now = start.Add(time.Duration(i) * 10 * time.Minute)
		fiveHourReset := firstReset
		if !now.Before(firstReset) {
			fiveHourReset = firstReset.Add(5 * time.Hour)
		}
		body = fmt.Sprintf(`{"rate_limit":{"primary_window":{"used_percent":%d,"limit_window_seconds":18000,"reset_at":%d},"secondary_window":{"used_percent":%d,"limit_window_seconds":604800,"reset_at":%d}}}`, tc.fiveHour, fiveHourReset.Unix(), tc.weekly, weekReset.Unix())
		report, samples, err := collector.tick(t.Context())
		if err != nil || len(samples) != 2 || len(report.Accounts) != 1 || len(report.Accounts[0].Forecasts) != 2 {
			t.Fatalf("tick %d: report=%+v samples=%d err=%v", i, report, len(samples), err)
		}
		fiveHour, weekly := report.Accounts[0].Forecasts[0], report.Accounts[0].Forecasts[1]
		if fiveHour.ID != constants.UsageWindowFiveHour || fiveHour.State != constants.ForecastState(tc.fiveHourState) || fiveHour.SecondsToLimit != nil ||
			weekly.ID != constants.UsageWindowSevenDay || !weekly.ResetsAt.Equal(weekReset) {
			t.Fatalf("tick %d joined unrelated windows or periods: %+v", i, report.Accounts[0].Forecasts)
		}
		if tc.weeklyETA == 0 {
			if weekly.State != constants.ForecastInsufficientHistory || weekly.SecondsToLimit != nil {
				t.Fatalf("tick %d: expected weekly warmup, got %+v", i, weekly)
			}
		} else if weekly.State != constants.ForecastNumeric || weekly.SecondsToLimit == nil || *weekly.SecondsToLimit != tc.weeklyETA {
			t.Fatalf("tick %d: expected weekly ETA of %ds, got %+v", i, tc.weeklyETA, weekly)
		}
	}
}

func TestQuotaWatchClockRollbackDoesNotSeedFromPrunedHistory(t *testing.T) {
	app := testApp(t, nil)
	now := app.Now().UTC()
	clock := now.Add(-time.Hour)
	app.Now = func() time.Time { return clock }
	quotaTestCapture(t, app, constants.ToolClaude, "main", "", credentialArtifactName(constants.ToolClaude))
	reset := now.Add(5 * time.Hour)
	history := quotaHistory{SchemaVersion: constants.SchemaVersion}
	for index, offset := range []time.Duration{-20 * time.Minute, -10 * time.Minute, 5 * time.Minute} {
		history.Samples = append(history.Samples, quotaHistorySample{
			Tool: constants.ToolClaude, Account: "main", AccountGeneration: accountGeneration(clock), ClaudeSource: constants.QuotaHistoryClaudeSaved,
			Sample: usagelimit.Sample{At: now.Add(offset), Window: usagelimit.Window{
				ID: constants.UsageWindowFiveHour, Minutes: 300, ResetsAt: reset, UsedPercent: float64((index + 1) * 10),
			}},
		})
	}
	if err := writeQuotaHistory(app.quotaHistoryFile(), &history, now.Add(5*time.Minute)); err != nil {
		t.Fatal(err)
	}
	clock = now
	reported, err := readQuotaHistory(app.quotaHistoryFile(), now)
	if err != nil || len(reported.Samples) != 2 {
		t.Fatalf("statistics included a future observation: %v, %v", reported, err)
	}
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(quotaResponse(constants.ToolClaude, 30, reset, false)))}, nil
	})}
	ticks := make(chan time.Time)
	close(ticks)
	code, out := captureStdout(t, func() int {
		return runQuotaWatch(t.Context(), app, commonOpts{Format: formatJSON}, ticks)
	})
	var snapshot quotaSnapshot
	if err := json.Unmarshal([]byte(out), &snapshot); code != 0 || err != nil || len(snapshot.Accounts) != 1 {
		t.Fatalf("watch failed: code=%d err=%v out=%s", code, err, out)
	}
	row := snapshot.Accounts[0]
	if row.State != constants.QuotaSampled || len(row.Forecasts) != 1 ||
		row.Forecasts[0].State != constants.ForecastInsufficientHistory || row.Forecasts[0].SecondsToLimit != nil {
		t.Fatalf("watch joined samples across a backward clock jump: %+v", row)
	}
}

func TestQuotaWatchClockRollbackDiscardsHistorySeed(t *testing.T) {
	for _, when := range []string{"between ticks", "before a request", "during a request"} {
		t.Run(when, func(t *testing.T) {
			app := testApp(t, nil)
			start := app.Now().UTC()
			capture := start.Add(-time.Hour)
			clock := capture
			app.Now = func() time.Time { return clock }
			quotaTestCapture(t, app, constants.ToolClaude, "main", "", credentialArtifactName(constants.ToolClaude))
			reset := start.Add(5 * time.Hour)
			var history []quotaHistorySample
			for i := 1; i <= 2; i++ {
				history = append(history, quotaHistorySample{
					Tool: constants.ToolClaude, Account: "main", AccountGeneration: accountGeneration(capture), ClaudeSource: constants.QuotaHistoryClaudeSaved,
					Sample: usagelimit.Sample{
						At: start.Add(time.Duration(i-3) * usageReadingTTL),
						Window: usagelimit.Window{
							ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: float64(i * 10), ResetsAt: reset,
						},
					},
				})
			}
			collector := newQuotaCollectorWithHistory(app, history)
			rewindOnRequest := when == "during a request"
			percent := 30.0
			app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				if rewindOnRequest {
					clock = start.Add(-time.Minute)
					rewindOnRequest = false
				}
				body := quotaResponse(constants.ToolClaude, percent, reset, false)
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			clock = start
			var publishBaseline func(quotaSnapshot) error
			if when == "before a request" {
				publishBaseline = func(quotaSnapshot) error {
					clock = start.Add(-time.Minute)
					return nil
				}
			}
			if when == "between ticks" {
				report, _, err := collector.tick(t.Context())
				if err != nil || len(report.Accounts) != 1 || len(report.Accounts[0].Forecasts) != 1 ||
					report.Accounts[0].Forecasts[0].State != constants.ForecastNumeric {
					t.Fatalf("initial response should restore the prior series: %+v err=%v", report, err)
				}
				clock = start.Add(-time.Minute)
			}
			report, samples, err := collector.tickWithUsage(t.Context(), publishBaseline != nil, publishBaseline)
			if err != nil || len(samples) != 0 || len(report.Accounts) != 1 ||
				report.Accounts[0].State != constants.QuotaWatchClockReversed {
				t.Fatalf("clock reversal should reject the sample: %+v samples=%d err=%v", report, len(samples), err)
			}
			for i, want := range []string{string(constants.ForecastInsufficientHistory), string(constants.ForecastInsufficientHistory), string(constants.ForecastNumeric)} {
				clock = start.Add(time.Duration(i+1) * usageReadingTTL)
				percent += 10
				report, samples, err := collector.tick(t.Context())
				if err != nil || len(samples) != 1 || len(report.Accounts) != 1 || len(report.Accounts[0].Forecasts) != 1 {
					t.Fatalf("tick %d: report=%+v samples=%d err=%v", i, report, len(samples), err)
				}
				forecast := report.Accounts[0].Forecasts[0]
				if forecast.State != constants.ForecastState(want) || (forecast.SecondsToLimit != nil) != (constants.ForecastState(want) == constants.ForecastNumeric) {
					t.Fatalf("tick %d: forecast from the new series should be %s, got %+v", i, want, forecast)
				}
			}
		})
	}
}

func TestQuotaWatchRequestClockRollbackBreaksOtherAccounts(t *testing.T) {
	app := testApp(t, nil)
	start := app.Now().UTC()
	capture := start.Add(-time.Hour)
	clock := capture
	app.Now = func() time.Time { return clock }
	const tool = constants.ToolClaude
	quotaTestAccount(t, app, tool, "alt", "-alt")
	quotaTestAccount(t, app, tool, "main", "-main")
	quotaTestAccount(t, app, tool, "side", "-side")
	reset := start.Add(5 * time.Hour)
	var history []quotaHistorySample
	for _, name := range []string{"alt", "side"} {
		for i := 1; i <= 2; i++ {
			history = append(history, quotaHistorySample{
				Tool: tool, Account: name, AccountGeneration: accountGeneration(capture), ClaudeSource: constants.QuotaHistoryClaudeSaved,
				Sample: usagelimit.Sample{
					At: start.Add(time.Duration(i-3) * usageReadingTTL),
					Window: usagelimit.Window{
						ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: float64(i * 10), ResetsAt: reset,
					},
				},
			})
		}
	}
	app.usageClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Header.Get("Authorization") == "Bearer "+quotaTokenCanary+"-main" {
			// The response arrives before this request began, but after the tick began.
			clock = start.Add(time.Minute)
		}
		body := quotaResponse(tool, 30, reset, false)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	collector := newQuotaCollectorWithHistory(app, history)
	clock = start
	report, _, err := collector.tickWithUsage(t.Context(), true, func(quotaSnapshot) error {
		clock = start.Add(2 * time.Minute)
		return nil
	})
	if err != nil || len(report.Accounts) != 3 ||
		report.Accounts[1].State != constants.QuotaWatchClockReversed ||
		report.Accounts[2].State != constants.QuotaWatchClockReversed {
		t.Fatalf("clock reversal should also break continuity for later accounts: %+v err=%v", report, err)
	}
	earlier := report.Accounts[0]
	if earlier.State != constants.QuotaSampled || len(earlier.Forecasts) != 1 ||
		earlier.Forecasts[0].State != constants.ForecastClockReversed ||
		earlier.Forecasts[0].Basis != constants.UsageTimeBasisUnknown || earlier.Forecasts[0].SecondsToLimit != nil {
		t.Fatalf("response acquired before the rollback must not publish a forecast: %+v", earlier)
	}
}

func TestQuotaWatchClockRollbackBeforeHistoryWrite(t *testing.T) {
	app := testApp(t, map[string]string{constants.QuotaForecastTrendEnv: "1"})
	start := app.Now().UTC()
	clock := start
	app.Now = func() time.Time { return clock }
	const tool = constants.ToolClaude
	quotaTestAccount(t, app, tool, "main", "")
	reset := start.Add(5 * time.Hour)
	history := quotaHistory{SchemaVersion: constants.SchemaVersion}
	for i := range 2 {
		history.Samples = append(history.Samples, quotaHistorySample{
			Tool: tool, Account: "main", AccountGeneration: accountGeneration(start), ClaudeSource: constants.QuotaHistoryClaudeSaved,
			Sample: usagelimit.Sample{At: start.Add(time.Duration(i+1) * usageReadingTTL), Window: usagelimit.Window{
				ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: float64(20 + 10*i), ResetsAt: reset,
			}},
		})
	}
	clock = start.Add(3 * usageReadingTTL)
	path := app.quotaHistoryFile()
	if err := writeQuotaHistory(path, &history, clock); err != nil {
		t.Fatal(err)
	}
	rollback := clock.Add(-time.Second)
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		reads := 0
		app.Now = func() time.Time {
			reads++
			if reads == 3 { // Response completion and snapshot construction have already read the clock.
				return rollback
			}
			return clock
		}
		body := quotaResponse(tool, 40, reset, false)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	ticks := make(chan time.Time)
	close(ticks)
	code, raw := captureStdout(t, func() int {
		return runQuotaWatchWithUsage(t.Context(), app, commonOpts{Format: formatJSON}, ticks, quotaFlags{includeLocalUsage: true}, nil)
	})
	var baseline, report quotaSnapshot
	decoder := json.NewDecoder(strings.NewReader(raw))
	if err := decoder.Decode(&baseline); err != nil || baseline.Phase != constants.QuotaPhaseBaseline {
		t.Fatalf("watch baseline: %v %+v", err, baseline)
	}
	if err := decoder.Decode(&report); code != constants.ExitOK || err != nil || len(report.Accounts) != 1 {
		t.Fatalf("watch did not emit a complete report: code=%d err=%v report=%+v", code, err, report)
	}
	row := report.Accounts[0]
	if !report.ObservedAt.Equal(rollback) || row.State != constants.QuotaSampled || len(row.Forecasts) != 1 ||
		row.Forecasts[0].State != constants.ForecastClockReversed || row.Forecasts[0].Basis != constants.UsageTimeBasisUnknown ||
		row.Forecasts[0].SecondsToLimit != nil || row.Forecasts[0].Trend != nil {
		t.Fatalf("published response kept forecast evidence across rollback: observed=%v row=%+v", report.ObservedAt, row)
	}
	persisted, err := loadQuotaHistory(path)
	if err != nil || !slices.Equal(history.Samples, persisted.Samples) {
		t.Fatalf("history should contain the earlier observations only: samples=%+v err=%v", persisted.Samples, err)
	}
}

func TestQuotaWatchSchedulesFromActualRequests(t *testing.T) {
	const responseDelay = 75 * time.Millisecond
	for _, tc := range []struct {
		name     string
		accounts []string
	}{
		{"startup delay", []string{"main"}},
		{"earlier account finishes faster on the next tick", []string{"main", "side"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			starts := make(map[string][]time.Time)
			code, out := captureStdout(t, func() int {
				var exit int
				synctest.Test(t, func(t *testing.T) {
					app := testApp(t, nil)
					app.Now = time.Now
					for _, name := range tc.accounts {
						quotaTestAccount(t, app, constants.ToolClaude, name, "-"+name)
					}
					reset := time.Now().Add(5 * time.Hour)
					app.usageClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
						_, name, _ := strings.Cut(req.Header.Get("Authorization"), quotaTokenCanary+"-")
						starts[name] = append(starts[name], time.Now())
						if name == "main" && (len(tc.accounts) == 1 || len(starts[name]) == 1) {
							time.Sleep(responseDelay)
						}
						body := quotaResponse(constants.ToolClaude, float64(10+len(starts[name])*10), reset, false)
						return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
					})}
					app.Now = func() time.Time {
						// Simulate a small pause in startup before the first collection.
						app.Now = time.Now
						time.Sleep(35 * time.Millisecond)
						return time.Now()
					}
					ctx, cancel := context.WithTimeout(t.Context(), 2*usageReadingTTL+time.Second)
					defer cancel()
					exit = runQuotaWatch(ctx, app, commonOpts{Format: formatJSON}, nil)
				})
				return exit
			})
			if code != constants.ExitOK {
				t.Fatalf("unexpected watch exit %d", code)
			}
			for _, name := range tc.accounts {
				times := starts[name]
				if len(times) != 3 {
					t.Fatalf("%s collected %d requests, want 3", name, len(times))
				}
				for i := 1; i < len(times); i++ {
					want := usageReadingTTL
					if len(tc.accounts) > 1 && name == "main" && i == 1 {
						want += responseDelay
					}
					if gap := times[i].Sub(times[i-1]); gap != want {
						t.Fatalf("%s request spacing = %v, want %v", name, gap, want)
					}
				}
			}
			decoder := json.NewDecoder(strings.NewReader(out))
			var snapshot quotaSnapshot
			for range 3 {
				if err := decoder.Decode(&snapshot); err != nil || len(snapshot.Accounts) != len(tc.accounts) {
					t.Fatalf("scheduled emission did not contain the account inventory: %v, %+v", err, snapshot)
				}
				for _, row := range snapshot.Accounts {
					if row.State != constants.QuotaSampled {
						t.Fatalf("scheduled emission did not contain a fresh sample for %s: %s", row.Account, row.State)
					}
				}
			}
			for _, row := range snapshot.Accounts {
				if len(row.Forecasts) != 1 || row.Forecasts[0].SecondsToLimit == nil {
					t.Fatalf("fresh scheduled observations did not warm up %s: %+v", row.Account, row.Forecasts)
				}
			}
		})
	}
}

func TestQuotaCollectorContinuityAndCache(t *testing.T) {
	for _, tc := range []struct{ name, tool, state, forecast string }{
		{"relative-reset-drift", constants.ToolCodex, string(constants.QuotaSampled), string(constants.ForecastResetContinuityUnknown)},
		{"credential-rotation", constants.ToolClaude, string(constants.QuotaCredentialChanged), string(constants.ForecastInsufficientHistory)},
		{"header-rotation", constants.ToolCodex, string(constants.QuotaCredentialChanged), string(constants.ForecastInsufficientHistory)},
		{"flat-remote", constants.ToolClaude, string(constants.QuotaSampled), string(constants.ForecastFlat)},
		{"percent-decrease", constants.ToolClaude, string(constants.QuotaSampled), string(constants.ForecastUnstable)},
		{"reset-change", constants.ToolClaude, string(constants.QuotaSampled), string(constants.ForecastResetContinuityUnknown)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			start := app.Now()
			clock := start
			app.Now = func() time.Time { return clock }
			quotaTestAccount(t, app, tc.tool, "main", "")
			hits := 0
			app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				hits++
				percent := float64(hits * 10)
				if tc.name == "flat-remote" {
					percent = 10
				}
				reset := start.Add(5 * time.Hour)
				if hits == 3 && tc.name == "percent-decrease" {
					percent = 5
				}
				if hits == 3 && tc.name == "reset-change" {
					reset = reset.Add(2 * time.Second)
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(quotaResponse(tc.tool, percent, reset, tc.name == "relative-reset-drift")))}, nil
			})}
			collector := newQuotaCollector(app)
			var report quotaSnapshot
			for i := 0; i < 3; i++ {
				clock = start.Add(time.Duration(i) * 10 * time.Minute)
				if i == 2 && tc.name == "credential-rotation" {
					quotaTestAccount(t, app, tc.tool, "main", "-rotated")
				}
				if i == 2 && tc.name == "header-rotation" {
					be, _ := app.secretBackend()
					if err := be.Set(t.Context(), account.SecretRef(tc.tool, "main", "auth"), []byte(codexChatGPTAuth(quotaIdentityCanary+"-rotated", jwtWithExp(start.Add(24*time.Hour))))); err != nil {
						t.Fatal(err)
					}
				}
				var err error
				report, _, err = collector.tick(t.Context())
				if err != nil {
					t.Fatal(err)
				}
			}
			row := report.Accounts[0]
			if hits != 3 || row.State != constants.QuotaWatchState(tc.state) || row.Forecasts[0].State != constants.ForecastState(tc.forecast) || row.Forecasts[0].SecondsToLimit != nil {
				t.Fatalf("hits=%d row=%+v", hits, row)
			}
			clock = clock.Add(time.Minute)
			report, samples, err := collector.tick(t.Context())
			if err != nil || len(samples) != 0 || hits != 3 || report.Accounts[0].State != constants.QuotaCacheReplay {
				t.Fatalf("cache repeated observation: hits=%d samples=%d err=%v", hits, len(samples), err)
			}
		})
	}
}

func TestQuotaWatchDoesNotReseedAfterScheduledScopeBreak(t *testing.T) {
	t.Run("changed", func(t *testing.T) { checkQuotaWatchScopeBreak(t, false) })
	t.Run("missing", func(t *testing.T) { checkQuotaWatchScopeBreak(t, true) })
}

func checkQuotaWatchScopeBreak(t *testing.T, missing bool) {
	t.Helper()
	var wrongEligibility []quotaHistorySample
	code, out := captureStdout(t, func() int {
		var exit int
		synctest.Test(t, func(t *testing.T) {
			app := testApp(t, nil)
			app.Now = time.Now
			start := app.Now()
			const tool = constants.ToolClaude
			quotaTestCapture(t, app, tool, "main", "-main", credentialArtifactName(constants.ToolClaude))
			quotaTestCapture(t, app, tool, "side", "-side", credentialArtifactName(constants.ToolClaude))
			app.usageClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				elapsed := app.Now().Sub(start)
				if req.Header.Get("Authorization") != "Bearer "+quotaTokenCanary+"-side" {
					want := "Bearer " + quotaTokenCanary + "-main"
					if elapsed >= 20*time.Minute {
						want = "Bearer " + quotaTokenCanary + "-rotated"
					}
					if req.Header.Get("Authorization") != want {
						t.Errorf("wrong fixture scope at %v", elapsed)
					}
				}
				used := 10 * float64(1+elapsed/(10*time.Minute))
				body := quotaResponse(tool, used, start.Add(5*time.Hour), false)
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			backend, err := app.secretBackend()
			if err != nil {
				t.Fatal(err)
			}
			go func() {
				time.Sleep(15 * time.Minute)
				ref := account.SecretRef(tool, "main", credentialArtifactName(constants.ToolClaude))
				if missing {
					if err := backend.Delete(t.Context(), ref); err != nil {
						t.Error(err)
					}
					time.Sleep(10 * time.Minute)
				}
				if err := backend.Set(t.Context(), ref, []byte(endOfLifeClaudeCred(start, 72*time.Hour, quotaTokenCanary+"-rotated"))); err != nil {
					t.Error(err)
				}
			}()
			run := func(duration time.Duration) int {
				ctx, cancel := context.WithTimeout(t.Context(), duration)
				defer cancel()
				return runQuotaWatch(ctx, app, commonOpts{Format: formatJSON}, nil)
			}
			exit = run(25 * time.Minute)
			if exit == constants.ExitOK {
				time.Sleep(5 * time.Minute)
				exit = run(21 * time.Minute)
			}
			history, err := loadQuotaHistory(app.quotaHistoryFile())
			wantSamples := 12
			if missing {
				wantSamples--
			}
			if err != nil || len(history.Samples) != wantSamples {
				t.Fatalf("scope change did not preserve all usage observations: %d samples, %v", len(history.Samples), err)
			}
			for _, sample := range history.Samples {
				want := accountGeneration(start)
				if sample.Account == "main" && sample.At.Before(start.Add(20*time.Minute)) {
					want = ""
				}
				if sample.AccountGeneration != want {
					wrongEligibility = append(wrongEligibility, sample)
				}
			}
		})
		return exit
	})
	if code != constants.ExitOK || strings.Contains(out, quotaTokenCanary) {
		t.Fatalf("invalid watch stream, exit %d", code)
	}
	dec := json.NewDecoder(strings.NewReader(out))
	for tick := range 6 {
		var snap quotaSnapshot
		if err := dec.Decode(&snap); err != nil || len(snap.Accounts) != 2 {
			t.Fatalf("tick %d: invalid snapshot: %v", tick, err)
		}
		main, side := snap.Accounts[0], snap.Accounts[1]
		if main.Account != "main" || side.Account != "side" || len(side.Forecasts) != 1 {
			t.Fatalf("tick %d: unexpected account projection", tick)
		}
		if tick >= 2 && side.Forecasts[0].State != constants.ForecastNumeric {
			t.Errorf("tick %d: unrelated account lost forecast", tick)
		}
		if missing && tick == 2 {
			if main.State != constants.QuotaWatchUnavailable || len(main.Forecasts) != 0 {
				t.Error("watch did not observe the missing request scope")
			}
			continue
		}
		want := constants.ForecastInsufficientHistory
		if tick == 5 || tick == 4 && !missing {
			want = constants.ForecastNumeric
		}
		if len(main.Forecasts) != 1 || main.Forecasts[0].State != want {
			t.Errorf("tick %d: main forecasts = %+v, want %s", tick, main.Forecasts, want)
		}
		if tick == 2 && main.State != constants.QuotaCredentialChanged {
			t.Error("watch did not observe the changed credential")
		}
	}
	for _, sample := range wrongEligibility {
		t.Errorf("sample %s at %v has the wrong restart eligibility", sample.Account, sample.At)
	}
}

func TestQuotaCollectorClaudeResetRange(t *testing.T) {
	crossSecond := [3]time.Duration{-240 * time.Millisecond, 240 * time.Millisecond, 20 * time.Millisecond}
	for _, tc := range []struct {
		name    string
		window  string
		offsets [3]time.Duration
		horizon time.Duration
		step    float64
		restart bool
		state   string
	}{
		{"one second across a whole-second boundary", "seven_day", [3]time.Duration{-240 * time.Millisecond, 760 * time.Millisecond, 20 * time.Millisecond}, 90 * time.Minute, 10, false, string(constants.ForecastNumeric)},
		{"reset before the crossing", "seven_day", crossSecond, 80 * time.Minute, 10, false, string(constants.ForecastResetFirst)},
		{"rounded ETA after earliest reset", "seven_day", [3]time.Duration{400 * time.Millisecond, 800 * time.Millisecond, 1200 * time.Millisecond}, 21 * time.Minute, 48000 / 1260.3, false, string(constants.ForecastResetFirst)},
		{"drift one nanosecond beyond the full range", "seven_day", [3]time.Duration{0, 600 * time.Millisecond, time.Second + time.Nanosecond}, 90 * time.Minute, 10, false, string(constants.ForecastResetContinuityUnknown)},
		{"restored points require exact deadlines", "seven_day", [3]time.Duration{0, 0, 600 * time.Millisecond}, 90 * time.Minute, 10, true, string(constants.ForecastResetContinuityUnknown)},
		{"five-hour observed drift with unchanged usage", "five_hour", [3]time.Duration{0, -199 * time.Millisecond, -278 * time.Millisecond}, 90 * time.Minute, 0, false, string(constants.ForecastFlat)},
		{"five-hour observed drift with rising usage", "five_hour", [3]time.Duration{0, -199 * time.Millisecond, -278 * time.Millisecond}, 90 * time.Minute, 10, false, string(constants.ForecastNumeric)},
		{"five-hour different reset invalidates previous points", "five_hour", [3]time.Duration{0, 600 * time.Millisecond, time.Second + time.Nanosecond}, 90 * time.Minute, 10, false, string(constants.ForecastResetContinuityUnknown)},
		{"five-hour restored points require exact deadlines", "five_hour", [3]time.Duration{0, 0, 600 * time.Millisecond}, 90 * time.Minute, 10, true, string(constants.ForecastResetContinuityUnknown)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, nil)
			start := app.Now().Truncate(time.Second)
			clock := start
			app.Now = func() time.Time { return clock }
			quotaTestCapture(t, app, constants.ToolClaude, "main", "", credentialArtifactName(constants.ToolClaude))
			hits := 0
			app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				deadline := start.Add(tc.horizon + tc.offsets[hits])
				used := 20 + float64(hits)*tc.step
				hits++
				body := fmt.Sprintf(`{%q:{"utilization":%g,"resets_at":%q}}`, tc.window, used, deadline.Format(time.RFC3339Nano))
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			collector := newQuotaCollector(app)
			collector.reportForecastTrend = true
			var report quotaSnapshot
			for i, offset := range tc.offsets {
				clock = start.Add(time.Duration(i) * 10 * time.Minute)
				got, samples, err := collector.tick(t.Context())
				if err != nil || len(samples) != 1 {
					t.Fatalf("tick %d samples=%d err=%v", i, len(samples), err)
				}
				report = got
				deadline := start.Add(tc.horizon + offset)
				row := report.Accounts[0]
				if !samples[0].Window.ResetsAt.Equal(deadline) || !row.Usage.Windows[0].ResetsAt.Equal(deadline) ||
					!row.Forecasts[0].ResetsAt.Equal(deadline) {
					t.Fatal("a deadline in the stream or history was rewritten")
				}
				if tc.restart && i == 0 {
					collector = newQuotaCollectorWithHistory(app, samples)
					collector.reportForecastTrend = true
				}
			}
			got := report.Accounts[0].Forecasts[0]
			if got.ID != tc.window || got.State != constants.ForecastState(tc.state) || (got.SecondsToLimit != nil) != (constants.ForecastState(tc.state) == constants.ForecastNumeric) {
				t.Fatalf("forecast=%+v want state %s", got, tc.state)
			}
			wantPoints := 3
			if constants.ForecastState(tc.state) == constants.ForecastResetContinuityUnknown {
				wantPoints = 0
			}
			if len(got.Trend) != wantPoints {
				t.Fatalf("trend=%+v, want %d points", got.Trend, wantPoints)
			}
			if constants.ForecastState(tc.state) == constants.ForecastResetContinuityUnknown {
				series := collector.series[toolAccount{tool: constants.ToolClaude, account: "main"}]
				points := series.windows[quotaWindowKey{id: got.ID, minutes: got.Minutes}]
				if len(points) != 1 || !points[0].Window.ResetsAt.Equal(got.ResetsAt) {
					t.Fatalf("reset did not discard the prior observations: %+v", points)
				}
			}
			if constants.ForecastState(tc.state) == constants.ForecastNumeric {
				if *got.SecondsToLimit != 3600 {
					t.Fatalf("ETA = %d seconds, want 3600", *got.SecondsToLimit)
				}
				clock = clock.Add(time.Minute)
				report, samples, err := collector.tick(t.Context())
				row := report.Accounts[0]
				if err != nil || len(samples) != 0 || hits != 3 || row.State != constants.QuotaCacheReplay ||
					row.Forecasts[0].SecondsToLimit == nil || *row.Forecasts[0].SecondsToLimit != *got.SecondsToLimit-60 || row.Forecasts[0].Trend != nil {
					t.Fatalf("matching cache did not age the estimate without sampling: hits=%d row=%+v err=%v", hits, row, err)
				}
			}
		})
	}
}

func TestQuotaWatchForecastTrendOptIn(t *testing.T) {
	for _, tc := range []struct {
		name, env                            string
		include, drop, missingReset, agedOut bool
		want                                 int
	}{
		{name: "latest twelve", env: "1", include: true, want: 12},
		{name: "restored decrease restarts the trend", env: "1", include: true, drop: true, want: 2},
		{name: "missing reset", env: "1", include: true, missingReset: true},
		{name: "snapshot assembled after the response age limit", env: "1", include: true, agedOut: true},
		{name: "native stream without opt-in", include: true},
		{name: "ordinary JSON watch ignores opt-in", env: "1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, map[string]string{constants.QuotaForecastTrendEnv: tc.env})
			const tool, name = constants.ToolClaude, "main"
			const priorPoints = 16
			now := app.Now().Add(123 * time.Nanosecond)
			app.Now = func() time.Time { return now }
			quotaTestCapture(t, app, tool, name, "", credentialArtifactName(constants.ToolClaude))
			reset := now.Add(5 * time.Hour)
			if tc.missingReset {
				reset = time.Time{}
			}
			history := quotaHistory{SchemaVersion: constants.SchemaVersion}
			for i := range priorPoints {
				used := float64(10 + i)
				if tc.drop && i+1 == priorPoints {
					used = 4
				}
				history.Samples = append(history.Samples, quotaHistorySample{
					Tool: tool, Account: name, AccountGeneration: accountGeneration(now), ClaudeSource: constants.QuotaHistoryClaudeSaved,
					Sample: usagelimit.Sample{At: now.Add(-time.Duration(priorPoints-i) * time.Minute), Window: usagelimit.Window{
						ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: used, ResetsAt: reset,
					}},
				})
			}
			if err := writeQuotaHistory(app.quotaHistoryFile(), &history, now); err != nil {
				t.Fatal(err)
			}
			app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				if tc.agedOut {
					reads := 0
					app.Now = func() time.Time {
						reads++
						if reads > 1 {
							return now.Add(15 * time.Minute)
						}
						return now
					}
				}
				body := quotaResponse(tool, 26, reset, false)
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			ticks := make(chan time.Time)
			close(ticks)
			code, raw := captureStdout(t, func() int {
				return runQuotaWatchWithUsage(t.Context(), app, commonOpts{Format: formatJSON}, ticks, quotaFlags{includeLocalUsage: tc.include}, nil)
			})
			if code != constants.ExitOK {
				t.Fatalf("watch exit=%d: %s", code, raw)
			}
			var report quotaSnapshot
			complete := strings.TrimSpace(raw)
			if tc.include {
				baseline, line, found := strings.Cut(complete, "\n")
				if !found || strings.Contains(baseline, `"trend":`) {
					t.Fatalf("expected a baseline without trend followed by the complete snapshot: %s", raw)
				}
				complete = line
			}
			if err := json.Unmarshal([]byte(complete), &report); err != nil || len(report.Accounts) != 1 || len(report.Accounts[0].Forecasts) != 1 {
				t.Fatalf("invalid complete snapshot: %s (%v)", complete, err)
			}
			trend := report.Accounts[0].Forecasts[0].Trend
			if len(trend) != tc.want || strings.Contains(complete, `"trend":`) != (tc.want > 0) {
				t.Fatalf("expected %d trend points: %s", tc.want, complete)
			}
			for i, point := range trend {
				index := priorPoints + 1 - tc.want + i
				wantAt, wantUsed := now, float64(26)
				if index < priorPoints {
					sample := history.Samples[index]
					wantAt, wantUsed = sample.At, sample.Window.UsedPercent
				}
				if !point.ObservedAt.Equal(wantAt) || point.UsedPercent != wantUsed || !strings.Contains(complete, wantAt.Format(time.RFC3339Nano)) {
					t.Fatalf("point %d changed the original evidence: %+v, want %v %g", i, point, wantAt, wantUsed)
				}
			}
		})
	}
}

func TestQuotaCollectorFailedBackoffAndMissingCredential(t *testing.T) {
	app := testApp(t, nil)
	start := app.Now()
	clock := start
	app.Now = func() time.Time { return clock }
	quotaTestAccount(t, app, constants.ToolClaude, "main", "")
	saveUsageCache(app.Paths.UsageCacheFile(), usageCache{Entries: []usageEntry{{Tool: constants.ToolClaude, Account: "main", ProbedAt: &start}}})
	hits := 0
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		hits++
		return &http.Response{StatusCode: 500, Body: io.NopCloser(strings.NewReader("failure"))}, nil
	})}
	collector := newQuotaCollector(app)
	for _, tc := range []struct {
		minutes int
		hits    int
		state   string
	}{{0, 0, string(constants.QuotaCooldown)}, {10, 1, string(constants.QuotaRequestFailed)}, {11, 1, string(constants.QuotaCooldown)}, {9, 1, string(constants.ForecastClockReversed)}} {
		clock = start.Add(time.Duration(tc.minutes) * time.Minute)
		report, samples, err := collector.tick(t.Context())
		if err != nil || hits != tc.hits || len(samples) != 0 || report.Accounts[0].State != constants.QuotaWatchState(tc.state) {
			t.Fatalf("minute=%d hits=%d report=%+v samples=%d err=%v", tc.minutes, hits, report, len(samples), err)
		}
	}
	be, _ := app.secretBackend()
	if err := be.Delete(t.Context(), account.SecretRef(constants.ToolClaude, "main", "auth")); err != nil {
		t.Fatal(err)
	}
	report, samples, err := collector.tick(t.Context())
	if err != nil || hits != 1 || len(samples) != 0 || report.Accounts[0].State != constants.QuotaWatchUnavailable || len(collector.series) != 0 {
		t.Fatalf("missing credential retained scope: %+v err=%v", report, err)
	}
}

func TestQuotaCollectorWarmsUpAfterLongResponseGap(t *testing.T) {
	app := testApp(t, nil)
	start := app.Now()
	clock := start
	app.Now = func() time.Time { return clock }
	quotaTestAccount(t, app, constants.ToolClaude, "main", "")
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		elapsed := clock.Sub(start)
		status, body := http.StatusServiceUnavailable, "unavailable"
		if elapsed < 20*time.Minute || elapsed >= 40*time.Minute {
			status = http.StatusOK
			body = quotaResponse(constants.ToolClaude, 10+elapsed.Minutes(), start.Add(5*time.Hour), false)
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	collector := newQuotaCollector(app)
	for i := range 7 {
		clock = start.Add(time.Duration(i) * 10 * time.Minute)
		report, samples, err := collector.tick(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		row := report.Accounts[0]
		if i == 2 || i == 3 {
			if row.State != constants.QuotaRequestFailed || len(samples) != 0 {
				t.Fatalf("tick %d: failed response supplied a sample: %+v", i, row)
			}
			continue
		}
		if row.State != constants.QuotaSampled || len(samples) != 1 || len(row.Forecasts) != 1 {
			t.Fatalf("tick %d: expected one successful observation: %+v", i, row)
		}
		f := row.Forecasts[0]
		if i < 6 {
			if f.State != constants.ForecastInsufficientHistory || f.SecondsToLimit != nil {
				t.Fatalf("tick %d: forecast crossed the response gap: %+v", i, f)
			}
		} else if f.State != constants.ForecastNumeric || f.SecondsToLimit == nil || *f.SecondsToLimit != 1800 {
			t.Fatalf("forecast did not recover with consecutive observations: %+v", f)
		}
	}
}

func TestQuotaWatchCancellationAndHistoryLifecycle(t *testing.T) {
	app := testApp(t, nil)
	quotaTestAccount(t, app, constants.ToolClaude, "main", "")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		l, err := app.acquireNamedLock("quota-history", quotaBusy)
		if l != nil {
			l.Release()
		}
		if exitOf(err) != constants.ExitLockBusy {
			t.Fatalf("watch writer is not exclusive: %v", err)
		}
		cancel()
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(refetchBody))}, nil
	})}
	code, out := captureStdout(t, func() int { return runQuotaWatch(ctx, app, commonOpts{Format: formatJSON}, make(chan time.Time)) })
	if code != 0 || out != "" {
		t.Fatalf("cancel: code=%d out=%s", code, out)
	}
	if _, err := os.Stat(app.quotaHistoryFile()); !os.IsNotExist(err) {
		t.Fatalf("late response wrote history: %v", err)
	}
	if _, err := os.Stat(app.Paths.UsageCacheFile()); !os.IsNotExist(err) {
		t.Fatalf("late response wrote shared cache: %v", err)
	}
	now := app.Now().UTC()
	h := quotaHistory{SchemaVersion: constants.SchemaVersion, Samples: []quotaHistorySample{}}
	for _, at := range []time.Time{now.Add(-8 * 24 * time.Hour), now.Add(-7 * 24 * time.Hour), now, now.Add(time.Minute)} {
		h.Samples = append(h.Samples, quotaHistorySample{Tool: constants.ToolClaude, Account: "main", Sample: usagelimit.Sample{At: at, Window: usagelimit.Window{ID: constants.UsageWindowFiveHour, UsedPercent: 10, ResetsAt: now.Add(time.Hour)}}})
	}
	// A retained sample's reset may be past now, but was future at observation.
	h.Samples[1].Window.ResetsAt = now.Add(-6 * 24 * time.Hour)
	h.Samples[2].AccountGeneration = now.Add(-time.Hour).Format(time.RFC3339Nano)
	h.Samples[2].ClaudeSource = constants.QuotaHistoryClaudeSaved
	if err := writeQuotaHistory(app.quotaHistoryFile(), &h, now); err != nil {
		t.Fatal(err)
	}
	for path, mode := range map[string]os.FileMode{filepath.Dir(app.quotaHistoryFile()): 0o700, app.quotaHistoryFile(): 0o600} {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != mode {
			t.Fatalf("permissions: %v %v", info, err)
		}
	}
	read, err := readQuotaHistory(app.quotaHistoryFile(), now)
	if err != nil || len(read.Samples) != 2 || !slices.Equal(read.Samples, h.Samples) {
		t.Fatalf("retention samples=%d err=%v", len(read.Samples), err)
	}
	code, out = captureStdout(t, func() int { return runQuotaHistory(app, commonOpts{}, false) })
	if code != constants.ExitOK || out != "quota history: 2 samples\nsamples excluded from restart forecasts: 1\n" {
		t.Fatalf("legacy history summary: code=%d output=%q", code, out)
	}
	for _, tc := range []struct {
		name   string
		change func(*quotaHistorySample)
		valid  bool
	}{
		{"valid-seven-day", func(*quotaHistorySample) {}, true},
		{"valid-account-generation", func(s *quotaHistorySample) { s.AccountGeneration = now.Add(-time.Hour).Format(time.RFC3339Nano) }, true},
		{"valid-arbitrary-window", func(s *quotaHistorySample) { s.Window.ID, s.Window.Minutes = "window_90", 90 }, true},
		{"valid-unknown-reset", func(s *quotaHistorySample) { s.Window.ResetsAt = time.Time{} }, true},
		{"account-terminal-control", func(s *quotaHistorySample) { s.Account = "main\x1b[31mHISTORY-UNTRUSTED-CANARY" }, false},
		{"unknown-tool", func(s *quotaHistorySample) { s.Tool = "HISTORY-UNTRUSTED-CANARY" }, false},
		{"window-id", func(s *quotaHistorySample) { s.Window.ID = "HISTORY-UNTRUSTED-CANARY" }, false},
		{"window-minutes", func(s *quotaHistorySample) { s.Window.Minutes = 90 }, false},
		{"window-percent", func(s *quotaHistorySample) { s.Window.UsedPercent = 101 }, false},
		{"observation-time", func(s *quotaHistorySample) { s.At = time.Time{} }, false},
		{"invalid-account-generation", func(s *quotaHistorySample) { s.AccountGeneration = "not-a-timestamp" }, false},
		{"reset-before-observation", func(s *quotaHistorySample) { s.Window.ResetsAt = s.At.Add(-time.Second) }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sample := read.Samples[0]
			tc.change(&sample)
			body, err := json.Marshal(quotaHistory{SchemaVersion: constants.SchemaVersion, Samples: []quotaHistorySample{sample}})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(app.quotaHistoryFile(), body, 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := readQuotaHistory(app.quotaHistoryFile(), now)
			if (err == nil) != tc.valid || (tc.valid && len(got.Samples) != 1) {
				t.Fatalf("valid=%v history=%+v err=%v", tc.valid, got, err)
			}
			if !tc.valid {
				code, output := captureStdout(t, func() int { return runQuotaHistory(app, commonOpts{Format: formatJSON}, false) })
				if code != constants.ExitError || strings.Contains(output, "HISTORY-UNTRUSTED-CANARY") {
					t.Fatalf("invalid history reached output: code=%d %s", code, output)
				}
			}
		})
	}
	t.Run("oversize", func(t *testing.T) {
		before, err := os.ReadFile(app.quotaHistoryFile())
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := json.Marshal(read.Samples[0])
		if err != nil {
			t.Fatal(err)
		}
		large := quotaHistory{SchemaVersion: constants.SchemaVersion, Samples: make([]quotaHistorySample, 1+(16<<20)/len(encoded))}
		for i := range large.Samples {
			large.Samples[i] = read.Samples[0]
		}
		if err := writeQuotaHistory(app.quotaHistoryFile(), &large, now); err == nil || err.Error() != quotaHistoryTooLarge {
			t.Fatalf("oversize write error=%v", err)
		}
		after, err := os.ReadFile(app.quotaHistoryFile())
		if err != nil || string(after) != string(before) {
			t.Fatalf("oversize write changed prior file: %v", err)
		}
		f, err := os.OpenFile(app.quotaHistoryFile(), os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.Truncate((16 << 20) + 1); err != nil {
			f.Close()
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := readQuotaHistory(app.quotaHistoryFile(), now); err == nil || err.Error() != quotaHistoryTooLarge {
			t.Fatalf("oversize error=%v", err)
		}
	})
	l, err := app.acquireNamedLock("quota-history", quotaBusy)
	if err != nil {
		t.Fatal(err)
	}
	code, out = captureStdout(t, func() int { return runQuotaHistory(app, commonOpts{Format: formatJSON}, true) })
	l.Release()
	if code != constants.ExitLockBusy || !strings.Contains(out, quotaBusy) {
		t.Fatalf("clear raced writer: %d out=%s", code, out)
	}
	code, out = captureStdout(t, func() int { return runQuotaHistory(app, commonOpts{Format: formatJSON}, true) })
	if cleared := decodeReport[quotaClearReport](t, out, "quota_history_clear_report"); code != 0 || cleared.DryRun {
		t.Fatalf("clear=%d output=%s", code, out)
	}
	read, err = readQuotaHistory(app.quotaHistoryFile(), now)
	if err != nil || len(read.Samples) != 0 {
		t.Fatalf("clear left samples: %+v %v", read, err)
	}
	code, out = captureStdout(t, func() int { return runQuotaHistory(app, commonOpts{}, false) })
	if code != constants.ExitOK || out != "quota history: 0 samples\n" {
		t.Fatalf("empty history summary: code=%d output=%q", code, out)
	}
}

func TestQuotaWatchNDJSONAndGrammar(t *testing.T) {
	app := testApp(t, nil)
	ticks := make(chan time.Time, 2)
	ticks <- app.Now()
	ticks <- app.Now()
	close(ticks)
	code, out := captureStdout(t, func() int { return runQuotaWatch(t.Context(), app, commonOpts{Format: formatJSON}, ticks) })
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if code != 0 || len(lines) != 3 {
		t.Fatalf("watch code=%d lines=%d out=%s", code, len(lines), out)
	}
	for _, line := range lines {
		decodeReport[quotaSnapshot](t, line, "quota_watch_snapshot")
		// Default watch omits phase (docs/CLI.md); the schema allows it.
		var keys map[string]json.RawMessage
		if err := json.Unmarshal([]byte(line), &keys); err != nil || keys["phase"] != nil {
			t.Fatalf("an ordinary watch snapshot carries phase: %s", line)
		}
	}
	l, err := app.acquireNamedLock("quota-history", quotaBusy)
	if err != nil {
		t.Fatal(err)
	}
	code, out = captureStdout(t, func() int { return runQuotaWatch(t.Context(), app, commonOpts{Format: formatJSON}, ticks) })
	l.Release()
	if code != constants.ExitLockBusy || strings.Count(out, "\n") != 1 || !strings.Contains(out, quotaBusy) {
		t.Fatalf("invalid terminal NDJSON failure: %d %s", code, out)
	}
	validateReport(t, out, "error_report")
	for _, args := range [][]string{nil, {"unknown"}, {"watch", "extra"}, {"clear"}, {"clear", "--yes=false"}, {"clear", "--dry-run=false"}, {"history", "--dry-run"}, {"watch", "--dry-run"}, {"history", "--dry-run=false"}, {"watch", "--dry-run=false"}} {
		if code, _ := captureStdout(t, func() int { return cmdQuota(t.Context(), args, testNewApp) }); code != constants.ExitUsage {
			t.Fatalf("args=%v code=%d", args, code)
		}
	}
}

func TestQuotaWatchMarksOnlyOptedInStdinProjection(t *testing.T) {
	for _, tc := range []struct {
		name, flag string
		mode       quotaFlags
		local      bool
	}{
		{name: "shared-file without opt-in", mode: quotaFlags{includeLocalUsage: true, fullInventory: true, codexSharedFile: "main"}},
		{name: "shared-file", flag: "1", mode: quotaFlags{includeLocalUsage: true, fullInventory: true, codexSharedFile: "main"}},
		{name: "include-local-usage", flag: "1", mode: quotaFlags{includeLocalUsage: true}},
		{name: "local-only", flag: "1", local: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, map[string]string{constants.QuotaRefreshProjectionEnv: tc.flag})
			ready := make(chan struct{}, 1)
			ready <- struct{}{}
			close(ready)
			refresh := &quotaRefreshInput{ready: ready}
			code, out := captureStdout(t, func() int {
				opts := commonOpts{Format: formatJSON}
				ticks := make(chan time.Time)
				if tc.local {
					return runLocalQuotaWatch(t.Context(), app, opts, ticks, refresh)
				}
				return runQuotaWatchWithUsage(t.Context(), app, opts, ticks, tc.mode, refresh)
			})
			lines := strings.Split(strings.TrimSpace(out), "\n")
			if code != 0 || len(lines) < 2 {
				t.Fatalf("watch code=%d output=%s", code, out)
			}
			for i, line := range lines {
				want := tc.flag == "1" && i == len(lines)-1
				var fields map[string]json.RawMessage
				if err := json.Unmarshal([]byte(line), &fields); err != nil {
					t.Fatal(err)
				}
				got, present := fields["refresh_projection"]
				if present != want || present && string(got) != "true" {
					t.Fatalf("line %d refresh_projection = %s, want present=%v", i, got, want)
				}
			}
		})
	}
}

func TestQuotaGapRefreshKeepsFreshRowsAndProviderBackoff(t *testing.T) {
	for _, tc := range []struct {
		name, optIn string
		states      [2]string
		requests    int
	}{
		{"saved login gap", "1", [2]string{string(constants.QuotaRequestFailed), string(constants.QuotaCooldown)}, 1},
		{"read-only refresh after an unavailable backend", "", [2]string{string(constants.QuotaCacheReplay), string(constants.QuotaCacheReplay)}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, map[string]string{constants.QuotaRefreshGapsEnv: tc.optIn, constants.QuotaRefreshProjectionEnv: "1"})
			const tool = constants.ToolClaude
			quotaTestAccount(t, app, tool, "main", "")
			quotaTestAccount(t, app, tool, "side", "")
			now := app.Now().UTC()
			clock := now
			updated := make(chan time.Time, 1)
			app.Now = func() time.Time {
				select {
				case clock = <-updated:
				default:
				}
				return clock
			}
			windows := []usagelimit.Window{{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 34, ResetsAt: now.Add(time.Hour)}}
			saveUsageCache(app.Paths.UsageCacheFile(), usageCache{Entries: []usageEntry{
				{Tool: tool, Account: "main", Origin: constants.UsageOriginRemote, ObservedAt: now, Windows: windows},
				{Tool: tool, Account: "side", Origin: constants.UsageOriginRemote, ObservedAt: now.Add(-9 * time.Minute), Windows: windows},
			}})
			history := quotaHistory{SchemaVersion: constants.SchemaVersion, Samples: []quotaHistorySample{{
				Tool: tool, Account: "main", AccountGeneration: accountGeneration(now), ClaudeSource: constants.QuotaHistoryClaudeSaved,
				Sample: usagelimit.Sample{At: now, Window: windows[0]},
			}}}
			if err := commitQuotaHistory(app.quotaHistoryFile(), history); err != nil {
				t.Fatal(err)
			}
			hits := 0
			app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				hits++
				return &http.Response{StatusCode: http.StatusTooManyRequests, Body: io.NopCloser(strings.NewReader(""))}, nil
			})}
			output, writer, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { output.Close(); writer.Close() })
			stdout := os.Stdout
			os.Stdout = writer
			t.Cleanup(func() { os.Stdout = stdout })
			inputRead, inputWrite, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { inputRead.Close(); inputWrite.Close() })
			refresh, stopRefresh, err := startQuotaRefreshInput(inputRead)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(stopRefresh)
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan int, 1)
			go func() {
				done <- runQuotaWatchWithUsage(ctx, app, commonOpts{Format: formatJSON}, make(chan time.Time),
					quotaFlags{includeLocalUsage: true}, refresh)
				close(done)
			}()
			t.Cleanup(func() { cancel(); <-done })
			decoder := json.NewDecoder(output)
			decode := func() quotaSnapshot {
				t.Helper()
				if err := output.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
					t.Fatal(err)
				}
				var report quotaSnapshot
				if err := decoder.Decode(&report); err != nil || len(report.Accounts) != 2 {
					t.Fatalf("invalid watch reply: %+v, error=%v", report, err)
				}
				return report
			}
			if baseline, first := decode(), decode(); baseline.Phase != constants.QuotaPhaseBaseline || first.Accounts[1].State != constants.QuotaCacheReplay {
				t.Fatalf("initial data missed the cache: %+v, %+v", baseline, first)
			}
			file := filepath.Join(app.Paths.GlobalIsolatedHomeDir(tool, "main"), "usage-exact.json")
			writeFile(t, file, fmt.Sprintf(`{"fiveHour":{"usedPercent":34,"resetsAt":%d}}`, now.Add(2*time.Hour).Unix()))
			recorded := now.Add(time.Minute)
			if err := os.Chtimes(file, recorded, recorded); err != nil {
				t.Fatal(err)
			}
			var failing *countingBackend
			ref := account.SecretRef(tool, "main", "auth")
			if tc.optIn == "" {
				failing = &countingBackend{Backend: preparedReadFailure{Backend: testBackend(t, app), key: ref}, gets: map[string]int{}}
				app.backendForTest = failing
			}
			for i, wantSide := range tc.states {
				updated <- now.Add(time.Duration(i+2) * time.Minute)
				if _, err := inputWrite.WriteString("\n"); err != nil {
					t.Fatal(err)
				}
				report := decode()
				if !report.RefreshProjection || report.Accounts[1].State != constants.QuotaWatchState(wantSide) ||
					report.Accounts[0].Usage == nil || report.Accounts[0].Usage.Windows[0].UsedPercent != 34 {
					t.Fatalf("gap refresh missed a reading or changed the fresh row: %+v", report.Accounts)
				}
				if failing != nil {
					failing.mu.Lock()
					reads := failing.gets[ref]
					failing.mu.Unlock()
					if reads != i+1 || report.Accounts[0].Credential != "" {
						t.Fatalf("failed credential lookup was retried or reused across passes: reads=%d, want=%d", reads, i+1)
					}
				}
			}
			if err := inputWrite.Close(); err != nil {
				t.Fatal(err)
			}
			if code := <-done; code != constants.ExitOK || hits != tc.requests {
				t.Fatalf("watch exit=%d, requests=%d; want %d", code, hits, tc.requests)
			}
			stored, err := loadQuotaHistory(app.quotaHistoryFile())
			if err != nil || !slices.Equal(stored.Samples, history.Samples) {
				t.Fatalf("displayed reset and failed request changed saved history: %+v, error=%v", stored, err)
			}
		})
	}
}

func TestQuotaGapRefreshRepairsPartialInactiveReadings(t *testing.T) {
	for _, tc := range []struct {
		name, tool, wantState, source string
		elapsed, cooling              bool
	}{
		{"Codex weekly only", constants.ToolCodex, string(constants.QuotaCacheReplay), "remote", false, false},
		{"Codex short window reset", constants.ToolCodex, string(constants.QuotaSampled), "remote", true, false},
		{"Codex reset during cooldown", constants.ToolCodex, string(constants.QuotaCooldown), "remote", true, true},
		{"Codex direct rollout with short window reset", constants.ToolCodex, string(constants.QuotaSampled), "rollout", false, false},
		{"Codex direct rollout without event time", constants.ToolCodex, string(constants.QuotaSampled), "untimed rollout", false, false},
		{"Codex saved rollout without event time", constants.ToolCodex, string(constants.QuotaSampled), "local cache", false, false},
		{"Claude missing short window", constants.ToolClaude, string(constants.QuotaSampled), "statusline", false, false},
		{"Claude partial local reading with expired capture", constants.ToolClaude, string(constants.QuotaWatchUnavailable), "expired statusline", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(constants.QuotaPastWindowsEnv, "")
			app := testApp(t, nil)
			now := app.Now().UTC()
			quotaTestAccount(t, app, tc.tool, "main", "-main")
			quotaTestAccount(t, app, tc.tool, "side", "-side")
			var reads *countingBackend
			var identityRef string
			if tc.source == "expired statusline" {
				backend := testBackend(t, app)
				dir := app.Paths.AccountDir(tc.tool, "side")
				acc, found, err := account.Load(dir)
				if err != nil || !found {
					t.Fatalf("load fixture: found=%t err=%v", found, err)
				}
				identityRef = account.SecretRef(tc.tool, "side", "oauth_account")
				acc.Artifacts["oauth_account"] = account.Artifact{Kind: "file", SecretRef: identityRef, Present: true}
				if err := account.Save(dir, acc); err != nil {
					t.Fatal(err)
				}
				expired := fmt.Appendf(nil, `{"claudeAiOauth":{"accessToken":%q,"expiresAt":%d}}`, quotaTokenCanary+"-side", now.Add(-time.Hour).UnixMilli())
				if err := backend.Set(t.Context(), acc.Artifacts["auth"].SecretRef, expired); err != nil {
					t.Fatal(err)
				}
				reads = &countingBackend{Backend: backend, gets: map[string]int{}}
				app.backendForTest = reads
			}
			if _, err := app.mutateState(func(st *state.State) { st.Active[tc.tool] = "main" }); err != nil {
				t.Fatal(err)
			}
			week := usagelimit.Window{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 20, ResetsAt: now.Add(24 * time.Hour)}
			main := usageEntry{
				Tool: tc.tool, Account: "main", Origin: constants.UsageOriginRemote,
				ObservedAt: now.Add(-time.Minute), Windows: []usagelimit.Window{week},
			}
			entries := []usageEntry{main}
			rollout := tc.source == "rollout" || tc.source == "untimed rollout"
			if tc.tool == constants.ToolClaude || rollout {
				observed := now.Add(-time.Minute)
				home := app.Paths.GlobalIsolatedHomeDir(tc.tool, "side")
				path := filepath.Join(home, "usage-exact.json")
				payload := fmt.Sprintf(`{"sevenDay":{"usedPercent":20,"resetsAt":%d}}`, week.ResetsAt.Unix())
				if rollout {
					path = filepath.Join(home, "sessions", "rollout-gap.jsonl")
					timestamp, reset := "", now.Add(4*time.Hour)
					if tc.source == "rollout" {
						timestamp, reset = fmt.Sprintf(`"timestamp":%q,`, observed.Format(time.RFC3339)), now
					}
					payload = fmt.Sprintf(`{%s"type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"window_minutes":300,"used_percent":100,"resets_at":%d},"secondary":{"window_minutes":10080,"used_percent":20,"resets_at":%d}}}}`+"\n",
						timestamp, reset.Unix(), week.ResetsAt.Unix())
				}
				writeFile(t, path, payload)
				if err := os.Chtimes(path, observed, observed); err != nil {
					t.Fatal(err)
				}
			} else {
				side := main
				side.Account = "side"
				if tc.source == "local cache" {
					side.Origin = constants.UsageOriginLocal
					side.SourcePath = filepath.Join(app.Paths.GlobalIsolatedHomeDir(tc.tool, "side"), "sessions", "rollout-gap.jsonl")
					side.ModTimeUnix = side.ObservedAt.UnixNano()
				}
				if tc.elapsed {
					side.Windows = append(slices.Clone(side.Windows), usagelimit.Window{
						ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 100, ResetsAt: now,
					})
				}
				if tc.cooling {
					side.ProbedAt = &side.ObservedAt
				}
				entries = append(entries, side)
			}
			saveUsageCache(app.Paths.UsageCacheFile(), usageCache{Entries: entries})
			hits := 0
			app.usageClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				hits++
				if tc.tool == constants.ToolCodex && req.Header.Get("ChatGPT-Account-Id") != quotaIdentityCanary+"-side" ||
					tc.tool == constants.ToolClaude && req.Header.Get("Authorization") != "Bearer "+quotaTokenCanary+"-side" {
					t.Error("gap refresh probed the selected account instead of the inactive one")
				}
				body := quotaResponse(tc.tool, 34, now.Add(4*time.Hour), false)
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			collector := newQuotaCollector(app)
			report, samples, err := collector.collectUsage(t.Context(), true, true, nil)
			if err != nil || len(report.Accounts) != 2 {
				t.Fatalf("gap refresh failed: %+v, %v", report, err)
			}
			row := report.Accounts[1]
			if row.Active == nil || *row.Active || row.Account != "side" || row.State != constants.QuotaWatchState(tc.wantState) || row.Usage == nil {
				t.Fatalf("wrong inactive reading: %+v", row)
			}
			wantHits := 0
			if constants.QuotaWatchState(tc.wantState) == constants.QuotaSampled {
				wantHits = 1
				if row.Usage.Windows[0].ID != constants.UsageWindowFiveHour || row.Usage.Windows[0].UsedPercent != 34 {
					t.Fatalf("short window did not recover: %+v", row.Usage)
				}
			}
			if hits != wantHits || len(samples) != wantHits {
				t.Fatalf("requests=%d samples=%d, want %d", hits, len(samples), wantHits)
			}
			if reads != nil && reads.gets[identityRef] != 0 {
				t.Fatal("quota refresh consulted Claude's identity settings for an expired access token")
			}
		})
	}
}

func TestQuotaSnapshotSavedCredentialText(t *testing.T) {
	now := time.Date(2026, time.June, 11, 1, 20, 0, 0, time.UTC)
	report := quotaSnapshot{ObservedAt: now, Accounts: []quotaAccount{
		{
			Tool: constants.ToolClaude, Account: "main", State: constants.QuotaWatchUnavailable,
			Credential: constants.CredentialExpiring, ReloginBy: now.Add(3 * 24 * time.Hour).Format(time.RFC3339),
		},
		{
			Tool: constants.ToolClaude, Account: "side", State: constants.QuotaRequestFailed,
			Credential: constants.CredentialStale,
		},
		{
			Tool: constants.ToolClaude, Account: "alt", State: constants.QuotaRequestFailed,
			RequestAuthentication: constants.QuotaRequestAuthRejected,
		},
		{
			Tool: constants.ToolClaude, Account: "beta", State: constants.QuotaCredentialChanged,
			RequestAuthentication: constants.QuotaRequestAuthRejected,
			Credential:            constants.CredentialExpiring, ReloginBy: now.Add(3 * 24 * time.Hour).Format(time.RFC3339),
		},
		{
			Tool: constants.ToolCodex, Account: "main", State: constants.QuotaCacheReplay,
			ReloginBy: quotaTokenCanary, Usage: &usageJSON{Windows: []usagelimit.Window{
				{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 25, ResetsAt: now.Add(4 * time.Hour)},
			}},
		},
	}}
	for _, tc := range []struct {
		name     string
		japanese bool
		headers  []string
	}{
		{"English", false, []string{
			"  claude/main: quota unavailable; snapshot auth: 3 day(s) left",
			"  claude/side: request failed; snapshot auth: stale",
			"  claude/alt: authentication rejected during fetch (401)",
			"  claude/beta: credentials changed; authentication rejected during fetch (401); snapshot auth: 3 day(s) left",
			"  codex/main: saved reading; no new observation",
		}},
		{"Japanese", true, []string{
			"  claude/main: 利用枠を確認できません; スナップショットの認証: 残り 3 日",
			"  claude/side: 取得できませんでした; スナップショットの認証: 古い",
			"  claude/alt: 取得時に認証を拒否（401）",
			"  claude/beta: 認証情報の変更を検出; 取得時に認証を拒否（401）; スナップショットの認証: 残り 3 日",
			"  codex/main: 保存済みの値",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.japanese {
				l10ntest.UseJapanese(t)
			}
			_, out := captureStdout(t, func() int { printQuotaSnapshot(report); return 0 })
			want := now.Format(time.RFC3339) + "\n" + strings.Join(tc.headers, "\n") + "\n    5h 25% (4h0m)\n"
			if out != want {
				t.Fatalf("snapshot output = %q, want %q", out, want)
			}
			if strings.Contains(out, quotaTokenCanary) {
				t.Fatal("unknown snapshot deadline leaked")
			}
		})
	}
}

func TestQuotaSnapshotHeadingIdentifiesRetainedReading(t *testing.T) {
	now := time.Date(2026, time.June, 11, 1, 20, 0, 0, time.UTC)
	local := &usageJSON{Source: constants.UsageSourceLocal, Windows: []usagelimit.Window{
		{ID: constants.UsageWindowFiveHour, UsedPercent: 37},
	}}
	cached := &usageJSON{Source: constants.UsageSourceCache, Windows: local.Windows}
	report := quotaSnapshot{ObservedAt: now, Accounts: []quotaAccount{
		{Tool: constants.ToolClaude, Account: "main", State: constants.QuotaWatchUnavailable, Usage: local},
		{Tool: constants.ToolClaude, Account: "side", State: constants.QuotaWatchUnavailable, Usage: cached},
		{
			Tool: constants.ToolClaude, Account: "alt", State: constants.QuotaRequestFailed,
			RequestAuthentication: constants.QuotaRequestAuthRejected, Usage: local,
		},
		{Tool: constants.ToolClaude, Account: "beta", State: constants.QuotaRequestFailed, Usage: cached},
		{
			Tool: constants.ToolClaude, Account: "zeta", State: constants.QuotaCredentialChanged,
			RequestAuthentication: constants.QuotaRequestAuthRejected, Usage: cached,
		},
		{Tool: constants.ToolCodex, Account: "main", State: constants.QuotaWatchUnavailable, Usage: cached, liveFileFailure: quotaLiveFileUnverified},
		{Tool: constants.ToolCodex, Account: "side", State: constants.QuotaWatchUnavailable, Usage: local, liveFileFailure: quotaLiveFileNotSelected},
	}}
	for _, tc := range []struct {
		lang    string
		headers []string
	}{
		{"English", []string{
			"claude/main: local usage reading",
			"claude/side: saved reading; no new observation",
			"claude/alt: authentication rejected during fetch (401); local usage reading",
			"claude/beta: request failed; saved reading; no new observation",
			"claude/zeta: credentials changed; authentication rejected during fetch (401); saved reading; no new observation",
			"codex/main: saved reading; no new observation; Codex file login could not be verified",
			"codex/side: local usage reading; account outside Codex isolated selection",
		}},
		{"Japanese", []string{
			"claude/main: 端末内の利用枠の記録",
			"claude/side: 保存済みの値",
			"claude/alt: 取得時に認証を拒否（401）; 端末内の利用枠の記録",
			"claude/beta: 取得できませんでした; 保存済みの値",
			"claude/zeta: 認証情報の変更を検出; 取得時に認証を拒否（401）; 保存済みの値",
			"codex/main: 保存済みの値; Codex ファイルの認証を確認できず",
			"codex/side: 端末内の利用枠の記録; Codex の独立取得対象外（未選択）",
		}},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			if tc.lang == "Japanese" {
				l10ntest.UseJapanese(t)
			}
			_, out := captureStdout(t, func() int { printQuotaSnapshot(report); return 0 })
			for _, header := range tc.headers {
				if !strings.Contains(out, "  "+header+"\n    5h 37%\n") {
					t.Fatalf("missing heading %q in %q", header, out)
				}
			}
		})
	}
}

func TestQuotaSnapshotForecastPeriodAndResetText(t *testing.T) {
	withLocalTimezone(t, time.FixedZone("JST", 9*60*60))
	now := time.Date(2026, time.June, 11, 12, 0, 0, 0, time.UTC)
	short := usagelimit.Window{ID: constants.UsageWindowFiveHour, UsedPercent: 42, ResetsAt: now.Add(4 * time.Hour)}
	numeric := func(responseAt time.Time, first, middle float64, window usagelimit.Window) usagelimit.Forecast {
		firstWindow, middleWindow := window, window
		firstWindow.UsedPercent, middleWindow.UsedPercent = first, middle
		forecast := usagelimit.Estimate([]usagelimit.Sample{
			{At: responseAt.Add(-20 * time.Minute), Window: firstWindow},
			{At: responseAt.Add(-10 * time.Minute), Window: middleWindow},
			{At: responseAt, Window: window},
		}, responseAt)
		if forecast.State != constants.ForecastNumeric {
			t.Fatalf("fixture must start with a numeric forecast: %+v", forecast)
		}
		return forecast
	}
	elapsed := usagelimit.Window{ID: "window_720", Minutes: 720, UsedPercent: 98, ResetsAt: now.Add(time.Hour)}
	unmatched := short
	unmatched.ID, unmatched.Minutes = "window_540", 540
	report := quotaSnapshot{ObservedAt: now, Accounts: []quotaAccount{{
		Tool: constants.ToolCodex, Account: "main", State: constants.QuotaSampled,
		Usage: &usageJSON{Windows: []usagelimit.Window{
			short,
			{ID: constants.UsageWindowSevenDay, UsedPercent: 100, ResetsAt: now.Add(210 * time.Minute)},
			elapsed,
		}},
		Forecasts: []usagelimit.Forecast{
			numeric(now.Add(-5*time.Minute), 26, 34, short),
			{ID: constants.UsageWindowSevenDay, State: constants.ForecastReached, ResetsAt: now.Add(210 * time.Minute)},
			numeric(now.Add(-5*time.Minute), 78, 88, elapsed),
			{ID: "window_360", Minutes: 360, State: constants.ForecastReached, ResetsAt: now},
			numeric(now.Add(-5*time.Minute), 26, 34, unmatched),
		},
	}, {
		Tool: constants.ToolCodex, Account: "side", State: constants.QuotaSampled,
		Usage: &usageJSON{Windows: []usagelimit.Window{
			{ID: constants.UsageWindowFiveHour, UsedPercent: 28, ResetsAt: now.Add(2 * time.Hour)},
			{ID: constants.UsageWindowSevenDay, UsedPercent: 63, ResetsAt: now.Add(72 * time.Hour)},
		}},
		Forecasts: []usagelimit.Forecast{
			{ID: constants.UsageWindowFiveHour, State: constants.ForecastInsufficientHistory, ResetsAt: now.Add(2 * time.Hour)},
			{ID: constants.UsageWindowSevenDay, State: constants.ForecastFlat, ResetsAt: now.Add(72 * time.Hour)},
		},
	}}}
	for _, tc := range []struct{ name, rows string }{
		{"English", "    5h 42% (4h0m) [at this pace, about 1h7m until the limit] · 7d 100% (3h30m, 2026-06-12 Fri 00:30 +09:00) · 12h 98% (1h0m) [forecast expired. Awaiting next reading]\n" +
			"    6h: at the limit\n" +
			"    9h: at this pace, about 1h7m until the limit\n" +
			"  codex/side: response received\n" +
			"    5h 28% (2h0m) [not enough observations] · 7d 63% (3d0h) [usage is flat]\n"},
		{"Japanese", "    5h 42% (4h0m) [このペースで上限まで約1h7m] · 7d 100% (3h30m, 2026-06-12 金 00:30 +09:00) · 12h 98% (1h0m) [予測の有効時間を経過。次の取得待ち]\n" +
			"    6h: 上限に達しています\n" +
			"    9h: このペースで上限まで約1h7m\n" +
			"  codex/side: 取得しました\n" +
			"    5h 28% (2h0m) [予測に必要な記録がありません] · 7d 63% (3d0h) [使用率に変化がありません]\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "Japanese" {
				l10ntest.UseJapanese(t)
			}
			_, out := captureStdout(t, func() int { printQuotaSnapshot(report); return 0 })
			if !strings.HasSuffix(out, tc.rows) {
				t.Fatalf("forecast output = %q, want suffix %q", out, tc.rows)
			}
		})
	}
}

func TestLocalQuotaSnapshotAddsDatesOnlyForReachedKnownResets(t *testing.T) {
	withLocalTimezone(t, time.FixedZone("JST", 9*60*60))
	now := time.Date(2026, time.June, 11, 12, 0, 0, 0, time.UTC)
	report := quotaSnapshot{ObservedAt: now, Accounts: []quotaAccount{{
		Tool: constants.ToolCodex, Account: "main", State: constants.QuotaWatchUnavailable,
		Usage: &usageJSON{Source: constants.UsageSourceLocal, Windows: []usagelimit.Window{
			{ID: constants.UsageWindowFiveHour, UsedPercent: 100, ResetsAt: now.Add(2*time.Hour + 13*time.Minute)},
			{ID: constants.UsageWindowSevenDay, UsedPercent: 100, ResetsAt: now.Add(76 * time.Hour)},
			{ID: "window_360", Minutes: 360, UsedPercent: 100},
			{ID: "window_720", Minutes: 720, UsedPercent: 99.8, ResetsAt: now.Add(time.Hour)},
		}},
	}}}
	for _, tc := range []struct{ name, usage string }{
		{"English", "5h 100% (2h13m, 2026-06-11 Thu 23:13 +09:00) · 7d 100% (3d4h, 2026-06-15 Mon 01:00 +09:00)"},
		{"Japanese", "5h 100% (2h13m, 2026-06-11 木 23:13 +09:00) · 7d 100% (3d4h, 2026-06-15 月 01:00 +09:00)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "Japanese" {
				l10ntest.UseJapanese(t)
			}
			_, out := captureStdout(t, func() int { printQuotaSnapshot(report); return 0 })
			want := "\n    " + tc.usage + " · 6h 100% · 12h <100% (1h0m)\n"
			if !strings.HasSuffix(out, want) {
				t.Fatalf("local snapshot = %q, want suffix %q", out, want)
			}
		})
	}
}

func TestQuotaSnapshotShowsRecordedCapDatesWithoutMatchingForecast(t *testing.T) {
	withLocalTimezone(t, time.FixedZone("JST", 9*60*60))
	now := time.Date(2026, time.June, 11, 12, 0, 0, 0, time.UTC)
	short, long := now.Add(2*time.Hour+13*time.Minute), now.Add(76*time.Hour)
	report := quotaSnapshot{ObservedAt: now, Accounts: []quotaAccount{{
		Tool: constants.ToolCodex, Account: "main", State: constants.QuotaCacheReplay,
		Usage: &usageJSON{Source: constants.UsageSourceCache, Windows: []usagelimit.Window{
			{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 100, ResetsAt: short},
			{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 100, ResetsAt: long},
		}},
	}}}
	const usage = "    5h 100% (2h13m, 2026-06-11 Thu 23:13 +09:00) · 7d 100% (3d4h, 2026-06-15 Mon 01:00 +09:00)\n"
	for _, tc := range []struct {
		name      string
		forecasts []usagelimit.Forecast
		want      string
	}{
		{"cache replay", nil, usage},
		{
			"reached after reset changed",
			[]usagelimit.Forecast{{ID: constants.UsageWindowSevenDay, Minutes: 10080, State: constants.ForecastResetContinuityUnknown, ResetsAt: long}},
			strings.TrimSuffix(usage, "\n") + " [reset continuity unknown]\n",
		},
		{
			"reached forecast for weekly",
			[]usagelimit.Forecast{{ID: constants.UsageWindowSevenDay, Minutes: 10080, State: constants.ForecastReached, ResetsAt: long}},
			usage,
		},
		{
			"reached forecast has different reset",
			[]usagelimit.Forecast{{ID: constants.UsageWindowSevenDay, Minutes: 10080, State: constants.ForecastReached, ResetsAt: short}},
			usage + "    7d: at the limit. Resets in 2h13m (2026-06-11 Thu 23:13 +09:00)\n",
		},
		{
			"same label and reset for a different window ID",
			[]usagelimit.Forecast{{ID: "window_300", Minutes: 300, State: constants.ForecastReached, ResetsAt: short}},
			usage + "    5h: at the limit. Resets in 2h13m (2026-06-11 Thu 23:13 +09:00)\n",
		},
		{
			"same ID and reset with a different window length",
			[]usagelimit.Forecast{{ID: constants.UsageWindowFiveHour, Minutes: 360, State: constants.ForecastReached, ResetsAt: short}},
			usage + "    5h: at the limit. Resets in 2h13m (2026-06-11 Thu 23:13 +09:00)\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report.Accounts[0].Forecasts = tc.forecasts
			_, out := captureStdout(t, func() int { printQuotaSnapshot(report); return 0 })
			if !strings.HasSuffix(out, tc.want) {
				t.Fatalf("snapshot = %q, want suffix %q", out, tc.want)
			}
		})
	}
}

func TestQuotaClearDryRun(t *testing.T) {
	savedTransport := http.DefaultTransport
	http.DefaultTransport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("clear dry-run made a network request")
		return nil, nil
	})
	t.Cleanup(func() { http.DefaultTransport = savedTransport })
	for _, storage := range []string{"absent", "present", "busy"} {
		for _, tc := range []struct {
			name string
			args []string
			json bool
			ja   bool
		}{
			{"preview", []string{"clear", "--dry-run"}, false, false},
			{"confirmed-preview", []string{"clear", "--yes", "--dry-run"}, false, false},
			{"json-preview", []string{"clear", "--dry-run", "--json"}, true, false},
			{"japanese-preview", []string{"clear", "--dry-run"}, false, true},
			{"japanese-json-preview", []string{"clear", "--yes", "--dry-run", "--json"}, true, true},
		} {
			t.Run(storage+"/"+tc.name, func(t *testing.T) {
				app := testApp(t, nil)
				isolateProcessEnv(t, app)
				if tc.ja {
					l10ntest.UseJapanese(t)
				}
				contents := quotaTokenCanary + quotaIdentityCanary + app.Env.Home
				writeFile(t, app.Paths.UsageCacheFile(), contents)
				if storage != "absent" {
					// Deletion previews need no history payload, including malformed data.
					writeFile(t, app.quotaHistoryFile(), contents)
				}
				if storage == "busy" {
					l, err := app.acquireNamedLock("quota-history", quotaBusy)
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(l.Release)
				}
				code, out := captureStdout(t, func() int { return cmdQuota(t.Context(), tc.args, testNewApp) })
				if code != constants.ExitOK {
					t.Fatalf("args=%v code=%d output=%s", tc.args, code, out)
				}
				if tc.json {
					if report := decodeReport[quotaClearReport](t, out, "quota_history_clear_report"); !report.DryRun {
						t.Fatalf("invalid preview JSON: %s", out)
					}
				} else {
					want := "Would clear quota history\n"
					if tc.ja {
						want = "利用枠の記録を削除する予定です\n"
					}
					if out != want {
						t.Fatalf("preview=%q want=%q", out, want)
					}
				}
				for _, path := range []string{app.quotaHistoryFile(), app.Paths.UsageCacheFile()} {
					data, err := os.ReadFile(path)
					if storage == "absent" && path == app.quotaHistoryFile() {
						if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
							t.Fatalf("preview created quota directory: %v", err)
						}
					} else if err != nil || string(data) != contents {
						t.Fatalf("preview changed existing data: %v", err)
					}
				}
				if storage != "busy" {
					if _, err := os.Stat(app.Paths.LocksDir()); !os.IsNotExist(err) {
						t.Fatalf("preview created locks: %v", err)
					}
				} else {
					l, err := app.acquireNamedLock("quota-history", quotaBusy)
					if l != nil {
						l.Release()
					}
					if exitOf(err) != constants.ExitLockBusy {
						t.Fatalf("preview disturbed the writer lock: %v", err)
					}
				}
			})
		}
	}
}

func TestQuotaClearDryRunRejectsSymlinkDirectory(t *testing.T) {
	app := testApp(t, nil)
	isolateProcessEnv(t, app)
	target := t.TempDir()
	contents := quotaTokenCanary + quotaIdentityCanary
	writeFile(t, filepath.Join(target, "history.json"), contents)
	if err := os.MkdirAll(app.Paths.StateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Dir(app.quotaHistoryFile())); err != nil {
		t.Fatal(err)
	}
	code, out := captureStdout(t, func() int {
		return cmdQuota(t.Context(), []string{"clear", "--dry-run", "--json"}, testNewApp)
	})
	failure := decodeReport[errorReport](t, out, "error_report")
	if code != constants.ExitError || failure.Message != "cannot clear quota history" || strings.Contains(out, contents) || strings.Contains(out, target) {
		t.Fatalf("unsafe preview response: %d %s", code, out)
	}
	data, err := os.ReadFile(filepath.Join(target, "history.json"))
	if err != nil || string(data) != contents {
		t.Fatalf("preview changed symlink target: %v", err)
	}
	if _, err := os.Stat(app.Paths.LocksDir()); !os.IsNotExist(err) {
		t.Fatalf("unsafe preview created locks: %v", err)
	}
}

func TestQuotaSelectionMetadataIsFreshAndStreamOnly(t *testing.T) {
	app := testApp(t, nil)
	quotaTestAccount(t, app, constants.ToolClaude, "main", "")
	quotaTestAccount(t, app, constants.ToolClaude, "side", "")
	collector := newQuotaCollector(app)
	for _, tc := range []struct {
		name, active, isolated string
		corrupt                bool
	}{
		{"missing-state-is-known-empty", "", "", false},
		{"shared-main-isolated-side", "main", "side", false},
		{"shared-side", "side", "", false},
		{"unreadable-selection", "", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.corrupt {
				writeFile(t, app.Paths.StateFile(), quotaIdentityCanary)
			} else {
				st := state.New()
				if tc.active != "" {
					st.Active[constants.ToolClaude] = tc.active
				}
				if tc.isolated != "" {
					st.Synced = map[string]string{constants.ToolClaude: tc.isolated}
				}
				if tc.name != "missing-state-is-known-empty" {
					if err := state.Save(app.Paths.StateFile(), st); err != nil {
						t.Fatal(err)
					}
				}
			}
			report, samples, err := collector.tick(t.Context())
			if err != nil || len(samples) != 0 || len(report.Accounts) != 2 || report.Accounts[0].Account != "main" || report.Accounts[1].Account != "side" {
				t.Fatalf("selection changed inventory: %+v %v", report, err)
			}
			encoded, _ := json.Marshal(report)
			if tc.corrupt {
				if report.SelectionState != constants.QuotaSelectionUnknown || report.GlobalIsolated != nil || report.Accounts[0].Active != nil || report.Accounts[1].Active != nil || strings.Contains(string(encoded), `"active"`) || strings.Contains(string(encoded), `"global_isolated"`) || strings.Contains(string(encoded), quotaIdentityCanary) {
					t.Fatalf("unknown selection became a false choice: %s", encoded)
				}
			} else {
				if report.SelectionState != constants.QuotaSelectionKnown || report.GlobalIsolated == nil {
					t.Fatalf("known selection omitted: %s", encoded)
				}
				for _, row := range report.Accounts {
					if row.Active == nil || *row.Active != (row.Account == tc.active) {
						t.Fatalf("wrong shared selection: %s", encoded)
					}
				}
				wantIsolated := 0
				if tc.isolated != "" {
					wantIsolated = 1
				}
				if len(*report.GlobalIsolated) != wantIsolated {
					t.Fatalf("wrong isolated selection: %s", encoded)
				}
				if wantIsolated == 1 && (*report.GlobalIsolated)[0].Account != tc.isolated {
					t.Fatalf("wrong isolated account: %s", encoded)
				}
				if wantIsolated == 0 && !strings.Contains(string(encoded), `"global_isolated":[]`) {
					t.Fatalf("empty selection is not []: %s", encoded)
				}
			}
		})
	}
}

func TestQuotaCollectorRefreshRetainsOnlyLiveScheduledEvidence(t *testing.T) {
	for _, change := range []string{
		"recapture at next nanosecond", "same-generation credential rotation",
		"rotation after retained evidence aged out", "conflicting local reading", "elapsed local reset", "later failed probe", "age limit",
	} {
		t.Run(change, func(t *testing.T) {
			chdirTemp(t)
			app := testApp(t, map[string]string{constants.QuotaForecastTrendEnv: "1"})
			const tool, name = constants.ToolClaude, "main"
			start := app.Now().Add(123 * time.Nanosecond)
			accountDir := app.Paths.AccountDir(tool, name)
			app.Now = func() time.Time { return start }
			quotaTestAccount(t, app, tool, name, "")
			acc, ok, err := account.Load(accountDir)
			if err != nil || !ok || !acc.CapturedAt.Equal(start) {
				t.Fatalf("fixture account: found=%v captured=%v err=%v", ok, acc.CapturedAt, err)
			}
			st := state.New()
			st.Active[tool] = name
			if err := state.Save(app.Paths.StateFile(), st); err != nil {
				t.Fatal(err)
			}
			reset := start.Truncate(time.Second).Add(21 * time.Minute)
			weeklyReset := start.Truncate(time.Second).Add(6 * time.Hour)
			clock := start
			clockChanges := make(chan time.Time, 1)
			app.Now = func() time.Time {
				select {
				case clock = <-clockChanges:
				default:
				}
				clock = clock.Add(11 * time.Nanosecond)
				return clock
			}
			hits := 0
			app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				hits++
				body := fmt.Sprintf(`{"five_hour":{"utilization":%d,"resets_at":%q},"seven_day":{"utilization":%d,"resets_at":%q}}`,
					1+(hits-1)*49, reset.Format(time.RFC3339), hits*10, weeklyReset.Format(time.RFC3339))
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}

			inputRead, inputWrite, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer inputRead.Close()
			defer inputWrite.Close()
			input, stopInput, err := startQuotaRefreshInput(inputRead)
			if err != nil {
				t.Fatal(err)
			}
			defer stopInput()
			outputRead, outputWrite, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer outputRead.Close()
			defer outputWrite.Close()
			oldOutput := os.Stdout
			os.Stdout = outputWrite
			defer func() { os.Stdout = oldOutput }()
			if err := outputRead.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			ticks := make(chan time.Time, 1)
			done := make(chan int, 1)
			go func() {
				done <- runQuotaWatchWithUsage(ctx, app, commonOpts{Format: formatJSON}, ticks, quotaFlags{includeLocalUsage: true}, input)
			}()
			defer func() {
				cancel()
				if done != nil {
					<-done
				}
			}()
			decoder := json.NewDecoder(outputRead)
			snapshot := func() (quotaSnapshot, quotaAccount) {
				t.Helper()
				var report quotaSnapshot
				if err := decoder.Decode(&report); err != nil || len(report.Accounts) != 1 {
					t.Fatalf("decode watch snapshot: %+v %v", report, err)
				}
				wire, err := json.Marshal(report)
				if err != nil || strings.Contains(string(wire), quotaTokenCanary) || strings.Contains(string(wire), quotaIdentityCanary) {
					t.Fatal("snapshot leaked scope material or could not be encoded")
				}
				return report, report.Accounts[0]
			}
			refresh := func(at time.Time) (quotaSnapshot, quotaAccount) {
				t.Helper()
				clockChanges <- at
				if _, err := inputWrite.WriteString("ignored bytes\n"); err != nil {
					t.Fatal(err)
				}
				return snapshot()
			}

			baseline, row := snapshot()
			if baseline.Phase != constants.QuotaPhaseBaseline || row.State != constants.QuotaPending || row.SampledSnapshotAt != "" {
				t.Fatalf("initial baseline: %+v %+v", baseline, row)
			}
			sampledReport, sampled := snapshot()
			if len(sampled.Forecasts) != 2 || sampled.Forecasts[0].Trend != nil || sampled.Forecasts[1].Trend != nil {
				t.Fatalf("first response should not supply a trend: %+v", sampled.Forecasts)
			}
			for i := 1; i <= 2; i++ {
				at := start.Add(time.Duration(i)*usageReadingTTL + time.Second)
				clockChanges <- at
				ticks <- at
				sampledReport, sampled = snapshot()
			}
			if sampled.State != constants.QuotaSampled || len(sampled.Forecasts) != 2 || sampled.Usage == nil ||
				sampled.SampledSnapshotAt != "" || sampled.Forecasts[0].State != constants.ForecastNumeric || sampled.Forecasts[1].State != constants.ForecastNumeric {
				t.Fatalf("expected a sampled complete row with two numeric forecasts: %+v", sampled)
			}
			if sampled.Usage.Observation == nil || sampled.Usage.Observation.At == sampledReport.ObservedAt.Format(time.RFC3339Nano) {
				t.Fatalf("fixture needs distinct remote and snapshot timestamps: %+v", sampled)
			}
			for i, f := range sampled.Forecasts {
				if len(f.Trend) != 3 || f.Trend[2].ObservedAt.Format(time.RFC3339Nano) != sampled.Usage.Observation.At ||
					f.Trend[2].UsedPercent != sampled.Usage.Windows[i].UsedPercent {
					t.Fatalf("forecast did not include the latest response at its original timestamp: %+v", f)
				}
			}
			cachePath, historyPath := app.Paths.UsageCacheFile(), app.quotaHistoryFile()
			cacheBefore, historyBefore := readFile(t, cachePath), readFile(t, historyPath)
			cacheInfo, err := os.Stat(cachePath)
			if err != nil {
				t.Fatal(err)
			}
			historyInfo, err := os.Stat(historyPath)
			if err != nil {
				t.Fatal(err)
			}
			assertUnwritten := func(path, want string, info os.FileInfo) {
				t.Helper()
				after, err := os.Stat(path)
				if err != nil || !os.SameFile(after, info) || !after.ModTime().Equal(info.ModTime()) || readFile(t, path) != want {
					t.Fatalf("requested projection wrote %s: %v", filepath.Base(path), err)
				}
			}

			st.Active[tool] = "side"
			if err := state.Save(app.Paths.StateFile(), st); err != nil {
				t.Fatal(err)
			}
			be, err := app.secretBackend()
			if err != nil {
				t.Fatal(err)
			}
			expiresAt := start.Add(2 * time.Hour)
			payload := fmt.Sprintf(`{"claudeAiOauth":{"accessToken":%q,"expiresAt":%d}}`, quotaTokenCanary, expiresAt.UnixMilli())
			if err := be.Set(ctx, acc.Artifacts["auth"].SecretRef, []byte(payload)); err != nil {
				t.Fatal(err)
			}
			observed, retained := refresh(sampledReport.ObservedAt.Add(time.Second))
			gotForecasts, _ := json.Marshal(retained.Forecasts)
			wantForecasts, _ := json.Marshal(sampled.Forecasts)
			if observed.Phase != constants.QuotaPhaseComplete || !observed.ObservedAt.After(sampledReport.ObservedAt) ||
				retained.State != constants.QuotaSampled || retained.Active == nil || *retained.Active ||
				sampled.Credential != constants.CredentialOK || retained.Credential != constants.CredentialExpiring ||
				retained.ReloginBy != expiresAt.Format(time.RFC3339) ||
				retained.SampledSnapshotAt != sampledReport.ObservedAt.Format(time.RFC3339Nano) ||
				retained.Usage == nil || retained.Usage.Observation == nil || *retained.Usage.Observation != *sampled.Usage.Observation ||
				retained.Usage.ObservedAt != sampled.Usage.ObservedAt || string(gotForecasts) != string(wantForecasts) {
				t.Fatalf("refresh should preserve evidence and project current selection: %v %+v forecasts=%s", observed.ObservedAt, retained, gotForecasts)
			}
			_, retained = refresh(reset)
			if retained.SampledSnapshotAt == "" || retained.Usage == nil || len(retained.Usage.Windows) != 1 ||
				retained.Usage.Windows[0].ID != constants.UsageWindowSevenDay || len(retained.Forecasts) != 1 || retained.Forecasts[0].State != constants.ForecastNumeric {
				t.Fatalf("reset boundary should leave the independent future window: %+v", retained)
			}
			assertUnwritten(cachePath, cacheBefore, cacheInfo)
			assertUnwritten(historyPath, historyBefore, historyInfo)

			at := reset.Add(time.Minute)
			agedOut := change == "rotation after retained evidence aged out"
			rotated := change == "same-generation credential rotation" || agedOut
			if agedOut {
				at = sampledReport.ObservedAt.Add(15 * time.Minute)
				_, expired := refresh(at)
				if expired.SampledSnapshotAt != "" || len(expired.Forecasts) != 0 {
					t.Fatalf("expired evidence remained visible before rotation: %+v", expired)
				}
				at = at.Add(time.Second)
			}
			switch change {
			case "recapture at next nanosecond":
				acc.CapturedAt = start.Add(time.Nanosecond)
				if err := account.Save(accountDir, acc); err != nil {
					t.Fatal(err)
				}
			case "same-generation credential rotation", "rotation after retained evidence aged out":
				payload := `{"claudeAiOauth":{"accessToken":"` + quotaTokenCanary + `-new","expiresAt":1800000000000}}`
				if err := be.Set(ctx, acc.Artifacts["auth"].SecretRef, []byte(payload)); err != nil {
					t.Fatal(err)
				}
			case "conflicting local reading", "elapsed local reset":
				st.Active[tool] = name
				if err := state.Save(app.Paths.StateFile(), st); err != nil {
					t.Fatal(err)
				}
				path := filepath.Join(app.Paths.GlobalIsolatedHomeDir(tool, name), "usage-exact.json")
				localReset := weeklyReset
				if change == "elapsed local reset" {
					localReset = at.Add(-time.Second)
				}
				writeFile(t, path, fmt.Sprintf(`{"sevenDay":{"usedPercent":90,"resetsAt":%d}}`, localReset.Unix()))
				if err := os.Chtimes(path, at, at); err != nil {
					t.Fatal(err)
				}
			case "later failed probe":
				cache, _ := loadUsageCache(cachePath)
				entry, _ := cache.byAccount(tool, name)
				entry.ProbedAt = &at
				cache.upsert(entry)
				saveUsageCache(cachePath, cache)
			case "age limit":
				at = sampledReport.ObservedAt.Add(15 * time.Minute)
			}
			_, fallback := refresh(at)
			if fallback.SampledSnapshotAt != "" || len(fallback.Forecasts) != 0 || fallback.State == constants.QuotaSampled ||
				(fallback.Usage != nil && fallback.Usage.Observation.Delivery == constants.UsageDeliveryRemoteResponse) {
				t.Fatalf("unsafe evidence retained: %+v", fallback)
			}
			if change == "later failed probe" {
				writeFile(t, cachePath, cacheBefore)
			}
			if rotated {
				if err := be.Set(ctx, acc.Artifacts["auth"].SecretRef, []byte(payload)); err != nil {
					t.Fatal(err)
				}
			}
			_, fallback = refresh(at.Add(time.Second))
			if fallback.SampledSnapshotAt != "" || len(fallback.Forecasts) != 0 {
				t.Fatalf("invalidated evidence revived: %+v", fallback)
			}
			assertUnwritten(historyPath, historyBefore, historyInfo)
			if change != "later failed probe" {
				assertUnwritten(cachePath, cacheBefore, cacheInfo)
			}
			wantHits := 3
			if agedOut {
				// An intervening scheduled inventory without a request drops the
				// live series. Recovering this key must still honor the barrier.
				ref := acc.Artifacts["auth"].SecretRef
				if err := be.Delete(ctx, ref); err != nil {
					t.Fatal(err)
				}
				missingAt := start.Add(38 * time.Minute)
				clockChanges <- missingAt
				ticks <- missingAt
				_, missing := snapshot()
				if missing.State == constants.QuotaSampled {
					t.Fatalf("missing request produced a sample: %+v", missing)
				}
				if err := be.Set(ctx, ref, []byte(payload)); err != nil {
					t.Fatal(err)
				}
			}
			if rotated {
				wantHits++
				nextTick := start.Add(3*usageReadingTTL + 2*time.Second)
				if agedOut {
					nextTick = start.Add(39 * time.Minute)
				}
				clockChanges <- nextTick
				ticks <- nextTick
				_, restarted := snapshot()
				if restarted.State != constants.QuotaSampled || len(restarted.Forecasts) != 1 ||
					restarted.Forecasts[0].State != constants.ForecastInsufficientHistory || restarted.Forecasts[0].Trend != nil {
					t.Fatalf("scheduled sampling bridged a scope change already observed on LF: %+v, forecasts=%+v", restarted, restarted.Forecasts)
				}
			}
			if err := inputWrite.Close(); err != nil {
				t.Fatal(err)
			}
			code := <-done
			done = nil
			if code != constants.ExitOK || hits != wantHits {
				t.Fatalf("closing input should exit after exactly %d scheduled provider probes: code=%d hits=%d", wantHits, code, hits)
			}
		})
	}
}

func TestRetainedQuotaProjectionCrossingResetKeepsIndependentForecast(t *testing.T) {
	reset := time.Date(2026, 11, 22, 1, 0, 0, 0, time.UTC)
	responseAt := reset.Add(-time.Minute)
	short := usagelimit.Window{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 80, ResetsAt: reset}
	weekly := usagelimit.Window{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 70, ResetsAt: reset.AddDate(0, 0, 1)}
	shortETA, weeklyETA := int64(30), int64(1800)
	weeklyForecast := usagelimit.Forecast{ID: weekly.ID, Minutes: weekly.Minutes, State: constants.ForecastNumeric, Basis: constants.UsageTimeBasisClientResponse, SecondsToLimit: &weeklyETA, ResetsAt: weekly.ResetsAt}
	sampled := quotaSampledRow{
		responseAt: responseAt, snapshotAt: responseAt.Add(time.Second),
		usage: usageJSON{Windows: []usagelimit.Window{short, weekly}},
		forecasts: []usagelimit.Forecast{
			{ID: short.ID, Minutes: short.Minutes, State: constants.ForecastNumeric, Basis: constants.UsageTimeBasisClientResponse, SecondsToLimit: &shortETA, ResetsAt: short.ResetsAt},
			weeklyForecast,
		},
	}
	t.Run("independent weekly forecast survives", func(t *testing.T) {
		// Both windows are eligible at read time, before the short reset.
		view := usageView{ObservedAt: reset.Add(-time.Second), Windows: []usagelimit.Window{short, weekly}}
		prior := sampled
		var row quotaAccount
		if !prior.project(&row, view, usageEntry{}, reset) || row.Usage == nil ||
			len(row.Usage.Windows) != 1 || row.Usage.Windows[0] != weekly ||
			len(row.Forecasts) != 1 || !reflect.DeepEqual(row.Forecasts[0], weeklyForecast) {
			t.Fatalf("refresh crossing a short reset lost the independent weekly forecast: %+v", row)
		}
	})
	t.Run("different weekly reset invalidates old forecast", func(t *testing.T) {
		newWeekly := weekly
		newWeekly.ResetsAt = reset
		view := usageView{ObservedAt: reset.Add(-time.Second), Windows: []usagelimit.Window{short, newWeekly}}
		prior := sampled
		var row quotaAccount
		if prior.project(&row, view, usageEntry{}, reset) {
			t.Fatalf("refresh kept the weekly forecast after observing a different reset: %+v", row)
		}
	})
	t.Run("Claude's recorded zero with no reset survives a cached projection", func(t *testing.T) {
		undated := short
		undated.UsedPercent, undated.ResetsAt = 0, time.Time{}
		for _, mode := range []string{"cached", "reconciled", "unconfirmed"} {
			prior := sampled
			prior.usage.Windows = []usagelimit.Window{undated, weekly}
			view := usageView{Source: constants.UsageSourceCache, ObservedAt: responseAt.Add(-time.Second), Windows: []usagelimit.Window{weekly}}
			want := []usagelimit.Window{weekly}
			if mode != "unconfirmed" {
				want = []usagelimit.Window{undated, weekly}
				view.Windows = want
				if mode == "reconciled" {
					view = usageView{
						Source: constants.UsageSourceLocal, ObservedAt: view.ObservedAt, Windows: []usagelimit.Window{weekly},
						claudeDisplay: &claudeQuotaDisplay{reading: view, replay: true},
					}
				}
			}
			row := quotaAccount{Tool: constants.ToolClaude, Account: "side"}
			if !prior.project(&row, view, usageEntry{}, reset) || row.Usage == nil || !slices.Equal(row.Usage.Windows, want) ||
				len(row.Forecasts) != 1 || !reflect.DeepEqual(row.Forecasts[0], weeklyForecast) {
				t.Fatalf("%s: cached projection lost the displayed windows or forecast: %+v", mode, row)
			}
		}
	})
}

func TestQuotaRefreshIgnoresSharedFileCachedUnderAnotherAccount(t *testing.T) {
	chdirTemp(t)
	app := testApp(t, nil)
	const tool = constants.ToolClaude
	start := app.Now()
	clock := start
	app.Now = func() time.Time { return clock }
	quotaTestAccount(t, app, tool, "main", "")
	quotaTestAccount(t, app, tool, "side", "-side")
	path := filepath.Join(app.Env.Home, ".claude", "usage-exact.json")
	writeFile(t, path, fmt.Sprintf(`{"fiveHour":{"usedPercent":77,"resetsAt":%d}}`, start.Add(time.Hour).Unix()))
	mtime := start.Add(-time.Minute)
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	st := state.New()
	st.Active[tool] = "main"
	if err := state.Save(app.Paths.StateFile(), st); err != nil {
		t.Fatal(err)
	}
	calls := 0
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		calls++
		body := quotaResponse(tool, float64(calls*10), start.Add(3*time.Hour), false)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	collector := newQuotaCollector(app)
	collector.owners = new(sharedUsageOwners)
	collector.retained = map[toolAccount]quotaSampledRow{}
	ctx := t.Context()
	for i := range 3 {
		clock = start.Add(time.Duration(i) * usageReadingTTL)
		if _, _, err := collector.tickWithUsage(ctx, true, nil); err != nil {
			t.Fatal(err)
		}
	}
	clock = clock.Add(time.Minute)
	st.Active[tool] = "side"
	if err := state.Save(app.Paths.StateFile(), st); err != nil {
		t.Fatal(err)
	}
	accounts, err := account.List(app.Paths.AccountsDir())
	if err != nil {
		t.Fatal(err)
	}
	// An independent listing reads the unchanged file under the new selection.
	app.accountUsages(ctx, accounts, st)
	cache, _ := loadUsageCache(app.Paths.UsageCacheFile())
	entry, ok := cache.byAccount(tool, "side")
	if !ok || entry.SourcePath != path {
		t.Fatalf("fixture lacks the duplicate file cache entry: %+v", entry)
	}
	report, err := app.projectQuotaSnapshot(ctx, collector.owners, collector)
	if err != nil || len(report.Accounts) != 2 || report.Accounts[1].Account != "side" || calls != 6 {
		t.Fatalf("refresh inventory or provider calls: %+v calls=%d err=%v", report, calls, err)
	}
	row := report.Accounts[1]
	if row.SampledSnapshotAt == "" || len(row.Forecasts) != 1 || row.Forecasts[0].State != constants.ForecastNumeric {
		t.Fatalf("unattributed shared file invalidated the side account forecast: %+v", row)
	}
}

func TestQuotaProviderWatchKeepsCodexDisplayAndCacheAssignments(t *testing.T) {
	chdirTemp(t)
	app := testApp(t, nil)
	_, st := seedVetoCodex(t, app, vetoMainID, vetoMainID)
	st.Active[constants.ToolCodex] = "main"
	if err := state.Save(app.Paths.StateFile(), st); err != nil {
		t.Fatal(err)
	}
	path := writeRollout(t, sharedCodexHome(app), vetoMainID)
	initial := app.Now().Add(-2 * time.Minute)
	if err := os.Chtimes(path, initial, initial); err != nil {
		t.Fatal(err)
	}
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("fixture attempted a provider request")
		return nil, nil
	})}
	collector := newQuotaCollector(app)
	collector.owners = new(sharedUsageOwners)
	checkDisplay := func(report quotaSnapshot, active string) {
		t.Helper()
		if len(report.Accounts) != 2 {
			t.Fatalf("account rows = %d, want 2", len(report.Accounts))
		}
		for _, row := range report.Accounts {
			if row.Active == nil || *row.Active != (row.Account == active) || len(row.Forecasts) != 0 {
				t.Errorf("unexpected account state during %s: %+v", report.Phase, row)
			}
			if row.Account == "main" {
				if row.Usage == nil || row.Usage.Source != constants.UsageSourceLocal ||
					usagelimit.Format(row.Usage.Windows) != "5h 42% · 7d 7%" {
					t.Errorf("main usage during %s = %+v", report.Phase, row.Usage)
				}
			} else if row.Usage != nil {
				t.Errorf("unexpected %s usage during %s: %+v", row.Account, report.Phase, row.Usage)
			}
		}
	}
	tick := func(active string, baseline func(quotaSnapshot) error) {
		t.Helper()
		report, samples, err := collector.tickWithUsage(t.Context(), true, baseline)
		if err != nil {
			t.Fatal(err)
		}
		if len(samples) != 0 {
			t.Fatalf("local display supplied forecast samples: %+v", samples)
		}
		checkDisplay(report, active)
	}
	tick("main", func(report quotaSnapshot) error {
		checkDisplay(report, "main")
		return nil
	})
	st.Active[constants.ToolCodex] = "side"
	if err := state.Save(app.Paths.StateFile(), st); err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, readFile(t, path)+`{"type":"response_item"}`+"\n")
	appended := initial.Add(time.Minute)
	if err := os.Chtimes(path, appended, appended); err != nil {
		t.Fatal(err)
	}
	const history = "history stays untouched on refresh"
	writeFile(t, app.quotaHistoryFile(), history)
	refresh := func(active string) {
		t.Helper()
		cache := readFile(t, app.Paths.UsageCacheFile())
		report, err := app.projectQuotaSnapshot(t.Context(), collector.owners, collector)
		if err != nil {
			t.Fatal(err)
		}
		checkDisplay(report, active)
		if readFile(t, app.Paths.UsageCacheFile()) != cache || readFile(t, app.quotaHistoryFile()) != history {
			t.Fatal("refresh changed the cache or history")
		}
	}
	refresh("side")
	// The refresh advances the cache's legacy owner for this file version.
	// The scheduled tick must retain that owner even after selection changes again.
	st.Active[constants.ToolCodex] = "main"
	if err := state.Save(app.Paths.StateFile(), st); err != nil {
		t.Fatal(err)
	}
	tick("main", nil)
	cache, readable := loadUsageCache(app.Paths.UsageCacheFile())
	if !readable {
		t.Fatal("provider watch wrote an unreadable usage cache")
	}
	entry, ok := cache.byAccount(constants.ToolCodex, "side")
	if !ok || entry.SourcePath != path || entry.ModTimeUnix != appended.UnixNano() {
		t.Fatal("provider watch did not preserve its existing local cache assignment")
	}
	refresh("main")
}

func TestQuotaProjectionScopeBreakPreventsHistoryReseed(t *testing.T) {
	for _, change := range []string{
		"rotated credential", "missing credential", "removed account", "missing at scheduled tick",
		"missing on first refresh", "missing on first scheduled tick",
	} {
		t.Run(change, func(t *testing.T) { checkQuotaProjectionScopeBreak(t, change) })
	}
}

func checkQuotaProjectionScopeBreak(t *testing.T, change string) {
	t.Helper()
	chdirTemp(t)
	app := testApp(t, nil)
	const tool, name = constants.ToolClaude, "main"
	start := app.Now()
	capture := start.Add(-time.Hour)
	clock := capture
	app.Now = func() time.Time { return clock }
	quotaTestCapture(t, app, tool, name, "", credentialArtifactName(constants.ToolClaude))
	ref := account.SecretRef(tool, name, credentialArtifactName(constants.ToolClaude))
	be, err := app.secretBackend()
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	original, found, err := be.Get(ctx, ref)
	if err != nil || !found {
		t.Fatalf("missing fixture credential: %v", err)
	}
	reset := start.Add(5 * time.Hour)
	history := []quotaHistorySample{}
	for i := 1; i <= 2; i++ {
		history = append(history, quotaHistorySample{
			Tool: tool, Account: name, AccountGeneration: accountGeneration(capture), ClaudeSource: constants.QuotaHistoryClaudeSaved,
			Sample: usagelimit.Sample{
				At: start.Add(time.Duration(i-3) * usageReadingTTL),
				Window: usagelimit.Window{
					ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: float64(i * 10), ResetsAt: reset,
				},
			},
		})
	}
	collector := newQuotaCollectorWithHistory(app, history)
	usedPercent := 30.0
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		body := quotaResponse(tool, usedPercent, reset, false)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	clock = start
	cold := change == "missing on first refresh" || change == "missing on first scheduled tick"
	if !cold {
		row, _, err := collector.tickWithUsage(ctx, true, nil)
		if err != nil || len(row.Accounts) != 1 || len(row.Accounts[0].Forecasts) != 1 || row.Accounts[0].Forecasts[0].State != constants.ForecastNumeric {
			t.Fatalf("cold start did not seed matching history: %+v %v", row, err)
		}
	}
	changed := `{"claudeAiOauth":{"accessToken":"` + quotaTokenCanary + `-new","expiresAt":1800000000000}}`
	path := app.Paths.AccountDir(tool, name)
	backup := filepath.Join(t.TempDir(), "snapshot")
	switch change {
	case "removed account":
		if err := os.Rename(path, backup); err != nil {
			t.Fatal(err)
		}
	case "rotated credential":
		if err := be.Set(ctx, ref, []byte(changed)); err != nil {
			t.Fatal(err)
		}
	case "missing credential", "missing at scheduled tick", "missing on first refresh", "missing on first scheduled tick":
		if err := be.Delete(ctx, ref); err != nil {
			t.Fatal(err)
		}
	}
	if change == "missing at scheduled tick" || change == "missing on first scheduled tick" {
		clock = start.Add(time.Minute)
		if _, samples, err := collector.tickWithUsage(ctx, true, nil); err != nil || len(samples) != 0 {
			t.Fatalf("missing credential supplied evidence: samples=%d err=%v", len(samples), err)
		}
	} else if _, err := app.projectQuotaSnapshot(ctx, nil, collector); err != nil {
		t.Fatal(err)
	}
	if change == "removed account" {
		if err := os.Rename(backup, path); err != nil {
			t.Fatal(err)
		}
	}
	if err := be.Set(ctx, ref, original); err != nil {
		t.Fatal(err)
	}
	usedPercent, clock = 40, start.Add(usageReadingTTL)
	if cold {
		// An immediate recovery could otherwise use both old responses.
		clock = start.Add(2 * time.Minute)
	}
	row, samples, err := collector.tickWithUsage(ctx, true, nil)
	if err != nil || len(samples) != 1 || len(row.Accounts) != 1 || len(row.Accounts[0].Forecasts) != 1 ||
		row.Accounts[0].Forecasts[0].State != constants.ForecastInsufficientHistory {
		t.Fatalf("recovered request should collect without reseeding: %+v samples=%d err=%v", row, len(samples), err)
	}
}

// A provider-only watch keeps running when a verified Claude response reports
// only elapsed windows: it has no local projection to replace.
func TestProviderQuotaWatchSurvivesElapsedClaudeReading(t *testing.T) {
	app := testApp(t, nil)
	now := app.Now()
	app.Now = func() time.Time { return now }
	ref := account.SecretRef(constants.ToolClaude, "main", credentialArtifactName(constants.ToolClaude))
	saveQuotaWatchClaudeCapture(t, app, "main", ref)
	if err := testBackend(t, app).Set(t.Context(), ref, []byte(endOfLifeClaudeCred(now, 24*time.Hour, quotaTokenCanary))); err != nil {
		t.Fatal(err)
	}
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		body := quotaResponse(constants.ToolClaude, 40, now.Add(-time.Minute), false)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	report, samples, err := newQuotaCollector(app).tick(t.Context())
	if err != nil || len(samples) != 0 || report.Accounts[0].State != constants.QuotaWatchUnavailable {
		t.Fatalf("state=%s samples=%d err=%v", report.Accounts[0].State, len(samples), err)
	}
}

func TestQuotaForecastTextShowsRoughEstimateForUnevenPace(t *testing.T) {
	start := time.Date(2026, 6, 11, 1, 0, 0, 0, time.UTC)
	series := func(values ...float64) []usagelimit.Sample {
		samples := make([]usagelimit.Sample, len(values))
		for i, value := range values {
			samples[i] = usagelimit.Sample{At: start.Add(time.Duration(i) * 10 * time.Minute), Window: usagelimit.Window{
				ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: value, ResetsAt: start.Add(5 * time.Hour),
			}}
		}
		return samples
	}
	last := start.Add(20 * time.Minute)
	for _, tc := range []struct {
		name   string
		values []float64
		now    time.Time
		want   string
	}{
		{"uneven", []float64{10, 40, 40}, last, "rough estimate: about 40m until the limit"},
		{"uneven-aged", []float64{10, 40, 40}, last.Add(10 * time.Minute), "rough estimate: about 30m until the limit"},
		{"uneven-expired", []float64{10, 40, 40}, last.Add(usagelimit.ForecastMaxAge), "no steady usage pace in recent readings"},
		{"decrease", []float64{40, 20, 30}, last, "no steady usage pace in recent readings"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := usagelimit.Estimate(series(tc.values...), last)
			if got := quotaForecastText(f, tc.now); got != tc.want {
				t.Fatalf("text = %q, want %q", got, tc.want)
			}
		})
	}
}
