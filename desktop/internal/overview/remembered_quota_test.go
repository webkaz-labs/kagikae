package overview

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestCLISelectedClaudePeriodShowsPreviousUntilReset(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	at := now.Add(-24*time.Minute + 123*time.Millisecond)
	reset := now.Add(time.Minute)
	evidence := fmt.Sprintf(`{"window":{"id":"five_hour","minutes":300,"used_percent":42,"resets_at":%q},"observed_at":%q}`,
		reset.Format(time.RFC3339), at.Format(time.RFC3339Nano))
	shortTrend := fmt.Sprintf(`{"id":"five_hour","minutes":300,"latest_resets_at":%q,"trend":[{"observed_at":%q,"used_percent":89}]}`,
		now.Add(time.Hour).Format(time.RFC3339), now.Add(-2*time.Minute).Format(time.RFC3339))
	weeklyTrend := fmt.Sprintf(`{"id":"seven_day","minutes":10080,"latest_resets_at":%q,"trend":[{"observed_at":%q,"used_percent":79}]}`,
		now.Add(48*time.Hour).Format(time.RFC3339), now.Add(-2*time.Minute).Format(time.RFC3339))
	primary := fmt.Sprintf(`,"usage":{"source":"local","observed_at":%q,"observation":{"delivery":"local_file","time_basis":"unknown"},"windows":[{"id":"seven_day","minutes":10080,"used_percent":34,"resets_at":%q}]}`,
		now.Add(-3*time.Minute).Format(time.RFC3339), now.Add(48*time.Hour).Format(time.RFC3339))
	for _, tc := range []struct {
		name, usage string
		watch       bool
	}{
		{"saved with a primary window", primary, false},
		{"watch with a primary window", primary, true},
		{"watch with only previous evidence", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := testApp()
			a.live, a.managementCLI = true, true
			a.Now = func() time.Time { return now }
			a.Accounts = nil
			a.menuBarQuotaPrefs = &MenuBarQuotaPreferences{}
			a.menuBarQuotaTarget = menuBarQuotaTarget{Mode: menuBarQuotaFixed, Tool: "claude", Account: "main"}
			history := shortTrend
			if tc.usage != "" {
				history += "," + weeklyTrend
			}
			raw := fmt.Appendf(nil, `{"schema_version":1,"event":"snapshot","phase":"complete","observed_at":%q,"selection_state":"known","global_isolated":[],"accounts":[{"tool":"claude","account":"main","active":true,"quota_generation":%q,"state":"unavailable","forecasts":[],"quota_history":[%s],"quota_previous_periods":[%s]%s}]}`,
				now.Format(time.RFC3339), now.Add(-time.Hour).Format(time.RFC3339), history, evidence, tc.usage)
			if tc.watch {
				snapshot, err := decodeQuota(raw)
				if err != nil || !snapshot.validLocalOnly() {
					t.Fatalf("watch snapshot: %+v, %v", snapshot, err)
				}
				a.applyQuota(snapshot)
			} else {
				result, err := decodeAccountInventory(raw)
				if err != nil {
					t.Fatal(err)
				}
				a.applyAccountInventory(result, now)
			}
			row := a.Accounts[0]
			period, known := row.rememberedPeriod("five_hour")
			if !known || period.Used != 42 || !period.at.Equal(at) || !period.ResetsAt.Equal(reset) ||
				slices.ContainsFunc(currentWindows(row, now), func(w Window) bool { return w.ID == "five_hour" }) ||
				len(a.limitEvents(now)) != 0 || !a.needsReadingRefresh(row, now) {
				t.Fatalf("CLI selection or current quota changed: %+v, %+v", row, period)
			}
			tray := a.MenuBarQuota()
			if tray.Periods[0] != (MenuBarQuotaGauge{true, 42}) || !tray.PeriodPrevious[0] || tray.PeriodPrevious[1] ||
				tray.Periods[1].Known != (tc.usage != "") || tray.Previous || !tray.NeedsRead || !tray.NextChange.Equal(reset) ||
				tc.usage != "" && tray.Periods[1].Used != 34 ||
				!strings.Contains(tray.Description, a.text("previousReading")) || !strings.Contains(tray.Description, a.fullResetTime(at)) ||
				!strings.Contains(tray.Description, a.recordedResetDescription(reset)) {
				t.Fatalf("tray previous period: %+v", tray)
			}
			if tc.watch {
				a.Collector = &Collector{}
				if stopped := a.MenuBarQuota(); stopped.Periods[0].Known || stopped.Periods[1].Known {
					t.Fatalf("stopped collection reinstated watch evidence: %+v", stopped)
				}
				a.Collector = nil
			}
			view := ui.NewTesterWith(a.View, 450, 620, ui.TesterOptions{Now: now})
			a.Now = view.Now
			if !view.HasText("42%") || view.HasText("89%") {
				t.Fatalf("overview did not render the CLI selection: %v", view.Texts())
			}
			view.Advance(time.Minute)
			if tray := a.MenuBarQuota(); tray.Periods[0].Known || tray.PeriodPrevious[0] || !tray.NeedsRead ||
				!view.HasText("5h "+a.text("quotaResetElapsed")) || view.HasText("42%") ||
				!strings.Contains(accountDisclosure(t, view, "claude / main").Description, a.fullResetTime(at)) {
				t.Fatalf("reset did not clear the gauge while keeping historical details: %+v, %v", tray, view.Texts())
			}
			view.Advance(at.Add(7 * 24 * time.Hour).Sub(reset))
			if strings.Contains(accountDisclosure(t, view, "claude / main").Description, a.fullResetTime(at)) {
				t.Fatalf("long-lived overview retained expired evidence: %v", view.Texts())
			}
		})
	}
}

