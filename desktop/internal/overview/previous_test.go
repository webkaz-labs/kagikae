package overview

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestPreviousOverviewIsIndependentAndInvalidated(t *testing.T) {
	for _, boundary := range []string{"loss", "inventory", "credential", "source", "switch", "demo", "clear"} {
		t.Run(boundary, func(t *testing.T) {
			snapshot, _ := decodeQuota(quotaFixture(t))
			a := testApp()
			a.applyQuota(snapshot)
			// A forecast, active flag and credential are deliberately present in the live
			// row. The independent record type has no fields through which to carry them.
			a.Accounts[0].Credential = "ok"
			original := a.Accounts[0].Usage
			snapshot.Accounts[0].Usage = nil
			snapshot.Accounts[0].Forecasts = []Forecast{}
			a.applyQuota(snapshot)
			if a.Accounts[0].Usage != nil || a.previousOverview == nil || a.previousOpen {
				t.Fatal("previous data joined current row or lacks collapsed record")
			}
			if strings.Contains(a.previousWindowText(Window{Used: 100}, exactForm), "0001") {
				t.Fatal("unknown recorded reset fabricated a time")
			}
			record := a.previousOverview.Records[0]
			original.Windows[0].Used = 99
			if record.Windows[0].Used != 30 || record.Source != "cache" || !record.ObservedAt.Equal(snapshot.ObservedAt) {
				t.Fatal("record lost original source/time or aliased window")
			}
			switch boundary {
			case "inventory":
				snapshot.Accounts = []quotaAccount{}
			case "credential":
				snapshot.Accounts[0].State = "credential_changed"
			case "source":
				snapshot.Accounts[0].Usage = &Reading{Source: "local", Windows: []Window{}}
			case "switch", "clear":
				a.discardPrevious()
				a.historyInvalid = true
			case "demo":
				a.cliIntent = false
				a.discardPrevious()
				a.historyInvalid = true
			}
			// A source replacement after missing Usage cannot prove prior continuity.
			a.applyQuota(snapshot)
			if boundary == "loss" && a.previousOverview == nil {
				t.Fatal("repeat empty result discarded original record")
			}
			if boundary != "loss" && a.previousOverview != nil {
				t.Fatal("invalidation revived previous record", boundary)
			}
		})
	}
}

func TestPreviousOverviewKeepsCodexQuotaRecordingTime(t *testing.T) {
	a := testApp()
	a.Japanese = true
	a.live = true
	a.cliIntent = true
	a.accountObservedAt = testNow
	recorded := testNow.Add(-time.Minute + 100*time.Millisecond)
	fileUpdated := recorded.Add(500 * time.Millisecond)
	observation := &Observation{
		Delivery: "local_file", TimeBasis: "unknown",
		RecordedAt: quotaRecordTime{Time: recorded},
	}
	a.Accounts = []Account{{Tool: "codex", Name: "main", Usage: &Reading{
		Source: "local", ObservedAt: fileUpdated, Observation: observation,
		Windows: []Window{{ID: "five_hour", Minutes: 300, Used: 100, ResetsAt: testNow.Add(time.Hour)}},
	}}}
	a.replaceOverview([]Account{{Tool: "codex", Name: "main"}})
	observation.RecordedAt.Time = testNow
	tt := ui.NewTester(a.View, 360, 500)
	if err := tt.Click(a.text("previousOverview")); err != nil {
		t.Fatal(err)
	}
	want := "記録時刻 " + recorded.Local().Format("01/02 15:04")
	if !tt.HasText("前回の概要、"+testNow.Local().Format("01/02 15:04")) ||
		!tt.HasText(want) || !tt.HasText("前回の記録 100%") || a.Accounts[0].Usage != nil {
		t.Fatalf("previous snapshot did not keep the original record time independently: %v", tt.Texts())
	}
	recordLabel := "記録時刻 " + recorded.Local().Format("2006-01-02 15:04:05.999999999")
	fileLabel := "ファイル更新 " + fileUpdated.Local().Format("2006-01-02 15:04:05.999999999")
	for _, node := range tt.AccessAll() {
		if strings.Contains(node.Name, want) &&
			strings.Contains(node.Description, recordLabel) && strings.Contains(node.Description, fileLabel) {
			return
		}
	}
	t.Fatal("previous reading did not expose the file timestamp separately")
}

