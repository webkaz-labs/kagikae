package cmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

func periodSample(tool, generation, source, id string, at, reset time.Time, used float64) quotaHistorySample {
	minutes := 300
	if id == constants.UsageWindowSevenDay {
		minutes = 10080
	}
	return quotaHistorySample{
		Tool: constants.QuotaTool(tool), Account: "main", AccountGeneration: generation, ClaudeSource: source,
		Sample: usagelimit.Sample{At: at, Window: usagelimit.Window{ID: id, Minutes: minutes, UsedPercent: used, ResetsAt: reset}},
	}
}

func periodSegmentSizes(r quotaPeriodRecord) []int {
	sizes := make([]int, len(r.Segments))
	for i, s := range r.Segments {
		sizes[i] = len(s.Points)
	}
	return sizes
}

const periodGeneration = "2026-06-01T00:00:00Z"

var periodGenerations = quotaGenerations{periodGeneration: {capturedAt: time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)}}

func TestQuotaPeriodWindowsKeepEveryObservationOfTheNewestPeriod(t *testing.T) {
	now := time.Date(2026, 6, 11, 12, 0, 0, 0, time.UTC)
	const saved = constants.QuotaHistoryClaudeSaved
	shortReset, weekReset := now.Add(time.Minute), now.Add(time.Minute)
	var samples []quotaHistorySample
	for i := range 30 {
		samples = append(samples, periodSample(constants.ToolClaude, periodGeneration, saved, constants.UsageWindowFiveHour,
			shortReset.Add(-300*time.Minute).Add(time.Duration(i)*10*time.Minute), shortReset, float64(i)))
	}
	for i := range 1008 {
		samples = append(samples, periodSample(constants.ToolClaude, periodGeneration, saved, constants.UsageWindowSevenDay,
			weekReset.Add(-10080*time.Minute).Add(time.Duration(i)*10*time.Minute), weekReset, float64(i)/20))
	}
	got := quotaPeriodWindows(samples, toolAccount{constants.ToolClaude, "main"}, periodGenerations, now)
	if len(got) != 2 || got[0].ID != constants.UsageWindowFiveHour || got[1].ID != constants.UsageWindowSevenDay ||
		!slices.Equal(periodSegmentSizes(got[0].Current), []int{30}) || !slices.Equal(periodSegmentSizes(got[1].Current), []int{1008}) ||
		got[1].Current.Truncated || got[0].Previous != nil || got[0].Current.Segments[0].Source != saved {
		t.Fatalf("periods = %+v", got)
	}
}

