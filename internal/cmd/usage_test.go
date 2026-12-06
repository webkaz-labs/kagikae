package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/state"
	"github.com/webkaz-labs/kagikae/internal/testutil/l10ntest"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

func TestUsageStaysWithTheAccountThatWroteTheFile(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	captured := []account.Account{
		{Tool: constants.ToolClaude, Name: "main"},
		{Tool: constants.ToolClaude, Name: "side"},
	}
	st := state.New()
	st.Active[constants.ToolClaude] = "main"
	path := filepath.Join(app.Env.Home, ".claude", "usage-exact.json")
	body := func(five, week int) string {
		return `{"schemaVersion":2,"fiveHour":{"usedPercent":` + strconv.Itoa(five) + `,"resetsAt":1800000000},"sevenDay":{"usedPercent":` + strconv.Itoa(week) + `,"resetsAt":1800003600}}`
	}
	writeFile(t, path, body(16, 95))

	views := app.accountUsages(ctx, captured, st)
	main := views[toolAccount{constants.ToolClaude, "main"}]
	if main.Source != constants.UsageSourceLocal || usagelimit.Format(main.Windows) != "5h 16% · 7d 95%" {
		t.Fatalf("main = %+v (%s)", main, usagelimit.Format(main.Windows))
	}
	if _, ok := views[toolAccount{constants.ToolClaude, "side"}]; ok {
		t.Fatal("side must not take the shared home's file")
	}

	// Switching the active account does not rewrite the file, so the reading
	// stays with the account that owned it.
	st.Active[constants.ToolClaude] = "side"
	views = app.accountUsages(ctx, captured, st)
	if views[toolAccount{constants.ToolClaude, "main"}].Source != constants.UsageSourceLocal {
		t.Fatalf("unchanged file stays with main: %+v", views[toolAccount{constants.ToolClaude, "main"}])
	}
	if _, ok := views[toolAccount{constants.ToolClaude, "side"}]; ok {
		t.Fatal("side must not inherit main's unchanged file")
	}

	writeFile(t, path, body(3, 4))
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
	views = app.accountUsages(ctx, captured, st)
	side := views[toolAccount{constants.ToolClaude, "side"}]
	if side.Source != constants.UsageSourceLocal || usagelimit.Format(side.Windows) != "5h 3% · 7d 4%" {
		t.Fatalf("rewritten file belongs to the active account: %+v (%s)", side, usagelimit.Format(side.Windows))
	}
	main = views[toolAccount{constants.ToolClaude, "main"}]
	if main.Source != constants.UsageSourceCache || usagelimit.Format(main.Windows) != "5h 16% · 7d 95%" {
		t.Fatalf("main keeps the previous reading: %+v (%s)", main, usagelimit.Format(main.Windows))
	}
}

// seedActiveClaudeMain captures claude/main and records it active, from a
// temporary working directory: bare ls resolves places from cwd, so a listing
// test must stay off the real checkout.
func seedActiveClaudeMain(t *testing.T) (*App, context.Context) {
	t.Helper()
	chdirTemp(t)
	app := testApp(t, nil)
	ctx := context.Background()
	seedClaude(t, app, mainToken, "main-uuid")
	if code, out := captureStdout(t, func() int {
		return runCapture(ctx, app, commonOpts{Format: formatText, NoColor: true}, "claude", "main")
	}); code != constants.ExitOK {
		t.Fatalf("capture: %s", out)
	}
	st := state.New()
	st.Active[constants.ToolClaude] = "main"
	if err := state.Save(app.Paths.StateFile(), st); err != nil {
		t.Fatal(err)
	}
	return app, ctx
}

