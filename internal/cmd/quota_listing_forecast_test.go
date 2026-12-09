package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/testutil/l10ntest"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

func TestQuotaWatchEmitsOnlyUsableRoughForecasts(t *testing.T) {
	for _, tc := range []struct {
		name string
		used float64
		want bool
	}{
		{"increasing pace", 65, true},
		{"flat pace", 55, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testApp(t, map[string]string{constants.QuotaForecastTrendEnv: "1", constants.QuotaOverviewHistoryEnv: "1"})
			captured := app.Now().UTC()
			quotaTestCapture(t, app, constants.ToolClaude, "main", "", credentialArtifactName(constants.ToolClaude))
			now := captured.Add(time.Hour)
			app.Now = func() time.Time { return now }
			reset := now.Add(2 * time.Hour)
			point := quotaHistorySample{
				Tool: constants.ToolClaude, Account: "main", AccountGeneration: accountGeneration(captured), ClaudeSource: constants.QuotaHistoryClaudeSaved,
				Sample: usagelimit.Sample{At: now.Add(-10 * time.Minute), Window: usagelimit.Window{
					ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 55, ResetsAt: reset,
				}},
			}
			history := quotaHistory{SchemaVersion: constants.SchemaVersion, Samples: []quotaHistorySample{point}}
			if err := writeQuotaHistory(app.quotaHistoryFile(), &history, now); err != nil {
				t.Fatal(err)
			}
			app.usageClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(quotaResponse(constants.ToolClaude, tc.used, reset, false)))}, nil
			})}
			ticks := make(chan time.Time)
			close(ticks)
			code, wire := captureStdout(t, func() int {
				return runQuotaWatchWithUsage(t.Context(), app, commonOpts{Format: formatJSON}, ticks, quotaFlags{includeLocalUsage: true}, nil)
			})
			_, line, _ := strings.Cut(strings.TrimSpace(wire), "\n")
			var snapshot quotaSnapshot
			if code != constants.ExitOK || json.Unmarshal([]byte(line), &snapshot) != nil ||
				len(snapshot.Accounts) != 1 || len(snapshot.Accounts[0].Forecasts) != 1 ||
				len(snapshot.Accounts[0].QuotaHistory) != 1 {
				t.Fatalf("invalid overview snapshot: %d %s", code, wire)
			}
			for _, forecast := range []usagelimit.Forecast{snapshot.Accounts[0].Forecasts[0], snapshot.Accounts[0].QuotaHistory[0]} {
				if forecast.State != constants.ForecastInsufficientHistory || forecast.SecondsToLimit != nil || len(forecast.Trend) != 2 {
					t.Fatalf("primary forecast or trend changed: %s", wire)
				}
				if tc.want {
					if forecast.Rough == nil || !forecast.Rough.LimitAt.Equal(now.Add(35*time.Minute)) || !forecast.Rough.ResetAt.Equal(reset) {
						t.Fatalf("missing response-anchored estimate: %s", wire)
					}
				} else if forecast.Rough != nil || strings.Contains(wire, `"rough":`) {
					t.Fatalf("forecast without increasing pace emitted a rough estimate: %s", wire)
				}
			}
		})
	}
}

func TestLiveRoughForecastAgesWithoutChangingRetainedForecasts(t *testing.T) {
	observed := time.Date(2026, 11, 16, 9, 0, 0, 0, time.UTC)
	window := usagelimit.Window{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 95, ResetsAt: observed.Add(time.Hour)}
	prior := window
	prior.UsedPercent = 55
	points := []usagelimit.Sample{{At: observed.Add(-6 * time.Minute), Window: prior}, {At: observed, Window: window}}
	forecast := usagelimit.Estimate(points, observed)
	forecast.Trend = quotaForecastTrend(points)
	retained := []usagelimit.Forecast{forecast}
	report := quotaSnapshot{ObservedAt: observed, Accounts: []quotaAccount{{
		State: constants.QuotaSampled, Forecasts: retained,
		Usage: &usageJSON{Windows: []usagelimit.Window{window}, Observation: &usageObservation{
			Delivery: constants.UsageDeliveryRemoteResponse, TimeBasis: constants.UsageTimeBasisClientResponse,
			At: observed.Format(time.RFC3339Nano),
		}},
	}}}
	report.addLiveRoughForecasts()
	if rough := report.Accounts[0].Forecasts[0].Rough; rough == nil || !rough.LimitAt.Equal(observed.Add(45*time.Second)) {
		t.Fatalf("missing first response estimate: %+v", rough)
	}
	if retained[0].Rough != nil {
		t.Error("publishing a rough estimate changed the retained forecast")
	}
	report.ObservedAt = observed.Add(time.Minute)
	report.addLiveRoughForecasts()
	if rough := report.Accounts[0].Forecasts[0].Rough; rough != nil {
		t.Fatalf("refresh carried a passed estimate: %+v", rough)
	}
}