func TestQuotaPeriodWindowsDisconnectGapsDecreasesSourcesAndResets(t *testing.T) {
	now := time.Date(2026, 6, 11, 12, 0, 0, 0, time.UTC)
	const saved, managed = constants.QuotaHistoryClaudeSaved, constants.QuotaHistoryClaudeManaged
	reset := now.Add(2 * time.Hour)
	at := func(minutes int) time.Time { return now.Add(time.Duration(minutes-180) * time.Minute) }
	five := constants.UsageWindowFiveHour
	samples := []quotaHistorySample{
		periodSample(constants.ToolClaude, "2026-05-01T00:00:00Z", saved, five, at(5), reset, 70),
		{
			Tool: constants.ToolClaude, Account: "side", AccountGeneration: periodGeneration, ClaudeSource: saved,
			Sample: usagelimit.Sample{At: at(6), Window: usagelimit.Window{ID: five, Minutes: 300, UsedPercent: 80, ResetsAt: reset}},
		},
		periodSample(constants.ToolClaude, periodGeneration, saved, five, at(0), reset, 10),
		periodSample(constants.ToolClaude, periodGeneration, saved, five, at(10), reset.Add(600*time.Millisecond), 12),
		// Another reset at an included time hides no interval.
		periodSample(constants.ToolClaude, periodGeneration, saved, five, at(10), reset.Add(time.Minute), 12),
		periodSample(constants.ToolClaude, periodGeneration, saved, five, at(15), reset, 12),
		// A 25-minute gap.
		periodSample(constants.ToolClaude, periodGeneration, saved, five, at(40), reset, 20),
		// A decrease stays visible and starts a segment.
		periodSample(constants.ToolClaude, periodGeneration, saved, five, at(50), reset, 15),
		periodSample(constants.ToolClaude, periodGeneration, saved, five, at(50), reset, 99), // repeated time
		// A source change keeps both sources' points in separate segments.
		periodSample(constants.ToolClaude, periodGeneration, managed, five, at(55), reset, 16),
		periodSample(constants.ToolClaude, periodGeneration, managed, five, at(58), reset, 16),
		periodSample(constants.ToolClaude, periodGeneration, saved, five, at(60), reset, 17),
		// Another reset between two observations breaks the series.
		periodSample(constants.ToolClaude, periodGeneration, saved, five, at(65), reset.Add(time.Minute), 18),
		periodSample(constants.ToolClaude, periodGeneration, saved, five, at(70), reset, 19),
		periodSample(constants.ToolClaude, periodGeneration, saved, five, now.Add(time.Minute), reset, 30), // future
	}
	got := quotaPeriodWindows(samples, toolAccount{constants.ToolClaude, "main"}, periodGenerations, now)
	if len(got) != 1 {
		t.Fatalf("periods = %+v", got)
	}
	current := got[0].Current
	if sizes := periodSegmentSizes(current); !slices.Equal(sizes, []int{3, 1, 1, 2, 1, 1}) {
		t.Fatalf("segments = %v: %+v", sizes, current.Segments)
	}
	if current.Segments[2].Points[0].UsedPercent != 15 || current.Segments[3].Source != managed || current.Segments[4].Source != saved {
		t.Fatalf("segments = %+v", current.Segments)
	}
	codex := []quotaHistorySample{
		periodSample(constants.ToolCodex, periodGeneration, "", five, at(0), reset, 10),
		periodSample(constants.ToolCodex, periodGeneration, "", five, at(10), reset.Add(600*time.Millisecond), 12),
		periodSample(constants.ToolCodex, periodGeneration, "", five, at(10), reset, 90),
	}
	got = quotaPeriodWindows(codex, toolAccount{constants.ToolCodex, "main"}, periodGenerations, now)
	if len(got) != 1 || !slices.Equal(periodSegmentSizes(got[0].Current), []int{1}) || got[0].Current.Segments[0].Points[0].UsedPercent != 12 {
		t.Fatalf("codex period crossed a reset: %+v", got)
	}
	// Another reset listed first at an included time still hides no interval.
	tie := []quotaHistorySample{
		periodSample(constants.ToolClaude, periodGeneration, saved, five, at(0), reset, 10),
		periodSample(constants.ToolClaude, periodGeneration, saved, five, at(10), reset.Add(time.Minute), 12),
		periodSample(constants.ToolClaude, periodGeneration, saved, five, at(10), reset, 12),
		periodSample(constants.ToolClaude, periodGeneration, saved, five, at(20), reset, 13),
	}
	got = quotaPeriodWindows(tie, toolAccount{constants.ToolClaude, "main"}, periodGenerations, now)
	if len(got) != 1 || !slices.Equal(periodSegmentSizes(got[0].Current), []int{3}) {
		t.Fatalf("file order broke a segment: %+v", got)
	}
	codex = append(codex, periodSample(constants.ToolCodex, periodGeneration, "", five, at(20), time.Time{}, 13))
	if got = quotaPeriodWindows(codex, toolAccount{constants.ToolCodex, "main"}, periodGenerations, now); len(got) != 0 {
		t.Fatalf("an unverified newest reset attached a period: %+v", got)
	}
}

func TestQuotaPeriodWindowsBoundEachPeriod(t *testing.T) {
	now := time.Date(2026, 6, 11, 12, 0, 0, 0, time.UTC)
	reset := now.Add(time.Hour)
	var samples []quotaHistorySample
	total := quotaPeriodMaxPoints + 100
	for i := range total {
		samples = append(samples, periodSample(constants.ToolCodex, periodGeneration, "", constants.UsageWindowSevenDay,
			now.Add(-time.Duration(total-i)*time.Minute), reset, 1))
	}
	got := quotaPeriodWindows(samples, toolAccount{constants.ToolCodex, "main"}, periodGenerations, now)
	if len(got) != 1 || !got[0].Current.Truncated || !slices.Equal(periodSegmentSizes(got[0].Current), []int{quotaPeriodMaxPoints}) {
		t.Fatalf("bounded period = %+v", got)
	}
}

