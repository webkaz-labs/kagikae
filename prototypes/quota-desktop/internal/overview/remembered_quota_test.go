package overview

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestClaudePartialQuotaKeepsVerifiedPeriodAcrossReset(t *testing.T) {
	for _, tc := range []struct {
		name, mode, period, other string
		minutes, otherMinutes     int
	}{
		{"main", "shared", "five_hour", "seven_day", 300, 10080},
		{"side", "isolated", "seven_day", "five_hour", 10080, 300},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := testApp()
			a.Japanese, a.live = true, true
			a.filter = "claude"
			now := testNow
			a.Now = func() time.Time { return now }
			oldWindow := Window{ID: tc.period, Minutes: tc.minutes, Used: 96, ResetsAt: now.Add(time.Minute)}
			other := Window{ID: tc.other, Minutes: tc.otherMinutes, Used: 6, ResetsAt: now.Add(time.Hour)}
			row := Account{
				Tool: "claude", Name: tc.name, GlobalMode: tc.mode, Active: true,
				QuotaGeneration: quotaRecordTime{Time: now.Add(-time.Hour)},
			}
			if tc.mode == "isolated" {
				row.IsolatedAccount = row.Name
			}
			use := func(windows ...Window) {
				next := row
				next.Usage = &Reading{Source: "local", ObservedAt: now, Windows: windows}
				a.replaceOverview([]Account{next})
			}
			a.Accounts = nil
			use(oldWindow, other)
			now = now.Add(30 * time.Second)
			use(other)
			tt := ui.NewTester(a.View, 450, 620)
			name := "claude / " + tc.name
			before := accountDisclosure(t, tt, name)
			if tt.HasText("—") || !strings.Contains(before.Description, a.rememberedQuotaDescription(rememberedQuotaPeriod{oldWindow, testNow})) {
				t.Fatal("the known period became a blank when the first partial read arrived", before, tt.Texts())
			}
			now = oldWindow.ResetsAt
			use(other)
			tt.Frame()
			resetLabel := windowName(oldWindow) + " " + a.text("quotaResetElapsed")
			if !strings.Contains(accountDisclosure(t, tt, name).Description, resetLabel) || !tt.HasText(resetLabel) ||
				tt.HasText("—") || tt.HasText("96%") || tt.HasText("≈") ||
				len(currentWindows(a.Accounts[0], now)) != 1 {
				t.Fatal("at the reset the prior period must have an empty track, no current value and no forecast", tt.Texts())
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
			use(fresh, other)
			tt.Frame()
			if _, known := a.Accounts[0].rememberedPeriod(tc.period); known || !tt.HasText("5%") {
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
		{"same-generation history on startup", Account{Tool: "claude", Name: "main", QuotaHistory: quotaOverviewHistory{
			{ID: w.ID, Minutes: w.Minutes, ResetsAt: w.ResetsAt, Trend: forecastTrend{{at: at, used: w.Used}}},
		}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			record := rememberClaudePeriods(tc.next, prior, testNow)
			if (len(record) > 0) != tc.want {
				t.Fatalf("remembered periods = %+v", record)
			}
		})
	}
}
