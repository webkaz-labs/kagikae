package overview

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

const sampleQuotaTrend = `[{"observed_at":"2026-11-16T23:40:00Z","used_percent":8},{"observed_at":"2026-11-16T23:50:00Z","used_percent":20},{"observed_at":"2026-11-17T00:00:00Z","used_percent":30}]`

func readQuotaTrendFixture(t *testing.T, trend string) quotaSnapshot {
	t.Helper()
	line := strings.Replace(string(quotaFixture(t)), `"seconds_to_limit":3600`, `"trend":`+trend+`,"seconds_to_limit":3600`, 1)
	snapshot, err := decodeQuota([]byte(line))
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func TestQuotaTrendMatchesItsCurrentForecastWindow(t *testing.T) {
	for _, tc := range []struct {
		name, input string
		shown       bool
	}{
		{"matching", sampleQuotaTrend, true},
		{"future end", strings.Replace(sampleQuotaTrend, "T00:00:00Z", "T00:01:00Z", 1), false},
		{"wrong consumption at end", strings.Replace(sampleQuotaTrend, `"used_percent":30`, `"used_percent":35`, 1), false},
		{"decreasing consumption", strings.Replace(sampleQuotaTrend, `"used_percent":20`, `"used_percent":40`, 1), false},
		{"missing percentage", strings.Replace(sampleQuotaTrend, `,"used_percent":8`, "", 1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snapshot := readQuotaTrendFixture(t, tc.input)
			a := testApp()
			a.collectionState = "collecting"
			a.applyQuota(snapshot)
			row := a.Accounts[0]
			w := row.Usage.Windows[0]
			now := snapshot.ObservedAt
			if got := len(a.currentQuotaTrend(row, w, now)) > 0; got != tc.shown {
				t.Fatalf("trend visible=%t, want %t", got, tc.shown)
			}
			if a.remainingForecast(row, w, now) != time.Hour {
				t.Fatal("optional chart affected ETA")
			}
			if len(a.currentQuotaTrend(row, w, now.Add(15*time.Minute))) != 0 {
				t.Fatal("expired response still supplied a trend")
			}
		})
	}
}

func TestQuotaOutlookAnnouncesObservedTrend(t *testing.T) {
	snapshot := readQuotaTrendFixture(t, sampleQuotaTrend)
	a := testApp()
	a.Japanese, a.collectionState = true, "collecting"
	a.Now = func() time.Time { return snapshot.ObservedAt }
	a.applyQuota(snapshot)
	a.toggleForecast()
	const description = "直近 20m の実測 · 8% → 30%"
	wide := ui.NewTester(a.View, 450, 500)
	usage, ok := wide.Find("30%")
	if !ok {
		t.Fatal("missing usage percentage")
	}
	wide.Move(usage.X-18, usage.Y+usage.H/2)
	wide.Advance(time.Second)
	if !wide.HasText("30% " + a.text("used") + " · " + a.text("conditionalPace") + "\n" + description) {
		t.Fatal("hovering the graph did not explain the observed usage", wide.Texts())
	}
	view := ui.NewTesterWith(a.View, 360, 500, ui.TesterOptions{Preferences: ui.Preferences{TextScale: 1.5}})
	event, ok := view.AccessByRole(ui.RoleButton, "claude / main · 5h")
	if !ok || !strings.Contains(event.Description, description) {
		t.Fatalf("missing trend in the outlook row description: %+v", event)
	}
}

func TestQuotaDetailsShowObservedTrendWithoutAnETA(t *testing.T) {
	flat := strings.NewReplacer(`"used_percent":8`, `"used_percent":30`, `"used_percent":20`, `"used_percent":30`).Replace(sampleQuotaTrend)
	snapshot := readQuotaTrendFixture(t, flat)
	forecast := &snapshot.Accounts[0].Forecasts[0]
	forecast.State, forecast.SecondsToLimit = "flat", nil
	a := testApp()
	a.Japanese, a.collectionState = true, "collecting"
	a.Now = func() time.Time { return snapshot.ObservedAt }
	a.applyQuota(snapshot)
	view := ui.NewTester(a.View, 450, 550)
	if err := view.Click(accountDisclosure(t, view, "claude / main").Name); err != nil {
		t.Fatal(err)
	}
	heading, ok := view.AccessByRole(ui.RoleHeading, "5h · 残り 70%")
	if !ok || heading.Description != "直近 20m の実測 · 30% → 30%" || !view.HasText(a.text("forecastFlatCompact")) {
		t.Fatalf("missing the flat period's observed trend or forecast state: %+v %q", heading, view.Texts())
	}
}

func TestRoughQuotaOutlook(t *testing.T) {
	a := testApp()
	last := forecastTrendPoint{at: testNow, used: 20}
	for _, tc := range []struct {
		name, state, want string
		first             forecastTrendPoint
		resetAfter        time.Duration
	}{
		{"reset first", "insufficient_history", "Rough pace · reset first", forecastTrendPoint{at: testNow.Add(-10 * time.Minute), used: 10}, time.Hour},
		{"rounding keeps limit before reset", "insufficient_history", "Rough limit · 1h20m", forecastTrendPoint{at: testNow.Add(-10 * time.Minute), used: 10}, 85 * time.Minute},
		{"flat", "insufficient_history", "", forecastTrendPoint{at: testNow.Add(-10 * time.Minute), used: 20}, 2 * time.Hour},
		{"samples close together", "insufficient_history", "", forecastTrendPoint{at: testNow.Add(-4 * time.Minute), used: 10}, 2 * time.Hour},
		{"numeric estimate takes precedence", "numeric", "", forecastTrendPoint{at: testNow.Add(-10 * time.Minute), used: 10}, 2 * time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := Forecast{State: tc.state, ResetsAt: testNow.Add(tc.resetAfter)}
			got, _ := a.roughQuotaOutlook(forecastTrend{tc.first, last}, f, testNow)
			if got != tc.want {
				t.Fatalf("rough estimate = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRoughQuotaOutlookUsesCLIResultAndDistinguishesAbsence(t *testing.T) {
	a := testApp()
	now := time.Date(2026, 11, 17, 0, 0, 0, 0, time.UTC)
	trend := forecastTrend{{at: now.Add(-10 * time.Minute), used: 10}, {at: now, used: 20}}
	for _, tc := range []struct {
		name, wire, want string
		after            time.Duration
	}{
		{"older CLI fallback", "", "Rough pace · reset first", 0},
		{"CLI withheld estimate", `{}`, "", 0},
		{"null never counts as absent", `null`, "", 0},
		{"invalid CLI estimate does not fall back", `{"reset_at":"2026-11-17T00:30:00Z","limit_at":"invalid"}`, "", 0},
		{"CLI estimate and reset bound", `{"reset_at":"2026-11-17T00:30:00Z","limit_at":"2026-11-17T00:10:00Z"}`, "Rough limit · 10m", 0},
		{"CLI estimate expires", `{"reset_at":"2026-11-17T00:30:00Z","limit_at":"2026-11-17T00:10:00Z"}`, "", 10 * time.Minute},
		{"CLI reset-first expires at bound", `{"reset_at":"2026-11-17T00:30:00Z"}`, "", 30 * time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var f Forecast
			raw := `{"state":"insufficient_history","resets_at":"2026-11-17T01:00:00Z"`
			if tc.wire != "" {
				raw += `,"rough":` + tc.wire
			}
			if !strictJSON([]byte(raw+"}"), &f) {
				t.Fatal("optional rough field invalidated forecast")
			}
			if got, _ := a.roughQuotaOutlook(trend, f, now.Add(tc.after)); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestQuotaDetailRoughOutlookExpires(t *testing.T) {
	for _, tc := range []struct {
		name  string
		used  int
		age   time.Duration
		label string
		after string
	}{
		{"projected limit", 96, 140 * time.Second, "概算 · 上限まで <5m", "5h · 残り 4%"},
		{"reading becomes stale for rough outlook", 85, readingFreshness - 10*time.Second, "概算 · 上限まで 20m", "5h · 85% 使用"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			trend := fmt.Sprintf(`[{"observed_at":"2026-11-16T23:50:00Z","used_percent":80},{"observed_at":"2026-11-17T00:00:00Z","used_percent":%d}]`, tc.used)
			snapshot := readQuotaTrendFixture(t, trend)
			account := &snapshot.Accounts[0]
			account.Usage.Windows[0].Used = float64(tc.used)
			f := &account.Forecasts[0]
			f.State, f.SecondsToLimit = "insufficient_history", nil
			a := testApp()
			a.Japanese, a.collectionState = true, "collecting"
			a.applyQuota(snapshot)
			view := newOverviewClockTester(a, snapshot.ObservedAt.Add(tc.age))
			hasRough := func() bool { return strings.Contains(strings.Join(view.Texts(), " "), "概算 ·") }
			if hasRough() {
				t.Fatal("rough estimate appeared on the overview")
			}
			a.toggleForecast()
			view.Frame()
			if hasRough() {
				t.Fatal("rough estimate appeared in the outlook")
			}
			a.toggleForecast()
			view.Frame()
			if err := view.Click(accountDisclosure(t, view, "claude / main").Name); err != nil {
				t.Fatal(err)
			}
			item, ok := view.Access(tc.label)
			basis := fmt.Sprintf("80%% → %d%%", tc.used)
			capacity := fmt.Sprintf("5h · 残り %d%%", 100-tc.used)
			if !ok || !strings.Contains(item.Description, basis) || !view.HasText(capacity) {
				t.Fatalf("remaining capacity or basis is missing: %+v", item)
			}
			view.Advance(9 * time.Second)
			if !view.HasText(tc.label) {
				t.Fatal("rough estimate disappeared before its deadline")
			}
			view.Advance(time.Second)
			if hasRough() {
				t.Fatal("rough estimate stayed visible past its deadline")
			}
			if !view.HasText(tc.after) {
				t.Fatalf("measured usage disappeared when rough estimate expired: %q", view.Texts())
			}
		})
	}
}