// previousFixture has a previous 5h period at ten-minute cadence whose usage
// rises one point per step from base, and a current period whose latest
// observation is fresh.
func previousFixture(now time.Time, previousUsed func(i int) float64, steps int) []quotaHistorySample {
	five := constants.UsageWindowFiveHour
	currentReset := now.Add(3 * time.Hour)
	currentStart := currentReset.Add(-5 * time.Hour)
	previousReset := currentStart.Add(-30 * time.Minute) // not contiguous
	previousStart := previousReset.Add(-5 * time.Hour)
	var samples []quotaHistorySample
	// An older period never becomes the previous one.
	samples = append(samples, periodSample(constants.ToolCodex, periodGeneration, "", five, previousStart.Add(-2*time.Hour), previousStart.Add(-time.Hour), 99))
	for i := range steps {
		samples = append(samples, periodSample(constants.ToolCodex, periodGeneration, "", five,
			previousStart.Add(time.Duration(i)*10*time.Minute), previousReset, previousUsed(i)))
	}
	for i := range 13 { // two hours, the last one two minutes old
		samples = append(samples, periodSample(constants.ToolCodex, periodGeneration, "", five,
			now.Add(-2*time.Minute-time.Duration(12-i)*10*time.Minute), currentReset, 40+float64(i)))
	}
	return samples
}

