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

func TestLimitEventsAfterCredentialChangeRequireNewResponse(t *testing.T) {
	snapshot, err := decodeQuota(quotaFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	row := &snapshot.Accounts[0]
	row.Tool, row.State = "codex", "credential_changed"
	row.Usage.Windows[0].Used = 100
	row.Usage.Windows = append(row.Usage.Windows, Window{
		ID: "seven_day", Minutes: 10080, Used: 40, ResetsAt: snapshot.ObservedAt.Add(24 * time.Hour),
	})
	// Even a carried numeric estimate may not cross a credential change.
	row.Forecasts[0].ID, row.Forecasts[0].Minutes = "seven_day", 10080
	row.Forecasts[0].ResetsAt = row.Usage.Windows[1].ResetsAt
	a := testApp()
	a.collectionState = "collecting"
	a.applyQuota(snapshot)
	now := snapshot.ObservedAt
	events := a.limitEvents(now)
	if len(events) != 1 || events[0].account != "codex/main" || events[0].window.ID != "five_hour" || events[0].eta != 0 {
		t.Fatalf("want only the newly observed 5-hour limit, got %+v", events)
	}
	if got := a.numericForecast(a.Accounts[0], row.Usage.Windows[1], now); got != "" {
		t.Fatalf("credential change carried an earlier estimate: %q", got)
	}
	a.Now = func() time.Time { return now }
	a.toggleForecast()
	view := ui.NewTester(a.View, 450, 500)
	if err := view.Click("codex / main · 5h"); err != nil {
		t.Fatal(err)
	}
	if !view.HasText(a.text("forecast_reached")) {
		t.Fatal("details did not show the confirmed limit from the new credential's response", view.Texts())
	}

	row.Usage.Windows[1].ResetsAt = now
	a.applyQuota(snapshot)
	if events := a.limitEvents(now); len(events) != 1 || events[0].window.ID != "five_hour" {
		t.Fatalf("an elapsed weekly reset hid the confirmed 5-hour limit: %+v", events)
	}

	row.Usage.Observation = &Observation{Delivery: "cache_replay", TimeBasis: "unknown"}
	a.applyQuota(snapshot)
	if got := a.limitEvents(now); len(got) != 0 {
		t.Fatalf("cache replay exposed a current limit: %+v", got)
	}
}

func TestLocalLimitEventsRequireFreshEvidenceAndKnownReset(t *testing.T) {
	now := testNow
	for _, tc := range []struct {
		name string
		edit func(*App, *Reading, *Window)
		want bool
	}{
		{"local record", func(_ *App, _ *Reading, _ *Window) {}, true},
		{"cached record", func(_ *App, r *Reading, _ *Window) {
			r.Source, r.Observation.Delivery = "cache", "cache_replay"
		}, true},
		{"expired sibling", func(_ *App, r *Reading, _ *Window) {
			r.Windows = append(r.Windows, Window{ID: "five_hour", Minutes: 300, Used: 100, ResetsAt: now})
		}, true},
		{"stale record", func(_ *App, r *Reading, _ *Window) { r.ObservedAt = now.Add(-10 * time.Minute) }, false},
		{"future record", func(_ *App, r *Reading, _ *Window) { r.ObservedAt = now.Add(time.Second) }, false},
		{"unknown observation", func(_ *App, r *Reading, _ *Window) { r.ObservedAt = time.Time{} }, false},
		{"unknown reset", func(_ *App, _ *Reading, w *Window) { w.ResetsAt = time.Time{} }, false},
		{"elapsed reset", func(_ *App, _ *Reading, w *Window) { w.ResetsAt = now }, false},
		{"near limit", func(_ *App, _ *Reading, w *Window) { w.Used = 99.8 }, false},
		{"legacy reading", func(_ *App, r *Reading, _ *Window) { r.Observation = nil }, false},
		{"source mismatch", func(_ *App, r *Reading, _ *Window) { r.Observation.Delivery = "cache_replay" }, false},
		{"demo", func(a *App, _ *Reading, _ *Window) { a.live = false }, false},
		{"switching", func(a *App, _ *Reading, _ *Window) { a.switchApplying = true }, false},
		{"refresh failure", func(a *App, _ *Reading, _ *Window) { a.failed = true }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := testApp()
			a.live = true
			a.Collector = &Collector{localOnly: true}
			a.collectionState = "collecting"
			r := &Reading{
				Source: "local", ObservedAt: now.Add(-time.Minute),
				Observation: &Observation{Delivery: "local_file", TimeBasis: "unknown"},
				Windows:     []Window{{ID: "seven_day", Minutes: 10080, Used: 100, ResetsAt: now.Add(time.Hour)}},
			}
			tc.edit(a, r, &r.Windows[0])
			withCLIDeadlines(r, now)
			a.Accounts = []Account{{Tool: "codex", Name: "main", Usage: r}}
			got := a.limitEvents(now)
			if tc.want && (len(got) != 1 || got[0].eta != 0 || got[0].window.ID != "seven_day") || !tc.want && len(got) != 0 {
				t.Fatalf("unexpected reached events: %+v", got)
			}
		})
	}
}

func TestDefaultOutlookShowsRecordedLocalLimitWithoutAnEstimate(t *testing.T) {
	a := testApp()
	a.live, a.collectionState, a.Japanese = true, "collecting", true
	a.Now = func() time.Time { return testNow }
	reading := &Reading{
		Source: "local", ObservedAt: testNow.Add(-time.Minute),
		Observation: &Observation{Delivery: "local_file", TimeBasis: "unknown"},
		Windows: []Window{
			{ID: "five_hour", Minutes: 300, Used: 100, ResetsAt: testNow.Add(time.Hour)},
			{ID: "seven_day", Minutes: 10080, Used: 0, ResetsAt: testNow},
		},
	}
	a.Accounts = withAccountDeadlines([]Account{{Tool: "codex", Name: "main", QuotaState: "request_failed", Usage: reading}}, testNow)
	a.toggleForecast()
	view := ui.NewTester(a.View, 360, 500)
	view.Frame()
	button, ok := view.AccessByRole(ui.RoleButton, ("codex / main" + testSeparator(a.Japanese) + "5h"))
	if !ok || !strings.Contains(button.Description, "記録 100%") || !strings.Contains(button.Description, a.text("reset")) {
		t.Fatalf("recorded reset missing from the outlook: %+v", button)
	}
	if err := view.Click(("codex / main" + testSeparator(a.Japanese) + "5h")); err != nil {
		t.Fatal(err)
	}
	if visibleWords(view, a.text("forecastSelected")) != 1 {
		t.Fatal("recorded reset did not open the account period, or says so twice", view.Texts())
	}
	reading.Source, reading.Observation.Delivery = "cache", "cache_replay"
	if events := a.limitEvents(testNow); len(events) != 0 {
		t.Fatalf("default outlook reused a replayed limit: %+v", events)
	}
}