func TestPreviousPeriodPresentationAndFixedComparisons(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		japanese, dark, high bool
		scale                float32
	}{
		{name: "en-narrow"}, {name: "ja-narrow", japanese: true, dark: true}, {name: "ja-large-hc", japanese: true, high: true, scale: 1.5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := testApp()
			a.Japanese = tc.japanese
			reset := testNow.Add(time.Minute)
			resetDay := shortResetLiteral(a, reset)
			a.Accounts = []Account{{Tool: "codex", Name: "main", Usage: &Reading{Source: "local", ObservedAt: testNow, Windows: []Window{{ID: "five_hour", Minutes: 300, Used: 100, ResetsAt: reset}}}}}
			a.live = true
			a.cliIntent = true
			a.accountObservedAt = testNow
			a.selected = "codex/main"
			for _, state := range []string{"before", "at", "after", "projection-loss", "disclosed"} {
				now := reset.Add(-time.Second)
				if state != "before" {
					now = reset
				}
				if state == "after" {
					now = reset.Add(time.Second)
				}
				a.Now = func() time.Time { return now }
				a.detailOpen = state == "after"
				if state == "projection-loss" {
					a.replaceOverview([]Account{{Tool: "codex", Name: "main"}})
				}
				if state == "disclosed" {
					a.previousOpen = true
				}
				tt := ui.NewTesterWith(a.View, 360, 500, ui.TesterOptions{Dark: tc.dark, Preferences: ui.Preferences{HighContrast: tc.high, TextScale: tc.scale}})
				if state == "after" {
					openAccountReadingDetails(t, a, tt)
				}
				if state == "before" {
					if len(currentWindows(a.Accounts[0], now)) != 1 || tt.HasText(a.text("previousReading")+"100%") {
						t.Fatal("valid current period hidden")
					}
				} else {
					if len(currentWindows(a.Accounts[0], now)) != 0 || a.numericForecast(a.Accounts[0], Window{}, now) != "" {
						t.Fatal("past record used for capacity or ETA")
					}
					texts := strings.Join(tt.Texts(), " ")
					if strings.Contains(texts, "1m (") || strings.Contains(texts, "Limit ~") || strings.Contains(texts, "上限目安 ~") {
						t.Fatal("past record has countdown/ETA", texts)
					}
					if state == "after" {
						if !strings.Contains(texts, a.text("previousReading")) || !strings.Contains(texts, "100%") || !strings.Contains(texts, resetDay) {
							t.Fatal("expired record disappeared", texts)
						}
					}
					if state == "at" {
						_, hasCurrentUsage := tt.Find("100%")
						_, hasPreviousUsage := tt.Find(fmt.Sprintf(a.text("previousValue"), "100%"))
						if hasCurrentUsage || hasPreviousUsage || strings.Contains(texts, resetDay) {
							t.Fatal("collapsed row repeated historical usage or dates", texts)
						}
					}
					if state == "projection-loss" {
						if !tt.HasText(a.text("previousOverview")) || strings.Contains(texts, "100%") {
							t.Fatal("previous overview not collapsed", texts)
						}
					}
					if state == "disclosed" {
						if !strings.Contains(texts, a.text("previousScope")) || !strings.Contains(texts, "100%") {
							t.Fatal("previous record inaccessible", texts)
						}
					}
				}
				writeTestPNG(t, os.Getenv("KAE_OVERVIEW_COMPARISON_RENDERS"), fmt.Sprintf("%s-%s", tc.name, state), tt.Image())
			}
		})
	}
}