func TestPreviousPeriodScenarioFollowsLaterObservedIncrements(t *testing.T) {
	now := time.Date(2026, 6, 11, 12, 0, 0, 0, time.UTC)
	key := toolAccount{constants.ToolCodex, "main"}
	scenario := func(samples []quotaHistorySample, at time.Time) (*quotaPeriodWindow, *quotaPreviousScenario) {
		got := quotaPeriodWindows(samples, key, periodGenerations, at)
		if len(got) != 1 {
			t.Fatalf("periods = %+v", got)
		}
		return &got[0], got[0].IfPreviousRepeats
	}
	// Previous usage rises 4 points per step: from 52 at the anchor it crosses 100 within one interval.
	window, s := scenario(previousFixture(now, func(i int) float64 { return min(100, float64(4*i)) }, 30), now)
	if window.Previous == nil || len(window.Previous.Segments) != 1 || len(window.Previous.Segments[0].Points) != 30 {
		t.Fatalf("previous period = %+v", window.Previous)
	}
	if s == nil || s.AnchorUsedPercent != 52 || s.LimitAfter.IsZero() || s.LimitBy.Sub(s.LimitAfter) > 10*time.Minute || s.ThroughUsed != nil {
		t.Fatalf("crossing = %+v", s)
	}
	endedCurrent := window.Current
	endedCurrent.ResetsAt = now
	endedPrevious := quotaPeriodRecord{ResetsAt: now.Add(-5 * time.Hour), Segments: []quotaPeriodSegment{{
		Points: []usagelimit.ForecastPoint{
			{ObservedAt: now.Add(-5*time.Hour - 3*time.Minute), UsedPercent: 70},
			{ObservedAt: now.Add(-5*time.Hour - time.Minute), UsedPercent: 74},
		},
	}}}
	if ended := previousPeriodScenario(endedCurrent, endedPrevious, 5*time.Hour, periodGenerations.current(), now); ended != nil {
		t.Fatalf("already reset period still has a scenario: %+v", ended)
	}
	// A slow previous period ends with a projected point at its last observation.
	_, s = scenario(previousFixture(now, func(i int) float64 { return float64(i) / 2 }, 30), now)
	if s == nil || !s.LimitAfter.IsZero() || s.ThroughUsed == nil || *s.ThroughUsed >= 100 || !s.ThroughAt.After(now) {
		t.Fatalf("through = %+v", s)
	}
	// The previous period's first 100% observation ends the scenario: later
	// observations at 100% hide how much more was needed.
	plateau := previousFixture(now, func(i int) float64 {
		if i < 20 {
			return float64(2 * i)
		}
		return 100
	}, 30)
	for i := range plateau {
		if plateau[i].Window.ResetsAt.After(now) {
			plateau[i].Window.UsedPercent -= 40 // the anchor is 12%
		}
	}
	_, s = scenario(plateau, now)
	if s == nil || !s.LimitAfter.IsZero() || s.ThroughUsed == nil || *s.ThroughUsed < 88.3 || *s.ThroughUsed > 88.5 ||
		!s.ThroughAt.Equal(now.Add(-2*time.Hour+200*time.Minute)) {
		t.Fatalf("plateau = %+v", s)
	}
	saturated := previousFixture(now, func(i int) float64 { return 100 }, 30)
	if _, s = scenario(saturated, now); s != nil {
		t.Fatalf("a saturated previous period projected increments: %+v", s)
	}
	// A previous period already at 100% at the anchor's elapsed time offers nothing,
	// even when the anchor falls exactly on that observation.
	exact := previousFixture(now, func(i int) float64 { return min(100, float64(10*i)) }, 30)
	for i := range exact {
		if exact[i].Window.ResetsAt.After(now) {
			exact[i].Window.UsedPercent -= 22                // the anchor is 30%
			exact[i].At = exact[i].At.Add(-18 * time.Minute) // the anchor sits at 100 elapsed minutes
		}
	}
	if _, s = scenario(exact, now.Add(-18*time.Minute)); s != nil {
		t.Fatalf("a saturated bracket projected increments: %+v", s)
	}
	// A previous period that ends before the anchor's elapsed time has no bracket.
	if _, s = scenario(previousFixture(now, func(i int) float64 { return float64(i) }, 8), now); s != nil {
		t.Fatalf("no bracket = %+v", s)
	}
	// A stale anchor gives no scenario.
	if _, s = scenario(previousFixture(now, func(i int) float64 { return float64(i) }, 30), now.Add(14*time.Minute)); s != nil {
		t.Fatalf("stale anchor = %+v", s)
	}
	// A previous gap at the anchor and another source give none.
	gapped := previousFixture(now, func(i int) float64 { return float64(i) }, 30)
	gapped = append(gapped[:13], gapped[16:]...)
	if _, s = scenario(gapped, now); s != nil {
		t.Fatalf("gap = %+v", s)
	}
	// An omitted 5h window ends the chain even though its next reading
	// is less than twenty minutes away.
	omitted := previousFixture(now, func(i int) float64 { return float64(i) }, 30)
	missingAt := now.Add(-5*time.Hour - 35*time.Minute)
	omitted = append(omitted, periodSample(constants.ToolCodex, periodGeneration, "", constants.UsageWindowSevenDay,
		missingAt, missingAt.Add(24*time.Hour), 16))
	got := quotaPeriodWindows(omitted, toolAccount{constants.ToolCodex, "main"}, periodGenerations, now)
	if len(got) == 0 || got[0].ID != constants.UsageWindowFiveHour || got[0].Previous == nil ||
		len(got[0].Previous.Segments) != 2 || got[0].IfPreviousRepeats != nil {
		t.Fatalf("omitted window did not break the previous chain: %+v", got)
	}
	decreased := previousFixture(now, func(i int) float64 {
		if i == 8 {
			return 100
		}
		return float64(i)
	}, 30)
	if _, s = scenario(decreased, now); s != nil {
		t.Fatalf("a decrease reopened the previous period after its limit: %+v", s)
	}
	olderOnly := previousFixture(now, func(i int) float64 { return float64(i) }, 30)
	olderOnly = append(olderOnly[:1:1], olderOnly[31:]...)
	if current, s := scenario(olderOnly, now); current.Previous != nil || s != nil {
		t.Fatalf("an older reset replaced the preceding period: %+v, %+v", current.Previous, s)
	}
}

func TestPreviousPeriodScenarioRequiresTheAnchorSource(t *testing.T) {
	now := time.Date(2026, 6, 11, 12, 0, 0, 0, time.UTC)
	for _, tool := range []string{constants.ToolClaude, constants.ToolCodex} {
		t.Run(tool, func(t *testing.T) {
			samples := previousFixture(now, func(i int) float64 { return float64(i) }, 30)
			for i := range samples {
				point := &samples[i]
				point.Tool = constants.QuotaTool(tool)
				previous := point.Window.ResetsAt.Before(now)
				if tool == constants.ToolClaude {
					point.ClaudeSource = constants.QuotaHistoryClaudeSaved
					if previous {
						point.ClaudeSource = constants.QuotaHistoryClaudeManaged
					}
				} else if !previous {
					point.CodexSource = constants.QuotaHistoryCodexAppServer
				}
			}
			got := quotaPeriodWindows(samples, toolAccount{tool, "main"}, periodGenerations, now)
			if len(got) != 1 || got[0].Previous != nil || got[0].IfPreviousRepeats != nil {
				t.Fatalf("a scenario mixed sources: %+v", got)
			}
		})
	}
}