func TestOutlookJumpsToEarliestEstimateBelowResets(t *testing.T) {
	snapshot, err := decodeQuota(quotaFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	a := testApp()
	a.Japanese, a.collectionState = true, "collecting"
	now := snapshot.ObservedAt.Add(time.Minute)
	a.Now = func() time.Time { return now }
	a.applyQuota(snapshot)
	estimate := &a.Accounts[0]
	weekly := Window{ID: "seven_day", Minutes: 10080, Used: 92, ResetsAt: a.Now().Add(24 * time.Hour)}
	weeklyETA := int64(19 * 60)
	estimate.Usage.Windows = append(estimate.Usage.Windows, weekly)
	estimate.Forecasts = append(estimate.Forecasts, Forecast{
		ID: weekly.ID, Minutes: weekly.Minutes, State: "numeric", Basis: "client_response",
		SecondsToLimit: &weeklyETA, ResetsAt: weekly.ResetsAt,
	})
	reached := *estimate.Usage
	reached.Windows = []Window{{ID: "five_hour", Minutes: 300, Used: 100, ResetsAt: now.Add(3 * time.Hour)}, weekly}
	reached.Windows[1].Used = 100
	reached.Windows[1].ResetsAt = now.Add(2*time.Hour + time.Minute)
	for _, name := range []string{"main", "side", "alt", "beta", "zeta"} {
		a.Accounts = append(a.Accounts, Account{
			Tool: "codex", Name: name, Usage: &reached,
			QuotaState: "sampled", QuotaObservedAt: snapshot.ObservedAt,
		})
	}
	tt := ui.NewTester(a.View, 360, 420)
	const clock, jump, event = "上限の見通し", "次の上限目安 ~18m、7d、claude / main", "claude / main、7d"
	button, found := tt.AccessByRole(ui.RoleButton, clock)
	if !found || !strings.Contains(button.Description, jump) || !tt.HasText("~18m") {
		t.Fatal("outlook control must expose its shortest estimate visibly", button)
	}
	const condition = "今のペースが続く場合"
	clockTip := jump + "\n" + condition
	tt.Move(button.Bounds.X+button.Bounds.W/2, button.Bounds.Y+button.Bounds.H/2)
	tt.Advance(time.Second)
	if !tt.HasText(clockTip) || button.Description != clockTip {
		t.Fatalf("clock needs forecast condition: tooltip found=%v, description=%q, want %q", tt.HasText(clockTip), button.Description, clockTip)
	}
	tt.Move(359, 419)
	tt.Advance(time.Second)
	if err := tt.Click(clock); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("claude / main") {
		t.Fatal("shortcut must show its account before the estimate row is scrolled into view")
	}
	nextLine, hasNext := tt.Find("次の上限目安 ~18m")
	targetLine, hasTarget := tt.Find("7d、claude / main")
	if !hasNext || !hasTarget || nextLine.Y >= targetLine.Y {
		t.Fatal("shortcut must read in two lines, the estimate above its window and account", tt.Texts())
	}
	shortcut, found := tt.AccessByRole(ui.RoleButton, jump)
	if !found || !strings.Contains(shortcut.Description, condition) {
		t.Fatal("shortcut accessibility description is missing the forecast condition", shortcut)
	}
	tt.Move(shortcut.Bounds.X+shortcut.Bounds.W/2, shortcut.Bounds.Y+shortcut.Bounds.H/2)
	tt.Advance(time.Second)
	if !tt.HasText(clockTip) {
		t.Fatal("shortcut tooltip is missing the forecast condition", tt.Texts())
	}
	tt.Move(359, 419)
	tt.Advance(time.Second)
	if node, found := tt.AccessByRole(ui.RoleButton, event); found && !node.Offscreen {
		t.Fatal("fixture must put the estimated window below the visible reset rows")
	}
	if err := tt.Click(jump); err != nil {
		t.Fatal(err)
	}
	if node, found := tt.AccessByRole(ui.RoleButton, event); !found || node.Offscreen || !node.Focused {
		t.Fatalf("jump did not scroll and focus the shortest estimate: %+v", node)
	}
	tt.Key(0, ui.KeyEnter)
	if !tt.Focused("上限の見通しに戻る") || !tt.HasText("見通し") || visibleWords(tt, a.text("forecastSelected")) != 1 {
		t.Fatal("keyboard activation did not open the selected window details")
	}
	tt.Key(0, ui.KeyEscape)
	if !tt.Focused(event) {
		t.Fatal("Back did not restore focus to the selected event")
	}
	weeklyETA = 2 * 60
	tt.Frame()
	now = now.Add(time.Minute)
	tt.Frame()
	const nextJump = "次の上限目安 ~58m、5h、claude / main"
	if _, present := tt.AccessByRole(ui.RoleButton, nextJump); !tt.Focused(clock) || !present {
		t.Fatal("an elapsed estimate did not return focus and reveal the next window")
	}
	a.focusTarget = "forecast-next"
	tt.Frame()
	if !tt.Focused(nextJump) {
		t.Fatal("forecast shortcut did not accept focus")
	}
	a.chooseFilter("codex")
	tt.Frame()
	if _, present := tt.AccessByRole(ui.RoleButton, nextJump); !tt.Focused(clock) || present {
		t.Fatal("shortcut for an out-of-scope estimate remained visible or retained focus")
	}
	if err := tt.Click(clock); err != nil {
		t.Fatal(err)
	}
	button, found = tt.AccessByRole(ui.RoleButton, clock)
	if !found || strings.Contains(button.Description, a.text("forecastNext")) || tt.HasText("~58m") {
		t.Fatal("account list showed an estimate outside the tool filter", button)
	}
	if !tt.HasText("リセット 2h") || !strings.Contains(button.Description, "codex / alt") || !strings.Contains(button.Description, "7d") {
		t.Fatal("account list did not show the earliest reached reset in the outlook control", button)
	}
	a.accountQuery = "side"
	tt.Frame()
	button, found = tt.AccessByRole(ui.RoleButton, clock)
	if !found || !strings.Contains(button.Description, "codex / side") || !tt.Focused(clock) {
		t.Fatal("the reached reset did not follow the account-name filter with focus intact", button)
	}
	a.Japanese = false
	tt.Frame()
	if !tt.HasText("Reset 2h") {
		t.Fatal("English clock did not show the compact reset", tt.Texts())
	}
}

func TestOutlookShowsResetDateAndReturnsToClockAfterExpiry(t *testing.T) {
	for _, tc := range []struct {
		name, availability, reached string
		localOnly                   bool
	}{
		{name: "provider response", availability: "forecastNeedsCollection", reached: "100%"},
		{name: "local record", availability: "forecastLocalNoCurrent", reached: "記録 100%", localOnly: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testOutlookResetDate(t, tc.localOnly, tc.availability, tc.reached)
		})
	}
}