func TestLsForecastUsesSameAccountReceiptAndHistory(t *testing.T) {
	chdirTemp(t)
	app := testApp(t, nil)
	app.usageClient = nil
	captured := app.Now().UTC()
	quotaTestAccount(t, app, constants.ToolCodex, "main", "")
	now := captured.Add(time.Hour)
	app.Now = func() time.Time { return now }

	fiveHour := usagelimit.Window{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 65, ResetsAt: now.Add(2 * time.Hour)}
	weekly := usagelimit.Window{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 40, ResetsAt: now.Add(time.Hour)}
	receipt := usageEntry{
		Tool: constants.ToolCodex, Account: "main", Origin: constants.UsageOriginRemote,
		CapturedAt: captured, ObservedAt: now, ResponseAt: now, SnapshotAt: now, Windows: []usagelimit.Window{fiveHour, weekly},
	}
	entryData, err := json.Marshal(usageCache{SchemaVersion: constants.SchemaVersion, Entries: []usageEntry{receipt}})
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, app.Paths.UsageCacheFile(), string(entryData))
	history := quotaHistory{SchemaVersion: constants.SchemaVersion}
	for _, window := range receipt.Windows {
		point := quotaHistorySample{
			Tool: receipt.Tool, Account: receipt.Account, AccountGeneration: accountGeneration(captured),
			Sample: usagelimit.Sample{At: now.Add(-10 * time.Minute), Window: window},
		}
		point.Window.UsedPercent -= 10
		history.Samples = append(history.Samples, point)
		point.At, point.Window = now, window
		history.Samples = append(history.Samples, point)
	}
	if err := writeQuotaHistory(app.quotaHistoryFile(), &history, now); err != nil {
		t.Fatal(err)
	}
	originalHistory := readFile(t, app.quotaHistoryFile())

	for _, locale := range []struct {
		name, forecastHeading, eta, reset string
	}{
		{"English", "Quota forecast:", "saved: about 35m to limit", "saved: reset first"},
		{"Japanese", "利用枠の予測:", "前回: 上限まで約35m", "前回: リセットが先"},
	} {
		t.Run(locale.name, func(t *testing.T) {
			if locale.name == "Japanese" {
				l10ntest.UseJapanese(t)
			}
			for _, width := range []int{80, 120} {
				withTerminalColumns(t, width)
				code, output := captureStdout(t, func() int {
					return runLsRequest(t.Context(), app, commonOpts{Format: formatText, NoColor: true}, lsRequest{})
				})
				summary, forecast, found := strings.Cut(output, "\n\n"+locale.forecastHeading+"\n")
				if code != constants.ExitOK || !found || strings.Contains(summary, locale.eta) ||
					!strings.Contains(strings.Join(strings.Fields(summary), " "), "5h 7d codex main 65% (2h0m) 40% (1h0m)") {
					t.Fatalf("width %d exit %d, usage lost its comparison columns: %s", width, code, output)
				}
				want := "5h 7d codex main " + locale.eta + " " + locale.reset
				forecastTable, _, _ := strings.Cut(forecast, "\n\n")
				if got := strings.Join(strings.Fields(forecastTable), " "); !strings.HasSuffix(got, want) {
					t.Fatalf("width %d: forecasts did not follow their columns: %s", width, output)
				}
				for line := range strings.SplitSeq(output, "\n") {
					if displayWidth(line) > width {
						t.Fatalf("width %d exceeded by %q", width, line)
					}
				}
				if strings.Contains(output, quotaTokenCanary) {
					t.Fatalf("unexpected credential at width %d: %s", width, output)
				}
				t.Logf("width %d\n%s", width, output)
			}
		})
	}

	code, stableJSON := captureStdout(t, func() int {
		return runLsAccount(t.Context(), app, commonOpts{Format: formatJSON})
	})
	if code != constants.ExitOK || strings.Contains(stableJSON, `"rough":`) || strings.Contains(stableJSON, `"forecasts":`) {
		t.Fatalf("ordinary JSON changed: %d %s", code, stableJSON)
	}
	now = now.Add(usagelimit.ForecastMaxAge)
	code, stale := captureStdout(t, func() int {
		return runLsRequest(t.Context(), app, commonOpts{Format: formatText}, lsRequest{target: constants.PlaceGroupAccount})
	})
	if code != constants.ExitOK || strings.Contains(stale, "to limit") || strings.Contains(stale, "reset first") ||
		readFile(t, app.quotaHistoryFile()) != originalHistory {
		t.Fatalf("stale evidence was displayed or history changed: %d %s", code, stale)
	}
}