func TestPreviousPeriodPointLimitKeepsComparableSources(t *testing.T) {
	now := time.Date(2026, 6, 11, 12, 0, 0, 0, time.UTC)
	samples := previousFixture(now, func(i int) float64 { return float64(i) }, 14)
	for i := range samples {
		samples[i].Tool = constants.ToolClaude
		samples[i].ClaudeSource = constants.QuotaHistoryClaudeSaved
	}
	previousReset := samples[1].Window.ResetsAt
	start := previousReset.Add(-2*time.Hour - 40*time.Minute)
	for i := range quotaPeriodMaxPoints {
		samples = append(samples, periodSample(constants.ToolClaude, periodGeneration, constants.QuotaHistoryClaudeManaged,
			constants.UsageWindowFiveHour, start.Add(time.Duration(i)*time.Second), previousReset, 30))
	}
	got := quotaPeriodWindows(samples, toolAccount{constants.ToolClaude, "main"}, periodGenerations, now)
	if len(got) != 1 || got[0].Previous == nil || got[0].IfPreviousRepeats == nil || got[0].Previous.Truncated ||
		!slices.Equal(periodSegmentSizes(*got[0].Previous), []int{14}) {
		t.Fatalf("incomparable source displaced earlier evidence: %+v", got)
	}
}

func TestQuotaHistoryAccountThroughRoot(t *testing.T) {
	chdirTemp(t)
	app := testApp(t, nil)
	isolateProcessEnv(t, app)
	writeFile(t, app.ConfigPath, "[security]\nsecret_backend = \"file\"\n")
	now := time.Now().UTC()
	app.Now = func() time.Time { return now.Add(-24 * time.Hour) }
	quotaTestAccount(t, app, constants.ToolCodex, "main", "")
	captured, err := account.ListForTool(app.Paths.AccountsDir(), constants.ToolCodex)
	if err != nil || len(captured) != 1 {
		t.Fatal(captured, err)
	}
	samples := previousFixture(now, func(i int) float64 { return float64(i) }, 30)
	for i := range samples {
		samples[i].AccountGeneration = accountGeneration(captured[0].CapturedAt)
	}
	staleAt, staleReset := now.Add(-8*24*time.Hour), now.Add(-4*24*time.Hour)
	samples = append(samples, periodSample(constants.ToolCodex, samples[0].AccountGeneration, "", constants.UsageWindowSevenDay, staleAt, staleReset, 15))
	if err := commitQuotaHistory(app.quotaHistoryFile(), quotaHistory{SchemaVersion: constants.SchemaVersion, Samples: samples}); err != nil {
		t.Fatal(err)
	}
	code, out := captureStdout(t, func() int {
		return Root([]string{"quota", "history", "--account", "codex/main", "--json"})
	})
	mustExit(t, constants.ExitOK, code, out)
	report := decodeReport[quotaAccountHistory](t, out, "quota_account_history_report")
	if report.Tool != constants.ToolCodex || report.Account != "main" ||
		len(report.Periods) != 1 || report.Periods[0].Previous == nil || report.Periods[0].IfPreviousRepeats == nil ||
		strings.Contains(out, quotaTokenCanary) || strings.Contains(out, quotaIdentityCanary) {
		t.Fatalf("account history = %s", out)
	}
	code, out = captureStdout(t, func() int { return CmdComplete(t.Context(), []string{"quota-accounts"}) })
	if code != constants.ExitOK || strings.TrimSpace(out) != "codex/main" {
		t.Fatalf("quota-accounts completion = %d %q", code, out)
	}
	// The unscoped history keeps its ordinary shape.
	code, out = captureStdout(t, func() int { return Root([]string{"quota", "history", "--json"}) })
	mustExit(t, constants.ExitOK, code, out)
	validateReport(t, out, "quota_history_report")
	for _, tc := range []struct {
		args []string
		exit int
	}{
		{[]string{"quota", "history", "--account", "codex/side", "--json"}, constants.ExitNotFound},
		{[]string{"quota", "history", "--account", "codex/main"}, constants.ExitUsage},
		{[]string{"quota", "history", "--account", "cursor/main", "--json"}, constants.ExitUsage},
		{[]string{"quota", "history", "--account", "codex/../main", "--json"}, constants.ExitUsage},
		{[]string{"quota", "list", "--tool", "codex", "--account", "codex/main", "--json"}, constants.ExitUsage},
	} {
		code, out := captureStdout(t, func() int { return Root(tc.args) })
		mustExit(t, tc.exit, code, out)
		if tc.exit != constants.ExitUsage {
			validateReport(t, out, "error_report")
		}
	}
}