func testOutlookResetDate(t *testing.T, localOnly bool, availability, reached string) {
	t.Helper()
	a := testApp()
	a.Japanese, a.live = true, true
	a.collectionState = "collecting"
	now := time.Date(2026, 11, 16, 21, 54, 0, 0, time.Local)
	reset := now.Add(6 * time.Minute)
	observed := now.Add(-time.Minute)
	a.Now = func() time.Time { return now }
	reading := &Reading{
		Source: "cache", ObservedAt: observed,
		Observation: &Observation{Delivery: "remote_response", TimeBasis: "client_response", At: observed},
		Windows:     []Window{{ID: "five_hour", Minutes: 300, Used: 100, ResetsAt: reset}},
	}
	if localOnly {
		a.Collector = &Collector{localOnly: true}
		reading.Source = "local"
		reading.Observation = &Observation{Delivery: "local_file", TimeBasis: "unknown"}
	}
	a.Accounts = withAccountDeadlines([]Account{{Tool: "codex", Name: "main", QuotaState: "sampled", QuotaObservedAt: observed, Usage: reading}}, now)
	tt := ui.NewTesterWith(a.View, 360, 500, ui.TesterOptions{
		Preferences: ui.Preferences{TextScale: 1.5, HighContrast: true},
	})
	clock := a.text("forecastOverview")
	button, ok := tt.AccessByRole(ui.RoleButton, clock)
	if !ok || !tt.HasText("リセット 6m") {
		t.Fatal("clock did not match the reached reset and selected quota mode", button)
	}
	if !strings.Contains(button.Description, "2026-11-16 22:00") || !strings.HasSuffix(button.Description, "月") {
		t.Fatal("clock did not describe the local reset date and weekday", button)
	}
	if strings.Contains(button.Description, a.text("forecastLocalReached")) != localOnly {
		t.Fatal("clock did not distinguish a recorded limit from a client response", button)
	}
	if err := tt.Click(clock); err != nil {
		t.Fatal(err)
	}
	label := ("codex / main" + testSeparator(a.Japanese) + "5h")
	const resetLine = "リセットまで 6m、11/16 月 22:00"
	value := reached
	button, ok = tt.AccessByRole(ui.RoleButton, label)
	if !ok || !tt.HasText(value) || !tt.HasText(resetLine) || !strings.Contains(button.Description, value+testSeparator(a.Japanese)+resetLine) ||
		strings.Contains(button.Description, "（") || strings.Contains(button.Description, "2026-11-16") {
		t.Fatalf("reset date not visible or accessible: %+v", button)
	}
	if list, ok := tt.AccessByRole(ui.RoleList, a.text("forecastEvents")); !ok || list.Description != "" {
		t.Fatalf("a list of reached rows carries the same-pace note: %+v", list)
	}
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	if !tt.Focused(a.text("forecastBack")) {
		t.Fatal("opening the reset did not focus Back")
	}
	now = reset
	tt.Key(0, ui.KeyEscape)
	if !tt.Focused(clock) || !tt.HasText(a.text(availability)) || tt.HasText(value) {
		t.Fatal("expired reset remained or focus was lost")
	}
	tt.Key(0, ui.KeyEscape)
	button, ok = tt.AccessByRole(ui.RoleButton, clock)
	if !ok || !button.Focused || button.Description != clock || tt.HasText("リセット 1m") {
		t.Fatal("expired reset remained on the account list or focus was lost", tt.Texts())
	}
}