func TestLsShowsAverageFromOneReadingWithoutInventingReset(t *testing.T) {
	chdirTemp(t)
	app := testApp(t, nil)
	app.usageClient = nil
	captured := app.Now().UTC()
	now := captured.Add(time.Hour)
	app.Now = func() time.Time { return now }
	quotaTestAccount(t, app, constants.ToolClaude, "side", "")
	writeState := usageEntry{
		Tool: constants.ToolClaude, Account: "side", Origin: constants.UsageOriginRemote,
		CapturedAt: now, ObservedAt: now, ResponseAt: now, SnapshotAt: now,
		ClaudeCaptureVerified: true,
		Windows: []usagelimit.Window{
			{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 0},
			{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 90, ResetsAt: now.Add(5 * 24 * time.Hour)},
		},
	}
	data, err := json.Marshal(usageCache{SchemaVersion: constants.SchemaVersion, Entries: []usageEntry{writeState}})
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, app.Paths.UsageCacheFile(), string(data))
	l10ntest.UseJapanese(t)
	withTerminalColumns(t, 80)
	code, out := captureStdout(t, func() int {
		return runLsRequest(t.Context(), app, commonOpts{Format: formatText, NoColor: true}, lsRequest{target: constants.PlaceGroupAccount})
	})
	summary, forecast, found := strings.Cut(out, "\n\n利用枠の予測:\n")
	if code != constants.ExitOK || !found ||
		!strings.Contains(strings.Join(strings.Fields(summary), " "), "claude side 0% 90% (5d0h)") ||
		!strings.Contains(strings.Join(strings.Fields(forecast), " "), "5h 7d claude side 予測待ち 前回の期間平均: 上限まで約5h20m") {
		t.Fatalf("unexpected account estimates: %d %s", code, out)
	}
	for line := range strings.SplitSeq(out, "\n") {
		if displayWidth(line) > 80 {
			t.Fatalf("line exceeds 80 columns: %s", line)
		}
	}
}

func TestListingAverageUsesDisplayedWindowAndItsOwnObservation(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	short := usagelimit.Window{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 10, ResetsAt: now.Add(time.Hour)}
	full := short
	full.UsedPercent = 100
	older := short
	older.ID, older.Minutes, older.UsedPercent = constants.UsageWindowSevenDay, 10080, 0
	older.ResetsAt = now.Add(2 * 24 * time.Hour)
	for _, tc := range []struct {
		name, tool, want string
		averageLabels    int
		usage            *usageJSON
	}{
		{
			"undated rollout", constants.ToolCodex, "awaiting pace", 0,
			&usageJSON{Source: constants.UsageSourceLocal, observedAt: now, Windows: []usagelimit.Window{short}},
		},
		{
			"duplicate full window", constants.ToolCodex, "window avg: reset first", 1,
			&usageJSON{Source: constants.UsageSourceLocal, observedAt: now, recordedAt: now, Windows: []usagelimit.Window{short, full}},
		},
		{
			"current Claude sibling", constants.ToolClaude, "window avg: reset first", 1,
			&usageJSON{
				observedAt: now.Add(-time.Hour), Windows: []usagelimit.Window{older},
				StatuslineFallback: &statuslineFallback{Window: short, ObservedAt: now},
			},
		},
		{
			"prior Claude callback", constants.ToolClaude, "10% (1h0m)", 0,
			&usageJSON{
				observedAt: now, Windows: []usagelimit.Window{older},
				StatuslineFallback: &statuslineFallback{Window: short, ObservedAt: now, PriorCallback: true},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, out := captureStdout(t, func() int {
				rows := []accountItem{{Tool: tc.tool, Account: "main", Usage: tc.usage, showQuotaPace: true}}
				printSubscriptionUsage(rows, now, false, false)
				return 0
			})
			if !strings.Contains(out, tc.want) || strings.Count(out, "window avg:") != tc.averageLabels {
				t.Fatalf("want %q and %d average labels in:\n%s", tc.want, tc.averageLabels, out)
			}
		})
	}
}