func TestCLISupersedesEntryReplacesClaudeReplay(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	stamp := func(at time.Time) string { return at.Format(time.RFC3339Nano) }
	generation := now.Add(-time.Hour)
	replayAt := now.Add(-30 * time.Minute)
	shortReset, weeklyReset := now.Add(2*time.Hour), now.Add(48*time.Hour)
	original := now.Add(-10*time.Minute + 123*time.Millisecond)
	entryWith := func(used float64, reset, at time.Time, qualifier string) string {
		return fmt.Sprintf(`{"window":{"id":"five_hour","minutes":300,"used_percent":%v,"resets_at":%q},"observed_at":%q,"supersedes":%q}`,
			used, stamp(reset), stamp(at), qualifier)
	}
	entry := func(reset, at time.Time, qualifier string) string { return entryWith(63, reset, at, qualifier) }
	malformed := fmt.Sprintf(`{"window":{"id":"five_hour","minutes":300,"used_percent":63,"resets_at":%q},"observed_at":"soon","supersedes":"cache_replay"}`, stamp(shortReset))
	accepted := entry(shortReset, original, "cache_replay")
	elapsedWeekly := fmt.Sprintf(`{"window":{"id":"seven_day","minutes":10080,"used_percent":42,"resets_at":%q},"observed_at":%q}`,
		stamp(now.Add(-15*time.Minute)), stamp(now.Add(-14*time.Minute)))
	openWeekly := fmt.Sprintf(`{"window":{"id":"seven_day","minutes":10080,"used_percent":42,"resets_at":%q},"observed_at":%q}`,
		stamp(weeklyReset), stamp(now.Add(-20*time.Minute)))
	// Native requests the provider receipt, so the replay carries it as watch output does.
	replayWith := func(weekly bool, shortMinutes int, receipt time.Time) string {
		windows := fmt.Sprintf(`{"id":"five_hour","minutes":%d,"used_percent":50,"resets_at":%q}`, shortMinutes, stamp(shortReset))
		if weekly {
			windows += fmt.Sprintf(`,{"id":"seven_day","minutes":10080,"used_percent":41,"resets_at":%q}`, stamp(weeklyReset))
		}
		return fmt.Sprintf(`,"usage":{"source":"cache","observed_at":%q,"observation":{"delivery":"cache_replay","time_basis":"unknown","claude_provider_received_at":%q},"windows":[%s]}`,
			stamp(replayAt), stamp(receipt), windows)
	}
	replay := func(weekly bool) string { return replayWith(weekly, 300, replayAt.Add(250*time.Millisecond)) }
	history := fmt.Sprintf(`,"quota_history":[{"id":"five_hour","minutes":300,"latest_resets_at":%q,"trend":[{"observed_at":%q,"used_percent":77}]}]`,
		stamp(shortReset), stamp(now.Add(-5*time.Minute)))
	// An elapsed callback covers 7d, so saved history can fill it while the CLI selects no open plain period.
	callbackSibling := strings.Replace(replay(false), `,"windows":`, fmt.Sprintf(`,"statusline_fallback":{"window":{"id":"seven_day","minutes":10080,"used_percent":30,"resets_at":%q},"observed_at":%q},"windows":`,
		stamp(now.Add(-time.Hour)), stamp(now.Add(-2*time.Hour))), 1) +
		fmt.Sprintf(`,"quota_history":[{"id":"seven_day","minutes":10080,"latest_resets_at":%q,"trend":[{"observed_at":%q,"used_percent":33}]}]`,
			stamp(weeklyReset), stamp(now.Add(-5*time.Minute)))
	periods := func(entries ...string) string {
		return `,"quota_previous_periods":[` + strings.Join(entries, ",") + `]`
	}
	// A first report holds newer evidence for the replayed period in memory.
	heldAt := now.Add(-2 * time.Minute)
	heldWindow := fmt.Sprintf(`"windows":[{"id":"five_hour","minutes":300,"used_percent":70,"resets_at":%q}]`, stamp(shortReset))
	heldCallback := fmt.Sprintf(`"state":"unavailable","usage":{"source":"local","observed_at":%q,"observation":{"delivery":"local_file","time_basis":"unknown"},%s}`,
		stamp(heldAt), heldWindow)
	heldResponse := fmt.Sprintf(`"state":"sampled","usage":{"source":"cache","observed_at":%q,"observation":{"delivery":"remote_response","time_basis":"client_response","at":%q},%s}`,
		stamp(heldAt), stamp(heldAt), heldWindow)
	// The replay keeps second precision; the CLI selects the same reading with a later receipt.
	sameAt := replayAt.Add(200 * time.Millisecond)
	marker := func(raw string) string {
		return strings.Replace(accepted, `"supersedes":"cache_replay"`, `"supersedes":`+raw, 1)
	}
	malformedWeekly := strings.Replace(openWeekly, stamp(now.Add(-20*time.Minute)), "soon", 1)
	invalidWeekly := strings.Replace(openWeekly, `"minutes":10080`, `"minutes":0`, 1)
	// A switch discards saved history, so this sibling waits for the next report.
	const historySibling = "supersedes beside a history-backed callback sibling"
	receiptless := strings.Replace(replay(true), fmt.Sprintf(`,"claude_provider_received_at":%q`, stamp(replayAt.Add(250*time.Millisecond))), "", 1)
	// A live response keeps its receipt but has no cache-replay provenance.
	liveResponse := strings.Replace(replayWith(true, 300, replayAt), `"delivery":"cache_replay","time_basis":"unknown"`,
		fmt.Sprintf(`"delivery":"remote_response","time_basis":"client_response","at":%q`, stamp(replayAt)), 1)
	// The row seam covers every case; these also run each ingress, the
	// held-report path and a switch through the rendered surfaces.
	rendered := map[string]bool{"accepted supersedes entry": true, "no supersedes entry": true, "same reading selected with a strictly newer receipt": true}
	for _, tc := range []struct {
		name, generation, periods, usage string
		superseded                       bool
		// weekly is the remembered 7d percentage; zero means none.
		weekly       float64
		weeklyReplay bool
		// prior is the account state and usage of a first report; used and at
		// override the expected replacement (63% at original).
		prior string
		used  float64
		at    time.Time
	}{
		{"accepted supersedes entry", stamp(generation), periods(accepted), replay(true), true, 0, true, "", 0, time.Time{}},
		{"mismatched reset", stamp(generation), periods(entry(shortReset.Add(time.Second), original, "cache_replay")), replay(true), false, 0, true, "", 0, time.Time{}},
		{"mismatched minutes", stamp(generation), periods(accepted), replayWith(true, 0, replayAt.Add(250*time.Millisecond)), false, 0, true, "", 0, time.Time{}},
		{"other generation", stamp(now.Add(-5 * time.Minute)), periods(accepted), replay(true), false, 0, true, "", 0, time.Time{}},
		{"older than the replay", stamp(generation), periods(entry(shortReset, replayAt.Add(-time.Minute), "cache_replay")), replay(true), false, 0, true, "", 0, time.Time{}},
		{"newer than observed_at but not newer than the provider receipt", stamp(generation), periods(accepted), replayWith(true, 300, now.Add(-5*time.Minute)), false, 0, true, "", 0, time.Time{}},
		{"supersedes beside an elapsed sibling", stamp(generation), periods(accepted, elapsedWeekly), replay(false), true, 42, false, "", 0, time.Time{}},
		{"supersedes beside an open sibling", stamp(generation), periods(accepted, openWeekly), replay(false), true, 42, false, "", 0, time.Time{}},
		{historySibling, stamp(generation), periods(accepted), callbackSibling, true, 33, false, "", 0, time.Time{}},
		{"unknown qualifier beside an elapsed sibling", stamp(generation), periods(entry(shortReset, original, "future"), elapsedWeekly), replay(false), false, 42, false, "", 0, time.Time{}},
		{"no supersedes entry", stamp(generation), periods(), replay(true), false, 0, true, "", 0, time.Time{}},
		{"absent periods with newer history", stamp(generation), history, replay(true), false, 0, true, "", 0, time.Time{}},
		{"replay without a provider receipt", stamp(generation), periods(accepted), receiptless, false, 0, true, "", 0, time.Time{}},
		{"live response with a provider receipt", stamp(generation), periods(accepted), liveResponse, false, 0, true, "", 0, time.Time{}},
		{"mixed-case marker disputes its window", stamp(generation), periods(strings.Replace(accepted, `"supersedes"`, `"Supersedes"`, 1)), replay(true), false, 0, true, "", 0, time.Time{}},
		{"repeated marker key after null disputes its window", stamp(generation), periods(strings.Replace(accepted, `"supersedes":`, `"supersedes":null,"supersedes":`, 1)), replay(true), false, 0, true, "", 0, time.Time{}},
		{"malformed duplicate disputes an accepted entry", stamp(generation), periods(accepted, malformed), replay(true), false, 0, true, "", 0, time.Time{}},
		{"null-marked duplicate disputes an accepted entry", stamp(generation), periods(marker("null"), accepted), replay(true), false, 0, true, "", 0, time.Time{}},
		{"malformed supersedes entry beside an elapsed sibling", stamp(generation), periods(malformed, elapsedWeekly), replay(false), false, 42, false, "", 0, time.Time{}},
		{"null marker beside an elapsed sibling", stamp(generation), periods(marker("null"), elapsedWeekly), replay(false), false, 42, false, "", 0, time.Time{}},
		{"empty marker beside an elapsed sibling", stamp(generation), periods(marker(`""`), elapsedWeekly), replay(false), false, 42, false, "", 0, time.Time{}},
		{"numeric marker beside an elapsed sibling", stamp(generation), periods(marker("5"), elapsedWeekly), replay(false), false, 42, false, "", 0, time.Time{}},
		{"malformed plain sibling beside an accepted entry", stamp(generation), periods(accepted, malformedWeekly), replay(false), true, 0, false, "", 0, time.Time{}},
		{"invalid plain sibling beside an accepted entry", stamp(generation), periods(malformedWeekly, invalidWeekly, accepted), replay(false), true, 0, false, "", 0, time.Time{}},
		{"duplicate plain siblings beside an accepted entry", stamp(generation), periods(openWeekly, accepted, openWeekly), replay(false), true, 0, false, "", 0, time.Time{}},
		{"accepted over a newer held callback", stamp(generation), periods(accepted), replay(true), true, 0, true, heldCallback, 0, time.Time{}},
		{"accepted over a newer held provider response", stamp(generation), periods(accepted), replay(true), true, 0, true, heldResponse, 0, time.Time{}},
		{"unmarked replay after a newer held callback", stamp(generation), periods(), replay(true), false, 0, true, heldCallback, 0, time.Time{}},
		{"unmarked replay after a newer held provider response", stamp(generation), periods(), replay(true), false, 0, true, heldResponse, 0, time.Time{}},
		{
			"same reading selected with a strictly newer receipt", stamp(generation), periods(entryWith(50, shortReset, sameAt, "cache_replay")),
			replayWith(true, 300, replayAt.Add(100*time.Millisecond)), true, 0, true, "", 50, sameAt,
		},
	} {
		want, wantAt := 63.0, original
		if tc.used != 0 {
			want, wantAt = tc.used, tc.at
		}
		runs := []string{"watch"}
		switch {
		case rendered[tc.name]:
			runs = []string{"saved", "watch", "saved/repeated", "watch/repeated", "saved/switched", "watch/switched"}
		case tc.name == historySibling:
			runs = []string{"watch", "watch/switched"}
		}
		for _, run := range runs {
			source, mode, _ := strings.Cut(run, "/")
			repeated, switched := mode == "repeated", mode == "switched"
			weeklyWant := tc.weekly
			if switched && tc.name == historySibling {
				weeklyWant = 0
			}
			t.Run(tc.name+"/"+run, func(t *testing.T) {
				a := testApp()
				a.live, a.managementCLI = true, true
				a.Now = func() time.Time { return now }
				a.Accounts = nil
				a.menuBarQuotaPrefs = &MenuBarQuotaPreferences{}
				a.menuBarQuotaTarget = menuBarQuotaTarget{Mode: menuBarQuotaFixed, Tool: "claude", Account: "main"}
				apply := func(generation, fields string) {
					t.Helper()
					raw := fmt.Appendf(nil, `{"schema_version":1,"event":"snapshot","phase":"complete","observed_at":%q,"selection_state":"known","global_isolated":[],"accounts":[{"tool":"claude","account":"main","active":true,"quota_generation":%q,"forecasts":[],%s}]}`,
						stamp(now), generation, fields)
					if source == "watch" {
						snapshot, err := decodeQuota(raw)
						if err != nil {
							t.Fatal(err)
						}
						a.applyQuota(snapshot)
					} else {
						result, err := decodeAccountInventory(raw)
						if err != nil {
							t.Fatal(err)
						}
						a.applyAccountInventory(result, now)
					}
				}
				report := `"state":"unavailable"` + tc.periods + tc.usage
				if tc.prior != "" {
					apply(tc.generation, tc.prior)
				}
				if repeated {
					apply(tc.generation, report)
				}
				if switched {
					// An accepted switch marks history invalid; the next report is the first after it.
					apply(tc.generation, report)
					a.discardPrevious()
					a.historyInvalid = true
				}
				apply(tc.generation, report)
				if a.historyInvalid {
					t.Fatal("the report did not end the switch boundary")
				}
				if got := a.Accounts[0].Usage.Observation.claudeProviderAt(); got.IsZero() && tc.usage != receiptless {
					t.Fatalf("fixture lost the provider receipt: %+v", a.Accounts[0].Usage.Observation)
				}
				row := a.Accounts[0]
				period, known := row.rememberedPeriod("five_hour")
				current := currentWindows(row, now)
				currentShort := slices.ContainsFunc(current, func(w Window) bool { return w.ID == "five_hour" && w.Used == 50 })
				if known != tc.superseded || currentShort == tc.superseded ||
					tc.superseded && (period.Used != want || !period.at.Equal(wantAt) || !period.ResetsAt.Equal(shortReset)) {
					t.Errorf("row: replay supersession = %t (%+v), current = %+v", known, period, current)
				}
				if weekly, kept := row.rememberedPeriod("seven_day"); kept != (weeklyWant != 0) || kept && weekly.Used != weeklyWant {
					t.Errorf("row: weekly sibling = %t (%+v), want %v", kept, weekly, weeklyWant)
				}
				if len(a.limitEvents(now)) != 0 {
					t.Errorf("row: previous evidence became a forecast: %+v", a.limitEvents(now))
				}
				if !rendered[tc.name] {
					return
				}
				tray := a.MenuBarQuota()
				wantShort := MenuBarQuotaGauge{true, 50}
				if tc.superseded {
					wantShort.Used = want
				}
				if tray.Periods[0] != wantShort || tray.PeriodPrevious[0] != tc.superseded ||
					tc.weeklyReplay && (tray.Periods[1] != MenuBarQuotaGauge{true, 41} || tray.PeriodPrevious[1]) {
					t.Errorf("status bar: %+v", tray)
				}
				view := ui.NewTesterWith(a.View, 450, 620, ui.TesterOptions{Now: now})
				a.Now = view.Now
				if view.HasText("63%") != (tc.superseded && want == 63) || view.HasText("50%") != (!tc.superseded || want == 50) ||
					view.HasText("70%") || view.HasText("77%") || tc.weeklyReplay && !view.HasText("41%") {
					t.Errorf("overview: %v", view.Texts())
				}
				disclosure := accountDisclosure(t, view, "claude / main")
				if strings.Contains(disclosure.Description, a.fullResetTime(wantAt)) != tc.superseded {
					t.Errorf("overview description: %q", disclosure.Description)
				}
				if err := view.Click(disclosure.Name); err != nil {
					t.Fatal(err)
				}
				if err := view.Click(a.text("accountReadingDetails")); err != nil {
					t.Fatal(err)
				}
				detail := "5h · " + a.rememberedQuotaDescription(period, now)
				if tc.superseded != view.HasText(detail) || tc.superseded && !strings.Contains(detail, a.fullResetTime(wantAt)) ||
					view.HasText("5h · 50% used") == tc.superseded {
					t.Errorf("detail %q: %v", detail, view.Texts())
				}
			})
		}
	}
}

