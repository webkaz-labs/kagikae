package overview

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestAccountDetailShowsSavedTrendAndDatedEstimateWithoutLiveResponse(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	last := now.Add(-90 * time.Minute)
	stamp := func(at time.Time) string { return at.Format(time.RFC3339Nano) }
	reset := last.Add(3 * time.Hour)
	latestReset := reset.Add(600 * time.Millisecond)
	raw := fmt.Sprintf(`{"schema_version":1,"accounts":[{"tool":"claude","account":"main","quota_generation":%q,"quota_history":[
		{"id":"seven_day","minutes":10080,"state":"numeric","basis":"client_response","seconds_to_limit":3600,"resets_at":%q,"latest_resets_at":%q,
		"trend":[{"observed_at":%q,"used_percent":10},{"observed_at":%q,"used_percent":25},{"observed_at":%q,"used_percent":50}]},
		{"id":"five_hour","minutes":300,"state":"insufficient_history","basis":"client_response","resets_at":%q,
		"trend":[{"observed_at":%q,"used_percent":10}]}]}]}`,
		stamp(last.Add(-24*time.Hour)), stamp(reset), stamp(latestReset), stamp(last.Add(-30*time.Hour)), stamp(last.Add(-20*time.Minute)), stamp(last), stamp(reset), stamp(last))
	inventory, err := decodeAccountInventory([]byte(raw))
	if err != nil || len(inventory.accounts) != 1 || len(inventory.accounts[0].QuotaHistory) != 2 {
		t.Fatalf("history was dropped at account load: %+v %v", inventory, err)
	}
	a := testApp()
	a.live, a.Japanese = true, true
	row := inventory.accounts[0]
	remembered := rememberClaudePeriods(row, Account{}, now)
	if len(remembered) != 0 || !row.QuotaHistory[0].ResetsAt.Equal(reset) ||
		!row.QuotaHistory[0].latestReset().Equal(latestReset) {
		t.Fatalf("the decoder did not keep saved forecast history independent from previous-period selection: %+v", row)
	}
	view := ui.NewTesterWith(func(c *ui.Context) { a.quotaDetail(c, row, now) }, 320, 220,
		ui.TesterOptions{Preferences: ui.Preferences{TextScale: 1.5}})
	for _, want := range []string{"7d、50% 使用", "5h、10% 使用", "観測時点、上限目安 ~1h", "観測 1 件"} {
		if !view.HasText(want) {
			t.Fatalf("missing %q in saved history: %v", want, view.Texts())
		}
	}
	// The CLI joins earlier generations of one registration, so a reading can predate quota_generation.
	if item, ok := view.Access("7d、50% 使用"); !ok || !strings.Contains(item.Description, "10% から 50%") {
		t.Fatalf("detail did not span the reading that predates the registration generation: %+v", item)
	}
	const guide = "点線は、期間の開始からリセットまで均等に使う場合の目安です（0% から 100%）。"
	for _, tc := range []struct {
		label    string
		hasGuide bool
	}{
		{"7d、50% 使用", true},
		{"5h、10% 使用", false},
	} {
		item, ok := view.Access(tc.label)
		if !ok || strings.Contains(item.Description, guide) != tc.hasGuide {
			t.Fatalf("saved trend %q has the wrong guide description: %+v", tc.label, item)
		}
	}
	if got := a.remainingForecast(row, Window{ID: "seven_day", Minutes: 10080}, now); got != 0 || row.Usage != nil {
		t.Fatal("saved points became current usage or a current forecast")
	}
	writeTestPNG(t, os.Getenv("KAE_QUOTA_HISTORY_RENDER_DIR"), "saved-trend-ja-320", view.Image())
	row.Usage = &Reading{
		Source: "cache", ObservedAt: last.Add(-2 * time.Second),
		Observation: &Observation{Delivery: "cache_replay", TimeBasis: "unknown", ClaudeProviderReceivedAt: quotaRecordTime{last.Add(-time.Second)}},
		Windows:     []Window{{ID: "seven_day", Minutes: 10080, Used: 50, ResetsAt: latestReset}},
	}
	view.Frame()
	replayed, hasReplay := view.AccessByRole(ui.RoleHeading, ("7d"+testSeparator(a.Japanese))+a.quotaCapacity(row.Usage.Windows[0], true))
	if !hasReplay || replayed.Description != "" || !view.HasText("7d、50% 使用") {
		t.Fatalf("show saved history without a second point at cache probe time: %+v, %v", replayed, view.Texts())
	}

	row.Usage.Windows[0].Used = 49
	if remembered = rememberClaudePeriods(row, Account{}, now); len(remembered) != 0 {
		t.Fatalf("saved history superseded the replay without the CLI's supersedes entry: %+v", remembered)
	}
	row.QuotaPreviousPeriods = quotaPreviousPeriods{{
		Window:     Window{ID: "seven_day", Minutes: 10080, Used: 50, ResetsAt: latestReset},
		ObservedAt: last, Supersedes: supersedesCacheReplay,
	}}
	remembered = rememberClaudePeriods(row, Account{}, now)
	if len(remembered) != 1 || remembered[0].Used != 50 || !remembered[0].ResetsAt.Equal(latestReset) || !remembered[0].at.Equal(last) {
		t.Fatalf("the CLI's supersedes entry did not qualify the older replay: %+v", remembered)
	}

	a.Accounts = inventory.accounts
	a.Now = func() time.Time { return now }
	a.toggleForecast()
	view = ui.NewTester(a.View, 450, 500)
	if len(a.limitEvents(now)) != 0 || !view.HasText(a.text("forecastHistoryTitle")) || !view.HasText("7d、50% 使用") {
		t.Fatalf("Outlook did not show recorded trends separately from the live queue: %v", view.Texts())
	}
	saved, ok := view.AccessByRole(ui.RoleButton, "claude / main")
	if !ok || !strings.Contains(saved.Description, "7d、50% 使用") {
		t.Fatalf("saved Outlook card lost its period summary: %+v", saved)
	}
	writeTestPNG(t, os.Getenv("KAE_QUOTA_HISTORY_RENDER_DIR"), "saved-outlook-ja-450", view.Image())
}