func TestLocalOutlookDistinguishesMissingReadingsFromNoKnownReset(t *testing.T) {
	for _, tc := range []struct {
		name string
		age  time.Duration
		used float64
		want string
	}{
		{"missing reading", 0, 0, "端末内に現在の利用枠の記録がありません。"},
		{"stale reading", 10 * time.Minute, 30, "端末内に現在の利用枠の記録がありません。"},
		{"below limit", time.Minute, 30, "リセット時刻が分かる上限到達の記録はありません。"},
		{"at limit with unknown reset", time.Minute, 100, "リセット時刻が分かる上限到達の記録はありません。"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := testApp()
			a.Japanese, a.live = true, true
			a.Collector = &Collector{localOnly: true}
			a.collectionState = "collecting"
			row := Account{Tool: "claude", Name: "main", QuotaState: "unavailable"}
			if tc.age > 0 {
				row.Usage = &Reading{
					Source: "local", ObservedAt: testNow.Add(-tc.age),
					Observation: &Observation{Delivery: "local_file", TimeBasis: "unknown"},
					Windows:     []Window{{ID: "five_hour", Minutes: 300, Used: tc.used}},
				}
			}
			a.Accounts = withAccountDeadlines([]Account{row}, testNow)
			tt := ui.NewTester(a.View, 360, 500)
			if err := tt.Click(a.text("forecastOverview")); err != nil {
				t.Fatal(err)
			}
			if !tt.HasText(tc.want) {
				t.Fatalf("expected %q in local outlook: %v", tc.want, tt.Texts())
			}
		})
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
	event, ok := tt.AccessByRole(ui.RoleButton, ("claude / main" + testSeparator(a.Japanese) + "5h"))
	if !ok || !tt.HasText("30%") || !strings.Contains(event.Description, "30% "+a.text("used")) {
		t.Fatal("forecast event did not expose the observed usage", event)
	}
	a.Accounts[0].Usage.Windows[0].Used = 99.8
	tt.Frame()
	event, ok = tt.AccessByRole(ui.RoleButton, ("claude / main" + testSeparator(a.Japanese) + "5h"))
	if !ok || !strings.Contains(event.Description, "<100% "+a.text("used")) {
		t.Fatal("forecast rounded a below-limit reading to 100%", event)
	}
	for _, label := range []string{"<100%", "上限目安 ~59m"} {
		bounds, found := tt.Find(label)
		if !found || bounds.W <= 0 || bounds.H <= 0 || bounds.X < event.Bounds.X || bounds.Y < event.Bounds.Y ||
			bounds.X+bounds.W > event.Bounds.X+event.Bounds.W || bounds.Y+bounds.H > event.Bounds.Y+event.Bounds.H {
			t.Fatalf("%q outside forecast row: %+v in %+v", label, bounds, event.Bounds)
		}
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
	field, ok := tt.AccessByRole(ui.RoleTextField, a.text("accountSearch"))
	if a.accountQuery != "" || !a.forecastOpen || !ok || !field.Focused {
		t.Fatal("Escape bypassed the active search field")
	}
	tt.Key(0, ui.KeyEscape)
	if a.accountSearchOpen || !a.forecastOpen || !tt.Focused(a.text("accountSearch")) {
		t.Fatal("Escape closed the outlook instead of closing its empty search field")
	}
	tt.Key(0, ui.KeyEscape)
	if a.forecastOpen || !tt.Focused(name) {
		t.Fatal("Escape did not close the outlook once search was closed")
	}
}

func TestForecastPanelExplainsEmptyOutlook(t *testing.T) {
	const elapsedAt = 14*time.Minute + 45*time.Second
	responseWithForecast := func(state string) func(*testing.T, *App) {
		return func(t *testing.T, a *App) {
			t.Helper()
			snapshot, err := decodeQuota(quotaFixture(t))
			if err != nil {
				t.Fatal(err)
			}
			a.applyQuota(snapshot)
			row := &a.Accounts[0]
			row.QuotaState = "sampled"
			row.QuotaObservedAt = testNow
			row.Usage.ObservedAt = testNow
			row.Usage.Observation.At = testNow
			row.Forecasts = []Forecast{{
				ID: "five_hour", Minutes: 300, State: state, Basis: "client_response",
				ResetsAt: snapshot.Accounts[0].Forecasts[0].ResetsAt,
			}}
			a.collectionState = "collecting"
		}
	}
	tests := []struct {
		name     string
		want     string
		japanese bool
		setup    func(*testing.T, *App)
	}{
		{
			name: "no matching account",
			want: "accountSearchEmpty",
			setup: func(t *testing.T, a *App) {
				snapshot, err := decodeQuota(quotaFixture(t))
				if err != nil {
					t.Fatal(err)
				}
				a.applyQuota(snapshot)
				a.accountQuery = "missing"
			},
		},
		{
			name:     "Japanese no-match copy at large text",
			want:     "accountSearchEmpty",
			japanese: true,
			setup: func(t *testing.T, a *App) {
				a.Japanese = true
				snapshot, err := decodeQuota(quotaFixture(t))
				if err != nil {
					t.Fatal(err)
				}
				a.applyQuota(snapshot)
				a.accountQuery = "missing"
			},
		},
		{
			name: "empty inventory",
			want: "empty",
			setup: func(t *testing.T, a *App) {
				snapshot, err := decodeQuota(quotaFixture(t))
				if err != nil {
					t.Fatal(err)
				}
				a.applyQuota(snapshot)
				a.Accounts = []Account{}
			},
		},
		{
			name: "demo source",
			want: "forecastDemoEmpty",
			setup: func(_ *testing.T, a *App) {
				a.Accounts = demo(testNow)
				a.live = false
			},
		},
		{
			name:     "saved reading needs collection",
			want:     "forecastNeedsCollection",
			japanese: true,
			setup: func(t *testing.T, a *App) {
				snapshot, err := decodeQuota(quotaFixture(t))
				if err != nil {
					t.Fatal(err)
				}
				a.applyQuota(snapshot)
				a.Accounts[0].QuotaState = "cache_replay"
				a.collectionState = "collecting"
			},
		},
		{
			name:     "estimate time passes without a new reading",
			want:     "forecastEstimateElapsed",
			japanese: true,
			setup: func(t *testing.T, a *App) {
				responseWithForecast("numeric")(t, a)
				seconds := int64(elapsedAt / time.Second)
				a.Accounts[0].Forecasts[0].SecondsToLimit = &seconds
			},
		},
		{
			name:  "fresh response with flat usage",
			want:  "forecast_flat",
			setup: responseWithForecast("flat"),
		},
		{
			name:     "recent readings do not support a steady pace",
			want:     "forecast_unstable",
			japanese: true,
			setup:    responseWithForecast("unstable"),
		},
		{
			name:     "reset comes before the estimate",
			want:     "forecast_reset_first",
			japanese: true,
			setup:    responseWithForecast("reset_first"),
		},
		{
			name:     "weekly response has no reset time",
			want:     "forecast_missing_reset",
			japanese: true,
			setup: func(t *testing.T, a *App) {
				responseWithForecast("missing_reset")(t, a)
				row := &a.Accounts[0]
				row.Tool = "codex"
				row.Usage.Windows = []Window{{ID: "seven_day", Minutes: 10080, Used: 62}}
				row.Forecasts = []Forecast{{ID: "seven_day", Minutes: 10080, State: "missing_reset", Basis: "client_response"}}
			},
		},
		{
			name:     "five-hour window that has not started is flat",
			want:     "forecast_flat",
			japanese: true,
			setup: func(t *testing.T, a *App) {
				responseWithForecast("flat")(t, a)
				row := &a.Accounts[0]
				row.Usage.Windows = []Window{{ID: "five_hour", Minutes: 300, Used: 0}}
				row.Forecasts = []Forecast{{ID: "five_hour", Minutes: 300, State: "flat", Basis: "client_response"}}
			},
		},
		{
			name:     "five-hour window that has not started is warming up",
			want:     "forecastOutlookWarmup",
			japanese: true,
			setup: func(t *testing.T, a *App) {
				responseWithForecast("insufficient_history")(t, a)
				row := &a.Accounts[0]
				row.Usage.Windows = []Window{{ID: "five_hour", Minutes: 300, Used: 0}}
				row.Forecasts = []Forecast{{ID: "five_hour", Minutes: 300, State: "insufficient_history", Basis: "client_response"}}
			},
		},
		{
			name: "two current windows have different reasons",
			want: "forecastEmpty",
			setup: func(t *testing.T, a *App) {
				responseWithForecast("flat")(t, a)
				row := &a.Accounts[0]
				reset := testNow.Add(24 * time.Hour)
				row.Usage.Windows = append(row.Usage.Windows, Window{ID: "seven_day", Minutes: 10080, Used: 45, ResetsAt: reset})
				row.Forecasts = append(row.Forecasts, Forecast{ID: "seven_day", Minutes: 10080, State: "unstable", Basis: "client_response", ResetsAt: reset})
			},
		},
		{
			name: "weekly period still available after short period reset",
			want: "forecastEmpty",
			setup: func(t *testing.T, a *App) {
				responseWithForecast("flat")(t, a)
				row := &a.Accounts[0]
				row.Usage.Windows[0].ResetsAt = testNow.Add(time.Minute)
				row.Forecasts[0].ResetsAt = row.Usage.Windows[0].ResetsAt
				row.Usage.Windows = append(row.Usage.Windows, Window{ID: "seven_day", Minutes: 10080, Used: 30, ResetsAt: testNow.Add(time.Hour)})
			},
		},
		{
			name:     "current response warming up",
			want:     "forecastOutlookWarmup",
			japanese: true,
			setup:    responseWithForecast("insufficient_history"),
		},
		{
			name:     "unverified reset takes priority over another window warming up",
			want:     "forecast_reset_continuity_unknown",
			japanese: true,
			setup: func(t *testing.T, a *App) {
				responseWithForecast("insufficient_history")(t, a)
				row := &a.Accounts[0]
				reset := testNow.Add(24 * time.Hour)
				row.Usage.Windows = append(row.Usage.Windows, Window{ID: "seven_day", Minutes: 10080, Used: 45, ResetsAt: reset})
				row.Forecasts = append(row.Forecasts, Forecast{ID: "seven_day", Minutes: 10080, State: "reset_continuity_unknown", Basis: "client_response", ResetsAt: reset})
			},
		},
		{
			name: "collection stops before the first complete snapshot",
			want: "forecastNeedsCollection",
			setup: func(_ *testing.T, a *App) {
				a.applyQuota(quotaSnapshot{
					Phase: "baseline", ObservedAt: testNow,
					Accounts: []quotaAccount{{Tool: "claude", Name: "main", State: "pending"}},
				})
				a.collectionState = "stopped"
			},
		},
		{
			name: "pending startup keeps status only",
			want: "",
			setup: func(t *testing.T, a *App) {
				snapshot, err := decodeQuota(quotaFixture(t))
				if err != nil {
					t.Fatal(err)
				}
				a.applyQuota(snapshot)
				a.Accounts[0].QuotaState = "pending"
				a.collectionState = "starting"
				a.overviewPending = true
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			a := testApp()
			tc.setup(t, a)
			a.Japanese = tc.japanese
			now := testNow.Add(time.Minute)
			if tc.want == "forecastEstimateElapsed" {
				now = testNow.Add(elapsedAt)
			}
			a.Now = func() time.Time { return now }
			tt := ui.NewTesterWith(a.View, 450, 500, ui.TesterOptions{Preferences: ui.Preferences{TextScale: 1.5}})
			if err := tt.Click(a.text("forecastOverview")); err != nil {
				t.Fatal(err)
			}
			if tc.want == "" {
				if tt.HasText(a.text("forecastDemoEmpty")) || tt.HasText(a.text("forecastNeedsCollection")) || tt.HasText(a.text("forecastEmpty")) {
					t.Fatalf("pending state gained a secondary empty explanation: %v", tt.Texts())
				}
				if !tt.HasText(a.text("overviewPending")) {
					t.Fatal("pending status disappeared")
				}
				return
			}
			message := a.text(tc.want)
			if tc.want == "forecastOutlookWarmup" {
				message = "予測に必要な履歴を収集中"
			}
			if tc.want == "forecastEstimateElapsed" {
				message = "予測時刻を経過。次の取得待ち"
			}
			if !tt.HasText(message) {
				t.Fatalf("empty state %q missing from outlook: %v", message, tt.Texts())
			}
			if _, ok := tt.AccessByRole(ui.RoleStatus, message); !ok {
				t.Fatalf("empty state %q is missing its accessibility status role", message)
			}
			if tc.want == "forecastEstimateElapsed" {
				if got := a.overviewFrameDelay(now); got != 15*time.Second {
					t.Fatalf("waiting message should redraw at response expiry, got %s", got)
				}
				now = testNow.Add(15 * time.Minute)
				tt.Frame()
				if tt.HasText(message) || !tt.HasText(a.text("forecastNeedsCollection")) {
					t.Fatal("waiting message survived response expiry", tt.Texts())
				}
			}
		})
	}
}

func TestClaudeReplayDetailShowsOriginalProviderReceipt(t *testing.T) {
	a := testApp()
	a.live, a.collectionState = true, "collecting"
	window := Window{ID: "five_hour", Minutes: 300, Used: 30, ResetsAt: testNow.Add(time.Hour)}
	receipt := testNow.Add(-4*time.Minute + 17*time.Second)
	row := Account{
		Tool: "claude", Name: "main", QuotaState: "cache_replay", QuotaObservedAt: testNow.Add(-time.Minute),
		Usage: &Reading{
			Source: "cache", ObservedAt: testNow.Add(-8 * time.Minute), Windows: []Window{window},
			Observation: &Observation{
				Delivery: "cache_replay", TimeBasis: "unknown", ClaudeProviderReceivedAt: quotaRecordTime{receipt},
			},
		},
	}
	withCLIDeadlines(row.Usage, testNow)
	a.Accounts = []Account{row}
	view := ui.NewTester(func(c *ui.Context) { a.detail(c, &row, testNow, true) }, 450, 500)
	point, found := view.AccessByRole(ui.RoleHeading, "5h · 70% left")
	if !found || !strings.Contains(point.Description, "One reading · "+receipt.Local().Format("2006-01-02 15:04")) {
		t.Fatalf("chart point must show the original receipt time: %+v", point)
	}
	if err := view.Click(a.text("accountReadingDetails")); err != nil {
		t.Fatal(err)
	}
	asOf := fmt.Sprintf(a.text("usageAsOf"), receipt.Local().Format("01/02 15:04"))
	if !hasFact(view, a.text("source"), a.text("sourceCache")) || !view.HasText(asOf) || !view.HasText(fmt.Sprintf(a.text("usageAgo"), "3m")) {
		t.Fatalf("detail must show the cached source and age from receipt: %v", view.Texts())
	}
	received, ok := view.Access("Claude response originally received " + receipt.Local().Format("01/02 15:04"))
	if !ok || received.Description != "Claude response originally received "+receipt.Local().Format("2006-01-02 15:04:05") || view.HasText(a.text("responseTimeUnknown")) || a.currentQuotaResponse(row, testNow) || len(a.limitEvents(testNow)) != 0 {
		t.Fatalf("verified replay must show its receipt without becoming a current response: %v", view.Texts())
	}
}

func TestSharedCodexForecastWaitsForScheduledReading(t *testing.T) {
	snapshot, err := decodeQuota(quotaFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	source := &snapshot.Accounts[0]
	source.Tool = "codex"
	source.State = "cache_replay"
	source.Forecasts = []Forecast{}
	source.Usage.Observation = &Observation{Delivery: "cache_replay", TimeBasis: "unknown"}
	a := testApp()
	a.Japanese = true
	a.Collector = &Collector{codexSharedFile: "main"}
	a.collectionState = "collecting"
	a.Now = func() time.Time { return snapshot.ObservedAt.Add(time.Minute) }
	a.applyQuota(snapshot)
	const pending = "予測は次の定期取得待ち"
	row := a.Accounts[0]
	detail := ui.NewTester(func(c *ui.Context) { a.detail(c, &row, a.Now(), true) }, 360, 500)
	if !detail.HasText(pending) {
		t.Fatal("account detail does not explain the shared forecast wait", detail.Texts())
	}
	a.toggleForecast()
	view := ui.NewTester(a.View, 360, 500)
	if _, ok := view.AccessByRole(ui.RoleStatus, pending); !ok || len(a.limitEvents(a.Now())) != 0 {
		t.Fatal("outlook did not distinguish a shared-file wait from an available estimate", view.Texts())
	}
	apply := func() {
		t.Helper()
		raw, err := json.Marshal(snapshot)
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := decodeQuota(raw)
		if err != nil {
			t.Fatal(err)
		}
		a.applyQuota(decoded)
		view.Frame()
	}
	snapshot.Phase = "complete"
	source.State = "sampled"
	source.LiveFileStatus = "file_login_sampled"
	source.Usage.Windows = []Window{{ID: "seven_day", Minutes: 10080, Used: 63, ResetsAt: snapshot.ObservedAt.Add(24 * time.Hour)}}
	source.Usage.Observation = &Observation{Delivery: "remote_response", TimeBasis: "client_response", At: snapshot.ObservedAt}
	source.Forecasts = []Forecast{{ID: "seven_day", Minutes: 10080, State: "insufficient_history", Basis: "client_response", ResetsAt: source.Usage.Windows[0].ResetsAt}}
	apply()
	if view.HasText(pending) || !view.HasText(a.text("forecastOutlookWarmup")) {
		t.Fatal("a sampled response should show forecast warmup", view.Texts())
	}
	source.State = "unavailable"
	source.LiveFileStatus = ""
	source.Forecasts = []Forecast{}
	source.Usage.Source = "local"
	source.Usage.Observation = &Observation{Delivery: "local_file", TimeBasis: "unknown"}
	snapshot.RefreshProjection = true
	apply()
	if _, ok := view.AccessByRole(ui.RoleStatus, pending); !ok {
		t.Fatal("local reading after refresh must show a forecast wait", view.Texts())
	}
	if got := a.quotaRowUpdate(a.Accounts[0], a.Now()).text(testSeparator(a.Japanese)); !strings.Contains(got, pending) {
		t.Fatalf("local refresh row status = %q, want %q", got, pending)
	}
	snapshot.RefreshProjection = false
	apply()
	if view.HasText(pending) || !strings.Contains(a.quotaRowUpdate(a.Accounts[0], a.Now()).text(testSeparator(a.Japanese)), a.text("quotaRetainedLocal")) {
		t.Fatal("an unmarked scheduled read with local data must identify the available source")
	}
	snapshot.RefreshProjection = true
	inactive := false
	source.Active = &inactive
	apply()
	if view.HasText(pending) {
		t.Fatal("a different selection must not suggest another scheduled reading for this row")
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
	tt.Move(0, 0) // Keep pointer tooltips out of the keyboard-only journey.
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
	clockButton, found := tt.AccessByRole(ui.RoleButton, clock)
	if a.forecastOpen || !found || !clockButton.Focused {
		t.Fatalf("Escape did not restore focus to the outlook control: outlook=%t target=%q found=%t button=%+v", a.forecastOpen, a.focusTarget, found, clockButton)
	}
}

func TestForecastEventAccountRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		name     string
		expanded bool
		change   string
	}{
		{"closed/click/back", false, ""},
		{"other-expanded/keyboard/escape", true, ""},
		{"elapsed", true, "elapsed"},
		{"elapsed-before-return-render", false, "render boundary"},
		{"removed", false, "removed"},
		{"source-changed", false, "demo"},
		{"period-replaced", true, "period"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snapshot, err := decodeQuota(quotaFixture(t))
			if err != nil {
				t.Fatal(err)
			}
			other := snapshot.Accounts[0]
			other.Name = "alt"
			snapshot.Accounts = append(snapshot.Accounts, other)
			a := testApp()
			a.applyQuota(snapshot)
			a.collectionState = "collecting"
			now := snapshot.ObservedAt.Add(time.Minute)
			a.Now = func() time.Time { return now }
			a.Reader = &Reader{}
			a.Manage = func() {}
			a.chooseFilter("claude")
			a.accountQuery = "A"
			a.selected, a.detailOpen = "claude/alt", tc.expanded
			tt := ui.NewTesterWith(a.View, 360, 500, ui.TesterOptions{Preferences: ui.Preferences{TextScale: 1.5}})
			clock, event := a.text("forecastOverview"), "claude / main · 5h"
			if tc.expanded {
				a.focusTarget = "forecast"
				tt.Frame()
				tt.Key(0, ui.KeyEnter)
			} else if err := tt.Click(clock); err != nil {
				t.Fatal(err)
			}
			if tc.expanded {
				button, _ := tt.AccessByRole(ui.RoleButton, event)
				for i := 0; i < 20 && !button.Focused; i++ {
					tt.Key(0, ui.KeyTab)
					button, _ = tt.AccessByRole(ui.RoleButton, event)
				}
				if !button.Focused {
					t.Fatal("event absent from keyboard order")
				}
				tt.Key(0, ui.KeyEnter)
			} else if err := tt.Click(event); err != nil {
				t.Fatal(err)
			}
			const back = "Back to quota outlook"
			if !tt.HasText(a.text("details")+": claude/main") || !tt.Focused(back) || a.selected != "claude/alt" || a.quickSwitchOpen || a.loading {
				t.Fatal("event did not open its own inert account details", tt.Texts())
			}
			if !tt.HasText("Limit ~59m") {
				t.Fatal("detail lost the selected window's estimate", tt.Texts())
			}
			if err := tt.Click(a.text("manageAccountAction")); err != nil {
				t.Fatal(err)
			}
			if a.ManagementAccount != "claude/main" || a.managementLoading {
				t.Fatal("management route targeted a different account or read data")
			}
			focus := event
			switch tc.change {
			case "elapsed":
				now = now.Add(time.Hour)
				focus = clock
			case "render boundary":
				a.returnToForecast()
				now = now.Add(time.Hour)
				focus = clock
			case "removed":
				snapshot.Accounts = snapshot.Accounts[1:]
				a.applyQuota(snapshot)
				focus = clock
			case "demo":
				a.live = false
				focus = clock
			case "period":
				window := &a.Accounts[0].Usage.Windows[0]
				window.ResetsAt = window.ResetsAt.Add(time.Hour)
				a.Accounts[0].Forecasts[0].ResetsAt = window.ResetsAt
				focus = clock
			}
			tt.Frame()
			if tc.change == "elapsed" && (!tt.HasText(a.text("details")+": claude/main") || tt.HasText(a.text("limitEstimate")) || !tt.HasText(a.text("forecast_stale"))) {
				t.Fatal("expired estimate remained visible or closed its account detail", tt.Texts())
			}
			if a.forecastDetail.event != "" {
				if tc.expanded {
					tt.Key(0, ui.KeyEscape)
				} else if err := tt.Click(back); err != nil {
					t.Fatal(err)
				}
			}
			button, _ := tt.AccessByRole(ui.RoleButton, focus)
			if !a.forecastOpen || !button.Focused || a.accountQuery != "A" || a.filter != "claude" || a.selected != "claude/alt" || a.detailOpen != tc.expanded {
				t.Fatal("outlook navigation lost originating context", focus, tt.Texts())
			}
			tt.Key(0, ui.KeyEscape)
			if a.forecastOpen || !tt.Focused(clock) || tt.HasText(a.text("details")+": claude/alt") != tc.expanded {
				t.Fatal("account list lost its previous disclosure")
			}
		})
	}
}