func TestWatchMixedResetPresentation(t *testing.T) {
	for _, tc := range []struct {
		name string
		age  time.Duration
		used float64
		old  bool
	}{
		{"fresh-estimate", time.Minute, 82, false},
		{"fresh-reached", time.Minute, 100, false},
		{"refresh due", 16 * time.Minute, 100, false},
		{"aged", quotaDisplayFreshness, 100, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snapshot, err := decodeQuota(quotaFixture(t))
			if err != nil {
				t.Fatal(err)
			}
			observed := snapshot.ObservedAt
			short := Window{ID: "five_hour", Minutes: 300, Used: 100, ResetsAt: observed.Add(time.Minute)}
			weekly := Window{ID: "seven_day", Minutes: 10080, Used: tc.used, ResetsAt: observed.Add(48 * time.Hour)}
			forecast := Forecast{ID: weekly.ID, Minutes: weekly.Minutes, State: "reached", Basis: "client_response", ResetsAt: weekly.ResetsAt}
			if tc.used < 100 {
				seconds := int64(3600)
				forecast.State, forecast.SecondsToLimit = "numeric", &seconds
			}
			snapshot.Accounts[0].Usage.Windows = []Window{short, weekly}
			snapshot.Accounts[0].Forecasts = []Forecast{forecast}
			a := testApp()
			a.Japanese = true
			a.applyQuota(snapshot)
			a.collectionState = "collecting"
			if a.overviewNeedsRead(short.ResetsAt.Add(-time.Second)) || !a.overviewNeedsRead(short.ResetsAt) {
				t.Fatal("reset must continue to trigger foreground revalidation")
			}
			a.Now = func() time.Time { return observed.Add(tc.age) }
			row := a.Accounts[0]
			a.openDetail(row.key())
			label := fmt.Sprintf(("7d" + testSeparator(a.Japanese) + "%.0f%%"), tc.used)
			if tc.old {
				label = "7d" + testSeparator(a.Japanese) + fmt.Sprintf(a.text("previousValue"), fmt.Sprintf("%.0f%%", tc.used))
			} else if tc.age >= readingFreshness {
				label += " " + a.text("used")
			} else if tc.used < 100 {
				label = fmt.Sprintf("7d、残り %.0f%%", 100-tc.used)
			}
			for _, width := range []int{360, 450} {
				tt := ui.NewTesterWith(a.View, width, 660, ui.TesterOptions{Preferences: ui.Preferences{TextScale: 1.5}})
				writeTestPNG(t, os.Getenv("KAE_PERIOD_FRESHNESS_RENDERS"), fmt.Sprintf("%s-ja-%d", tc.name, width), tt.Image())
				node := accountDisclosure(t, a.Japanese, tt, "claude / main")
				if strings.Contains(node.Name, a.text("stale")) != tc.old || !tt.HasText(label) {
					t.Errorf("%dpx: wrong weekly freshness for %q: %q", width, label, node.Description)
				}
				if !strings.Contains(node.Description, "5h: 前回の記録 100%") {
					t.Fatalf("mixed row lost the prior usage from its help: %q", node.Description)
				}
				openAccountReadingDetails(t, a, tt)
				if !hasFact(tt, "5h", a.previousWindowText(short, shortForm)) || !strings.Contains(a.previousWindowText(short, shortForm), a.text("previousReading")+" 100%") || !tt.HasText(shortResetLiteral(a, short.ResetsAt)) {
					t.Errorf("%dpx: the expired short period lost its recorded reset or historical label", width)
				}
				if tt.HasText("上限目安 ~59m") != (tc.used < 100) {
					t.Errorf("%dpx: wrong weekly conditional estimate", width)
				}
			}
		})
	}
}

func TestBaselineProtocolStrictness(t *testing.T) {
	for _, tc := range []struct {
		phase, state string
		forecast     bool
		valid        bool
	}{
		{"baseline", "pending", false, true},
		{"complete", "sampled", true, true},
		{"", "sampled", true, true},
		{"invalid", "sampled", false, false},
		{"", "pending", false, false},
		{"complete", "pending", false, false},
		{"baseline", "pending", true, false},
	} {
		t.Run(tc.phase+"-"+tc.state+fmt.Sprint(tc.forecast), func(t *testing.T) {
			snapshot, _ := decodeQuota(quotaFixture(t))
			snapshot.Phase = tc.phase
			snapshot.Accounts[0].State = tc.state
			if !tc.forecast {
				snapshot.Accounts[0].Forecasts = []Forecast{}
			}
			raw, _ := json.Marshal(snapshot)
			_, err := decodeQuota(raw)
			if (err == nil) != tc.valid {
				t.Fatal("baseline protocol validation", err)
			}
		})
	}
}