func TestCLIPreviousPeriodValidationLeavesQuotaReadable(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second).Add(-time.Minute)
	stamp := func(offset time.Duration) string { return now.Add(offset).Format(time.RFC3339Nano) }
	generation := fmt.Sprintf(`,"quota_generation":%q`, stamp(-time.Hour))
	observed, reset := stamp(-30*time.Minute), stamp(-15*time.Minute)
	period := fmt.Sprintf(`{"window":{"id":"five_hour","minutes":300,"used_percent":0,"resets_at":%q},"observed_at":%q}`, reset, observed)
	weekly := fmt.Sprintf(`{"id":"seven_day","minutes":10080,"used_percent":34,"resets_at":%q}`, stamp(48*time.Hour))
	short := fmt.Sprintf(`{"id":"five_hour","minutes":300,"used_percent":88,"resets_at":%q}`, stamp(30*time.Minute))
	conflict := fmt.Sprintf(`,"window_conflicts":[{"id":"five_hour","reason":"statusline_conflict","resets_at":%q}]`, stamp(30*time.Minute))
	fallback := fmt.Sprintf(`,"statusline_fallback":{"window":%s,"observed_at":%q,"prior_callback":true}`, short, stamp(-20*time.Minute))
	for _, tc := range []struct {
		name, tool, generation, evidence, windows, supplemental string
		watch, saved                                            int
	}{
		{"measured zero from elapsed period", "claude", generation, period, weekly, "", 1, 1},
		{"closed conflict", "claude", generation, period, weekly, strings.Replace(conflict, stamp(30*time.Minute), stamp(0), 1), 1, 1},
		{"non-Claude", "codex", generation, period, weekly, "", 0, 0},
		{"no generation", "claude", "", period, weekly, "", 0, 0},
		{"before generation", "claude", generation, strings.Replace(period, observed, stamp(-2*time.Hour), 1), weekly, "", 0, 0},
		{"after snapshot", "claude", generation, strings.NewReplacer(reset, stamp(30*time.Minute), observed, stamp(time.Millisecond)).Replace(period), weekly, "", 0, 1},
		{"observed at reset", "claude", generation, strings.Replace(period, observed, reset, 1), weekly, "", 1, 1},
		{"observed without reset", "claude", generation, strings.Replace(period, fmt.Sprintf(`,"resets_at":%q`, reset), "", 1), weekly, "", 1, 1},
		{"past retention", "claude", strings.Replace(generation, stamp(-time.Hour), stamp(-8*24*time.Hour), 1), strings.Replace(period, observed, stamp(-7*24*time.Hour-time.Minute), 1), weekly, "", 0, 0},
		{"missing percentage", "claude", generation, strings.Replace(period, `,"used_percent":0`, "", 1), weekly, "", 0, 0},
		{"wrong duration", "claude", generation, strings.Replace(period, `"minutes":300`, `"minutes":0`, 1), weekly, "", 0, 0},
		{"duplicate period", "claude", generation, period + "," + period, weekly, "", 0, 0},
		{"null marker", "claude", generation, strings.TrimSuffix(period, "}") + `,"supersedes":null}`, weekly, "", 0, 0},
		{"mixed-case null marker", "claude", generation, strings.TrimSuffix(period, "}") + `,"Supersedes":null}`, weekly, "", 0, 0},
		{"mixed-case null-marked weekly beside a valid period", "claude", generation, period + "," + strings.NewReplacer(`"five_hour","minutes":300`, `"seven_day","minutes":10080`).Replace(strings.TrimSuffix(period, "}")) + `,"Supersedes":null}`, weekly, "", 1, 1},
		{"null-marked weekly beside a valid period", "claude", generation, period + "," + strings.NewReplacer(`"five_hour","minutes":300`, `"seven_day","minutes":10080`).Replace(strings.TrimSuffix(period, "}")) + `,"supersedes":null}`, weekly, "", 1, 1},
		{"invalid weekly beside a valid period", "claude", generation, period + "," + strings.NewReplacer(`"five_hour","minutes":300`, `"seven_day","minutes":0`).Replace(period), weekly, "", 1, 1},
		{"null percentage", "claude", generation, strings.Replace(period, `"used_percent":0`, `"used_percent":null`, 1), weekly, "", 0, 0},
		{"malformed duplicate disputes a valid period", "claude", generation, period + "," + strings.Replace(period, observed, "soon", 1), weekly, "", 0, 0},
		{"malformed weekly beside a valid period", "claude", generation, period + "," + strings.NewReplacer(`"five_hour","minutes":300`, `"seven_day","minutes":10080`, observed, "soon").Replace(period), weekly, "", 1, 1},
		{"primary covers period", "claude", generation, period, weekly + "," + short, "", 0, 0},
		{"fallback covers period", "claude", generation, period, weekly, fallback, 0, 0},
		{"elapsed fallback no longer covers period", "claude", generation, period, weekly, strings.Replace(fallback, stamp(30*time.Minute), stamp(-time.Minute), 1), 1, 1},
		{"open conflict", "claude", generation, period, weekly, conflict, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := fmt.Appendf(nil, `{"schema_version":1,"event":"snapshot","phase":"complete","observed_at":%q,"selection_state":"unknown","accounts":[{"tool":%q,"account":"main","state":"unavailable","forecasts":[]%s,"quota_previous_periods":[%s],"usage":{"source":"local","observed_at":%q,"observation":{"delivery":"local_file","time_basis":"unknown"},"windows":[%s]%s}}]}`,
				stamp(0), tc.tool, tc.generation, tc.evidence, stamp(0), tc.windows, tc.supplemental)
			watch, err := decodeQuota(raw)
			if err != nil || len(watch.Accounts) != 1 || len(watch.Accounts[0].QuotaPreviousPeriods) != tc.watch || watch.Accounts[0].Usage.Windows[0].Used != 34 {
				t.Fatalf("watch: %+v, %v", watch, err)
			}
			list, err := decodeAccountInventory(raw)
			if err != nil || len(list.accounts) != 1 || len(list.accounts[0].QuotaPreviousPeriods) != tc.saved || list.accounts[0].Usage.Windows[0].Used != 34 {
				t.Fatalf("saved inventory: %+v, %v", list, err)
			}
		})
	}
}

