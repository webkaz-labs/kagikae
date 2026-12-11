package overview

import (
	"bytes"
	"context"
	"encoding/json"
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
	view := ui.NewTester(func(c *ui.Context) { a.quotaDetail(c, row, testNow, false) }, 420, 1100)
	chart := func(id string) ui.AccessInfo {
		t.Helper()
		for _, item := range view.AccessAll() {
			if item.Role == ui.RoleImage && strings.HasPrefix(item.Name, id+" period") {
				return item
			}
		}
		t.Fatalf("no %s chart in %v", id, view.Texts())
		return ui.AccessInfo{}
	}
	return view, chart
}

func TestAccountDetailComparesThePreviousPeriod(t *testing.T) {
	a := testApp()
	view, chart := contractView(t, a, contractSeries(t))
	if !view.HasText("Reset period") || !view.HasText("Last 24h") {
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
	if !view.HasText(scenario) || strings.Count(strings.Join(view.Texts(), "\n"), "If the previous period repeats") != 1 {
		t.Fatalf("scenario text = %v", view.Texts())
	}
	// Once its reading is fifteen minutes old, the scenario is no longer shown.
	stale := ui.NewTester(func(c *ui.Context) { a.quotaDetail(c, contractRow(), testNow.Add(13*time.Minute), false) }, 420, 1100)
	if strings.Contains(strings.Join(stale.Texts(), "\n"), "If the previous period repeats") {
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
	if label := chart("7d").Name; !strings.Contains(label, a.fullResetTime(testNow.Add(-24*time.Hour))) ||
		!strings.Contains(label, "72 readings") {
		t.Fatalf("7d range did not narrow to 24 hours: %q", label)
	}
	if label := chart("5h").Name; !strings.Contains(label, a.fullResetTime(contractShortReset.Add(-5*time.Hour))) {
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
	if !slices.ContainsFunc(view.Texts(), func(s string) bool { return strings.HasPrefix(s, "前回と同じ使い方なら、") }) {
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
			view := ui.NewTester(func(c *ui.Context) { a.quotaDetail(c, row, testNow, false) }, 420, 600)
			if view.HasText("Reset period") {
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
	view := ui.NewTester(func(c *ui.Context) { a.quotaPeriodChart(c, series, testNow) }, 320, 600)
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
	view := ui.NewTester(func(c *ui.Context) { a.quotaPeriodCharts(c, row, current, testNow) }, 320, 600)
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
// (PRODUCT.md § Early provider resets). The values are the 2026-12-11
// weekly readings.
func TestQuotaPeriodDecodeAcceptsAnInterruptedPreviousPeriod(t *testing.T) {
	now := time.Date(2026, 12, 11, 3, 5, 0, 0, time.UTC)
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
				"current": map[string]any{"resets_at": "2026-12-18T02:00:00Z", "segments": []any{map[string]any{
					"source": "managed_sdk", "points": []any{point("2026-12-11T02:50:00Z", 0), point("2026-12-11T03:00:00Z", 1)},
				}}},
				"previous": map[string]any{"resets_at": "2026-12-14T13:00:00Z", "segments": segments},
			}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	_, series, err := decodeQuotaPeriods(report(point("2026-12-10T17:05:15Z", 32)), "claude", "main", now)
	if err != nil || len(series) != 1 || series[0].previous == nil || !series[0].previous.resetsAt.Equal(time.Date(2026, 12, 14, 13, 0, 0, 0, time.UTC)) {
		t.Fatalf("interrupted previous period rejected: %+v %v", series, err)
	}
	if _, _, err := decodeQuotaPeriods(report(point("2026-12-10T17:05:15Z", 32), point("2026-12-11T02:55:00Z", 33)), "claude", "main", now); err == nil {
		t.Fatal("a previous period observed after the current one began was accepted")
	}
	// Codex relative resets move with each read, so only Claude has
	// interrupted periods.
	tool = "codex"
	if _, _, err := decodeQuotaPeriods(report(point("2026-12-10T17:05:15Z", 32)), "codex", "main", now); err == nil {
		t.Fatal("a Codex previous period after the current start was accepted")
	}
}