func TestLsAndStatusShowLocalUsage(t *testing.T) {
	app, ctx := seedActiveClaudeMain(t)
	opts := commonOpts{Format: formatText, NoColor: true}
	writeFile(t, filepath.Join(app.Paths.GlobalIsolatedHomeDir(constants.ToolClaude, "main"), "usage-exact.json"),
		`{"schemaVersion":2,"fiveHour":{"usedPercent":16,"resetsAt":1800000000},"sevenDay":{"usedPercent":95,"resetsAt":1800003600}}`)
	_, text := captureStdout(t, func() int { return runLs(ctx, app, opts) })
	for _, want := range []string{"Subscription usage:", "5h", "7d", "16%", "95%"} {
		if !strings.Contains(text, want) {
			t.Fatalf("ls missing %q:\n%s", want, text)
		}
	}
	code, out := captureStdout(t, func() int { return runLs(ctx, app, commonOpts{Format: formatJSON}) })
	mustExit(t, constants.ExitOK, code, out)
	if !strings.Contains(out, `"source": "local"`) || !strings.Contains(out, `"id": "five_hour"`) {
		t.Fatalf("ls JSON missing usage: %s", out)
	}
	_, status := captureStdout(t, func() int { return runStatus(ctx, app, opts) })
	for _, report := range []string{text, status} {
		if !strings.Contains(report, "Subscription usage:") || !slices.ContainsFunc(strings.Split(report, "\n"), func(line string) bool {
			return strings.Contains(line, "16%") && strings.Contains(line, "95%")
		}) {
			t.Fatalf("expected one line with both windows:\n%s", report)
		}
	}
}

// A remembered reading (the usage cache in the shape the listing writes it,
// observed_at with nanoseconds) older than ten minutes shows its age with or
// without --full, and --json is byte-identical with and without it.
func TestListingsShowTheRememberedReadingAge(t *testing.T) {
	withLocalTimezone(t, time.UTC)
	app, ctx := seedActiveClaudeMain(t)
	// app.Now() is 2026-06-11T01:23:45Z. The report truncates observed_at to
	// seconds, so the reading is 22h13m30s old; the five-hour window has
	// already reset and the seven-day one resets in 4d8h36m.
	writeFile(t, app.Paths.UsageCacheFile(), `{
  "schema_version": 1,
  "entries": [
    {
      "tool": "claude",
      "account": "main",
      "origin": "remote",
      "observed_at": "2026-06-10T03:10:15.123456789Z",
      "windows": [
        {"id": "five_hour", "used_percent": 90, "resets_at": "2026-06-10T05:00:00Z", "minutes": 300},
        {"id": "seven_day", "used_percent": 23, "resets_at": "2026-06-15T10:00:00Z", "minutes": 10080}
      ]
    }
  ]
}
`)
	text := func(full bool) commonOpts { return commonOpts{Format: formatText, NoColor: true, Full: full} }
	listings := map[string]func(commonOpts) int{
		"ls":       func(o commonOpts) int { return runLs(ctx, app, o) },
		"accounts": func(o commonOpts) int { return runAccounts(ctx, app, o) },
		"status":   func(o commonOpts) int { return runStatus(ctx, app, o) },
	}
	for name, run := range listings {
		prefix := "claude main"
		if name != "status" {
			prefix += " *"
		}
		for _, full := range []bool{false, true} {
			expected := prefix + " - 23% (4d8h) 22h13m ago"
			if full {
				expected = prefix + " - 23% (4d8h, 2026-06-15 Mon 10:00 +00:00) 22h13m ago"
			}
			code, out := captureStdout(t, func() int { return run(text(full)) })
			mustExit(t, constants.ExitOK, code, out)
			if !strings.Contains(strings.Join(strings.Fields(out), " "), expected) ||
				strings.Count(out, " ago") != 1 || strings.Contains(out, "90%") || strings.Contains(out, "\x1b[") {
				t.Fatalf("%s --full=%t, expected %q:\n%s", name, full, expected, out)
			}
		}
	}

	for name, run := range listings {
		code, plainJSON := captureStdout(t, func() int { return run(commonOpts{Format: formatJSON}) })
		mustExit(t, constants.ExitOK, code, plainJSON)
		code, fullJSON := captureStdout(t, func() int { return run(commonOpts{Format: formatJSON, Full: true}) })
		mustExit(t, constants.ExitOK, code, fullJSON)
		if plainJSON != fullJSON {
			t.Fatalf("%s --json changed under --full:\n%s\n---\n%s", name, plainJSON, fullJSON)
		}
		if !strings.Contains(plainJSON, `"observed_at": "2026-06-10T03:10:15Z"`) || strings.Contains(plainJSON, "ago") {
			t.Fatalf("%s --json:\n%s", name, plainJSON)
		}
	}

	l10ntest.UseJapanese(t)
	code, out := captureStdout(t, func() int { return runLs(ctx, app, text(true)) })
	mustExit(t, constants.ExitOK, code, out)
	if !strings.Contains(strings.Join(strings.Fields(out), " "), "claude main * - 23% (4d8h, 2026-06-15 月 10:00 +00:00) 22h13m 前") {
		t.Fatalf("ja ls --full:\n%s", out)
	}
}