func TestQuotaDetailsSavedTrendUsesMatchingCacheBounds(t *testing.T) {
	a := testApp()
	a.live = true
	reset := testNow.Add(3 * time.Hour)
	row := Account{
		Tool: "claude", Name: "main",
		Usage: &Reading{Source: "cache", ObservedAt: testNow, Windows: []Window{
			{ID: "five_hour", Minutes: 300, Used: 30, ResetsAt: reset},
		}},
		QuotaHistory: quotaOverviewHistory{{
			ID: "five_hour", Minutes: 300, ResetsAt: reset,
			Trend: forecastTrend{
				{at: testNow.Add(-20 * time.Minute), used: 10},
				{at: testNow.Add(-10 * time.Minute), used: 30},
			},
		}},
	}
	view := ui.NewTester(func(c *ui.Context) { a.quotaDetail(c, row, testNow) }, 450, 240)
	const label = "5h · 30% used"
	const guide = "The dotted guide shows even use from 0% at the start to 100% at reset."
	item, ok := view.Access(label)
	if !ok || !strings.Contains(item.Description, guide) {
		t.Fatalf("saved trend lost the matching cache window's guide: %+v", item)
	}

	row.Usage.Windows[0].ResetsAt = reset.Add(time.Minute)
	view.Frame()
	item, ok = view.Access(label)
	if !ok || strings.Contains(item.Description, guide) {
		t.Fatalf("saved trend borrowed reset evidence from a different window: %+v", item)
	}
}

func TestQuotaDetailsEvenUseGuideForExpiredReading(t *testing.T) {
	a := testApp()
	a.live = true
	observed := testNow.Add(-2 * time.Hour)
	row := Account{Tool: "codex", Name: "main", Usage: &Reading{
		Source: "local", ObservedAt: observed,
		Observation: &Observation{Delivery: "local_file", TimeBasis: "unknown", RecordedAt: quotaRecordTime{Time: observed}},
		Windows:     []Window{{ID: "five_hour", Minutes: 300, Used: 30, ResetsAt: observed.Add(time.Hour)}},
	}}
	view := ui.NewTester(func(c *ui.Context) { a.quotaDetail(c, row, testNow) }, 450, 240)
	item, ok := view.Access("5h · 30% used")
	const guide = "The dotted guide shows even use from 0% at the start to 100% at reset."
	if !ok || !strings.Contains(item.Description, guide) {
		t.Fatalf("elapsed reading did not retain its measured period boundaries: %+v", item)
	}
	row.Usage.Observation.RecordedAt = quotaRecordTime{}
	view.Frame()
	item, ok = view.Access("5h · 30% used")
	if !ok || strings.Contains(item.Description, guide) {
		t.Fatalf("elapsed reading treated file mtime as measurement time: %+v", item)
	}
}

