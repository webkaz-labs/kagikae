package overview

import (
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestOverviewCompactPeriods(t *testing.T) {
	a := testApp()
	row := Account{Tool: "codex", Name: "main", Usage: &Reading{ObservedAt: testNow, Windows: []Window{
		{ID: "window_360", Used: 63, Minutes: 360},
		{ID: "seven_day", Used: 0, Minutes: 10080},
	}}}
	view := func(c *ui.Context) { a.overviewMeters(c, row, testNow) }
	tt := ui.NewTester(view, 220, 160)
	short, hasShort := tt.Find("5h")
	week, hasWeek := tt.Find("7d")
	dash, hasDash := tt.Find("—")
	zero, hasZero := tt.Find("0%")
	bar, hasBar := tt.Find("codex/main 7d 0% used")
	extra, hasExtra := tt.Find("6h0m")
	if !hasShort || !hasWeek || !hasDash || !hasZero || !hasBar || !hasExtra || !tt.HasText("63%") {
		t.Fatalf("missing, measured and extra periods must stay distinguishable: %v", tt.Texts())
	}
	if math.Abs(float64(short.Y-week.Y)) > .01 || math.Abs(float64(dash.Y-short.Y)) > .01 || math.Abs(float64(zero.Y-week.Y)) > .01 || dash.X >= week.X || zero.X <= week.X ||
		bar.Y < zero.Y+zero.H || bar.H >= zero.H || extra.Y <= bar.Y {
		t.Fatalf("periods and percentages must align above thin tracks: short=%+v week=%+v dash=%+v zero=%+v bar=%+v extra=%+v",
			short, week, dash, zero, bar, extra)
	}
	if _, ok := tt.Find("codex/main 5h 0% used"); ok {
		t.Fatal("a missing period must not have a numerical progress bar")
	}

	for _, windows := range [][]Window{row.Usage.Windows, {{ID: "five_hour", Minutes: 300, Used: 50}}, nil} {
		row.Usage.Windows = windows
		for _, render := range []func(*ui.Context, Account, time.Time){a.overviewMeters, a.accountMeters} {
			large := ui.NewTesterWith(func(c *ui.Context) { render(c, row, testNow) }, 220, 170,
				ui.TesterOptions{Preferences: ui.Preferences{TextScale: 1.5}})
			short, hasShort := large.Find("5h")
			week, hasWeek := large.Find("7d")
			if !hasShort || !hasWeek || short.X != week.X || short.Y >= week.Y {
				t.Fatalf("large type must stack the expected periods in order: windows=%v short=%+v week=%+v", windows, short, week)
			}
		}
	}
}

func TestOverviewCompactUnsupportedProvider(t *testing.T) {
	a := testApp()
	row := Account{Tool: "cursor", Name: "main"}
	tt := ui.NewTester(func(c *ui.Context) { a.overviewMeters(c, row, testNow) }, 220, 160)
	if !tt.HasText("Quota tracking unsupported") || tt.HasText("5h") || tt.HasText("7d") {
		t.Fatalf("unsupported quota should not imply standard periods: %v", tt.Texts())
	}

	row.Usage = &Reading{ObservedAt: testNow, Windows: []Window{{ID: "window_360", Minutes: 360, Used: 63}}}
	tt.Frame()
	if tt.HasText("Quota tracking unsupported") || !tt.HasText("6h0m") || !tt.HasText("63%") || tt.HasText("5h") || tt.HasText("7d") {
		t.Fatalf("only actual readings should be shown for another provider: %v", tt.Texts())
	}
}