func TestCodexLocalUsageAgeUsesRecordTimeWithoutChangingLegacyJSON(t *testing.T) {
	app := testApp(t, nil)
	_, st := seedVetoCodex(t, app, "", "")
	if err := state.Save(app.Paths.StateFile(), st); err != nil {
		t.Fatal(err)
	}
	now := app.Now()
	recorded := now.Add(-32 * time.Minute)
	fileUpdated := now.Add(-time.Minute)
	rollout := filepath.Join(sharedCodexHome(app), "sessions", "rollout-time.jsonl")
	line := `{"timestamp":"` + recorded.UTC().Format(time.RFC3339Nano) + `","type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":42,"window_minutes":300,"resets_at":1800000000}}}}`
	writeFile(t, rollout, line+"\n"+`{"type":"event_msg","payload":{"type":"warning"}}`+"\n")
	if err := os.Chtimes(rollout, fileUpdated, fileUpdated); err != nil {
		t.Fatal(err)
	}
	run := func(format string) string {
		t.Helper()
		code, out := captureStdout(t, func() int {
			return runLs(context.Background(), app, commonOpts{Format: format, NoColor: true})
		})
		mustExit(t, constants.ExitOK, code, out)
		return out
	}
	t.Setenv(constants.UsageRecordedAtEnv, "")
	if text := run(formatText); !strings.Contains(text, "32m ago") {
		t.Fatalf("listing did not use the quota record's age: %s", text)
	}
	legacy := run(formatJSON)
	if strings.Contains(legacy, "recorded_at") || !strings.Contains(legacy, fileUpdated.UTC().Format(time.RFC3339)) {
		t.Fatalf("default JSON did not preserve the file timestamp: %s", legacy)
	}
	t.Setenv(constants.UsageRecordedAtEnv, "1")
	enriched := run(formatJSON)
	if !strings.Contains(enriched, `"recorded_at": "`+recorded.UTC().Format(time.RFC3339Nano)+`"`) ||
		!strings.Contains(enriched, fileUpdated.UTC().Format(time.RFC3339)) || strings.Contains(enriched, `"time_basis": "client_response"`) {
		t.Fatalf("opt-in JSON did not separate the two time sources: %s", enriched)
	}
	if cache := readFile(t, app.Paths.UsageCacheFile()); strings.Contains(cache, "recorded_at") {
		t.Fatal("the display timestamp was persisted in the cache")
	}
	future := now.Add(time.Minute)
	futureFile := future.Add(time.Minute)
	writeFile(t, rollout, strings.Replace(line, recorded.UTC().Format(time.RFC3339Nano), future.UTC().Format(time.RFC3339Nano), 1)+"\n")
	if err := os.Chtimes(rollout, futureFile, futureFile); err != nil {
		t.Fatal(err)
	}
	if report := run(formatJSON); strings.Contains(report, "recorded_at") ||
		!strings.Contains(report, futureFile.UTC().Format(time.RFC3339)) || !strings.Contains(report, `"used_percent": 42`) {
		t.Fatalf("future recording time changed available quota or JSON metadata: %s", report)
	}
}

func TestUsageIsolatedHomeBelongsToThatAccount(t *testing.T) {
	app := testApp(t, nil)
	st := state.New()
	st.Active[constants.ToolClaude] = "main"
	path := filepath.Join(app.Paths.GlobalIsolatedHomeDir(constants.ToolClaude, "side"), "usage-exact.json")
	writeFile(t, path, `{"fiveHour":{"usedPercent":7,"resetsAt":1800000000}}`)
	views := app.accountUsages(context.Background(), []account.Account{
		{Tool: constants.ToolClaude, Name: "main"},
		{Tool: constants.ToolClaude, Name: "side"},
	}, st)
	side := views[toolAccount{constants.ToolClaude, "side"}]
	if side.Source != constants.UsageSourceLocal || usagelimit.Format(side.Windows) != "5h 7%" {
		t.Fatalf("side = %+v (%s)", side, usagelimit.Format(side.Windows))
	}
	if _, ok := views[toolAccount{constants.ToolClaude, "main"}]; ok {
		t.Fatal("main must not receive side's isolated home")
	}
}