func TestCLIResetlessObservationSupersedesSeparateCallback(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	a := testApp()
	a.live, a.managementCLI = true, true
	a.Now = func() time.Time { return now }
	a.Accounts = nil
	apply := func(t *testing.T, evidence string) {
		t.Helper()
		raw := fmt.Appendf(nil, `{"schema_version":1,"event":"snapshot","phase":"complete","observed_at":%q,"selection_state":"known","global_isolated":[],"accounts":[{"tool":"claude","account":"main","active":true,"quota_generation":%q,"state":"unavailable","forecasts":[]%s}]}`,
			now.Format(time.RFC3339), now.Add(-time.Hour).Format(time.RFC3339), evidence)
		snapshot, err := decodeQuota(raw)
		if err != nil || !snapshot.validLocalOnly() {
			t.Fatalf("watch snapshot: %+v, %v", snapshot, err)
		}
		a.applyQuota(snapshot)
	}
	initial := fmt.Sprintf(`,"usage":{"source":"local","observed_at":%q,"windows":[{"id":"five_hour","minutes":300,"used_percent":42,"resets_at":%q}],"observation":{"delivery":"local_file","time_basis":"unknown"}}`,
		now.Add(-24*time.Minute).Format(time.RFC3339), now.Add(time.Hour).Format(time.RFC3339))
	withoutReset := func(at time.Time) string {
		return fmt.Sprintf(`,"quota_previous_periods":[{"window":{"id":"five_hour","minutes":300,"used_percent":13},"observed_at":%q}]`, at.Format(time.RFC3339))
	}
	history := fmt.Sprintf(`,"quota_history":[{"id":"five_hour","minutes":300,"latest_resets_at":%q,"trend":[{"observed_at":%q,"used_percent":79}]}]`,
		now.Add(time.Hour).Format(time.RFC3339), now.Add(-2*time.Minute).Format(time.RFC3339))
	for _, tc := range []struct {
		name, evidence            string
		wantCallback, decisionSet bool
	}{
		{"absent choice keeps the separately observed callback", history, true, false},
		{"empty choice keeps the separately observed callback", `,"quota_previous_periods":[]` + history, true, true},
		{"invalid choice keeps the separately observed callback", `,"quota_previous_periods":[{}]` + history, true, false},
		{"older resetless observation keeps the newer callback", withoutReset(now.Add(-30 * time.Minute)), true, true},
		{"newer resetless observation supersedes the callback", withoutReset(now.Add(-time.Minute)), false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a.Accounts = nil
			apply(t, initial)
			apply(t, tc.evidence)
			got, ok := a.Accounts[0].rememberedPeriod("five_hour")
			if ok != tc.wantCallback || ok && got.Used != 42 || len(a.limitEvents(now)) != 0 ||
				(a.Accounts[0].QuotaPreviousPeriods != nil) != tc.decisionSet {
				t.Fatalf("remembered period = %+v, known=%t, want callback=%t; decision = %+v", got, ok, tc.wantCallback, a.Accounts[0].QuotaPreviousPeriods)
			}
		})
	}
}