func TestForecastEventReturnsAfterReorder(t *testing.T) {
	snapshot, err := decodeQuota(quotaFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	a := testApp()
	a.applyQuota(snapshot)
	a.collectionState = "collecting"
	a.Now = func() time.Time { return snapshot.ObservedAt.Add(time.Minute) }
	for i := range 40 {
		row := a.Accounts[0]
		row.Name = fmt.Sprintf("alt-%02d", i)
		a.Accounts = append(a.Accounts, row)
	}
	tt := ui.NewTester(a.View, 360, 420)
	if err := tt.Click(a.text("forecastOverview")); err != nil {
		t.Fatal(err)
	}
	event := "claude / alt-00 · 5h"
	if err := tt.Click(event); err != nil {
		t.Fatal(err)
	}
	row := &a.Accounts[1]
	row.Forecasts = append([]Forecast(nil), row.Forecasts...)
	later := int64(5400)
	row.Forecasts[0].SecondsToLimit = &later
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	node, ok := tt.AccessByRole(ui.RoleButton, event)
	if !ok || !node.Focused || node.Offscreen || node.Bounds.H <= 0 {
		t.Fatal("reordered event was not revealed and focused", node, a.forecastList)
	}
}

func TestAccountEstimateOpensItsOutlookEvent(t *testing.T) {
	snapshot, err := decodeQuota(quotaFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	a := testApp()
	a.applyQuota(snapshot)
	a.collectionState = "collecting"
	a.Now = func() time.Time { return snapshot.ObservedAt }
	row := &a.Accounts[0]
	week := Window{ID: "seven_day", Minutes: 10080, Used: 36, ResetsAt: a.Now().Add(48 * time.Hour)}
	weeklyETA := int64(3 * 60 * 60)
	row.Usage.Windows = append(row.Usage.Windows, week)
	row.Forecasts = append(row.Forecasts, Forecast{ID: week.ID, Minutes: week.Minutes, State: "numeric", Basis: "client_response", SecondsToLimit: &weeklyETA, ResetsAt: week.ResetsAt})
	a.chooseFilter("claude")
	a.accountQuery = "MAI"
	tt := ui.NewTester(a.View, 420, 650)
	if err := tt.Click(accountDisclosure(t, a.Japanese, tt, "claude / main").Name); err != nil {
		t.Fatal(err)
	}
	const estimate, event = "Limit ~3h · 7d", "claude / main · 7d"
	button, found := tt.AccessByRole(ui.RoleButton, estimate)
	if !found || !strings.Contains(button.Description, "Quota outlook") || !strings.Contains(button.Description, a.text("conditionalPace")) {
		t.Fatalf("weekly detail has no documented Outlook action: %+v", button)
	}
	for i := 0; i < 20 && !tt.Focused(estimate); i++ {
		tt.Key(0, ui.KeyTab)
	}
	if !tt.Focused(estimate) {
		t.Fatal("weekly estimate absent from keyboard order")
	}
	for _, width := range []int{450, 420} {
		tt.SetSize(width, 650)
		tt.Frame()
		if !tt.Focused(estimate) {
			t.Fatalf("reflow at width %d lost the focused weekly estimate", width)
		}
	}
	tt.Key(0, ui.KeyEnter)
	if !tt.Focused(event) || a.accountQuery != "MAI" || a.filter != "claude" || a.selected != "claude/main" || a.loading {
		t.Fatal("weekly action did not open its own Outlook event with account context", tt.Texts())
	}
	if err := tt.Click(event); err != nil {
		t.Fatal(err)
	}
	if _, found := tt.AccessByRole(ui.RoleButton, estimate); found {
		t.Fatal("an Outlook account detail must use its existing Back action")
	}
	if err := tt.Click(a.text("forecastBack")); err != nil || !tt.Focused(event) {
		t.Fatal("Back did not restore the Outlook event", err)
	}
	tt.Key(0, ui.KeyEscape)
	if !tt.Focused(estimate) || !a.detailOpen || a.forecastOpen {
		t.Fatal("closing Outlook did not restore its originating detail estimate", tt.Texts())
	}
	if err := tt.Click(estimate); err != nil {
		t.Fatal(err)
	}
	row.Forecasts[1].State = "flat"
	tt.Frame()
	if err := tt.Click(a.text("forecastOverview")); err != nil {
		t.Fatal(err)
	}
	if !tt.Focused(drawerHeading(a)) || !a.detailOpen || a.forecastOpen {
		t.Fatal("closing Outlook after losing the estimate did not restore the detail heading", tt.Texts())
	}
}

func TestForecastEventOpensItsWindowFirst(t *testing.T) {
	snapshot, err := decodeQuota(quotaFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	a := testApp()
	a.Japanese = true
	a.applyQuota(snapshot)
	a.collectionState = "collecting"
	a.Now = func() time.Time { return snapshot.ObservedAt }
	row := &a.Accounts[0]
	short := Window{ID: "five_hour", Minutes: 300, Used: 100, ResetsAt: a.Now().Add(time.Hour)}
	week := Window{ID: "seven_day", Minutes: 10080, Used: 36, ResetsAt: a.Now().Add(48 * time.Hour)}
	row.Usage.Windows = []Window{short, week}
	eta := int64(3 * 60 * 60)
	row.Forecasts = []Forecast{{ID: week.ID, Minutes: week.Minutes, State: "numeric", Basis: "client_response", SecondsToLimit: &eta, ResetsAt: week.ResetsAt}}
	tt := ui.NewTesterWith(a.View, 360, 650, ui.TesterOptions{Preferences: ui.Preferences{TextScale: 1.5, HighContrast: true}})
	if err := tt.Click(a.text("forecastOverview")); err != nil {
		t.Fatal(err)
	}
	const weeklyEvent = "claude / main、7d"
	writeTestPNG(t, os.Getenv("KAE_OUTLOOK_RENDER_DIR"), "outlook-large-text", tt.Image())
	heading, hasHeading := tt.AccessByRole(ui.RoleHeading, a.text("forecastOverview"))
	shortcut, hasShortcut := tt.AccessByRole(ui.RoleButton, "次の上限目安 ~3h、7d、claude / main")
	nextLine, hasNext := tt.Find("次の上限目安 ~3h")
	targetLine, hasTarget := tt.Find("7d、claude / main")
	if !hasHeading || !hasShortcut || !hasNext || !hasTarget || nextLine.Y >= targetLine.Y || shortcut.Bounds.X < heading.Bounds.X+heading.Bounds.W ||
		shortcut.Bounds.X+shortcut.Bounds.W > 360 {
		t.Fatalf("at large text size, the two-line shortcut must sit beside the heading inside the window: heading=%+v shortcut=%+v", heading, shortcut)
	}
	if err := tt.Click(weeklyEvent); err != nil {
		t.Fatal(err)
	}
	const selected = "7d、残り 64%、見通しで選択"
	expected, hasExpected := tt.AccessByRole(ui.RoleHeading, selected)
	other, hasOther := tt.AccessByRole(ui.RoleHeading, ("5h" + testSeparator(a.Japanese) + "100%"))
	if !hasExpected || !hasOther || expected.Bounds.Y >= other.Bounds.Y || !tt.HasText("上限目安 ~3h") || !tt.HasText(selected) {
		t.Fatalf("weekly ETA did not open the weekly window first: weekly=%+v short=%+v", expected, other)
	}
	shortReset := shortResetLiteral(a, short.ResetsAt)
	if !tt.HasText("観測時に上限到達") || !tt.HasText("1h0m 後") || !tt.HasText(shortReset) {
		t.Fatal("the reached five-hour period lost its reset time or observation label", tt.Texts())
	}
	renderDir := os.Getenv("KAE_WINDOW_DETAIL_RENDERS")
	writeTestPNG(t, renderDir, "outlook-weekly-first-ja", tt.Image())
	row.Usage.Windows[1].ResetsAt = week.ResetsAt.Add(time.Hour)
	tt.Frame()
	replacement, hasReplacement := tt.AccessByRole(ui.RoleHeading, "7d、残り 64%")
	other, hasOther = tt.AccessByRole(ui.RoleHeading, ("5h" + testSeparator(a.Japanese) + "100%"))
	const unavailable = "7d、選んだ期間の現在の記録なし"
	_, hasNotice := tt.AccessByRole(ui.RoleStatus, unavailable)
	if !hasReplacement || !hasOther || replacement.Bounds.Y <= other.Bounds.Y || !hasNotice || !tt.HasText(unavailable) || tt.HasText(selected) {
		t.Fatal("a replacement weekly window inherited selection from an earlier period")
	}
	writeTestPNG(t, renderDir, "outlook-weekly-replaced-ja", tt.Image())
	row.Usage.Windows[1] = week
	tt.Key(0, ui.KeyEscape)
	if !tt.Focused(weeklyEvent) || !a.forecastOpen {
		t.Fatal("Back did not return to the weekly event")
	}
}

func TestForecastUnknownResetSelectionFollowsItsResponse(t *testing.T) {
	snapshot, err := decodeQuota(quotaFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	a := testApp()
	a.applyQuota(snapshot)
	a.collectionState = "collecting"
	now := snapshot.ObservedAt.Add(2 * time.Minute)
	a.Now = func() time.Time { return now }
	row := &a.Accounts[0]
	row.Usage.Windows[0].Used, row.Usage.Windows[0].ResetsAt = 100, time.Time{}
	tt := ui.NewTester(a.View, 450, 550)
	clock := a.text("forecastOverview")
	if button, ok := tt.AccessByRole(ui.RoleButton, clock); !ok || button.Description != clock {
		t.Fatal("the clock implied a reset or estimate for an unknown deadline", button)
	}
	if err := tt.Click(clock); err != nil {
		t.Fatal(err)
	}
	const event = "claude / main · 5h"
	if err := tt.Click(event); err != nil {
		t.Fatal(err)
	}
	const selected = "5h · 100% · From outlook"
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleHeading, selected); !ok {
		t.Fatal("the original unknown-reset response lost its selection")
	}
	row.Usage.Observation.At = now
	row.Usage.ObservedAt, row.QuotaObservedAt = now, now
	tt.Frame()
	const missing = "5h · Selected period has no current reading"
	if _, ok := tt.AccessByRole(ui.RoleStatus, missing); !ok || tt.HasText(selected) {
		t.Fatal("the newer unknown-reset response inherited selection", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	if _, ok := tt.AccessByRole(ui.RoleButton, event); !ok || !tt.Focused(clock) {
		t.Fatal("return from the original response focused a different response")
	}
}

func TestOutlookListsRoughEstimateForUnevenPace(t *testing.T) {
	for _, rough := range []bool{true, false} {
		snapshot, err := decodeQuota(quotaFixture(t))
		if err != nil {
			t.Fatal(err)
		}
		a := testApp()
		a.applyQuota(snapshot)
		a.collectionState = "collecting"
		now := snapshot.ObservedAt.Add(time.Minute)
		a.Now = func() time.Time { return now }
		a.Reader = &Reader{}
		row := &a.Accounts[0]
		w := row.Usage.Windows[0]
		f := Forecast{ID: w.ID, Minutes: w.Minutes, State: "unstable", Basis: "client_response", ResetsAt: w.ResetsAt}
		if rough {
			// A decrease or invalid reading leaves the CLI's rough object out.
			f.Rough = roughForecast{ResetAt: w.ResetsAt, LimitAt: row.Usage.Observation.At.Add(w.ResetsAt.Sub(row.Usage.Observation.At) / 2)}
		}
		row.Forecasts = []Forecast{f}
		events := a.limitEvents(now)
		if !rough {
			if len(events) != 0 {
				t.Fatalf("unstable forecast without a rough estimate listed: %+v", events)
			}
			continue
		}
		if len(events) != 1 || !events[0].rough || events[0].eta != f.Rough.LimitAt.Sub(now) {
			t.Fatalf("events = %+v, want one rough estimate", events)
		}
		tt := ui.NewTester(a.View, 420, 650)
		roughLabel, _ := a.roughQuotaLimitLabel(events[0].eta, w.ResetsAt.Sub(now))
		if !slices.Contains(tt.Texts(), roughLabel) || slices.Contains(tt.Texts(), forecastETALabel(events[0].eta)) {
			t.Fatalf("outlook clock does not show the rough estimate %q: %q", roughLabel, tt.Texts())
		}
		if err := tt.Click(a.text("forecastOverview")); err != nil {
			t.Fatal(err)
		}
		const event = "claude / main · 5h"
		button, found := tt.AccessByRole(ui.RoleButton, event)
		if !found || !strings.Contains(button.Description, a.text("forecastRoughBasis")) ||
			!strings.Contains(button.Description, "Rough limit") || strings.Contains(button.Description, a.text("conditionalPace")) {
			t.Fatalf("rough outlook row = %+v", button)
		}
		if err := tt.Click(event); err != nil {
			t.Fatal(err)
		}
		if a.forecastDetail.event != events[0].key || a.forecastDetail.account != "claude/main" {
			t.Fatalf("rough outlook row did not open its detail: %+v", a.forecastDetail)
		}
	}
}

// visibleWords counts the places a word is visible on the screen.
func visibleWords(view *ui.Tester, word string) int {
	n := 0
	for _, text := range view.Texts() {
		n += strings.Count(text, word)
	}
	return n
}