func TestQuotaDetailsSavedTrendRequiresConsistentResets(t *testing.T) {
	for _, tc := range []struct {
		name, tool string
		drift      time.Duration
		wantGuide  bool
	}{
		{"Claude rounding", "claude", 600 * time.Millisecond, true},
		{"Claude changed reset", "claude", time.Second + time.Nanosecond, false},
		{"Codex changed reset", "codex", time.Nanosecond, false},
		{"Codex matching reset", "codex", 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := testApp()
			a.live = true
			reset := testNow.Add(time.Hour)
			row := Account{Tool: tc.tool, Name: "main", QuotaHistory: quotaOverviewHistory{{
				ID: "five_hour", Minutes: 300, ResetsAt: reset,
				LatestResetsAt: quotaRecordTime{Time: reset.Add(tc.drift)},
				Trend:          forecastTrend{{at: testNow.Add(-time.Minute), used: 30}},
			}}}
			view := ui.NewTester(func(c *ui.Context) { a.quotaDetail(c, row, testNow) }, 450, 200)
			item, ok := view.Access("5h · 30% used")
			if !ok || strings.Contains(item.Description, a.text("quotaEvenUseGuide")) != tc.wantGuide {
				t.Fatalf("saved trend has the wrong guide description: %+v", item)
			}
		})
	}
}