func TestCLIElapsedResetPreservesIndependentClaudePeriod(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second).Add(-time.Minute)
	generation := now.Add(-time.Hour)
	observed := now.Add(-20 * time.Minute)
	weekly := fmt.Sprintf(`{"window":{"id":"seven_day","minutes":10080,"used_percent":42,"resets_at":%q},"observed_at":%q}`,
		now.Add(48*time.Hour).Format(time.RFC3339), observed.Format(time.RFC3339))
	localShort := fmt.Sprintf(`,"usage":{"source":"local","observed_at":%q,"observation":{"delivery":"local_file","time_basis":"unknown"},"windows":[{"id":"five_hour","minutes":300,"used_percent":34,"resets_at":%q}]}`,
		observed.Format(time.RFC3339), now.Add(time.Hour).Format(time.RFC3339))
	elapsedReset := now.Add(-15 * time.Minute)
	elapsed := fmt.Sprintf(`{"window":{"id":"seven_day","minutes":10080,"used_percent":42,"resets_at":%q},"observed_at":%q}`,
		elapsedReset.Format(time.RFC3339), now.Add(-14*time.Minute).Format(time.RFC3339))
	historyAt := func(at time.Time) string {
		return fmt.Sprintf(`,"quota_history":[{"id":"seven_day","minutes":10080,"latest_resets_at":%q,"trend":[{"observed_at":%q,"used_percent":79}]}]`,
			now.Add(48*time.Hour).Format(time.RFC3339), at.Format(time.RFC3339))
	}
	closedConflict := fmt.Sprintf(`,"usage":{"source":"local","observed_at":%q,"observation":{"delivery":"local_file","time_basis":"unknown"},"windows":[],"window_conflicts":[{"id":"seven_day","reason":"statusline_conflict","resets_at":%q}]}`,
		now.Format(time.RFC3339), elapsedReset.Format(time.RFC3339))
	olderShortReplay := fmt.Sprintf(`,"usage":{"source":"cache","observed_at":%q,"observation":{"delivery":"cache_replay","time_basis":"unknown"},"windows":[{"id":"five_hour","minutes":300,"used_percent":12,"resets_at":%q}]}`,
		now.Add(-30*time.Minute).Format(time.RFC3339), now.Add(time.Hour).Format(time.RFC3339))
	for _, tc := range []struct {
		name, selection, supplemental string
		wantWeekly                    float64
		wantElapsed, wantWeeklyPeriod bool
	}{
		{"elapsed weekly reset beside a closed conflict", `,"quota_previous_periods":[` + elapsed + `]`, closedConflict, 42, true, true},
		{"elapsed weekly reset beside an older five-hour replay", `,"quota_previous_periods":[` + elapsed + `]`, olderShortReplay, 42, true, true},
		{"elapsed weekly reset with newer forecast history", `,"quota_previous_periods":[` + elapsed + `]`, historyAt(now.Add(-10 * time.Minute)), 42, true, true},
		{"empty selection drops a previously selected stored period", `,"quota_previous_periods":[]`, historyAt(observed), 0, false, false},
		{"absent selection does not reconstruct a stored period", "", historyAt(observed), 0, false, false},
	} {
		for _, source := range []string{"saved", "watch"} {
			t.Run(tc.name+"/"+source, func(t *testing.T) {
				a := testApp()
				a.live, a.managementCLI = true, true
				a.Now = func() time.Time { return now }
				a.Accounts = nil
				apply := func(fields, state string) {
					t.Helper()
					raw := fmt.Appendf(nil, `{"schema_version":1,"event":"snapshot","phase":"complete","observed_at":%q,"selection_state":"known","global_isolated":[],"accounts":[{"tool":"claude","account":"main","active":true,"state":%q,"forecasts":[],"quota_generation":%q%s}]}`,
						now.Format(time.RFC3339), state, generation.Format(time.RFC3339), fields)
					if source == "watch" {
						snapshot, err := decodeQuota(raw)
						if err != nil || !snapshot.validLocalOnly() {
							t.Fatalf("watch snapshot: %+v, %v", snapshot, err)
						}
						a.applyQuota(snapshot)
					} else {
						result, err := decodeAccountInventory(raw)
						if err != nil {
							t.Fatal(err)
						}
						a.applyAccountInventory(result, now)
					}
				}
				apply(`,"quota_previous_periods":[`+weekly+`]`+localShort, "unavailable")
				if _, ok := a.Accounts[0].rememberedPeriod("seven_day"); !ok {
					t.Fatal("fixture did not retain the original weekly period")
				}
				state := "unavailable"
				if tc.supplemental == olderShortReplay {
					state = "cache_replay"
				}
				apply(tc.selection+tc.supplemental, state)
				p, ok := a.Accounts[0].rememberedPeriod("seven_day")
				if ok != tc.wantWeeklyPeriod || p.Used != tc.wantWeekly || p.ResetsAt.Equal(elapsedReset) != tc.wantElapsed {
					t.Fatalf("previous weekly period = %+v, want used=%v, elapsed=%t", p, tc.wantWeekly, tc.wantElapsed)
				}
				if description := a.rememberedQuotaDescription(p, now); tc.wantElapsed &&
					(!strings.Contains(description, a.text("quotaResetElapsed")) || strings.Contains(description, "42%")) {
					t.Fatalf("elapsed receipt should describe the reset without the observed percentage: %s", description)
				}
				// A replay yields only to the CLI's supersedes entry, not to the newer callback held from the first report.
				if tc.supplemental == olderShortReplay {
					if p, ok := a.Accounts[0].rememberedPeriod("five_hour"); ok ||
						!slices.ContainsFunc(currentWindows(a.Accounts[0], now), func(w Window) bool { return w.ID == "five_hour" && w.Used == 12 }) {
						t.Fatalf("a held callback replaced the unmarked replay: %+v", p)
					}
				} else if p, ok := a.Accounts[0].rememberedPeriod("five_hour"); !ok || p.Used != 34 || !p.ResetsAt.After(now) {
					t.Fatalf("weekly selection discarded the independent five-hour period: %+v", p)
				}
			})
		}
	}
}