func TestUsageProbeDoesNotLeakTheTokenAndUsesTheCache(t *testing.T) {
	// bare ls resolves places from cwd; keep it off the real checkout.
	chdirTemp(t)
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText, NoColor: true}
	const canary = "sk-ant-oat01-USAGE-CANARY-zzzz"
	seedClaudeOAuth(t, app, `{"accessToken":"`+canary+`","refreshToken":"refresh-LEAK-CANARY","expiresAt":1800000000000}`)
	if code, out := captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "main") }); code != constants.ExitOK {
		t.Fatalf("capture: %s", out)
	}
	var hits int
	app.usageClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		hits++
		if r.URL.Host != "api.anthropic.com" {
			t.Errorf("host = %s", r.URL.Host)
		}
		if !strings.Contains(r.Header.Get("Authorization"), canary) {
			t.Error("probe did not present the access token")
		}
		body := `{"five_hour":{"utilization":10,"resets_at":"2026-07-01T00:00:00Z"},"seven_day":{"utilization":20,"resets_at":"2026-07-08T00:00:00Z"}}`
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(body)),
			Header:     make(http.Header),
		}, nil
	})}
	code, out := captureStdout(t, func() int { return runLs(ctx, app, opts) })
	mustExit(t, constants.ExitOK, code, out)
	if hits != 1 {
		t.Fatalf("hits = %d, want 1", hits)
	}
	listed := strings.Join(strings.Fields(out), " ")
	if !strings.Contains(listed, "claude main * 10% (19d22h) 20% (26d22h)") {
		t.Fatalf("ls missing the probed windows:\n%s", out)
	}
	if strings.Contains(out, canary) || strings.Contains(out, "refresh-LEAK-CANARY") {
		t.Fatalf("listing leaked a token:\n%s", out)
	}
	cache, err := os.ReadFile(app.Paths.UsageCacheFile())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(cache), canary) || strings.Contains(string(cache), "refresh-LEAK") {
		t.Fatalf("cache leaked a token: %s", cache)
	}
	code, out = captureStdout(t, func() int { return runLs(ctx, app, opts) })
	mustExit(t, constants.ExitOK, code, out)
	if hits != 1 {
		t.Fatalf("a fresh cache must not probe again, hits = %d", hits)
	}
}

func TestUsageObservationLocalAndCacheStayUnknown(t *testing.T) {
	app, ctx := seedActiveClaudeMain(t)
	path := filepath.Join(app.Paths.GlobalIsolatedHomeDir(constants.ToolClaude, "main"), "usage-exact.json")
	writeFile(t, path, `{"fiveHour":{"usedPercent":16,"resetsAt":1800000000},"timestamp":"PRIVATE-TIMESTAMP-CANARY","identity":"PRIVATE-IDENTITY-CANARY"}`)
	for _, tc := range []struct {
		name, delivery string
		age            time.Duration
		remove         bool
	}{
		{"local", constants.UsageDeliveryLocalFile, 5 * time.Minute, false},
		{"mtime-only", constants.UsageDeliveryLocalFile, time.Minute, false},
		{"cache", constants.UsageDeliveryCacheReplay, time.Minute, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			observed := app.Now().Add(-tc.age)
			if tc.remove {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				cache, _ := loadUsageCache(app.Paths.UsageCacheFile())
				entry, ok := cache.byAccount(constants.ToolClaude, "main")
				if !ok {
					t.Fatal("fixture did not save the prior reading")
				}
				entry.Origin = constants.UsageOriginRemote
				cache.upsert(entry)
				saveUsageCache(app.Paths.UsageCacheFile(), cache)
			} else if err := os.Chtimes(path, observed, observed); err != nil {
				t.Fatal(err)
			}
			code, out, stderr := captureBoth(t, func() int { return runLsAccount(ctx, app, commonOpts{Format: formatJSON}) })
			mustExit(t, constants.ExitOK, code, out+stderr)
			var report lsReport
			if err := json.Unmarshal([]byte(out), &report); err != nil || len(report.Accounts) != 1 || report.Accounts[0].Usage == nil {
				t.Fatalf("reading missing: %v: %s", err, out)
			}
			usage := report.Accounts[0].Usage
			want := usageObservation{Delivery: tc.delivery, TimeBasis: constants.UsageTimeBasisUnknown}
			if usage.Observation == nil || *usage.Observation != want || usage.ObservedAt != observed.UTC().Format(time.RFC3339) || usagelimit.Format(usage.Windows) != "5h 16%" {
				t.Fatalf("usage = %+v, observation = %+v, want %+v at %s", usage, usage.Observation, want, observed)
			}
			for _, private := range []string{path, "PRIVATE-TIMESTAMP-CANARY", "PRIVATE-IDENTITY-CANARY", `"source_path"`, `"at"`} {
				if strings.Contains(out+stderr, private) {
					t.Fatalf("unknown observation exposed %q: %s / %s", private, out, stderr)
				}
			}
			cache := readFile(t, app.Paths.UsageCacheFile())
			if strings.Contains(cache, "observation") || strings.Contains(cache, "response_at") || strings.Contains(cache, "time_basis") {
				t.Fatalf("observation metadata must not be persisted: %s", cache)
			}
		})
	}
}

