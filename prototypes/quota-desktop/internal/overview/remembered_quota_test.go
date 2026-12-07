package overview

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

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