func TestListingUsesMatchingManagedClaudeHistory(t *testing.T) {
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	capture := at.Add(-time.Hour)
	w := usagelimit.Window{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 65, ResetsAt: at.Add(time.Hour)}
	entry := usageEntry{
		Tool: constants.ToolClaude, Account: "main", Origin: constants.UsageOriginRemote,
		CapturedAt: capture, ObservedAt: at, ResponseAt: at, SnapshotAt: at,
		ClaudeCaptureVerified: true, Windows: []usagelimit.Window{w},
	}
	row := accountItem{Tool: entry.Tool, Account: entry.Account, capturedAt: capture, Usage: cachedUsageView(entry, entry.Windows, at).report()}
	last := quotaHistorySample{
		Tool: entry.Tool, Account: entry.Account, AccountGeneration: accountGeneration(capture), ClaudeSource: constants.QuotaHistoryClaudeManaged,
		Sample: usagelimit.Sample{At: at, Window: w},
	}
	for _, tc := range []struct {
		name, source string
		resetOffset  time.Duration
		want         bool
	}{
		{"same SDK series tolerates subsecond rounding", constants.QuotaHistoryClaudeManaged, -500 * time.Millisecond, true},
		{"different credential route", constants.QuotaHistoryClaudeSaved, 0, false},
		{"different period", constants.QuotaHistoryClaudeManaged, -2 * time.Second, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first := last
			first.At = at.Add(-10 * time.Minute)
			first.Window.ResetsAt = w.ResetsAt.Add(tc.resetOffset)
			first.Window.UsedPercent = 55
			first.ClaudeSource = tc.source
			history := []quotaHistorySample{first, last}
			labels := listingWindowForecasts(row, entry, history, at)
			if (len(labels) != 0) != tc.want {
				t.Fatalf("managed history labels = %v, want estimate %t", labels, tc.want)
			}
			if points := recentQuotaSamples(history, toolAccount{entry.Tool, entry.Account}, accountGeneration(capture),
				quotaWindowKey{w.ID, w.Minutes}, w.ResetsAt, at.Add(time.Nanosecond), capture); len(points) != 0 {
				t.Fatalf("managed window seeded a new live forecast: %v", points)
			}
		})
	}
}