func TestUsageObservationDistinguishesSameValueResponsesAndReplay(t *testing.T) {
	chdirTemp(t)
	app := testApp(t, nil)
	ctx := context.Background()
	const token = "sk-ant-oat01-OBSERVATION-CANARY"
	seedClaudeOAuth(t, app, `{"accessToken":"`+token+`","refreshToken":"PRIVATE-REFRESH-CANARY","expiresAt":1800000000000}`)
	if code, out := captureStdout(t, func() int { return runCapture(ctx, app, commonOpts{Format: formatText}, "claude", "main") }); code != constants.ExitOK {
		t.Fatalf("capture: %s", out)
	}
	start := app.Now()
	clock := start
	app.Now = func() time.Time { return clock }
	hits := 0
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		hits++
		completed := clock.Add(2*time.Second + 123*time.Nanosecond)
		body := strings.TrimSuffix(refetchBody, "}") + `,"source_path":"PRIVATE-PATH-CANARY","identity":"PRIVATE-IDENTITY-CANARY","token":"` + token + `"}`
		return &http.Response{
			StatusCode: http.StatusOK, Header: make(http.Header),
			Body: io.NopCloser(usageCompletionReader{Reader: strings.NewReader(body), complete: func() { clock = completed }}),
		}, nil
	})}
	for _, tc := range []struct {
		name, delivery, at string
		requestAt          time.Time
		wantHits           int
	}{
		{"first response", constants.UsageDeliveryRemoteResponse, "2026-06-11T01:23:47.000000123Z", start, 1},
		{"replay", constants.UsageDeliveryCacheReplay, "", start, 1},
		{"same value second response", constants.UsageDeliveryRemoteResponse, "2026-06-11T01:33:47.000000123Z", start.Add(usageReadingTTL), 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.wantHits == 2 {
				clock = tc.requestAt
			}
			code, out, stderr := captureBoth(t, func() int { return runLsAccount(ctx, app, commonOpts{Format: formatJSON}) })
			mustExit(t, constants.ExitOK, code, out+stderr)
			var report lsReport
			if err := json.Unmarshal([]byte(out), &report); err != nil || len(report.Accounts) != 1 || report.Accounts[0].Usage == nil {
				t.Fatalf("reading missing: %v: %s", err, out)
			}
			usage := report.Accounts[0].Usage
			basis := constants.UsageTimeBasisUnknown
			if tc.at != "" {
				basis = constants.UsageTimeBasisClientResponse
			}
			want := usageObservation{Delivery: tc.delivery, TimeBasis: basis, At: tc.at}
			if usage.Observation == nil || *usage.Observation != want || hits != tc.wantHits || usage.ObservedAt != tc.requestAt.UTC().Format(time.RFC3339) || usage.Source != constants.UsageSourceCache || usagelimit.Format(usage.Windows) != "5h 10% · 7d 20%" {
				t.Fatalf("usage = %+v, observation = %+v, want %+v, hits=%d want %d", usage, usage.Observation, want, hits, tc.wantHits)
			}
			for _, private := range []string{token, "PRIVATE-REFRESH-CANARY", "PRIVATE-PATH-CANARY", "PRIVATE-IDENTITY-CANARY"} {
				if strings.Contains(out+stderr, private) {
					t.Fatalf("observation exposed %q: %s / %s", private, out, stderr)
				}
			}
			cache := readFile(t, app.Paths.UsageCacheFile())
			if strings.Contains(cache, "observation") || strings.Contains(cache, "response_at") || strings.Contains(cache, "time_basis") {
				t.Fatalf("observation metadata must not be persisted: %s", cache)
			}
		})
	}
}