func TestHistoricalRowsStayCompactAndDetailsKeepDates(t *testing.T) {
	// The UI renders device-local times, so expected dates derive from the
	// local rendering of the fixture instants, not from their UTC dates.
	observedAt := testNow.Add(-48 * time.Hour)
	reset5, reset7 := testNow.Add(-time.Hour), testNow.Add(-24*time.Hour)
	reset5Day, reset7Day := reset5.Local().Format(time.DateOnly), reset7.Local().Format(time.DateOnly)
	for _, tc := range []struct {
		name     string
		width    int
		scale    float32
		japanese bool
	}{
		{"ja-450", 450, 1, true}, {"en-450", 450, 1, false}, {"ja-360-large", 360, 1.5, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := testApp()
			a.Japanese = tc.japanese
			a.live = true
			a.cliIntent = true
			a.Accounts = nil
			for _, tool := range []string{"claude", "codex"} {
				for _, name := range []string{"main", "side"} {
					a.Accounts = append(a.Accounts, Account{Tool: tool, Name: name, Usage: &Reading{Source: "cache", ObservedAt: observedAt, Windows: []Window{
						{ID: "five_hour", Minutes: 300, Used: 100, ResetsAt: reset5},
						{ID: "seven_day", Minutes: 10080, Used: 84, ResetsAt: reset7},
					}}})
				}
			}
			a.Accounts[2].Usage.Source = "local"
			const height = 560
			tt := ui.NewTesterWith(a.View, tc.width, height, ui.TesterOptions{Preferences: ui.Preferences{TextScale: tc.scale}})
			rowHeight := accountDisclosure(t, a.Japanese, tt, "claude / main").Bounds.H
			for _, row := range a.Accounts {
				node := accountDisclosure(t, a.Japanese, tt, row.Tool+" / "+row.Name)
				maxHeight := 60 * tc.scale
				if delta := node.Bounds.H - rowHeight; delta < -1 || delta > 1 || node.Bounds.H <= 0 ||
					node.Bounds.H > maxHeight || node.Bounds.Y+node.Bounds.H > height {
					t.Fatalf("historical row no longer compact/reachable: %s %+v", row.key(), node.Bounds)
				}
				summary := ("Previous" + testSeparator(a.Japanese) + "5h 100%" + testSeparator(a.Japanese) + "7d 84%")
				if tc.japanese {
					summary = "前回の記録、5h 100%、7d 84%"
				}
				if tt.HasText(fmt.Sprintf(a.text("previousValue"), "100%")) || tt.HasText(fmt.Sprintf(a.text("previousValue"), "84%")) {
					t.Fatal("collapsed history repeated previous percentages", tt.Texts())
				}
				if want := row.Tool + " / " + row.Name + testSeparator(a.Japanese) + summary; node.Name != want {
					t.Fatalf("previous-only disclosure name = %q, want %q", node.Name, want)
				}
				if strings.Contains(node.Description, "%") || !strings.Contains(node.Description, a.text("previousPeriodHint")) ||
					!strings.Contains(node.Description, "5h: "+a.text("recordedReset")) || !strings.Contains(node.Description, "7d: "+a.text("recordedReset")) ||
					!strings.Contains(node.Description, reset7Day) {
					t.Fatal("historical evidence missing from account accessibility help", node.Description)
				}
				if hasEstimate := strings.Contains(node.Description, a.text("estimatedNextReset")+" "); hasEstimate != (row.Tool == "claude") {
					t.Fatalf("unexpected next weekly reset for %s: %s", row.key(), node.Description)
				}
				if row.Usage.Source == "local" && (!strings.Contains(node.Description, a.text("quotaFileUpdated")) || strings.Contains(node.Description, "original observation") || strings.Contains(node.Description, "元の観測時刻")) {
					t.Fatal("history implied a confirmed usage observation for a local file", node.Description)
				}
				t.Logf("%s row-height %.1f", row.key(), node.Bounds.H)
			}
			texts := strings.Join(tt.Texts(), " ")
			if strings.Contains(texts, "≈") {
				t.Fatalf("elapsed rows must keep weekly estimates in their help: %s", texts)
			}
			if strings.Contains(texts, reset7Day) || strings.Contains(texts, reset5Day) || tt.HasText(a.text("noReading")) {
				t.Fatal("collapsed history repeats full dates or current no-reading placeholder", texts)
			}
			writeTestPNG(t, os.Getenv("KAE_DENSITY_RENDERS"), tc.name+"-compact", tt.Image())
			if err := tt.Click(accountDisclosure(t, a.Japanese, tt, "claude / main").Name); err != nil {
				t.Fatal(err)
			}
			if !tt.HasText(a.text("previousReading") + (testSeparator(a.Japanese) + "5h 100%" + testSeparator(a.Japanese) + "7d 84%")) {
				t.Fatal("detail must initially summarize the previous periods", tt.Texts())
			}
			openAccountReadingDetails(t, a, tt)
			asOf, found := tt.Access(fmt.Sprintf(a.text("usageAsOf"), observedAt.Local().Format("01/02 15:04")))
			if !found || asOf.Description != observedAt.Local().Format("2006-01-02 15:04:05") {
				t.Fatalf("the reading note lost its date or exact time: %+v", asOf)
			}
			texts = strings.Join(tt.Texts(), " ")
			for _, want := range []string{shortResetLiteral(a, reset7), shortResetLiteral(a, reset5), a.text("sourceCache"), a.text("recordedReset")} {
				if !strings.Contains(texts, want) {
					t.Fatalf("expanded detail lost full source/original date %q: %s", want, texts)
				}
			}
			writeTestPNG(t, os.Getenv("KAE_DENSITY_RENDERS"), tc.name+"-details", tt.Image())
			a.Now = func() time.Time { return testNow.Add(6 * 24 * time.Hour) }
			tt.Frame()
			if after := accountDisclosure(t, a.Japanese, tt, "claude / main"); strings.Contains(after.Description, a.text("estimatedNextReset")) {
				t.Fatal("the projected weekly reset rolled over without a new observation", after.Description)
			}
			tt.Key(0, ui.KeyEscape)
			account := accountDisclosure(t, a.Japanese, tt, "claude / main")
			if a.detailOpen || account.Expanded || !account.Focused {
				t.Fatalf("Escape must close the detail panel and restore row focus: %+v", account)
			}
		})
	}
}