func TestClaudePreviousVerifiedReplaySupersedesRememberedDisputedWindow(t *testing.T) {
	now := testNow
	registered := quotaRecordTime{Time: now.Add(-4 * time.Hour)}
	weeklyReset := now.Add(3 * 24 * time.Hour)
	past := Window{ID: "five_hour", Minutes: 300, Used: 22, ResetsAt: now.Add(-time.Hour)}
	prior := Account{
		Tool: "claude", Name: "main", Active: true, QuotaGeneration: registered, GlobalMode: "shared",
		Usage: &Reading{Source: "local", ObservedAt: now.Add(-2 * time.Minute), Windows: []Window{
			{ID: "seven_day", Minutes: 10080, Used: 30, ResetsAt: weeklyReset},
		}},
	}
	replayed := prior
	replayed.Usage = &Reading{
		Source: "cache", PreviousVerified: true, ObservedAt: now.Add(-2 * time.Hour),
		Observation:        &Observation{Delivery: "cache_replay", TimeBasis: "unknown"},
		Windows:            []Window{{ID: "seven_day", Minutes: 10080, Used: 41, ResetsAt: weeklyReset.Add(200 * time.Millisecond)}},
		StatuslineFallback: &statuslineFallback{Window: past, ObservedAt: now.Add(-90 * time.Minute)},
	}
	for _, stream := range []bool{false, true} {
		a := testApp()
		a.Japanese, a.live, a.managementCLI = true, true, true
		a.Now = func() time.Time { return now }
		a.Accounts = []Account{prior}
		a.menuBarQuotaPrefs = &MenuBarQuotaPreferences{}
		a.menuBarQuotaTarget = menuBarQuotaTarget{Mode: menuBarQuotaFixed, Tool: "claude", Account: "main"}
		isolated := []isolatedSelection{}
		if stream {
			active := true
			row := quotaAccount{
				Tool: "claude", Name: "main", Active: &active, QuotaGeneration: registered,
				State: "unavailable", Usage: replayed.Usage, Forecasts: []Forecast{},
			}
			snapshot := quotaSnapshot{
				Schema: 1, Event: "snapshot", Phase: "complete", ObservedAt: now, SelectionState: "known", Isolated: &isolated,
				Accounts: []quotaAccount{row},
			}
			raw, err := json.Marshal(snapshot)
			if err != nil {
				t.Fatal(err)
			}
			read, err := decodeQuota(raw)
			if err != nil {
				t.Fatal(err)
			}
			a.applyQuota(read)
		} else {
			raw, err := json.Marshal(map[string]any{"schema_version": 1, "accounts": []Account{replayed}, "global_isolated": isolated})
			if err != nil {
				t.Fatal(err)
			}
			rows, err := decode(raw)
			if err != nil {
				t.Fatal(err)
			}
			a.replaceOverview(rows)
		}
		windows := currentWindows(a.Accounts[0], now)
		menu := a.MenuBarQuota()
		if len(windows) != 1 || windows[0].Used != 41 || !menu.Periods[1].Known || menu.Periods[1].Used != 41 ||
			menu.Periods[0].Known || !menu.NeedsRead || a.Accounts[0].statuslinePeriod() == nil {
			t.Fatalf("stream=%t lost historical replay or local sibling: windows=%+v menu=%+v", stream, windows, menu)
		}
		view := ui.NewTester(a.View, 450, 620)
		view.Frame()
		if !view.HasText("41%") || view.HasText("30%") {
			t.Fatalf("stream=%t remembered the disputed local value: %v", stream, view.Texts())
		}
	}
}

