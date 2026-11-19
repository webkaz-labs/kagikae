package overview

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestLimitEventsFollowScopedWindows(t *testing.T) {
	snapshot, err := decodeQuota(quotaFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	a := testApp()
	a.applyQuota(snapshot)
	a.collectionState = "collecting"
	now := snapshot.ObservedAt.Add(time.Minute)
	reached := a.Accounts[0]
	reached.Tool = "codex"
	usage := *reached.Usage
	observation := *usage.Observation
	usage.Observation = &observation
	usage.Windows = []Window{
		{ID: "seven_day", Used: 100, Minutes: 10080},
		{ID: "five_hour", Used: 100, Minutes: 300, ResetsAt: now.Add(time.Hour)},
	}
	reached.Usage = &usage
	a.Accounts = append(a.Accounts, reached)
	events := a.limitEvents(now)
	if len(events) != 3 || events[0].window.ID != "five_hour" || events[0].eta != 0 || !events[1].window.ResetsAt.IsZero() || events[2].eta != 59*time.Minute {
		t.Fatalf("events at +1m: %+v", events)
	}
	for _, tc := range []struct {
		age  time.Duration
		want time.Duration
	}{{11 * time.Minute, 49 * time.Minute}, {15 * time.Minute, 0}} {
		older := a.limitEvents(snapshot.ObservedAt.Add(tc.age))
		if tc.want == 0 && len(older) != 0 || tc.want > 0 && (len(older) != 1 || older[0].eta != tc.want) {
			t.Fatalf("events at %s: %+v", tc.age, older)
		}
	}
	observed := a.Accounts[0].Usage.ObservedAt
	for _, legacyTime := range []time.Time{{}, now.Add(time.Second)} {
		a.Accounts[0].Usage.ObservedAt = legacyTime
		if got := a.limitEvents(now); len(got) != 3 || got[2].eta != 59*time.Minute {
			t.Fatalf("eligible estimate lost with legacy reading time %v: %+v", legacyTime, got)
		}
	}
	a.Accounts[0].Usage.ObservedAt = observed
	a.chooseFilter("codex")
	a.accountQuery = " MAI "
	if got := a.limitEvents(now); len(got) != 2 {
		t.Fatal(got)
	}
	a.accountQuery = "codex"
	if got := a.limitEvents(now); len(got) != 0 {
		t.Fatal("matched tool as account name", got)
	}
	a.accountQuery = ""
	reached.Usage.Observation.Delivery = "cache_replay"
	if got := a.limitEvents(now); len(got) != 0 {
		t.Fatal("replayed limit", got)
	}
}

func TestForecastPanelPreservesAccountSearch(t *testing.T) {
	snapshot, err := decodeQuota(quotaFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	a := testApp()
	a.Japanese = true
	a.applyQuota(snapshot)
	a.collectionState = "collecting"
	a.Now = func() time.Time { return snapshot.ObservedAt.Add(time.Minute) }
	tt := ui.NewTesterWith(a.View, 360, 500, ui.TesterOptions{Preferences: ui.Preferences{TextScale: 1.5, HighContrast: true}})
	name := a.text("forecastOverview")
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Type("MAIN")
	if err := tt.Click(name); err != nil {
		t.Fatal(err)
	}
	if !a.forecastOpen || !tt.HasText("上限目安 ~59m") || a.forecastList.Key == nil {
		t.Fatal("forecast did not open the matching window")
	}
	tt.Key(0, ui.KeyEscape)
	if a.forecastOpen || a.accountQuery != "MAIN" || !tt.Focused(name) || a.forecastList.Key != nil {
		t.Fatal("return from the forecast lost search or retained projection")
	}
	if err := tt.Click(name); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Key(0, ui.KeyEscape)
	if a.accountQuery != "" || !a.forecastOpen || !tt.Focused(a.text("accountSearch")) {
		t.Fatal("Escape bypassed the active search field")
	}
	tt.Key(0, ui.KeyEscape)
	if a.forecastOpen || !tt.Focused(name) {
		t.Fatal("Escape did not close the forecast once search was cleared")
	}
}

func TestForecastPanelKeyboardScroll(t *testing.T) {
	snapshot, err := decodeQuota(quotaFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	a := testApp()
	a.applyQuota(snapshot)
	a.collectionState = "collecting"
	a.Now = func() time.Time { return snapshot.ObservedAt.Add(time.Minute) }
	for i := range 16 {
		row := a.Accounts[0]
		row.Name = fmt.Sprintf("alt-%02d", i)
		a.Accounts = append(a.Accounts, row)
	}
	tt := ui.NewTester(a.View, 360, 500)
	clock, list := a.text("forecastOverview"), a.text("forecastEvents")
	if err := tt.Click(clock); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 10 && !tt.Focused(list); i++ {
		tt.Key(0, ui.KeyTab)
	}
	if !tt.Focused(list) {
		t.Fatal("forecast list is outside the keyboard focus order")
	}
	start, _ := a.forecastList.Visible()
	tt.Key(0, ui.KeyPageDown)
	if first, _ := a.forecastList.Visible(); first <= start {
		t.Fatal("Page Down did not reveal more forecast events", start, first)
	}
	tt.Key(0, ui.KeyEscape)
	if a.forecastOpen || !tt.Focused(clock) {
		t.Fatal("Escape did not restore focus to the outlook control")
	}
}