// quotaHistoryContractFile is the report Native's decoder reads in its tests,
// so the public JSON and the desktop decoder cannot drift apart.
var quotaHistoryContractFile = filepath.Join("..", "..", "desktop", "internal", "overview", "testdata", "quota-history-account.json")

// TestQuotaAccountHistoryContract covers a 5h period whose previous period
// reaches 100% under the scenario, and a 7d period with a source change whose
// previous period is saturated at the anchor, so it offers no scenario.
func TestQuotaAccountHistoryContract(t *testing.T) {
	now := time.Date(2026, 11, 16, 9, 0, 0, 0, time.UTC)
	const saved, managed = constants.QuotaHistoryClaudeSaved, constants.QuotaHistoryClaudeManaged
	five, week := constants.UsageWindowFiveHour, constants.UsageWindowSevenDay
	var samples []quotaHistorySample
	add := func(source, id string, at, reset time.Time, used float64) {
		samples = append(samples, periodSample(constants.ToolClaude, periodGeneration, source, id, at, reset, used))
	}
	shortReset := now.Add(3 * time.Hour)
	previousShortReset := shortReset.Add(-5*time.Hour - 30*time.Minute)
	for i := range 30 {
		add(managed, five, previousShortReset.Add(-5*time.Hour+time.Duration(i)*10*time.Minute), previousShortReset, min(100, float64(3*i)))
	}
	for i := range 24 { // every five minutes up to two minutes ago
		add(managed, five, now.Add(-2*time.Minute-time.Duration(23-i)*5*time.Minute), shortReset, 40+float64(i)/2)
	}
	weekReset := now.Add(48 * time.Hour)
	weekStart := weekReset.Add(-7 * 24 * time.Hour)
	for i := range 504 { // every 20 minutes, at 100% from its 100th hour
		add(saved, week, weekStart.Add(-7*24*time.Hour+time.Duration(i)*20*time.Minute), weekStart, min(100, float64(i)/3))
	}
	for i := range 360 {
		source := saved
		if i < 120 {
			source = managed
		}
		add(source, week, now.Add(-3*time.Minute-time.Duration(359-i)*20*time.Minute), weekReset, float64(i)/12)
	}
	report := quotaAccountHistory{
		SchemaVersion: constants.SchemaVersion, Tool: constants.ToolClaude, Account: "main", EvaluatedAt: now, QuotaGeneration: periodGeneration,
		Periods: quotaPeriodWindows(samples, toolAccount{constants.ToolClaude, "main"}, periodGenerations, now),
	}
	if len(report.Periods) != 2 {
		t.Fatalf("periods = %+v", report.Periods)
	}
	short, weekly := report.Periods[0], report.Periods[1]
	if short.Previous == nil || short.IfPreviousRepeats == nil || short.IfPreviousRepeats.LimitBy.IsZero() ||
		weekly.Previous == nil || weekly.IfPreviousRepeats != nil || len(weekly.Current.Segments) != 2 ||
		weekly.Current.Segments[0].Source != managed || weekly.Current.Segments[1].Source != saved {
		t.Fatalf("contract fixture lost its cases: 5h scenario present=%t, 7d scenario present=%t, 7d current segments=%v", short.IfPreviousRepeats != nil, weekly.IfPreviousRepeats != nil, periodSegmentSizes(weekly.Current))
	}
	want, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	validateReport(t, string(want), "quota_account_history_report")
	checkContractFixture(t, quotaHistoryContractFile, "KAE_UPDATE_QUOTA_HISTORY_CONTRACT", append(want, '\n'))
}