func TestClaudePartialQuotaKeepsVerifiedPeriodAcrossReset(t *testing.T) {
	for _, tc := range []struct {
		name, mode, period, other string
		minutes, otherMinutes     int
		used                      float64
	}{
		{"main", "shared", "five_hour", "seven_day", 300, 10080, 96},
		{"side", "isolated", "seven_day", "five_hour", 10080, 300, 100},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := testApp()
			a.Japanese, a.live = true, true
			a.filter = "claude"
			now := testNow
			a.Now = func() time.Time { return now }
			previousAt := now.Add(-2 * time.Minute)
			oldWindow := Window{ID: tc.period, Minutes: tc.minutes, Used: tc.used, ResetsAt: now.Add(time.Minute)}
			other := Window{ID: tc.other, Minutes: tc.otherMinutes, Used: 6, ResetsAt: now.Add(time.Hour)}
			row := Account{
				Tool: "claude", Name: tc.name, GlobalMode: tc.mode, Active: true,
				QuotaGeneration: quotaRecordTime{Time: now.Add(-time.Hour)},
			}
			if tc.mode == "isolated" {
				row.IsolatedAccount = row.Name
			}
			isolated := []isolatedSelection{}
			if tc.mode == "isolated" {
				isolated = append(isolated, isolatedSelection{Tool: "claude", Account: row.Name, Home: "/fixture/side"})
			}
			use := func(source string, at time.Time, windows ...Window) {
				t.Helper()
				next := row
				next.Usage = &Reading{Source: source, ObservedAt: at, Windows: windows}
				raw, err := json.Marshal(struct {
					Schema   int                 `json:"schema_version"`
					Accounts []Account           `json:"accounts"`
					Isolated []isolatedSelection `json:"global_isolated"`
				}{1, []Account{next}, isolated})
				if err != nil {
					t.Fatal(err)
				}
				rows, err := decode(raw)
				if err != nil || rows[0].GlobalMode != tc.mode {
					t.Fatalf("fixture inventory: %v, mode %s", err, tc.mode)
				}
				a.replaceOverview(rows)
			}
			a.Accounts = nil
			use("local", previousAt, oldWindow, other)
			now = now.Add(30 * time.Second)
			use("local", now, other)
			older := oldWindow
			older.Used, older.ResetsAt = 21, now.Add(2*time.Minute)
			a.managementCLI = true
			a.menuBarQuotaPrefs = &MenuBarQuotaPreferences{}
			a.menuBarQuotaTarget = menuBarQuotaTarget{Mode: menuBarQuotaFixed, Tool: "claude", Account: tc.name}
			gaugeIndex := 0
			if tc.period == "seven_day" {
				gaugeIndex = 1
			}
			for _, replayTime := range []time.Time{testNow.Add(-time.Minute), testNow, {}} {
				use("cache", replayTime, older, other)
				current := currentWindows(a.Accounts[0], now)
				status := a.MenuBarQuota()
				if slices.ContainsFunc(current, func(w Window) bool { return w.ID == tc.period }) ||
					!slices.Contains(overviewMissingPeriods(a.Accounts[0], current, now), tc.period) ||
					status.Periods[gaugeIndex].Known || !status.NeedsRead {
					t.Fatalf("unverified replay at %v displaced the retained observation or suppressed a refresh: %+v", replayTime, status)
				}
			}
			use("local", now, other)
			tt := ui.NewTesterWith(a.View, 450, 620, ui.TesterOptions{Now: now})
			a.Now = tt.Now
			name := "claude / " + tc.name
			before := accountDisclosure(t, tt, name)
			previous := "前回の記録 " + previousAt.Local().Format("01/02 15:04")
			percent := usagePercent(tc.used)
			value, reset := percent, "1分"
			if tc.used == 100 {
				value = a.text("previous") + percent
				reset = a.text("resetHeading") + " " + a.localResetTime(oldWindow.ResetsAt, false)
			}
			if tt.HasText("—") || !tt.HasText(value) || tt.HasText(previous) || !tt.HasText(reset) || strings.Contains(before.Name, percent) ||
				!strings.Contains(before.Description, a.text("previousReading")+" "+percent) || !strings.Contains(before.Description, "1m") ||
				!strings.Contains(before.Description, a.fullResetTime(previousAt)) ||
				len(currentWindows(a.Accounts[0], now)) != 1 || a.overviewFrameDelay(now) != 30*time.Second {
				t.Fatal("the known period became a blank when the first partial read arrived", before, tt.Texts())
			}
			now = oldWindow.ResetsAt
			tt.Advance(30 * time.Second)
			resetLabel := windowName(oldWindow) + " " + a.text("quotaResetElapsed")
			after := accountDisclosure(t, tt, name)
			if hasEstimate := strings.Contains(after.Description, a.text("estimatedNextReset")); hasEstimate != (tc.period == "seven_day") {
				t.Fatalf("unexpected reset estimate in the retained period help: %q", after.Description)
			}
			if !strings.Contains(after.Description, resetLabel) || !tt.HasText(resetLabel) ||
				before.Bounds.H != after.Bounds.H || tt.HasText(previous) || tt.HasText("—") || tt.HasText(value) || tt.HasText("≈") ||
				len(currentWindows(a.Accounts[0], now)) != 1 {
				t.Fatal("the elapsed period must have an empty track and show no current value or inline estimate", tt.Texts())
			}
			// A failed read keeps the presentation, and a successfully observed
			// new window wins over all retained evidence.
			a.failed = true
			tt.Frame()
			if !tt.HasText(resetLabel) {
				t.Fatal("a failed refresh removed the known reset")
			}
			a.failed = false
			fresh := Window{ID: tc.period, Minutes: tc.minutes, Used: 5, ResetsAt: now.Add(time.Duration(tc.minutes) * time.Minute)}
			use("local", now, fresh, other)
			tt.Frame()
			if _, known := a.Accounts[0].rememberedPeriod(tc.period); known || !tt.HasText("5%") || tt.HasText(previous) {
				t.Fatal("the new measurement did not replace the retained display", tt.Texts())
			}
		})
	}
}

