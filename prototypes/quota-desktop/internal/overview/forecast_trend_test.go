package overview

import (
	"os"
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

func TestQuotaDetailRoughOutlookUsesCurrentObservedPace(t *testing.T) {
	const recentTrend = `[{"observed_at":"2026-11-16T23:50:00Z","used_percent":20},{"observed_at":"2026-11-17T00:00:00Z","used_percent":30}]`
	const roughLimit = "概算 · 上限まで 1h"
	const resetFirst = "概算 · リセットが先"
	for _, tc := range []struct {
		name, trend, state, want string
		age, resetAfter          time.Duration
	}{
		{"two readings", recentTrend, "insufficient_history", roughLimit, 0, 2 * time.Hour},
		{"uneven pace", recentTrend, "unstable", roughLimit, 0, 2 * time.Hour},
		{"reset comes first", recentTrend, "insufficient_history", resetFirst, 0, time.Hour},
		{"flat", strings.Replace(recentTrend, `"used_percent":20`, `"used_percent":30`, 1), "insufficient_history", "", 0, 2 * time.Hour},
		{"close together", strings.Replace(recentTrend, "23:50:00", "23:56:00", 1), "insufficient_history", "", 0, 2 * time.Hour},
		{"stale sample", recentTrend, "insufficient_history", "", 15 * time.Minute, 2 * time.Hour},
		{"numeric estimate takes precedence", recentTrend, "numeric", "", 0, 2 * time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snapshot := readQuotaTrendFixture(t, tc.trend)
			account := &snapshot.Accounts[0]
			f := &account.Forecasts[0]
			f.State, f.ResetsAt = tc.state, snapshot.ObservedAt.Add(tc.resetAfter)
			if tc.state != "numeric" {
				f.SecondsToLimit = nil
			}
			account.Usage.Windows[0].ResetsAt = f.ResetsAt
			a := testApp()
			a.Japanese, a.collectionState = true, "collecting"
			a.Now = func() time.Time { return snapshot.ObservedAt.Add(tc.age) }
			a.applyQuota(snapshot)
			view := ui.NewTester(a.View, 450, 550)
			if view.HasText(roughLimit) || view.HasText(resetFirst) {
				t.Fatal("rough estimate appeared on the overview")
			}
			if err := view.Click(accountDisclosure(t, view, "claude / main").Name); err != nil {
				t.Fatal(err)
			}
			for _, label := range []string{roughLimit, resetFirst} {
				if view.HasText(label) != (tc.want == label) {
					t.Errorf("wanted %q, detail shows %v", tc.want, view.Texts())
				}
			}
			if tc.want == roughLimit {
				item, ok := view.Access(tc.want)
				if !ok || !strings.Contains(item.Description, "20% → 30%") || !view.HasText("5h · 残り 70%") {
					t.Fatalf("remaining capacity or basis is missing: %+v", item)
				}
				writeTestPNG(t, os.Getenv("KAE_WINDOW_DETAIL_RENDERS"), "quota-detail-"+strings.ReplaceAll(tc.name, " ", "-"), view.Image())
			}
		})
	}
}
