package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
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
			if !tc.want && strings.Contains(wire, `"rough":`) {
				t.Fatalf("forecast without increasing pace emitted a rough estimate: %s", wire)
			}
			for _, forecast := range []usagelimit.Forecast{snapshot.Accounts[0].Forecasts[0], snapshot.Accounts[0].QuotaHistory[0]} {
				if forecast.State != constants.ForecastInsufficientHistory || forecast.SecondsToLimit != nil || len(forecast.Trend) != 2 {
					t.Fatalf("primary forecast or trend changed: %s", wire)
				}
				if tc.want {
					if forecast.Rough == nil || !forecast.Rough.LimitAt.Equal(now.Add(35*time.Minute)) || !forecast.Rough.ResetAt.Equal(reset) {
						t.Fatalf("missing response-anchored estimate: %s", wire)
					}
				} else if forecast.Rough != nil {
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
	quotaTestAccount(t, app, constants.ToolCodex, "side", "")
	now := captured.Add(time.Hour)
	app.Now = func() time.Time { return now }

	fiveHour := usagelimit.Window{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: 65, ResetsAt: now.Add(2 * time.Hour)}
	weekly := usagelimit.Window{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 40, ResetsAt: now.Add(time.Hour)}
	receipt := usageEntry{
		Tool: constants.ToolCodex, Account: "main", Origin: constants.UsageOriginRemote,
		CapturedAt: captured, ObservedAt: now, ResponseAt: now, SnapshotAt: now, Windows: []usagelimit.Window{fiveHour, weekly},
	}
	sideReceipt := receipt
	sideReceipt.Account = "side"
	sideAt := now.Add(-12 * time.Minute)
	sideReceipt.ObservedAt, sideReceipt.ResponseAt, sideReceipt.SnapshotAt = sideAt, sideAt, sideAt
	sideWindow := fiveHour
	sideWindow.UsedPercent = 0
	sideReceipt.Windows = []usagelimit.Window{sideWindow}
	entryData, err := json.Marshal(usageCache{SchemaVersion: constants.SchemaVersion, Entries: []usageEntry{receipt, sideReceipt}})
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, app.Paths.UsageCacheFile(), string(entryData))
	history := quotaHistory{SchemaVersion: constants.SchemaVersion}
	for _, window := range receipt.Windows {
		point := quotaHistorySample{
			Tool: constants.QuotaTool(receipt.Tool), Account: receipt.Account, AccountGeneration: accountGeneration(captured),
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
		name, usageHeading, forecastHeading, legend, mainAge, sideAge string
	}{
		{"English", "Subscription usage: used % (time to reset)", "Quota forecast:", "! limit before reset / R reset first / ? awaiting pace / p previous observation", "1m ago", "12m ago"},
		{"Japanese", "利用枠: 使用率（リセットまで）", "利用枠の予測:", "! リセット前に上限 / R リセットが先 / ? 予測待ち / p 前回の観測から推定", "1m 前", "12m 前"},
	} {
		t.Run(locale.name, func(t *testing.T) {
			if locale.name == "Japanese" {
				l10ntest.UseJapanese(t)
			}
			for _, width := range []int{57, 80, 120} {
				withTerminalColumns(t, width)
				code, output := captureStdout(t, func() int {
					return runLsRequest(t.Context(), app, commonOpts{Format: formatText, NoColor: true}, lsRequest{target: constants.PlaceGroupAccount})
				})
				_, quotaOutput, found := strings.Cut(output, locale.usageHeading+"\n")
				lines := strings.Split(strings.TrimSpace(quotaOutput), "\n")
				if code != constants.ExitOK || !found || len(lines) < 4 ||
					!strings.Contains(strings.Join(strings.Fields(lines[0]), " "), "5h 7d") {
					t.Fatalf("width %d exit %d, missing quota table rows: %s", width, code, output)
				}
				want := "codex main 65% (2h0m) !35m p 40% (1h0m) R p"
				wantSide := "codex side 0% (2h0m) ? - " + locale.sideAge
				if width == 57 {
					wantSide = "codex side 0% (2h0m) - " + locale.sideAge
					want = "codex main 65% (2h0m) 40% (1h0m)"
					if len(lines) < 8 || lines[4] != locale.forecastHeading ||
						!strings.HasSuffix(strings.Join(strings.Fields(lines[5]), " "), "5h 7d") ||
						strings.Join(strings.Fields(lines[6]), " ") != "codex main !35m p R p" ||
						strings.Join(strings.Fields(lines[7]), " ") != "codex side ?" {
						t.Fatalf("narrow terminal lost the aligned forecasts: %s", output)
					}
					fiveHour := displayWidth(lines[5][:strings.Index(lines[5], "5h")])
					sidePace := displayWidth(lines[7][:strings.Index(lines[7], "?")])
					if sidePace != fiveHour {
						t.Fatalf("side forecast is in column %d, want 5h in column %d: %s", sidePace, fiveHour, output)
					}
				} else if strings.Contains(quotaOutput, locale.forecastHeading) {
					t.Fatalf("width %d: expected one table: %s", width, output)
				}
				want += " " + locale.mainAge
				if got := strings.Join(strings.Fields(lines[1]), " "); got != want {
					t.Fatalf("width %d: account row = %q, want %q: %s", width, got, want, output)
				}
				if got := strings.Join(strings.Fields(lines[2]), " "); got != wantSide {
					t.Fatalf("width %d: second account row = %q, want %q: %s", width, got, wantSide, output)
				}
				if !strings.Contains(strings.Join(strings.Fields(quotaOutput), " "), locale.legend) ||
					strings.Contains(output, quotaTokenCanary) || strings.Contains(output, "\x1b[") {
					t.Fatalf("width %d: expected a plain legend without private fields: %s", width, output)
				}
				for _, line := range lines {
					if displayWidth(line) > width {
						t.Fatalf("width %d exceeded by %q", width, line)
					}
				}
				t.Logf("width %d\n%s", width, quotaOutput)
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
	if code != constants.ExitOK || strings.Contains(stale, "! limit before reset") || strings.Contains(stale, " reset first") ||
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
	if code != constants.ExitOK ||
		!strings.Contains(strings.Join(strings.Fields(out), " "), "claude side 0% ? 90% (5d0h) !5h20m ap") ||
		!strings.Contains(strings.Join(strings.Fields(out), " "), "a 期間平均 / p 前回の観測から推定") {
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
	second := short
	second.UsedPercent = 20
	older := short
	older.ID, older.Minutes, older.UsedPercent = constants.UsageWindowSevenDay, 10080, 0
	older.ResetsAt = now.Add(2 * 24 * time.Hour)
	for _, tc := range []struct {
		name, tool, want string
		averageLabels    int
		usage            *usageJSON
	}{
		{
			"undated rollout", constants.ToolCodex, "10% (1h0m) ? time unknown", 0,
			&usageJSON{Source: constants.UsageSourceLocal, observedAt: now, Windows: []usagelimit.Window{short}},
		},
		{
			"duplicate full window", constants.ToolCodex, "10% (1h0m) R a 5h 100% (1h0m) 1m ago", 1,
			&usageJSON{Source: constants.UsageSourceLocal, observedAt: now, recordedAt: now, Windows: []usagelimit.Window{short, full}},
		},
		{
			"duplicate forecastable window", constants.ToolCodex, "5h 20% (1h0m) R a 1m ago", 2,
			&usageJSON{Source: constants.UsageSourceLocal, observedAt: now, recordedAt: now, Windows: []usagelimit.Window{short, second}},
		},
		{
			"current Claude sibling", constants.ToolClaude, "10% (1h0m) R a 0% (2d0h) ? 7d (1h0m ago)", 1,
			&usageJSON{
				observedAt: now.Add(-time.Hour), Windows: []usagelimit.Window{older},
				StatuslineFallback: &statuslineFallback{Window: short, ObservedAt: now},
			},
		},
		{
			"prior Claude callback", constants.ToolClaude, "10% (1h0m) 0% (2d0h) ? 1m ago", 0,
			&usageJSON{
				observedAt: now, Windows: []usagelimit.Window{older},
				StatuslineFallback: &statuslineFallback{Window: short, ObservedAt: now, PriorCallback: true},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withTerminalColumns(t, 0)
			_, out := captureStdout(t, func() int {
				rows := []accountItem{{Tool: constants.ToolName(tc.tool), Account: "main", Usage: tc.usage, showQuotaPace: true}}
				printSubscriptionUsage(rows, now, false, false)
				return 0
			})
			lines := strings.Split(strings.TrimSpace(out), "\n")
			if len(lines) < 3 || !strings.HasSuffix(strings.Join(strings.Fields(lines[2]), " "), tc.want) ||
				strings.Count(out, "R a") != tc.averageLabels {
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
	row := accountItem{Tool: constants.ToolName(entry.Tool), Account: entry.Account, capturedAt: capture, Usage: cachedUsageView(entry, entry.Windows, at).report()}
	last := quotaHistorySample{
		Tool: constants.QuotaTool(entry.Tool), Account: entry.Account, AccountGeneration: accountGeneration(capture), ClaudeSource: constants.QuotaHistoryClaudeManaged,
		Sample: usagelimit.Sample{At: at, Window: w},
	}
	for _, tc := range []struct {
		name        string
		source      constants.QuotaHistoryClaudeSource
		resetOffset time.Duration
		want        bool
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
			if points := recentQuotaSamples(history, toolAccount{entry.Tool, entry.Account}, accountGeneration(capture), nil,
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
				Tool: constants.ToolName(receipt.Tool), Account: receipt.Account, capturedAt: capturedAt,
				Usage: cachedUsageView(receipt, receipt.Windows, responseAt).report(),
			}
			last := quotaHistorySample{
				Tool: constants.QuotaTool(receipt.Tool), Account: receipt.Account, AccountGeneration: accountGeneration(capturedAt),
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
		{"estimate counts down", 65, 10, time.Hour, time.Minute, "!34m p"},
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
				Tool: constants.ToolName(receipt.Tool), Account: receipt.Account, capturedAt: captured,
				Usage: cachedUsageView(receipt, receipt.Windows, observed).report(),
			}
			last := quotaHistorySample{
				Tool: constants.QuotaTool(receipt.Tool), Account: receipt.Account, AccountGeneration: accountGeneration(captured),
				Sample: usagelimit.Sample{At: observed, Window: window},
			}
			first := last
			first.Sample = usagelimit.Sample{At: observed.Add(-10 * time.Minute), Window: prior}
			items := []accountItem{row}
			projectListingQuotaForecasts(items, usageCache{Entries: []usageEntry{receipt}}, []quotaHistorySample{first, last}, observed)
			outputAt := func(at time.Time) string {
				_, out := captureStdout(t, func() int {
					printSubscriptionUsage(items, at, true, false)
					return 0
				})
				return out
			}
			if out := outputAt(observed); !strings.Contains(out, "previous observation") {
				t.Fatalf("fixture projected no pace: %s", out)
			}
			out := outputAt(observed.Add(tc.printDelay))
			if tc.want == "" && strings.Contains(out, "previous observation") || tc.want != "" && !strings.Contains(stripANSI(out), tc.want) {
				t.Fatalf("aged pace should render %q: %s", tc.want, out)
			}
			if tc.want != "" && !strings.Contains(out, "\x1b[31m!34m\x1b[0m") ||
				tc.want == "" && strings.Contains(out, "\x1b[31m!") {
				t.Fatalf("only a current ETA should be red: %q", out)
			}
		})
	}
}

// A stored App Server receipt takes its pace from the App Server samples a
// watch recorded for it, never from GET samples, and only while it is fresh.
func TestLsForecastUsesAppServerReceiptAndItsSamples(t *testing.T) {
	const as = constants.QuotaHistoryCodexAppServer
	for _, tc := range []struct {
		name, generic string
		age           time.Duration
		sources       [3]constants.QuotaHistoryCodexSource
		want          string
	}{
		{"App Server samples with unreadable GET cache", "corrupt", time.Minute, [3]constants.QuotaHistoryCodexSource{as, as, as}, "44% (4d23h) !4h39m p 1m ago"},
		{"GET sample between them", "", time.Minute, [3]constants.QuotaHistoryCodexSource{as, "", as}, "44% (4d23h) !4h39m p 1m ago"},
		{"GET samples only", "", time.Minute, [3]constants.QuotaHistoryCodexSource{"", "", ""}, "44% (4d23h) !2d13h ap 1m ago"},
		{"GET receipt with App Server samples", "get", time.Minute, [3]constants.QuotaHistoryCodexSource{as, as, as}, "44% (4d23h) !2d13h ap 1m ago"},
		{"failed refresh after the App Server receipt", "failed", time.Minute, [3]constants.QuotaHistoryCodexSource{as, as, as}, "44% (4d23h) !2d13h ap 1m ago"},
		{"expired estimate", "", 16 * time.Minute, [3]constants.QuotaHistoryCodexSource{as, as, as}, "44% (4d23h) ? 16m ago"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chdirTemp(t)
			app := testApp(t, nil)
			app.usageClient = nil
			captured := app.Now().UTC()
			quotaTestAccount(t, app, constants.ToolCodex, "main", "")
			receivedAt := captured.Add(time.Hour)
			reset := receivedAt.Add(5 * 24 * time.Hour)
			weekly := func(used float64) usagelimit.Window {
				return usagelimit.Window{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: used, ResetsAt: reset}
			}
			app.Now = func() time.Time { return receivedAt }
			if tc.generic != "get" {
				receipt := managedCodexReceipt{CapturedAt: captured, ReceivedAt: receivedAt, Windows: []usagelimit.Window{weekly(44)}}
				app.rememberManagedCodexReceipts(t.Context(), map[string]managedCodexReceipt{"main": receipt}, receivedAt)
			}
			switch tc.generic {
			case "get":
				entry := usageEntry{
					Tool: constants.ToolCodex, Account: "main", Origin: constants.UsageOriginRemote, CapturedAt: captured,
					ObservedAt: receivedAt, ResponseAt: receivedAt, SnapshotAt: receivedAt, Windows: []usagelimit.Window{weekly(44)},
				}
				data, err := json.Marshal(usageCache{SchemaVersion: constants.SchemaVersion, Entries: []usageEntry{entry}})
				if err != nil {
					t.Fatal(err)
				}
				writeFile(t, app.Paths.UsageCacheFile(), string(data))
			case "corrupt":
				writeFile(t, app.Paths.UsageCacheFile(), "{")
			case "failed":
				cache := usageCache{SchemaVersion: constants.SchemaVersion}
				cache.markFailedProbe(toolAccount{constants.ToolCodex, "main"}, captured, receivedAt.Add(30*time.Second))
				saveUsageCache(app.Paths.UsageCacheFile(), cache)
			}
			// Three responses ten minutes apart, rising 2 points each: 56 points
			// at 4 points per 20 minutes reach the limit 280 minutes after the last.
			history := quotaHistory{SchemaVersion: constants.SchemaVersion}
			for i, source := range tc.sources {
				history.Samples = append(history.Samples, quotaHistorySample{
					Tool: constants.ToolCodex, Account: "main", AccountGeneration: accountGeneration(captured), CodexSource: source,
					Sample: usagelimit.Sample{At: receivedAt.Add(time.Duration(i-2) * 10 * time.Minute), Window: weekly(float64(40 + 2*i))},
				})
			}
			if err := writeQuotaHistory(app.quotaHistoryFile(), &history, receivedAt); err != nil {
				t.Fatal(err)
			}
			originalHistory := readFile(t, app.quotaHistoryFile())
			now := receivedAt.Add(tc.age)
			app.Now = func() time.Time { return now }
			withTerminalColumns(t, 120)
			code, output := captureStdout(t, func() int {
				return runLsRequest(t.Context(), app, commonOpts{Format: formatText, NoColor: true}, lsRequest{target: constants.PlaceGroupAccount})
			})
			var row string
			for _, line := range strings.Split(output, "\n") {
				if fields := strings.Fields(line); len(fields) > 2 && fields[0] == "codex" && strings.Contains(line, "%") {
					row = strings.Join(fields[2:], " ")
				}
			}
			if code != constants.ExitOK || row != tc.want {
				t.Fatalf("exit %d, row %q, want %q: %s", code, row, tc.want, output)
			}
			if readFile(t, app.quotaHistoryFile()) != originalHistory {
				t.Fatal("listing changed the quota history")
			}
		})
	}
}

func TestListingAppServerForecastRejectsMismatchedEvidence(t *testing.T) {
	captured := time.Date(2026, 6, 11, 0, 0, 0, 0, time.UTC)
	receivedAt := captured.Add(time.Hour)
	window := func(used float64) usagelimit.Window {
		return usagelimit.Window{ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: used, ResetsAt: receivedAt.Add(5 * 24 * time.Hour)}
	}
	receipt := managedCodexReceipt{CapturedAt: captured, ReceivedAt: receivedAt, Windows: []usagelimit.Window{window(44)}}
	var history []quotaHistorySample
	for i := range 3 {
		history = append(history, quotaHistorySample{
			Tool: constants.ToolCodex, Account: "main", AccountGeneration: accountGeneration(captured), CodexSource: constants.QuotaHistoryCodexAppServer,
			Sample: usagelimit.Sample{At: receivedAt.Add(time.Duration(i-2) * 10 * time.Minute), Window: window(float64(40 + 2*i))},
		})
	}
	now := receivedAt.Add(time.Minute)
	for _, tc := range []struct {
		name   string
		mutate func(*managedCodexReceipt, []quotaHistorySample)
	}{
		{"another capture", func(r *managedCodexReceipt, _ []quotaHistorySample) { r.CapturedAt = captured.Add(time.Second) }},
		{"different observation at same time", func(_ *managedCodexReceipt, points []quotaHistorySample) { points[2].Window.UsedPercent++ }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			usage := receipt.liveView(now).report()
			altered, points := receipt, slices.Clone(history)
			tc.mutate(&altered, points)
			items := []accountItem{{Tool: constants.ToolCodex, Account: "main", Usage: usage, capturedAt: captured}}
			projectListingQuotaForecasts(items, usageCache{managedCodex: map[string]managedCodexReceipt{"main": altered}}, points, now)
			if len(items[0].forecasts) != 0 {
				t.Fatalf("mismatched evidence produced a forecast: %+v", items[0].forecasts)
			}
		})
	}
}