// TestDisplayedResetToleranceWidensForLocalClaudeReadings uses the 2026-12-16
// observation: a provider reset 1.002645 s after the statusline's whole-second
// reset of the same period.
func TestDisplayedResetToleranceWidensForLocalClaudeReadings(t *testing.T) {
	reset := time.Date(2026, 12, 16, 6, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name, tool, source string
		shift              time.Duration
		want               bool
	}{
		{"Claude local reading at the observed offset", "claude", "local", 1002645 * time.Microsecond, true},
		{"Claude local reading beyond the statusline tolerance", "claude", "local", 1600 * time.Millisecond, false},
		{"Claude cached reading at the observed offset", "claude", "cache", 1002645 * time.Microsecond, false},
		{"Claude cached reading within the reset tolerance", "claude", "cache", 900 * time.Millisecond, true},
		{"Codex local reading", "codex", "local", time.Nanosecond, false},
	} {
		row := Account{Tool: tc.tool, Name: "main", Usage: &Reading{Source: tc.source}}
		if got := withinResetTolerance(row, reset.Add(tc.shift), reset); got != tc.want {
			t.Errorf("%s: withinResetTolerance = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestSavedOutlookCardOpensAccountDetailsAndReturns(t *testing.T) {
	for _, tc := range []struct {
		name        string
		eventAppear bool
	}{
		{"card", false},
		{"limit-event-appears-before-return", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snapshot, err := decodeQuota(quotaFixture(t))
			if err != nil {
				t.Fatal(err)
			}
			now := snapshot.ObservedAt.Add(time.Minute)
			stamp := func(at time.Time) string { return at.Format(time.RFC3339Nano) }
			raw := fmt.Sprintf(`{"schema_version":1,"accounts":[{"tool":"claude","account":"main","quota_generation":%q,"quota_history":[
				{"id":"seven_day","minutes":10080,"state":"unstable","basis":"client_response","resets_at":%q,
				"trend":[{"observed_at":%q,"used_percent":83},{"observed_at":%q,"used_percent":83},{"observed_at":%q,"used_percent":84}]}]}]}`,
				stamp(now.Add(-3*time.Hour)), stamp(now.Add(3*time.Hour)), stamp(now.Add(-40*time.Minute)), stamp(now.Add(-30*time.Minute)), stamp(now.Add(-20*time.Minute)))
			inventory, err := decodeAccountInventory([]byte(raw))
			if err != nil || len(inventory.accounts) != 1 {
				t.Fatal(err)
			}
			a := testApp()
			a.applyQuota(snapshot)
			a.Accounts[0].QuotaHistory = inventory.accounts[0].QuotaHistory
			a.Now = func() time.Time { return now }
			a.toggleForecast()
			tt := ui.NewTester(a.View, 450, 500)
			if len(a.limitEvents(now)) != 0 || !tt.HasText(a.text("forecastHistoryTitle")) {
				t.Fatalf("setup did not show a saved card without a live event: %v", tt.Texts())
			}
			const card = "claude / main"
			if err := tt.Click(card); err != nil {
				t.Fatalf("saved card is not a control: %v %v", err, tt.Texts())
			}
			back := a.text("forecastBack")
			if !tt.HasText(a.text("details")+": claude/main") || !tt.Focused(back) || tt.HasText(a.text("forecastSelectionLost")) {
				t.Fatalf("saved card did not open the account details: %v", tt.Texts())
			}
			if tc.eventAppear {
				a.collectionState = "collecting"
				if len(a.limitEvents(now)) == 0 {
					t.Fatal("setup did not produce a limit event")
				}
			}
			if err := tt.Click(back); err != nil {
				t.Fatal(err)
			}
			focus := card
			if tc.eventAppear {
				focus = a.text("forecastOverview")
			}
			button, _ := tt.AccessByRole(ui.RoleButton, focus)
			if !a.forecastOpen || a.forecastDetail.event != "" || !button.Focused {
				t.Fatalf("return did not restore focus to %q: %+v %v", focus, button, tt.Texts())
			}
			if !tc.eventAppear {
				if !strings.Contains(button.Description, "7d · 84%") {
					t.Fatalf("card description lost its summary: %+v", button)
				}
				tt.Key(0, ui.KeyEnter)
				if !tt.HasText(a.text("details") + ": claude/main") {
					t.Fatalf("keyboard activation did not open the account details: %v", tt.Texts())
				}
			}
		})
	}
}

func TestSavedOutlookShowsASharedRecordingTimeOnce(t *testing.T) {
	a := testApp()
	a.live = true
	at := testNow.Add(-2 * time.Minute)
	period := func(id string, minutes int, points ...forecastTrendPoint) Forecast {
		return Forecast{ID: id, Minutes: minutes, ResetsAt: testNow.Add(3 * time.Hour), Trend: forecastTrend(points)}
	}
	shared := Account{Tool: "claude", Name: "main", QuotaHistory: quotaOverviewHistory{
		period("five_hour", 300, forecastTrendPoint{at: at.Add(-30 * time.Minute), used: 10}, forecastTrendPoint{at: at, used: 20}),
		period("seven_day", 10080, forecastTrendPoint{at: at.Add(-time.Hour), used: 5}, forecastTrendPoint{at: at, used: 6}),
	}}
	split := Account{Tool: "codex", Name: "side", QuotaHistory: quotaOverviewHistory{
		period("five_hour", 300, forecastTrendPoint{at: at.Add(-30 * time.Minute), used: 1}, forecastTrendPoint{at: at, used: 2}),
		period("seven_day", 10080, forecastTrendPoint{at: at.Add(-90 * time.Minute), used: 1}, forecastTrendPoint{at: at.Add(-time.Hour), used: 2}),
	}}
	a.Accounts = []Account{shared, split}
	a.toggleForecast()
	view := ui.NewTester(a.View, 450, 600)
	recorded := func(at time.Time) string {
		return fmt.Sprintf(a.text("forecastHistoryRecorded"), at.Local().Format("01/02 15:04"))
	}
	texts := view.Texts()
	count := func(s string) int {
		return len(slices.DeleteFunc(slices.Clone(texts), func(text string) bool { return text != s }))
	}
	// One heading time for the shared card, and the split card's two rows keep theirs.
	if count(recorded(at)) != 2 || count(recorded(at.Add(-time.Hour))) != 1 {
		t.Fatalf("recording times were not folded per card: %v", texts)
	}
	card, ok := view.AccessByRole(ui.RoleButton, "claude / main")
	if !ok || strings.Count(card.Description, recorded(at)) != 2 {
		t.Fatalf("the shared card's description lost a period's recording time: %+v", card)
	}
}