// checkContractFixture compares CLI output with a fixture that a Native test
// decodes. Setting updateEnv to 1 rewrites the fixture first.
func checkContractFixture(t *testing.T, path, updateEnv string, want []byte) {
	t.Helper()
	if os.Getenv(updateEnv) == "1" {
		if err := os.WriteFile(path, want, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("%s differs from the CLI output (rerun with %s=1): %v", path, updateEnv, err)
	}
}

// Once a provider reading confirms an early weekly reset, the interrupted
// period is the previous period when all its observations precede the new
// period's first one (PRODUCT.md § Early provider resets).
func TestQuotaPeriodWindowsTreatAnInterruptedPeriodAsPrevious(t *testing.T) {
	scheduled := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	early := time.Date(2026, 12, 28, 4, 0, 0, 0, time.UTC)
	now := time.Date(2026, 12, 21, 5, 5, 0, 0, time.UTC)
	const managed = constants.QuotaHistoryClaudeManaged
	sample := func(at time.Time, reset time.Time, used float64) quotaHistorySample {
		return periodSample(constants.ToolClaude, periodGeneration, managed, constants.UsageWindowSevenDay, at, reset, used)
	}
	samples := []quotaHistorySample{
		sample(time.Date(2026, 12, 20, 8, 50, 0, 0, time.UTC), scheduled, 30),
		sample(time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC), scheduled, 31),
		sample(time.Date(2026, 12, 20, 9, 10, 0, 0, time.UTC), scheduled, 32),
		sample(time.Date(2026, 12, 21, 4, 50, 0, 0, time.UTC), early, 0),
		sample(time.Date(2026, 12, 21, 5, 0, 0, 0, time.UTC), early, 1),
	}
	t.Run("Codex relative reset moving between reads", func(t *testing.T) {
		reset := time.Date(2026, 6, 11, 15, 0, 0, 0, time.UTC)
		input := []quotaHistorySample{
			periodSample(constants.ToolCodex, periodGeneration, "", constants.UsageWindowFiveHour, reset.Add(-61*time.Minute), reset.Add(-time.Second), 10),
			periodSample(constants.ToolCodex, periodGeneration, "", constants.UsageWindowFiveHour, reset.Add(-time.Hour), reset, 11),
		}
		got := quotaPeriodWindows(input, toolAccount{constants.ToolCodex, "main"}, periodGenerations, reset.Add(-59*time.Minute))
		if len(got) != 1 || got[0].Previous != nil {
			t.Fatalf("a moving Codex reset became an interrupted previous period: %+v", got)
		}
	})
	// A current period longer than the point bound keeps its first
	// observation for the comparison even after the bound drops it.
	var long []quotaHistorySample
	longStart := time.Date(2026, 12, 21, 4, 0, 0, 0, time.UTC)
	for i := range quotaPeriodMaxPoints + 52 {
		long = append(long, sample(longStart.Add(time.Duration(i)*2*time.Minute), early, float64(i)/100))
	}
	longNow := longStart.Add(time.Duration(len(long)) * 2 * time.Minute)
	for _, tc := range []struct {
		name string
		// current replaces the two current observations; late adds an
		// observation of the scheduled reset at that time.
		current      []quotaHistorySample
		late         time.Time
		now          time.Time
		wantPrevious bool
	}{
		{name: "interrupted period", now: now, wantPrevious: true},
		{name: "old period observed after the new one began", late: time.Date(2026, 12, 21, 4, 55, 0, 0, time.UTC), now: now},
		{name: "old period observed with the new one's first observation", late: time.Date(2026, 12, 21, 4, 50, 0, 0, time.UTC), now: now},
		{name: "old period observed among dropped points of a long new period", current: long, late: longStart.Add(21 * time.Minute), now: longNow},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := slices.Clone(samples)
			wantPoints := 2
			if tc.current != nil {
				input = append(input[:3], tc.current...)
				wantPoints = quotaPeriodMaxPoints
			}
			if !tc.late.IsZero() {
				input = append(input, sample(tc.late, scheduled, 33))
			}
			got := quotaPeriodWindows(input, toolAccount{constants.ToolClaude, "main"}, periodGenerations, tc.now)
			if len(got) != 1 || !got[0].Current.ResetsAt.Equal(early) || got[0].Current.points != wantPoints {
				t.Fatalf("periods = %+v", got)
			}
			previous := got[0].Previous
			if !tc.wantPrevious {
				if previous != nil {
					t.Fatalf("a contradicted period became the previous one: %+v", previous)
				}
				return
			}
			if previous == nil || !previous.ResetsAt.Equal(scheduled) || !slices.Equal(periodSegmentSizes(*previous), []int{3}) {
				t.Fatalf("previous = %+v", previous)
			}
		})
	}
}
