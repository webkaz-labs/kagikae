package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
	ref := account.SecretRef(tool, name, "auth")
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
	acc := account.Account{Version: 1, Tool: tool, Name: name, Identity: quotaIdentityCanary, CapturedAt: app.Now().UTC(), Artifacts: map[string]account.Artifact{"auth": {Kind: "file", SecretRef: ref, Present: true}}}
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

func TestQuotaCollectorAbsoluteResetNumericAndRedaction(t *testing.T) {
	for _, tool := range []string{constants.ToolClaude, constants.ToolCodex} {
		t.Run(tool, func(t *testing.T) {
			app := testApp(t, nil)
			start := app.Now().Add(123 * time.Nanosecond).In(time.FixedZone("fixture", 9*60*60))
			clock := start
			app.Now = func() time.Time { return clock }
			quotaTestAccount(t, app, tool, "main", "")
			st := state.New()
			st.Active[tool] = "main"
			if err := state.Save(app.Paths.StateFile(), st); err != nil {
				t.Fatal(err)
			}
			// A local reading is deliberately present; watch must use GET.
			writeFile(t, filepath.Join(app.Env.Home, ".claude", "usage-exact.json"), refetchBody)
			if tool == constants.ToolCodex {
				writeRollout(t, sharedCodexHome(app), quotaIdentityCanary)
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
			if err := writeQuotaHistory(app.quotaHistoryFile(), history, clock); err != nil {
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
			_, human := captureStdout(t, func() int { printQuotaSnapshot(report, false); return 0 })
			for _, output := range []string{string(b), string(disk), human} {
				for _, canary := range []string{quotaTokenCanary, quotaIdentityCanary, app.Env.Home, "Authorization", "secret_ref", "source_path", "request_scope", "anchor"} {
					if strings.Contains(output, canary) {
						t.Fatalf("new output leaked %q", canary)
					}
				}
			}
			// A new run can replay the shared cache but cannot seed an estimate
			// from the persisted three points.
			replayCollector := newQuotaCollectorWithHistory(app, history.Samples)
			replay, samples, err := replayCollector.tick(t.Context())
			if err != nil || len(samples) != 0 || hits != 3 || replay.Accounts[0].State != constants.QuotaCacheReplay || replay.Accounts[0].Forecasts[0].State != constants.ForecastInsufficientHistory || replay.Accounts[0].Forecasts[0].Basis != constants.UsageTimeBasisUnknown {
				t.Fatalf("cache replay used as a history confirmation: %+v samples=%d hits=%d err=%v", replay, len(samples), hits, err)
			}
			clock = start.Add(30 * time.Minute)
			resumed, newSamples, err := replayCollector.tick(t.Context())
			if err != nil || len(newSamples) != 1 || hits != 4 || resumed.Accounts[0].State != constants.QuotaSampled || resumed.Accounts[0].Forecasts[0].State != constants.ForecastNumeric {
				t.Fatalf("restart did not reuse the recent matching chain: %+v samples=%d hits=%d err=%v", resumed, len(newSamples), hits, err)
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
			Tool: key.tool, Account: key.account, AccountGeneration: generation,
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
	got := recentQuotaSamples(history, key, generation, window, reset, base.Add(30*time.Minute))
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
			if got := recentQuotaSamples(history, key, tc.generation, window, tc.deadline, tc.before); len(got) != 0 {
				t.Fatalf("ineligible history joined a series: %+v", got)
			}
		})
	}
	for _, tc := range []struct {
		name    string
		barrier quotaHistorySample
	}{
		{"intervening reset", sample(base.Add(15*time.Minute), generation, reset.Add(time.Second))},
		{"intervening generation", sample(base.Add(15*time.Minute), otherGeneration, reset)},
		{"ambiguous response time", sample(base.Add(10*time.Minute), generation, reset)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			interrupted := append([]quotaHistorySample{tc.barrier}, history...)
			got := recentQuotaSamples(interrupted, key, generation, window, reset, base.Add(30*time.Minute))
			if len(got) != 2 || !got[0].At.Equal(base.Add(20*time.Minute)) || !got[1].At.Equal(base.Add(25*time.Minute)) {
				t.Fatalf("history crossed a continuity break: %+v", got)
			}
		})
	}
}

func TestQuotaWatchClockRollbackDoesNotSeedFromPrunedHistory(t *testing.T) {
	app := testApp(t, nil)
	now := app.Now().UTC()
	clock := now.Add(-time.Hour)
	app.Now = func() time.Time { return clock }
	quotaTestAccount(t, app, constants.ToolClaude, "main", "")
	reset := now.Add(5 * time.Hour)
	history := quotaHistory{SchemaVersion: constants.SchemaVersion}
	for index, offset := range []time.Duration{-20 * time.Minute, -10 * time.Minute, 5 * time.Minute} {
		history.Samples = append(history.Samples, quotaHistorySample{
			Tool: constants.ToolClaude, Account: "main", AccountGeneration: accountGeneration(clock),
			Sample: usagelimit.Sample{At: now.Add(offset), Window: usagelimit.Window{
				ID: constants.UsageWindowFiveHour, Minutes: 300, ResetsAt: reset, UsedPercent: float64((index + 1) * 10),
			}},
		})
	}
	if err := writeQuotaHistory(app.quotaHistoryFile(), history, now.Add(5*time.Minute)); err != nil {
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

func TestQuotaCollectorContinuityAndCache(t *testing.T) {
	for _, tc := range []struct{ name, tool, state, forecast string }{
		{"relative-reset-drift", constants.ToolCodex, constants.QuotaSampled, constants.ForecastResetContinuityUnknown},
		{"credential-rotation", constants.ToolClaude, constants.QuotaCredentialChanged, constants.ForecastInsufficientHistory},
		{"header-rotation", constants.ToolCodex, constants.QuotaCredentialChanged, constants.ForecastInsufficientHistory},
		{"flat-remote", constants.ToolClaude, constants.QuotaSampled, constants.ForecastFlat},
		{"percent-decrease", constants.ToolClaude, constants.QuotaSampled, constants.ForecastUnstable},
		{"reset-change", constants.ToolClaude, constants.QuotaSampled, constants.ForecastResetContinuityUnknown},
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
					reset = reset.Add(time.Second)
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
			if hits != 3 || row.State != tc.state || row.Forecasts[0].State != tc.forecast || row.Forecasts[0].SecondsToLimit != nil {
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
	}{{0, 0, constants.QuotaCooldown}, {10, 1, constants.QuotaRequestFailed}, {11, 1, constants.QuotaCooldown}, {9, 1, constants.ForecastClockReversed}} {
		clock = start.Add(time.Duration(tc.minutes) * time.Minute)
		report, samples, err := collector.tick(t.Context())
		if err != nil || hits != tc.hits || len(samples) != 0 || report.Accounts[0].State != tc.state {
			t.Fatalf("minute=%d hits=%d report=%+v samples=%d err=%v", tc.minutes, hits, report, len(samples), err)
		}
	}
	be, _ := app.secretBackend()
	if err := be.Delete(t.Context(), account.SecretRef(constants.ToolClaude, "main", "auth")); err != nil {
		t.Fatal(err)
	}
	report, samples, err := collector.tick(t.Context())
	if err != nil || hits != 1 || len(samples) != 0 || report.Accounts[0].State != constants.QuotaUnavailable || len(collector.series) != 0 {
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
	if err := writeQuotaHistory(app.quotaHistoryFile(), h, now); err != nil {
		t.Fatal(err)
	}
	for path, mode := range map[string]os.FileMode{filepath.Dir(app.quotaHistoryFile()): 0o700, app.quotaHistoryFile(): 0o600} {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != mode {
			t.Fatalf("permissions: %v %v", info, err)
		}
	}
	read, err := readQuotaHistory(app.quotaHistoryFile(), now)
	if err != nil || len(read.Samples) != 2 {
		t.Fatalf("retention samples=%d err=%v", len(read.Samples), err)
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
		if err := writeQuotaHistory(app.quotaHistoryFile(), large, now); err == nil || err.Error() != quotaHistoryTooLarge {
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
	code, _ = captureStdout(t, func() int { return runQuotaHistory(app, commonOpts{Format: formatJSON}, true) })
	l.Release()
	if code != constants.ExitLockBusy {
		t.Fatalf("clear raced writer: %d", code)
	}
	code, out = captureStdout(t, func() int { return runQuotaHistory(app, commonOpts{Format: formatJSON}, true) })
	var cleared map[string]any
	if code != 0 || json.Unmarshal([]byte(out), &cleared) != nil || len(cleared) != 2 || cleared["ok"] != true || cleared["schema_version"] != float64(constants.SchemaVersion) {
		t.Fatalf("clear=%d output=%s", code, out)
	}
	read, err = readQuotaHistory(app.quotaHistoryFile(), now)
	if err != nil || len(read.Samples) != 0 {
		t.Fatalf("clear left samples: %+v %v", read, err)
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
		var report quotaSnapshot
		if err := json.Unmarshal([]byte(line), &report); err != nil || report.Event != constants.QuotaEventSnapshot || report.SchemaVersion != constants.SchemaVersion || report.Accounts == nil || report.Phase != "" || strings.Contains(line, `"phase"`) {
			t.Fatalf("invalid NDJSON snapshot: %s %v", line, err)
		}
	}
	l, err := app.acquireNamedLock("quota-history", quotaBusy)
	if err != nil {
		t.Fatal(err)
	}
	code, out = captureStdout(t, func() int { return runQuotaWatch(t.Context(), app, commonOpts{Format: formatJSON}, ticks) })
	l.Release()
	var failure errorReport
	if code != constants.ExitLockBusy || strings.Count(out, "\n") != 1 || json.Unmarshal([]byte(out), &failure) != nil || failure.OK {
		t.Fatalf("invalid terminal NDJSON failure: %d %s", code, out)
	}
	for _, args := range [][]string{nil, {"unknown"}, {"watch", "extra"}, {"clear"}, {"clear", "--yes=false"}, {"clear", "--dry-run=false"}, {"history", "--dry-run"}, {"watch", "--dry-run"}, {"history", "--dry-run=false"}, {"watch", "--dry-run=false"}} {
		if code, _ := captureStdout(t, func() int { return CmdQuota(t.Context(), args) }); code != constants.ExitUsage {
			t.Fatalf("args=%v code=%d", args, code)
		}
	}
}

func TestQuotaSnapshotSavedCredentialText(t *testing.T) {
	now := time.Date(2026, time.June, 11, 1, 20, 0, 0, time.UTC)
	report := quotaSnapshot{ObservedAt: now, Accounts: []quotaAccount{
		{
			Tool: constants.ToolClaude, Account: "main", State: constants.QuotaUnavailable,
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
			"  claude/side: request failed; snapshot auth: re-login now",
			"  claude/alt: saved credential rejected (may be old or revoked); snapshot auth: -",
			"  claude/beta: credentials changed; forecast restarted; saved credential rejected (may be old or revoked); snapshot auth: 3 day(s) left",
			"  codex/main: saved reading; no new observation; snapshot auth: -",
		}},
		{"Japanese", true, []string{
			"  claude/main: 利用枠を確認できません; スナップショットの認証: 残り 3 日",
			"  claude/side: 取得できませんでした; スナップショットの認証: 今すぐ再ログイン",
			"  claude/alt: 保存済みの認証情報が拒否されました（古くなったか無効になった可能性があります）; スナップショットの認証: -",
			"  claude/beta: 認証情報の変更により予測を再開; 保存済みの認証情報が拒否されました（古くなったか無効になった可能性があります）; スナップショットの認証: 残り 3 日",
			"  codex/main: 保存済みの値; スナップショットの認証: -",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.japanese {
				l10ntest.UseJapanese(t)
			}
			_, out := captureStdout(t, func() int { printQuotaSnapshot(report, false); return 0 })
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

func TestQuotaSnapshotForecastPeriodAndResetText(t *testing.T) {
	withLocalTimezone(t, time.FixedZone("JST", 9*60*60))
	now := time.Date(2026, time.June, 11, 12, 0, 0, 0, time.UTC)
	estimate := int64(4200)
	report := quotaSnapshot{ObservedAt: now, Accounts: []quotaAccount{{
		Tool: constants.ToolCodex, Account: "main", State: constants.QuotaSampled,
		Forecasts: []usagelimit.Forecast{
			{ID: constants.UsageWindowFiveHour, State: constants.ForecastNumeric, SecondsToLimit: &estimate},
			{ID: constants.UsageWindowSevenDay, State: constants.ForecastReached, ResetsAt: now.Add(210 * time.Minute)},
			{ID: "window_360", Minutes: 360, State: constants.ForecastReached, ResetsAt: now},
		},
	}}}
	for _, tc := range []struct{ name, rows string }{
		{"English", "    5h: at this pace, about 1h10m until the limit\n" +
			"    7d: at the limit. Resets in 3h30m (2026-06-12 Fri 00:30 +09:00)\n" +
			"    6h: at the limit\n"},
		{"Japanese", "    5h: このペースで上限まで約1h10m\n" +
			"    7d: 上限に達しています。リセットまで 3h30m（2026-06-12 金 00:30 +09:00）\n" +
			"    6h: 上限に達しています\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "Japanese" {
				l10ntest.UseJapanese(t)
			}
			_, out := captureStdout(t, func() int { printQuotaSnapshot(report, false); return 0 })
			if !strings.HasSuffix(out, tc.rows) {
				t.Fatalf("forecast output = %q, want suffix %q", out, tc.rows)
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
				code, out := captureStdout(t, func() int { return CmdQuota(t.Context(), tc.args) })
				if code != constants.ExitOK {
					t.Fatalf("args=%v code=%d output=%s", tc.args, code, out)
				}
				if tc.json {
					var report map[string]any
					if json.Unmarshal([]byte(out), &report) != nil || len(report) != 3 || report["schema_version"] != float64(constants.SchemaVersion) || report["ok"] != true || report["dry_run"] != true {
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
		return CmdQuota(t.Context(), []string{"clear", "--dry-run", "--json"})
	})
	var failure errorReport
	if code != constants.ExitError || json.Unmarshal([]byte(out), &failure) != nil || failure.OK || failure.Message != "cannot clear quota history" || strings.Contains(out, contents) || strings.Contains(out, target) {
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