func TestRememberedClaudeQuotaRequiresMatchingRegistration(t *testing.T) {
	generation := quotaRecordTime{Time: testNow.Add(-time.Hour)}
	w := Window{ID: "five_hour", Minutes: 300, Used: 6, ResetsAt: testNow.Add(-time.Minute)}
	at := testNow.Add(-3 * time.Minute)
	prior := Account{
		Tool: "claude", Name: "main", QuotaGeneration: generation,
		Usage: &Reading{Source: "local", ObservedAt: at, Windows: []Window{w}},
	}
	for _, tc := range []struct {
		name string
		next Account
		want bool
	}{
		{"same account and generation", Account{Tool: "claude", Name: "main", QuotaGeneration: generation}, true},
		{"different account", Account{Tool: "claude", Name: "side", QuotaGeneration: generation}, false},
		{"different capture", Account{Tool: "claude", Name: "main", QuotaGeneration: quotaRecordTime{Time: testNow}}, false},
		{"changed live login", Account{Tool: "claude", Name: "main", QuotaGeneration: generation, SharedConfigLoginAt: testNow}, false},
		{"credential change", Account{Tool: "claude", Name: "main", QuotaGeneration: generation, QuotaState: "credential_changed"}, false},
		{"legacy response without proof", Account{Tool: "claude", Name: "main"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			record := rememberClaudePeriods(tc.next, prior, testNow)
			if (len(record) > 0) != tc.want {
				t.Fatalf("remembered periods = %+v", record)
			}
			if tc.want && !record[0].ResetsAt.Equal(w.ResetsAt) {
				t.Fatalf("substituted the forecast deadline for the original reset: %+v", record[0])
			}
		})
	}
	prior.Usage.Source = "cache"
	if recovered := rememberClaudePeriods(Account{Tool: "claude", Name: "main", QuotaGeneration: generation}, prior, testNow); len(recovered) != 0 {
		t.Fatalf("legacy cache was attributed to a current capture: %+v", recovered)
	}
}

func TestClaudeTrayKeepsSameProviderReadingAfterRefreshFailure(t *testing.T) {
	now := testNow.Truncate(time.Second)
	sampledAt := now.Add(123 * time.Millisecond)
	window := Window{ID: "five_hour", Minutes: 300, Used: 21, ResetsAt: now.Add(time.Hour)}
	weekly := Window{ID: "seven_day", Minutes: 10080, Used: 48, ResetsAt: now.Add(72 * time.Hour)}
	for _, tc := range []struct {
		name     string
		replayAt time.Time
	}{
		{"original receipt precision", sampledAt},
		{"recorded second", now},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := testApp()
			a.Now = func() time.Time { return sampledAt }
			a.menuBarQuotaPrefs = &MenuBarQuotaPreferences{}
			a.menuBarQuotaTarget = menuBarQuotaTarget{Mode: menuBarQuotaFixed, Tool: "claude", Account: "main"}
			active, isolated := true, []isolatedSelection{}
			row := quotaAccount{
				Tool: "claude", Name: "main", Active: &active, State: "sampled",
				QuotaGeneration: quotaRecordTime{Time: now.Add(-time.Hour)},
				Usage: &Reading{
					Source: "cache", ObservedAt: now, Windows: []Window{window, weekly},
					Observation: &Observation{Delivery: "remote_response", TimeBasis: "client_response", At: sampledAt},
				},
			}
			snapshot := quotaSnapshot{
				Phase: "complete", SelectionState: "known", Isolated: &isolated,
				ObservedAt: sampledAt, Accounts: []quotaAccount{row},
			}
			a.applyQuota(snapshot)
			snapshot.ObservedAt = now.Add(22 * time.Minute)
			a.Now = func() time.Time { return snapshot.ObservedAt }
			replay := *row.Usage
			replay.ObservedAt = tc.replayAt
			replay.Observation = &Observation{Delivery: "cache_replay", TimeBasis: "unknown"}
			snapshot.Accounts[0].Usage = &replay
			snapshot.Accounts[0].State = "request_failed"
			a.applyQuota(snapshot)
			tray := a.MenuBarQuota()
			if tray.Periods != [2]MenuBarQuotaGauge{{true, 21}, {true, 48}} || !tray.Previous || !tray.NeedsRead ||
				!a.Accounts[0].Usage.ObservedAt.Equal(tc.replayAt) || a.currentQuotaResponse(a.Accounts[0], a.Now()) {
				t.Fatalf("failed refresh hid or re-timed usable quota: %+v, reading=%+v", tray, a.Accounts[0].Usage)
			}
		})
	}
}

// A CLI row names its verified earlier capture in quota_history_since, so
// Native keeps a previous reading observed before the current generation.
// Without it, or when it does not precede the generation, the reading stays
// bound to the generation.
func TestPreviousPeriodsFollowVerifiedHistorySince(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	stamp := func(at time.Time) string { return at.Format(time.RFC3339) }
	generation, observed := now.Add(-time.Hour), now.Add(-2*time.Hour)
	period := fmt.Sprintf(`{"window":{"id":"five_hour","minutes":300,"used_percent":42,"resets_at":%q},"observed_at":%q}`, stamp(now.Add(2*time.Hour)), stamp(observed))
	for _, tc := range []struct {
		name, since string
		kept        bool
	}{
		{"verified earlier capture", stamp(now.Add(-3 * time.Hour)), true},
		{"no earlier capture", "", false},
		{"since after the generation", stamp(now.Add(-30 * time.Minute)), false},
		{"since after the observation", stamp(observed.Add(time.Minute)), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			since := ""
			if tc.since != "" {
				since = fmt.Sprintf(`,"quota_history_since":%q`, tc.since)
			}
			row := fmt.Sprintf(`{"tool":"claude","account":"main","active":true,"quota_generation":%q%s,"state":"unavailable","forecasts":[],"quota_previous_periods":[%s]}`, stamp(generation), since, period)
			raw := fmt.Appendf(nil, `{"schema_version":1,"event":"snapshot","phase":"complete","observed_at":%q,"selection_state":"known","global_isolated":[],"accounts":[%s]}`, stamp(now), row)
			snapshot, err := decodeQuota(raw)
			if err != nil || len(snapshot.Accounts) != 1 {
				t.Fatalf("watch snapshot: %+v %v", snapshot, err)
			}
			if got := len(snapshot.Accounts[0].QuotaPreviousPeriods) == 1; got != tc.kept {
				t.Fatalf("watch kept=%v, want %v: %+v", got, tc.kept, snapshot.Accounts[0].QuotaPreviousPeriods)
			}
			listing, err := decodeAccountInventory(raw)
			if err != nil || len(listing.accounts) != 1 {
				t.Fatalf("listing: %+v %v", listing, err)
			}
			if got := len(listing.accounts[0].QuotaPreviousPeriods) == 1; got != tc.kept {
				t.Fatalf("listing kept=%v, want %v: %+v", got, tc.kept, listing.accounts[0].QuotaPreviousPeriods)
			}
		})
	}
}