func TestPreviousOverviewRetainsLostHistoricalPeriod(t *testing.T) {
	for _, tc := range []struct {
		name, change string
		retain       bool
	}{
		{"expired-five_hour91-seven_day35-to-seven_day36", "removed", true},
		{"same-ID-new-reset", "rollover", true},
		{"same-period-preserved", "same", false},
		{"normalized-window-key", "normalized", false},
		{"source-invalidates-partial-loss", "source", false},
		{"credential-invalidates-partial-loss", "credential", false},
		{"inventory-invalidates-partial-loss", "inventory", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := testApp()
			a.live = true
			a.accountObservedAt = testNow
			original := &Reading{Source: "cache", ObservedAt: testNow.Add(-time.Minute), Windows: []Window{
				{ID: "five_hour", Minutes: 300, Used: 91, ResetsAt: testNow.Add(-time.Second)},
				{ID: "seven_day", Minutes: 10080, Used: 35, ResetsAt: testNow.Add(time.Hour)},
			}}
			a.Accounts = []Account{{Tool: "codex", Name: "main", Active: true, Credential: "ok", Usage: original}}
			next := Account{Tool: "codex", Name: "main", Usage: &Reading{Source: "cache", ObservedAt: testNow, Windows: []Window{
				{ID: "seven_day", Minutes: 10080, Used: 36, ResetsAt: testNow.Add(time.Hour)},
			}}}
			switch tc.change {
			case "rollover":
				next.Usage.Windows = append(next.Usage.Windows, Window{ID: "five_hour", Minutes: 300, Used: 2, ResetsAt: testNow.Add(5 * time.Hour)})
			case "same", "normalized":
				w := original.Windows[0]
				if tc.change == "normalized" {
					w.Minutes = 0
				}
				next.Usage.Windows = append(next.Usage.Windows, w)
			case "source":
				next.Usage.Source = "local"
			case "credential":
				next.QuotaState = "credential_changed"
			case "inventory":
				next.Name = "side"
			}
			wantCurrent := append([]Window(nil), next.Usage.Windows...)
			a.replaceOverview([]Account{next})
			if (a.previousOverview != nil) != tc.retain {
				t.Fatalf("historical retention = %t, want %t", a.previousOverview != nil, tc.retain)
			}
			if !slices.Equal(a.Accounts[0].Usage.Windows, wantCurrent) {
				t.Fatal("old historical window was joined into current Usage")
			}
			if tc.retain {
				if a.previousOpen || len(a.previousOverview.Records) != 1 {
					t.Fatal("historical snapshot not independent and collapsed")
				}
				record := a.previousOverview.Records[0]
				if record.Source != "cache" || !record.ObservedAt.Equal(testNow.Add(-time.Minute)) || len(record.Windows) != 2 || record.Windows[0].Used != 91 || record.Windows[1].Used != 35 {
					t.Fatal("original five_hour91/seven_day35 period evidence changed", record)
				}
				original.Windows[0].Used = 12
				if record.Windows[0].Used != 91 {
					t.Fatal("retained historical period aliases current source")
				}
			}
		})
	}
}
