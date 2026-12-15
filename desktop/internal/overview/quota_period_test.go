package overview

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

// The CLI's TestQuotaAccountHistoryContract writes this report: a 5h period
// whose previous period reaches 100% under the scenario, and a 7d period with
// a source change whose previous period is saturated, so no scenario.
var (
	contractGeneration = time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	contractShortReset = testNow.Add(3 * time.Hour)
	contractWeekReset  = testNow.Add(48 * time.Hour)
)

func contractReport(t *testing.T) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "quota-history-account.json"))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// editReport rewrites the contract report through generic JSON.
func editReport(t *testing.T, edit func(report map[string]any)) []byte {
	t.Helper()
	var report map[string]any
	if err := json.Unmarshal(contractReport(t), &report); err != nil {
		t.Fatal(err)
	}
	edit(report)
	raw, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func reportPeriod(report map[string]any, i int) map[string]any {
	return report["periods"].([]any)[i].(map[string]any)
}

func firstPoint(record map[string]any) map[string]any {
	segment := record["segments"].([]any)[0].(map[string]any)
	return segment["points"].([]any)[0].(map[string]any)
}

func contractRow() Account {
	return Account{
		Tool: "claude", Name: "main", QuotaGeneration: quotaRecordTime{contractGeneration},
		Usage: withCLIDeadlines(&Reading{Source: "cache", ObservedAt: testNow.Add(-2 * time.Minute), Windows: []Window{
			{ID: "five_hour", Minutes: 300, Used: 51.5, ResetsAt: contractShortReset},
			{ID: "seven_day", Minutes: 10080, Used: 30, ResetsAt: contractWeekReset},
		}}, testNow),
	}
}

func contractSeries(t *testing.T) []quotaPeriodSeries {
	t.Helper()
	generation, series, err := decodeQuotaPeriods(contractReport(t), "claude", "main", testNow)
	if err != nil || !generation.Equal(contractGeneration) {
		t.Fatalf("contract report rejected: %v %v", generation, err)
	}
	return series
}

func TestQuotaPeriodDecodeKeepsCurrentPreviousAndScenario(t *testing.T) {
	series := contractSeries(t)
	if len(series) != 2 {
		t.Fatalf("series = %+v", series)
	}
	short, week := series[0], series[1]
	if short.current.points != 24 || short.previous == nil || short.previous.points != 30 || short.scenario == nil ||
		short.scenario.limitBy.Sub(short.scenario.limitAfter) != 10*time.Minute || !short.current.resetsAt.Equal(contractShortReset) {
		t.Fatalf("5h = %+v %+v %+v", short.current, short.previous, short.scenario)
	}
	if week.current.points != 360 || len(week.current.segments) != 2 || week.current.segments[0].source == week.current.segments[1].source ||
		week.previous == nil || week.previous.points != 504 || week.scenario != nil {
		t.Fatalf("7d = %d %d %+v", week.current.points, len(week.current.segments), week.scenario)
	}
	// The pace scale includes the previous period: it rose 3 points per 10 minutes.
	if short.peakRate != 18 {
		t.Fatalf("peak = %v", short.peakRate)
	}
	for name, raw := range map[string][]byte{
		"another account": editReport(t, func(r map[string]any) { r["account"] = "side" }),
		"no generation":   editReport(t, func(r map[string]any) { delete(r, "quota_generation") }),
		"previous after the current start": editReport(t, func(r map[string]any) {
			reportPeriod(r, 0)["previous"].(map[string]any)["resets_at"] = contractShortReset.Add(-time.Hour)
		}),
		"gap in a segment": editReport(t, func(r map[string]any) {
			segment := reportPeriod(r, 0)["current"].(map[string]any)["segments"].([]any)[0].(map[string]any)
			points := segment["points"].([]any)
			segment["points"] = append(points[:1], points[5:]...)
		}),
		"decrease in a segment": editReport(t, func(r map[string]any) {
			firstPoint(reportPeriod(r, 0)["current"].(map[string]any))["used_percent"] = 90
		}),
		"future observation": editReport(t, func(r map[string]any) {
			firstPoint(reportPeriod(r, 0)["current"].(map[string]any))["observed_at"] = testNow.Add(time.Second)
		}),
		"scenario off the anchor": editReport(t, func(r map[string]any) {
			reportPeriod(r, 0)["if_previous_period_repeats"].(map[string]any)["anchor_used_percent"] = 50
		}),
		"scenario with both ends": editReport(t, func(r map[string]any) {
			s := reportPeriod(r, 0)["if_previous_period_repeats"].(map[string]any)
			s["through_at"], s["through_used_percent"] = testNow.Add(time.Hour), 60
		}),
		"scenario past the reset": editReport(t, func(r map[string]any) {
			reportPeriod(r, 0)["if_previous_period_repeats"].(map[string]any)["limit_by"] = contractShortReset.Add(time.Minute)
		}),
		"scenario without previous": editReport(t, func(r map[string]any) { delete(reportPeriod(r, 0), "previous") }),
		"wrong length":              editReport(t, func(r map[string]any) { reportPeriod(r, 1)["minutes"] = 300 }),
	} {
		if _, _, err := decodeQuotaPeriods(raw, "claude", "main", testNow); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	empty := editReport(t, func(r map[string]any) { r["periods"] = []any{} })
	if _, series, err := decodeQuotaPeriods(empty, "claude", "main", testNow); err != nil || len(series) != 0 {
		t.Fatalf("an empty report was rejected: %v", err)
	}
}

func contractView(t *testing.T, a *App, series []quotaPeriodSeries) (*ui.Tester, func(id string) ui.AccessInfo) {
	t.Helper()
	a.live = true
	row := contractRow()
	a.quotaPeriod = &quotaPeriodFetch{key: quotaPeriodKey(row), accountKey: row.key(), generation: contractGeneration, series: series}
	view := ui.NewTester(func(c *ui.Context) { a.quotaDetail(c, row, testNow) }, 420, 1100)
	return view, func(id string) ui.AccessInfo { t.Helper(); return findChart(t, view, id) }
}

func TestAccountDetailComparesThePreviousPeriod(t *testing.T) {
	a := testApp()
	view, chart := contractView(t, a, contractSeries(t))
	if !view.HasText("History (reset period)") || !view.HasText("Last 24h") {
		t.Fatalf("period chart or range missing: %v", view.Texts())
	}
	short, week := chart("5h"), chart("7d")
	for _, want := range []string{"24 readings", "Used 40% to 52%", "Dashed line: previous period", a.text("quotaEvenUseGuide")} {
		if !strings.Contains(short.Name, want) {
			t.Fatalf("5h label lacks %q: %q", want, short.Name)
		}
	}
	if !strings.Contains(week.Name, "360 readings") || !strings.Contains(week.Name, "1 breaks") {
		t.Fatalf("7d label did not keep the source change apart: %q", week.Name)
	}
	scenario := "If the previous period repeats: reaches 100% between " +
		quotaPeriodTime(testNow.Add(150*time.Minute)) + " and " + quotaPeriodTime(testNow.Add(160*time.Minute)) + "."
	// TestQuotaPeriodScenarioShortForm owns the date rule; this checks the wiring.
	after, by := testNow.Add(150*time.Minute), testNow.Add(160*time.Minute)
	shortScenario := "Previous pace: limit " + quotaPeriodShortTime(after, testNow) + "–" + quotaPeriodShortTime(by, after)
	if item, ok := view.Access(shortScenario); !ok || item.Description != scenario ||
		strings.Count(strings.Join(view.Texts(), "\n"), "Previous pace") != 1 {
		t.Fatalf("scenario text = %+v %v", item, view.Texts())
	}
	// Once its reading is fifteen minutes old, the scenario is no longer shown.
	stale := ui.NewTester(func(c *ui.Context) { a.quotaDetail(c, contractRow(), testNow.Add(13*time.Minute)) }, 420, 1100)
	if strings.Contains(strings.Join(stale.Texts(), "\n"), "Previous pace") {
		t.Fatalf("a stale scenario stayed: %v", stale.Texts())
	}
	// The newest reading is the default readout; Left steps to the reading before it.
	newest := quotaPeriodTime(testNow.Add(-2*time.Minute)) + " · 51.5% used"
	if !view.HasText(newest) {
		t.Fatalf("newest readout missing: %v", view.Texts())
	}
	if !view.HasText(quotaPeriodTime(testNow.Add(-3*time.Minute)) + " · 29.92% used") {
		t.Fatalf("weekly percentage readout is missing or overprecise: %v", view.Texts())
	}
	writeTestPNG(t, os.Getenv("KAE_QUOTA_HISTORY_RENDER_DIR"), "period-comparison-cumulative-420", view.Image())
	rect, ok := view.Find(short.Name)
	if !ok {
		t.Fatal("5h chart not found")
	}
	view.Press(rect.X+rect.W-4, rect.Y+rect.H/2)
	view.Release(rect.X+rect.W-4, rect.Y+rect.H/2)
	view.Frame()
	view.Key(0, ui.KeyLeft)
	view.Frame()
	before := quotaPeriodTime(testNow.Add(-7*time.Minute)) + " · 51% used"
	if !view.HasText(before) {
		t.Fatalf("Left did not select the earlier reading: %v", view.Texts())
	}
	// Pointing at the chart's middle selects the reading nearest that time.
	view.Move(rect.X+3+(rect.W-6)/2, rect.Y+rect.H/2)
	view.Frame()
	// Readings end before the middle of the period, so the newest is nearest.
	if !view.HasText(newest) {
		t.Fatalf("pointer did not select the nearest reading: %v", view.Texts())
	}
	view.Key(0, ui.KeyHome)
	view.Frame()
	if !view.HasText(quotaPeriodTime(testNow.Add(-117*time.Minute)) + " · 40% used") {
		t.Fatalf("Home did not select the first reading: %v", view.Texts())
	}

	if err := view.Click("Pace"); err != nil {
		t.Fatal(err)
	}
	if a.quotaPeriodView != quotaPeriodPaceView || !view.HasText("20 pt/h") {
		t.Fatalf("pace was not scaled to the observed periods: %v", view.Texts())
	}
	writeTestPNG(t, os.Getenv("KAE_QUOTA_HISTORY_RENDER_DIR"), "period-comparison-pace-420", view.Image())

	if err := view.Click("Last 24h"); err != nil {
		t.Fatal(err)
	}
	if a.quotaPeriodRange != quotaPeriodRecentRange {
		t.Fatal("recent range was not selected")
	}
	// The label counts the readings drawn: 72 at 20-minute steps in 24 hours.
	if label := chart("7d").Name; !strings.Contains(label, a.exactMinuteTime(testNow.Add(-24*time.Hour))) ||
		!strings.Contains(label, "72 readings") {
		t.Fatalf("7d range did not narrow to 24 hours: %q", label)
	}
	if label := chart("5h").Name; !strings.Contains(label, a.exactMinuteTime(contractShortReset.Add(-5*time.Hour))) {
		t.Fatalf("5h range changed: %q", label)
	}
	writeTestPNG(t, os.Getenv("KAE_QUOTA_HISTORY_RENDER_DIR"), "period-comparison-recent-420", view.Image())
}

func TestAccountDetailOmitsAbsentPreviousEvidence(t *testing.T) {
	series := contractSeries(t)
	for i := range series {
		series[i].previous, series[i].scenario = nil, nil
	}
	a := testApp()
	view, chart := contractView(t, a, series)
	if strings.Contains(chart("5h").Name, "previous") || strings.Contains(strings.Join(view.Texts(), "\n"), "previous") {
		t.Fatalf("a previous label appeared without evidence: %v", view.Texts())
	}
	a.Japanese = true
	view.Frame()
	if strings.Contains(strings.Join(view.Texts(), "\n"), "前回") {
		t.Fatalf("Japanese previous label without evidence: %v", view.Texts())
	}
	series = contractSeries(t)
	a = testApp()
	a.Japanese = true
	view, _ = contractView(t, a, series)
	after, by := testNow.Add(150*time.Minute), testNow.Add(160*time.Minute)
	if item, ok := view.Access("前回ペース: " + quotaPeriodShortTime(after, testNow) + "〜" +
		quotaPeriodShortTime(by, after) + " に上限"); !ok || !strings.HasPrefix(item.Description, "前回と同じ使い方なら、") {
		t.Fatalf("Japanese scenario missing: %v", view.Texts())
	}
}

func TestQuotaPeriodAttachesOnlyToTheSameCaptureAndReset(t *testing.T) {
	series := contractSeries(t)
	for name, edit := range map[string]func(*Account){
		"other generation": func(row *Account) { row.QuotaGeneration.Time = contractGeneration.Add(time.Second) },
		"other account":    func(row *Account) { row.Name = "side" },
		"other reset": func(row *Account) {
			row.Usage.Windows[0].ResetsAt = contractShortReset.Add(2 * time.Second)
			row.Usage.Windows[1].ResetsAt = contractWeekReset.Add(-2 * time.Second)
		},
	} {
		t.Run(name, func(t *testing.T) {
			a := testApp()
			a.live = true
			row := contractRow()
			a.quotaPeriod = &quotaPeriodFetch{key: quotaPeriodKey(row), accountKey: row.key(), generation: contractGeneration, series: series}
			edit(&row)
			view := ui.NewTester(func(c *ui.Context) { a.quotaDetail(c, row, testNow) }, 420, 600)
			if view.HasText(a.text("quotaPeriodTitle")) || view.HasText("Previous pace") {
				t.Fatalf("period attached across %s", name)
			}
		})
	}
}

func TestQuotaPeriodFetchUsesThePublicAccountHistory(t *testing.T) {
	var requests []runner.ReadRequest
	generation := contractGeneration
	reader, err := NewReader("/opt/kae/bin/kae", func(_ context.Context, request runner.ReadRequest) (runner.ReadResult, error) {
		requests = append(requests, request)
		raw := contractReport(t)
		if !generation.Equal(contractGeneration) {
			raw = editReport(t, func(r map[string]any) { r["quota_generation"] = generation })
		}
		return runner.ReadResult{Stdout: raw}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	published := make(chan func(), 2)
	a := testApp()
	a.live, a.Reader, a.Publish = true, reader, func(f func()) { published <- f }
	row := contractRow()
	a.ensureQuotaPeriod(row)
	(<-published)()
	row.QuotaObservedAt = testNow.Add(time.Minute)
	a.ensureQuotaPeriod(row)
	if len(requests) != 1 || !slices.Equal(requests[0].Args, []string{"quota", "history", "--account", "claude/main", "--json"}) {
		t.Fatalf("period requests = %+v", requests)
	}
	if s, ok := a.quotaPeriodFor(row, row.Usage.Windows[0]); !ok || s.current.points != 24 {
		t.Fatalf("fetched period not attached: %+v", a.quotaPeriod)
	}
	// A new reading refreshes in place; the earlier result stays until then.
	a.selectQuotaPeriodPoint("five_hour", quotaPeriodSelection{point: forecastTrendPoint{at: testNow.Add(-7 * time.Minute)}})
	row.Usage.Observation = &Observation{RecordedAt: quotaRecordTime{testNow}}
	a.ensureQuotaPeriod(row)
	if s, ok := a.quotaPeriodFor(row, row.Usage.Windows[0]); !ok || s.scenario != nil || a.quotaPeriodPoint == nil {
		t.Fatal("the period or its selection disappeared before the refresh completed")
	}
	(<-published)()
	// A report for another capture generation attaches nothing.
	generation = generation.Add(time.Second)
	row.Usage.Observation.RecordedAt.Time = testNow.Add(time.Second)
	a.ensureQuotaPeriod(row)
	(<-published)()
	if _, ok := a.quotaPeriodFor(row, row.Usage.Windows[0]); ok || len(requests) != 3 {
		t.Fatalf("a period from another capture generation attached: %d", len(requests))
	}
	a.cancelAccountDetailChecks()
	if a.quotaPeriod != nil || a.quotaPeriodPoint != nil {
		t.Fatal("closing the detail kept its period read or selection")
	}
}

func TestQuotaPeriodNarrowChartAndSmallPace(t *testing.T) {
	a := testApp()
	series := contractSeries(t)[0]
	view := ui.NewTester(func(c *ui.Context) { a.quotaPeriodChart(c, series, testNow, savedEstimate{}) }, 320, 600)
	items := view.AccessAll()
	idx := slices.IndexFunc(items, func(item ui.AccessInfo) bool { return item.Role == ui.RoleImage })
	if idx < 0 {
		t.Fatal("narrow chart absent")
	}
	item := items[idx]
	r, ok := view.Find(item.Name)
	if !ok || r.W <= 0 || r.X < 0 || r.X+r.W > 320 {
		t.Fatalf("narrow chart bounds: %+v", r)
	}
	view.Key(0, ui.KeyTab)
	view.Frame()
	view.Key(0, ui.KeyHome)
	view.Frame()
	if !view.HasText(quotaPeriodTime(testNow.Add(-117*time.Minute)) + " · 40% used") {
		t.Fatal("keyboard focus did not reach narrow chart")
	}
	choice := quotaPeriodSelection{rate: &quotaPeriodRate{perHour: .006}}
	if text := a.quotaPeriodReadout(choice, true); !strings.Contains(text, "0.006 pt/h") {
		t.Fatal(text)
	}
}

func TestQuotaPeriodReadRequiresResetAndPausesWhileOccluded(t *testing.T) {
	a := testApp()
	reader, err := NewReader("/opt/kae/bin/kae", func(context.Context, runner.ReadRequest) (runner.ReadResult, error) { return runner.ReadResult{}, nil })
	if err != nil {
		t.Fatal(err)
	}
	a.live, a.Reader, a.Publish = true, reader, func(func()) {}
	row := contractRow()
	current := []Window{{ID: "five_hour"}, {ID: "extra", ResetsAt: contractShortReset}}
	view := ui.NewTester(func(c *ui.Context) { a.quotaPeriodCharts(c, row, current, testNow, nil) }, 320, 600)
	if a.quotaPeriod != nil {
		t.Fatal("read without a standard window with a reset")
	}
	view.SetWindowHidden(true)
	current = row.Usage.Windows
	view.Frame()
	if a.quotaPeriod != nil {
		t.Fatal("hidden frame started a read")
	}
	a.detailOpen = true
	view.Frame()
	first := a.quotaPeriod
	if first == nil {
		t.Fatal("opening account detail while occluded did not read history")
	}
	defer a.cancelQuotaPeriod()
	row.Usage.ObservedAt = testNow.Add(time.Minute)
	view.Frame()
	if a.quotaPeriod != first {
		t.Fatal("an occluded frame replaced the open detail's history read")
	}
}

func TestQuotaPeriodLargeReport(t *testing.T) {
	var raw bytes.Buffer
	err := json.Indent(&raw, contractReport(t), "", strings.Repeat(" ", 64))
	if err != nil || raw.Len() <= 1<<20 {
		t.Fatalf("invalid large fixture: %d bytes, %v", raw.Len(), err)
	}
	if _, series, err := decodeQuotaPeriods(raw.Bytes(), "claude", "main", testNow); err != nil || len(series) != 2 {
		t.Fatalf("large period report rejected: %v", err)
	}
}

func TestQuotaPeriodRecentRangeEndsAtLastElapsedTime(t *testing.T) {
	weekly := contractSeries(t)[1]
	span := weekly.span()
	now := span.start.Add(time.Hour)
	if got := weekly.view(true, now); !got.start.Equal(span.start) || !got.end.Equal(now) {
		t.Fatalf("early period range = %v", got)
	}
	if got := weekly.view(true, span.end.Add(time.Hour)); !got.start.Equal(span.end.Add(-24*time.Hour)) || !got.end.Equal(span.end) {
		t.Fatalf("completed period range = %v", got)
	}
}

func TestQuotaPeriodPaceMarkerRequiresMeasuredInterval(t *testing.T) {
	choice := quotaPeriodSelection{point: forecastTrendPoint{used: 43}}
	if value, ok := choice.markerValue(false); !ok || value != 43 {
		t.Fatalf("cumulative marker = %v, %v", value, ok)
	}
	if _, ok := choice.markerValue(true); ok {
		t.Fatal("missing interval produced pace marker")
	}
	choice.rate = &quotaPeriodRate{}
	if value, ok := choice.markerValue(true); !ok || value != 0 {
		t.Fatalf("measured zero pace marker = %v, %v", value, ok)
	}
}

// An early reset that a provider reading confirmed ends the previous period
// before the current one starts; the CLI reports it as the previous period
// only when all its observations precede the current period's first one
// (PRODUCT.md § Early provider resets).
func TestQuotaPeriodDecodeAcceptsAnInterruptedPreviousPeriod(t *testing.T) {
	now := time.Date(2026, 12, 21, 5, 5, 0, 0, time.UTC)
	point := func(at string, used float64) map[string]any {
		return map[string]any{"observed_at": at, "used_percent": used}
	}
	tool := "claude"
	report := func(previousPoints ...map[string]any) []byte {
		segments := []any{}
		for _, p := range previousPoints {
			segments = append(segments, map[string]any{"source": "managed_sdk", "points": []any{p}})
		}
		raw, err := json.Marshal(map[string]any{
			"schema_version": 1, "tool": tool, "account": "main", "quota_generation": "2026-12-01T00:00:00Z",
			"periods": []any{map[string]any{
				"id": "seven_day", "minutes": 10080,
				"current": map[string]any{"resets_at": "2026-12-28T04:00:00Z", "segments": []any{map[string]any{
					"source": "managed_sdk", "points": []any{point("2026-12-21T04:50:00Z", 0), point("2026-12-21T05:00:00Z", 1)},
				}}},
				"previous": map[string]any{"resets_at": "2026-12-24T09:00:00Z", "segments": segments},
			}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	_, series, err := decodeQuotaPeriods(report(point("2026-12-20T09:10:00Z", 32)), "claude", "main", now)
	if err != nil || len(series) != 1 || series[0].previous == nil || !series[0].previous.resetsAt.Equal(time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)) {
		t.Fatalf("interrupted previous period rejected: %+v %v", series, err)
	}
	if _, _, err := decodeQuotaPeriods(report(point("2026-12-20T09:10:00Z", 32), point("2026-12-21T04:55:00Z", 33)), "claude", "main", now); err == nil {
		t.Fatal("a previous period observed after the current one began was accepted")
	}
	// Codex relative resets move with each read, so only Claude has
	// interrupted periods.
	tool = "codex"
	if _, _, err := decodeQuotaPeriods(report(point("2026-12-20T09:10:00Z", 32)), "codex", "main", now); err == nil {
		t.Fatal("a Codex previous period after the current start was accepted")
	}
}

func TestQuotaPeriodScenarioShortForm(t *testing.T) {
	now := time.Date(2026, 11, 16, 19, 0, 0, 0, time.Local)
	at := func(hour, minute int) time.Time { return time.Date(2026, 11, 16, hour, minute, 0, 0, time.Local) }
	for _, tc := range []struct {
		name              string
		scenario          quotaPeriodScenario
		english, japanese string
	}{
		{
			"limit today",
			quotaPeriodScenario{limitAfter: at(20, 30), limitBy: at(20, 40)},
			"Previous pace: limit 20:30–20:40", "前回ペース: 20:30〜20:40 に上限",
		},
		{
			"limit past midnight",
			quotaPeriodScenario{limitAfter: at(23, 50), limitBy: at(24, 10)},
			"Previous pace: limit 23:50–11/17 00:10", "前回ペース: 23:50〜11/17 00:10 に上限",
		},
		{
			"limit tomorrow",
			quotaPeriodScenario{limitAfter: at(25, 0), limitBy: at(25, 20)},
			"Previous pace: limit 11/17 01:00–01:20", "前回ペース: 11/17 01:00〜01:20 に上限",
		},
		{
			"readings end",
			quotaPeriodScenario{throughAt: at(21, 0), throughUsed: 85},
			"Previous pace: 85% at 21:00, end of its readings", "前回ペース: 21:00 に 85%（前回の観測はここまで）",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scenario := tc.scenario
			scenario.anchorAt = now.Add(-time.Minute)
			s := quotaPeriodSeries{scenario: &scenario}
			a := testApp()
			for _, want := range []struct {
				japanese    bool
				short, lead string
			}{{false, tc.english, "If the previous period repeats: "}, {true, tc.japanese, "前回と同じ使い方なら、"}} {
				a.Japanese = want.japanese
				short, full := a.quotaPeriodScenarioText(s, now)
				if short != want.short || !strings.HasPrefix(full, want.lead) {
					t.Errorf("got %q / %q, want %q with the full sentence", short, full, want.short)
				}
			}
		})
	}
}

func TestQuotaPeriodChartKeepsCountAndPreviousSentenceAccessible(t *testing.T) {
	a := testApp()
	series := contractSeries(t)
	view, chart := contractView(t, a, series)
	texts := view.Texts()
	if !slices.Contains(texts, "5h") || slices.ContainsFunc(texts, func(s string) bool {
		return strings.HasPrefix(s, "5h · ") && strings.Contains(s, "readings")
	}) {
		t.Fatalf("the chart caption still shows the reading count: %v", texts)
	}
	short := series[0]
	legend, full := a.quotaPeriodPreviousLegend(short)
	start := short.previous.resetsAt.Add(-short.length())
	// The legend drops the end's date only when the previous period ends on its
	// start's local day, which depends on the zone the test runs in.
	end := short.previous.resetsAt
	endText := quotaPeriodTime(end)
	if start.Local().Format(time.DateOnly) == end.Local().Format(time.DateOnly) {
		endText = end.Local().Format("15:04")
	}
	wantLegend := "Dashed: previous " + quotaPeriodTime(start) + "–" + endText
	if !slices.Contains(texts, legend) || slices.Contains(texts, full) || legend != wantLegend {
		t.Fatalf("previous legend %q is not the short visible form of %q: %v", legend, full, texts)
	}
	if name := chart("5h").Name; !strings.Contains(name, "24 readings") || !strings.Contains(name, full) {
		t.Fatalf("the chart's accessible label lost the count or the previous period: %q", name)
	}
}

// chartedSavedRow is contractRow with a saved 5h segment that ends in the
// charted reset period, and the period charts loaded.
func chartedSavedRow(t *testing.T, a *App) Account {
	t.Helper()
	a.live = true
	a.collectionState = "collecting"
	row := contractRow()
	row.QuotaState = "sampled"
	row.QuotaHistory = quotaOverviewHistory{{
		ID: "five_hour", Minutes: 300, ResetsAt: contractShortReset, State: "reset_first",
		Trend: forecastTrend{{at: testNow.Add(-30 * time.Minute), used: 48}, {at: testNow.Add(-2 * time.Minute), used: 51.5}},
	}}
	a.quotaPeriod = &quotaPeriodFetch{key: quotaPeriodKey(row), accountKey: row.key(), generation: contractGeneration, series: contractSeries(t)}
	return row
}

func TestChartedPeriodCarriesItsSavedEstimate(t *testing.T) {
	a := testApp()
	row := chartedSavedRow(t, a)
	view := ui.NewTester(func(c *ui.Context) { a.quotaDetail(c, row, testNow) }, 420, 1100)
	saved := row.QuotaHistory[0]
	estimate := a.historicalQuotaEstimate(saved, testNow.Add(-2*time.Minute))
	reason := a.forecastUnavailableReason(row, row.Usage.Windows[0], testNow)
	t.Run("estimate under its chart", func(t *testing.T) {
		if view.HasText("5h · 52% used") {
			t.Fatalf("the saved segment was repeated beside the chart that plots it: %v", view.Texts())
		}
		item, ok := view.Access(estimate)
		if !ok || item.Description != a.quotaHistoryDescription(saved) || strings.Count(strings.Join(view.Texts(), "\n"), estimate) != 1 {
			t.Fatalf("the saved estimate did not move under the chart: %+v %v", item, view.Texts())
		}
		rect, found := view.Find(estimate)
		if !found || rect.Y < findChart(t, view, "5h").Bounds.Y || rect.Y > findChart(t, view, "7d").Bounds.Y {
			t.Fatalf("the saved estimate is not under the 5h chart: %+v", rect)
		}
	})
	t.Run("reason folds into the heading", func(t *testing.T) {
		heading, ok := view.AccessByRole(ui.RoleHeading, "5h · "+a.quotaCapacity(row.Usage.Windows[0], false))
		if !ok || !strings.Contains(heading.Description, reason) {
			t.Fatalf("the folded reason left the period heading: %+v", heading)
		}
		var beside []ui.AccessInfo
		for _, item := range view.AccessAll() {
			if item.Role != ui.RoleHeading && (item.Name == reason || item.Description == reason) {
				beside = append(beside, item)
			}
		}
		// Only the 7d period, without a saved estimate, has a Forecast line.
		if len(beside) != 1 || beside[0].Role == ui.RoleImage {
			t.Fatalf("want only the 7d Forecast line, got %+v", beside)
		}
	})
	t.Run("details list every reason", func(t *testing.T) {
		if err := view.Click(a.text("quotaObservationDetails")); err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"5h: " + reason, "7d: " + reason} {
			if !view.HasText(want) {
				t.Fatalf("the estimate-and-response details lack %q: %v", want, view.Texts())
			}
		}
	})
}

func TestChartedPeriodKeepsFailedAndWaitingReasons(t *testing.T) {
	for _, tc := range []struct {
		name string
		set  func(*App, *Account)
		word string
	}{
		{"read failed", func(_ *App, row *Account) { row.QuotaState = "request_failed" }, "forecastAttentionReadFailed"},
		{"authentication rejected", func(_ *App, row *Account) { row.RequestAuthentication = quotaRequestAuthRejected }, "forecastAttentionReadFailed"},
		{"not collecting", func(a *App, row *Account) { row.QuotaState, a.collectionState = "pending", "stopped" }, "forecastAttentionNotCollecting"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, japanese := range []bool{false, true} {
				a := testApp()
				a.Japanese = japanese
				row := chartedSavedRow(t, a)
				tc.set(a, &row)
				view := ui.NewTester(func(c *ui.Context) { a.quotaDetail(c, row, testNow) }, 420, 1100)
				reason, _, _ := a.periodForecastText(row, row.Usage.Windows[0], 0, testNow, false, true)
				if !view.HasText(a.historicalQuotaEstimate(row.QuotaHistory[0], testNow.Add(-2*time.Minute))) {
					t.Fatalf("the saved estimate left its chart: %v", view.Texts())
				}
				words := 0
				for _, item := range view.AccessAll() {
					if item.Name == a.text(tc.word) && item.Description == reason {
						words++
					}
				}
				if words != 2 || !view.HasText(reason) {
					t.Fatalf("Japanese=%t: want %q beside both periods with the reason %q, got %d: %v", japanese, a.text(tc.word), reason, words, view.Texts())
				}
				heading, _ := view.AccessByRole(ui.RoleHeading, ("5h"+testSeparator(a.Japanese))+a.quotaCapacity(row.Usage.Windows[0], false))
				if strings.Contains(heading.Description, reason) {
					t.Fatalf("a failed or waiting reason was folded into the heading: %+v", heading)
				}
			}
		})
	}
}

func TestSavedSegmentOfAnotherResetStaysListed(t *testing.T) {
	a := testApp()
	row := chartedSavedRow(t, a)
	row.QuotaHistory[0].ResetsAt = contractShortReset.Add(-5 * time.Hour)
	view := ui.NewTester(func(c *ui.Context) { a.quotaDetail(c, row, testNow) }, 420, 1100)
	if !view.HasText("5h · 52% used") {
		t.Fatalf("a saved segment of the previous reset period left its own line: %v", view.Texts())
	}
	reason := a.forecastUnavailableReason(row, row.Usage.Windows[0], testNow)
	heading, _ := view.AccessByRole(ui.RoleHeading, "5h · "+a.quotaCapacity(row.Usage.Windows[0], false))
	if strings.Contains(heading.Description, reason) {
		t.Fatalf("the reason folded under an estimate the chart does not carry: %+v", heading)
	}
}

// hasAccessDescription reports whether an element carries description, as a
// short word or icon does for the full reason it stands for.
func hasAccessDescription(view *ui.Tester, description string) bool {
	return slices.ContainsFunc(view.AccessAll(), func(item ui.AccessInfo) bool { return item.Description == description })
}

// The inset card opens with the two period cards and the 5h period's whole
// plot in view, from its 100% tick to the time line under it, with History
// after the cards and no Current usage heading above them.
func TestInsetDetailShowsTheWholeFiveHourPlot(t *testing.T) {
	for _, japanese := range []bool{false, true} {
		for _, size := range []struct {
			width int
			scale float32
		}{{450, 1}, {450, 1.5}, {360, 1}} {
			name := fmt.Sprintf("ja-%t-%d-%.1fx", japanese, size.width, size.scale)
			t.Run(name, func(t *testing.T) {
				a := testApp()
				a.Japanese, a.live, a.collectionState = japanese, true, "collecting"
				row := usageStateRow(51.5, 30, 0)
				a.Accounts = []Account{row}
				a.openDetail(row.key())
				a.quotaPeriod = &quotaPeriodFetch{key: quotaPeriodKey(row), accountKey: row.key(), generation: contractGeneration, series: contractSeries(t)}
				view := ui.NewTesterWith(a.View, size.width, 620, ui.TesterOptions{Preferences: ui.Preferences{TextScale: size.scale, ReduceMotion: true}})
				if _, ok := view.AccessByRole(ui.RoleHeading, a.text("usageCurrentTitle")); ok {
					t.Fatal("Current usage heads the cards instead of Reading and authentication")
				}
				chartName := "5h period"
				if japanese {
					chartName = "5h の期間"
				}
				var chart ui.AccessInfo
				for _, item := range view.AccessAll() {
					if item.Role == ui.RoleImage && strings.HasPrefix(item.Name, chartName) {
						chart = item
						break
					}
				}
				viewport, ok := view.AccessByRole(ui.RoleScroll, a.text("details"))
				if !ok || chart.Name == "" {
					t.Fatalf("missing the card or its 5h chart: card=%+v chart=%+v", viewport, chart)
				}
				heading := func(text string) ui.AccessInfo {
					item, ok := view.AccessByRole(ui.RoleHeading, text)
					if !ok {
						t.Fatalf("missing heading %q", text)
					}
					return item
				}
				if first, history := heading(a.joinParts("5h", a.quotaCapacity(row.Usage.Windows[0], false))), heading(a.text("quotaPeriodTitle")); history.Bounds.Y <= first.Bounds.Y {
					t.Fatalf("History must follow the period cards: %+v %+v", first.Bounds, history.Bounds)
				}
				writeTestPNG(t, os.Getenv("KAE_USAGE_DETAIL_RENDERS"), "inset-"+name, view.Image())
				if size.width != 450 || size.scale != 1 {
					return
				}
				// The time line under the plot names the latest reading.
				clock := testNow.Add(-2 * time.Minute).Local().Format("01/02 15:04")
				timeLine := clock + " · 51.5% used"
				if japanese {
					timeLine = clock + " 時点で 51.5% 使用"
				}
				// Find and Bounds give the part inside the visible range, so the
				// plot and the line are whole when they are as tall as an axis
				// label, which is not cut, and as the plot's quotaPlotHeight.
				axis, axisFound := view.Find("100%")
				line, found := view.Find(timeLine)
				if !axisFound || !found {
					t.Fatalf("missing the plot's axis or time line: %q", view.Texts())
				}
				if chart.Offscreen || chart.Bounds.H < 0.95*quotaPlotHeight || line.H < 0.95*axis.H {
					t.Fatalf("the 5h plot or its time line is cut: plot %v of %v, line %v of %v", chart.Bounds.H, quotaPlotHeight, line.H, axis.H)
				}
				// The line keeps a margin above the card's lower edge.
				if room := viewport.Bounds.Y + viewport.Bounds.H - (line.Y + line.H); room < 6 {
					t.Fatalf("the time line is %v points above the card's edge, want 6", room)
				}
			})
		}
	}
}

func findChart(t *testing.T, view *ui.Tester, id string) ui.AccessInfo {
	t.Helper()
	for _, item := range view.AccessAll() {
		if item.Role == ui.RoleImage && strings.HasPrefix(item.Name, id+" period") {
			return item
		}
	}
	t.Fatalf("no %s chart in %v", id, view.Texts())
	return ui.AccessInfo{}
}