func TestListingForecastRejectsMismatchedWindowEvidence(t *testing.T) {
	responseAt := time.Date(2026, 11, 16, 9, 0, 0, 0, time.UTC)
	capturedAt := responseAt.Add(-time.Hour)
	window := usagelimit.Window{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 65, ResetsAt: responseAt.Add(time.Hour)}
	for _, tc := range []struct {
		name   string
		change func(*accountItem, *usageEntry, []quotaHistorySample)
	}{
		{"usage differs", func(row *accountItem, _ *usageEntry, _ []quotaHistorySample) { row.Usage.Windows[0].UsedPercent++ }},
		{"reset differs", func(row *accountItem, _ *usageEntry, _ []quotaHistorySample) {
			row.Usage.Windows[0].ResetsAt = window.ResetsAt.Add(time.Second)
		}},
		{"current window is in conflict", func(row *accountItem, _ *usageEntry, _ []quotaHistorySample) {
			row.Usage.Conflicts = []usagelimit.WindowConflict{{ID: window.ID, ResetsAt: window.ResetsAt}}
		}},
		{"local file", func(row *accountItem, _ *usageEntry, _ []quotaHistorySample) {
			row.Usage.Observation.Delivery = constants.UsageDeliveryLocalFile
		}},
		{"different captured generation", func(_ *accountItem, receipt *usageEntry, _ []quotaHistorySample) { receipt.CapturedAt = responseAt }},
		{"old history generation", func(_ *accountItem, _ *usageEntry, history []quotaHistorySample) {
			history[0].AccountGeneration = accountGeneration(capturedAt.Add(-time.Hour))
		}},
		{"seed predates its claimed capture", func(row *accountItem, receipt *usageEntry, history []quotaHistorySample) {
			row.capturedAt = responseAt.Add(-5 * time.Minute)
			receipt.CapturedAt = row.capturedAt
			for i := range history {
				history[i].AccountGeneration = accountGeneration(row.capturedAt)
			}
		}},
		{"failed refresh after original response", func(_ *accountItem, receipt *usageEntry, _ []quotaHistorySample) {
			receipt.ProbedAt = &responseAt
		}},
		{"newer history at different receipt", func(_ *accountItem, _ *usageEntry, history []quotaHistorySample) {
			history[1].At = responseAt.Add(time.Minute)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			receipt := usageEntry{
				Tool: constants.ToolCodex, Account: "main", Origin: constants.UsageOriginRemote,
				CapturedAt: capturedAt, ObservedAt: responseAt, ResponseAt: responseAt, SnapshotAt: responseAt,
				Windows: []usagelimit.Window{window},
			}
			row := accountItem{
				Tool: receipt.Tool, Account: receipt.Account, capturedAt: capturedAt,
				Usage: cachedUsageView(receipt, receipt.Windows, responseAt).report(),
			}
			last := quotaHistorySample{
				Tool: receipt.Tool, Account: receipt.Account, AccountGeneration: accountGeneration(capturedAt),
				Sample: usagelimit.Sample{At: responseAt, Window: window},
			}
			first := last
			first.At, first.Window.UsedPercent = responseAt.Add(-10*time.Minute), 55
			points := []quotaHistorySample{first, last}
			tc.change(&row, &receipt, points)
			if labels := listingWindowForecasts(row, receipt, points, responseAt); len(labels) > 0 {
				t.Fatalf("ineligible evidence supplied a label: %v", labels)
			}
		})
	}
}

func TestSubscriptionTextRechecksPaceAfterProjection(t *testing.T) {
	observed := time.Date(2026, 11, 16, 9, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name              string
		used, increase    float64
		reset, printDelay time.Duration
		want              string
	}{
		{"estimate counts down", 65, 10, time.Hour, time.Minute, "saved: about 34m to limit"},
		{"limit passes", 95, 20, time.Hour, 3 * time.Minute, ""},
		{"reset passes", 65, 10, time.Minute, time.Minute, ""},
		{"observation expires", 65, 10, time.Hour, usagelimit.ForecastMaxAge, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			window := usagelimit.Window{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: tc.used, ResetsAt: observed.Add(tc.reset)}
			prior := window
			prior.UsedPercent -= tc.increase
			captured := observed.Add(-time.Hour)
			receipt := usageEntry{
				Tool: constants.ToolCodex, Account: "main", Origin: constants.UsageOriginRemote,
				CapturedAt: captured, ObservedAt: observed, ResponseAt: observed, SnapshotAt: observed,
				Windows: []usagelimit.Window{window},
			}
			row := accountItem{
				Tool: receipt.Tool, Account: receipt.Account, capturedAt: captured,
				Usage: cachedUsageView(receipt, receipt.Windows, observed).report(),
			}
			last := quotaHistorySample{
				Tool: receipt.Tool, Account: receipt.Account, AccountGeneration: accountGeneration(captured),
				Sample: usagelimit.Sample{At: observed, Window: window},
			}
			first := last
			first.Sample = usagelimit.Sample{At: observed.Add(-10 * time.Minute), Window: prior}
			items := []accountItem{row}
			projectListingQuotaForecasts(items, usageCache{Entries: []usageEntry{receipt}}, []quotaHistorySample{first, last}, observed)
			outputAt := func(at time.Time) string {
				_, out := captureStdout(t, func() int {
					printSubscriptionUsage(items, at, false, false)
					return 0
				})
				return out
			}
			if out := outputAt(observed); !strings.Contains(out, "saved:") {
				t.Fatalf("fixture projected no pace: %s", out)
			}
			out := outputAt(observed.Add(tc.printDelay))
			if tc.want == "" && strings.Contains(out, "saved:") || tc.want != "" && !strings.Contains(out, tc.want) {
				t.Fatalf("aged pace should render %q: %s", tc.want, out)
			}
		})
	}
}