func TestUsageProbeRefusesAForeignHost(t *testing.T) {
	app := testApp(t, nil)
	const canary = "sk-ant-oat01-USAGE-CANARY-zzzz"
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("a foreign host must not be contacted")
		return nil, nil
	})}
	req, err := http.NewRequest(http.MethodGet, "https://evil.example/usage", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+canary)
	if _, ok, status, _ := app.doUsageProbe(context.Background(), claude.Claude{}, req, app.Now(), nil); ok || status != 0 {
		t.Fatal("foreign host was accepted")
	}
}

func TestUsageProbeKeepsHTTPStatusWhenErrorBodyCannotBeRead(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusOK} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			app := testApp(t, nil)
			app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: status,
					Body:       io.NopCloser(failingReader{err: errors.New("body read failed")}),
					Header:     make(http.Header),
				}, nil
			})}
			req, err := http.NewRequest(http.MethodGet, "https://api.anthropic.com/api/oauth/usage", nil)
			if err != nil {
				t.Fatal(err)
			}
			_, ok, gotStatus, _ := app.doUsageProbe(context.Background(), claude.Claude{}, req, app.Now(), nil)
			if ok {
				t.Fatal("unreadable response body was accepted")
			}
			if status == http.StatusUnauthorized && gotStatus != http.StatusUnauthorized {
				t.Fatalf("HTTP 401 status lost after body read failure: got %d", gotStatus)
			}
			if status != http.StatusUnauthorized && gotStatus == http.StatusUnauthorized {
				t.Fatalf("doUsageProbe() = ok %v, status %d; response status %d", ok, gotStatus, status)
			}
		})
	}
}

func TestCodexUsageProbeAnchorsRelativeResetToAppClock(t *testing.T) {
	app := testApp(t, nil)
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		body := `{"rate_limit":{"primary_window":{"used_percent":25,"limit_window_seconds":18000,"reset_after_seconds":120}}}`
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(body)),
			Header:     make(http.Header),
		}, nil
	})}
	req, err := http.NewRequest(http.MethodGet, "https://chatgpt.com/backend-api/wham/usage", nil)
	if err != nil {
		t.Fatal(err)
	}
	now := app.Now()
	reading, ok, _, _ := app.doUsageProbe(context.Background(), codex.Codex{}, req, now, nil)
	if !ok || len(reading.Windows) != 1 {
		t.Fatalf("reading = %+v, ok = %v", reading, ok)
	}
	if got, want := reading.Windows[0].ResetsAt, now.Add(2*time.Minute); !got.Equal(want) {
		t.Fatalf("ResetsAt = %s, want app clock + 2m (%s)", got, want)
	}
}

func TestUsageResetFileDropsTheRememberedPercent(t *testing.T) {
	app := testApp(t, nil)
	ctx := context.Background()
	captured := []account.Account{{Tool: constants.ToolClaude, Name: "main"}}
	st := state.New()
	st.Active[constants.ToolClaude] = "main"
	path := filepath.Join(app.Env.Home, ".claude", "usage-exact.json")
	writeFile(t, path, `{"fiveHour":{"usedPercent":16,"resetsAt":1800000000}}`)
	views := app.accountUsages(ctx, captured, st)
	if usagelimit.Format(views[toolAccount{constants.ToolClaude, "main"}].Windows) != "5h 16%" {
		t.Fatalf("before reset: %+v", views)
	}

	// The tool rewrote the file after the window closed. The old percent
	// must not stay on the account.
	writeFile(t, path, `{"fiveHour":{"usedPercent":16,"resetsAt":1700000000}}`)
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
	views = app.accountUsages(ctx, captured, st)
	if _, ok := views[toolAccount{constants.ToolClaude, "main"}]; ok {
		t.Fatalf("a reset window must not keep the old percent: %+v", views)
	}
}

func TestUsageResetFileProbesOnceThenUsesTheCache(t *testing.T) {
	// bare ls resolves places from cwd; keep it off the real checkout.
	chdirTemp(t)
	app := testApp(t, nil)
	ctx := context.Background()
	opts := commonOpts{Format: formatText, NoColor: true}
	const canary = "sk-ant-oat01-USAGE-CANARY-zzzz"
	seedClaudeOAuth(t, app, `{"accessToken":"`+canary+`","refreshToken":"refresh-LEAK-CANARY","expiresAt":1800000000000}`)
	if code, out := captureStdout(t, func() int { return runCapture(ctx, app, opts, "claude", "main") }); code != constants.ExitOK {
		t.Fatalf("capture: %s", out)
	}
	path := filepath.Join(app.Env.Home, ".claude", "usage-exact.json")
	writeFile(t, path, `{"fiveHour":{"usedPercent":90,"resetsAt":1700000000}}`)
	// The file is older than the clock listings use, so a reading fetched
	// after it was written stays newer than the file.
	written := app.Now().Add(-time.Hour)
	if err := os.Chtimes(path, written, written); err != nil {
		t.Fatal(err)
	}
	var hits int
	app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		hits++
		body := `{"five_hour":{"utilization":4,"resets_at":"2026-07-01T00:00:00Z"}}`
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(body)),
			Header:     make(http.Header),
		}, nil
	})}
	code, out := captureStdout(t, func() int { return runLs(ctx, app, opts) })
	mustExit(t, constants.ExitOK, code, out)
	if hits != 1 || !strings.Contains(strings.Join(strings.Fields(out), " "), "claude main * 4% (19d22h) -") {
		t.Fatalf("hits = %d, ls:\n%s", hits, out)
	}
	if strings.Contains(out, canary) {
		t.Fatalf("listing leaked a token:\n%s", out)
	}
	code, out = captureStdout(t, func() int { return runLs(ctx, app, opts) })
	mustExit(t, constants.ExitOK, code, out)
	if hits != 1 {
		t.Fatalf("a reset file must not probe on every listing, hits = %d", hits)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCodexDesktopListingRetainsElapsedWindow(t *testing.T) {
	app := testApp(t, nil)
	_, st := seedVetoCodex(t, app, "", "")
	if err := state.Save(app.Paths.StateFile(), st); err != nil {
		t.Fatal(err)
	}
	now := app.Now()
	reset := now.Add(-time.Minute)
	observed := now.Add(-3 * time.Minute)
	rollout := filepath.Join(sharedCodexHome(app), "sessions", "rollout-reset.jsonl")
	writeFile(t, rollout, fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":100,"window_minutes":300,"resets_at":%d},"secondary":{"used_percent":28,"window_minutes":10080,"resets_at":%d}}}}`+"\n", observed.UTC().Format(time.RFC3339), reset.Unix(), now.Add(time.Hour).Unix()))
	if err := os.Chtimes(rollout, observed, observed); err != nil {
		t.Fatal(err)
	}
	read := func(enabled string) *usageJSON {
		t.Helper()
		t.Setenv(constants.QuotaPastWindowsEnv, enabled)
		code, out := captureStdout(t, func() int {
			return runLsAccountWithUsage(context.Background(), app, commonOpts{Format: formatJSON}, true)
		})
		mustExit(t, constants.ExitOK, code, out)
		var report lsReport
		if err := json.Unmarshal([]byte(out), &report); err != nil {
			t.Fatal(err)
		}
		for _, row := range report.Accounts {
			if row.Tool == constants.ToolCodex && row.Account == "side" && row.Usage != nil {
				return row.Usage
			}
		}
		t.Fatal("attributed Codex usage missing")
		return nil
	}
	if windows := read("").Windows; len(windows) != 1 || windows[0].ID != constants.UsageWindowSevenDay {
		t.Fatalf("ordinary ls included an elapsed window: %+v", windows)
	}
	local := read("1")
	if windows := local.Windows; len(windows) != 2 || windows[0].ID != constants.UsageWindowFiveHour || !windows[0].ResetsAt.Equal(reset) {
		t.Fatalf("desktop ls lost the observed five-hour reset: %+v", windows)
	}
	if err := os.Remove(rollout); err != nil {
		t.Fatal(err)
	}
	saveUsageCache(app.Paths.UsageCacheFile(), usageCache{Entries: []usageEntry{{
		Tool: constants.ToolCodex, Account: "side", Origin: constants.UsageOriginLocal,
		ObservedAt: observed, Windows: append(local.Windows, usagelimit.Window{ID: "window_25", Minutes: 25, UsedPercent: -1, ResetsAt: reset}),
	}}})
	if replay := read("1"); replay.Source != constants.UsageSourceCache || !slices.Equal(replay.Windows, local.Windows) {
		t.Fatalf("cache replay lost valid reset evidence or admitted an invalid window: %+v", replay)
	}
}
