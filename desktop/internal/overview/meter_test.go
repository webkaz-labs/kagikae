package overview

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestOverviewCompactPeriods(t *testing.T) {
	a := testApp()
	row := Account{Tool: "claude", Name: "main", Usage: &Reading{ObservedAt: testNow, Windows: []Window{
		{ID: "window_360", Used: 63, Minutes: 360},
		{ID: "seven_day", Used: 0, Minutes: 10080},
	}}}
	view := func(c *ui.Context) { a.overviewMeters(c, row, testNow) }
	tt := ui.NewTester(view, 220, 160)
	short, hasShort := tt.Find("5h")
	week, hasWeek := tt.Find("7d")
	dash, hasDash := tt.Find("—")
	zero, hasZero := tt.Find("0%")
	bar, hasBar := tt.Find("claude/main 7d 0% used")
	extra, hasExtra := tt.Find("6h0m")
	if !hasShort || !hasWeek || !hasDash || !hasZero || !hasBar || !hasExtra || !tt.HasText("63%") {
		t.Fatalf("missing, measured and extra periods must stay distinguishable: %v", tt.Texts())
	}
	if math.Abs(float64(short.Y-week.Y)) > .01 || math.Abs(float64(dash.Y-short.Y)) > .01 || math.Abs(float64(zero.Y-week.Y)) > .01 || dash.X >= week.X || zero.X <= week.X ||
		bar.Y < zero.Y+zero.H || bar.H >= zero.H || extra.Y <= bar.Y {
		t.Fatalf("periods and percentages must align above thin tracks: short=%+v week=%+v dash=%+v zero=%+v bar=%+v extra=%+v",
			short, week, dash, zero, bar, extra)
	}
	if _, ok := tt.Find("claude/main 5h 0% used"); ok {
		t.Fatal("a missing period must not have a numerical progress bar")
	}
	pixels := tt.Image()
	x, y := int(short.X+20), int(bar.Y+bar.H/2)
	if pixels.RGBAAt(x, y) == pixels.RGBAAt(x, int(bar.Y+bar.H+1)) {
		t.Fatal("a missing period should still draw its neutral track")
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
	row.Name = "side"
	row.Usage.Windows = []Window{{ID: "five_hour", Minutes: 300}, {ID: "seven_day", Minutes: 10080, Used: 99}}
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleProgress, "claude/side 5h 0% used"); !ok {
		t.Fatal("a reported zero must remain visible without a reset timestamp", tt.Texts())
	}
	row.Usage.Windows[0].ResetsAt = testNow
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleImage, "5h "+a.text("quotaResetElapsed")); !ok || tt.HasText("0%") {
		t.Fatal("a recorded reset must use the reset mark and empty track", tt.Texts())
	}
}

func TestCodexOverviewOmitsUnreportedPeriods(t *testing.T) {
	a := testApp()
	row := Account{Tool: "codex", Name: "main", Usage: &Reading{ObservedAt: testNow, Windows: []Window{
		{ID: "seven_day", Used: 58, Minutes: 10080, ResetsAt: testNow.Add(time.Hour)},
	}}}
	view := ui.NewTester(func(c *ui.Context) { a.overviewMeters(c, row, testNow) }, 220, 160)
	if view.HasText("5h") || view.HasText("—") || !view.HasText("7d") || !view.HasText("58%") {
		t.Fatal("the weekly-only reading should display just the weekly meter", view.Texts())
	}
	row.Usage.Windows = append(row.Usage.Windows, Window{ID: "five_hour", Used: 25, Minutes: 300, ResetsAt: testNow.Add(time.Hour)})
	view.Frame()
	if !view.HasText("5h") || !view.HasText("25%") || !view.HasText("7d") {
		t.Fatal("the five-hour meter should appear when it is reported", view.Texts())
	}
}

func TestOverviewCompactResetCountdown(t *testing.T) {
	for _, tc := range []struct {
		name, short, weekly string
		width               int
		scale               float32
		japanese            bool
	}{
		{"en-narrow", "2h12m", "3d4h", 360, 1, false},
		{"ja-narrow", "2 時間 12 分", "3 日 4 時間", 360, 1, true},
		{"ja-large", "2 時間 12 分", "3 日 4 時間", 360, 1.5, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := testApp()
			a.Japanese = tc.japanese
			a.Accounts = a.Accounts[:1]
			row := &a.Accounts[0]
			row.Usage.ObservedAt = testNow
			withCLIDeadlines(row.Usage, testNow)
			row.Usage.Windows = []Window{
				{ID: "five_hour", Minutes: 300, Used: 34},
				{ID: "seven_day", Minutes: 10080, Used: 62},
			}
			tt := ui.NewTesterWith(a.View, tc.width, 500, ui.TesterOptions{Preferences: ui.Preferences{TextScale: tc.scale}})
			before := accountDisclosure(t, a.Japanese, tt, "claude / main")
			row.Usage.Windows[0].ResetsAt = testNow.Add(2*time.Hour + 12*time.Minute)
			row.Usage.Windows[1].ResetsAt = testNow.Add(76 * time.Hour)
			tt.Frame()
			after := accountDisclosure(t, a.Japanese, tt, "claude / main")
			if before.Bounds.H != after.Bounds.H || !strings.Contains(after.Description, a.text("reset")+" 2h12m") {
				t.Fatalf("compact countdown changed row height or lost accessible detail: %v → %v, %q", before.Bounds, after.Bounds, after.Description)
			}
			for _, line := range [][3]string{{"5h", tc.short, "34%"}, {"7d", tc.weekly, "62%"}} {
				period, hasPeriod := tt.Find(line[0])
				countdown, hasCountdown := tt.Find(line[1])
				used, hasUsed := tt.Find(line[2])
				if !hasPeriod || !hasCountdown || !hasUsed || period.W <= 0 || countdown.W <= 0 ||
					period.Y != countdown.Y || countdown.Y != used.Y || period.X+period.W > countdown.X || countdown.X+countdown.W > used.X {
					t.Fatalf("%v must fit on one line: period=%+v countdown=%+v used=%+v", line, period, countdown, used)
				}
			}
			row.Active = false
			row.Usage.ObservedAt = testNow.Add(-readingFreshness)
			withCLIDeadlines(row.Usage, testNow)
			tt.Frame()
			rechecking := accountDisclosure(t, a.Japanese, tt, "claude / main")
			if rechecking.Bounds.H != after.Bounds.H || !a.readingStale(*row, testNow) || tt.HasText(a.text("staleCompact")) ||
				!strings.Contains(rechecking.Description, a.text("reset")+" 2h12m") {
				t.Fatalf("a due refresh changed the countdown or row height: %v → %v, %q",
					after.Bounds, rechecking.Bounds, rechecking.Description)
			}
			row.Usage.ObservedAt = testNow.Add(-quotaDisplayFreshness)
			withCLIDeadlines(row.Usage, testNow)
			tt.Frame()
			previous := accountDisclosure(t, a.Japanese, tt, "claude / main")
			if previous.Bounds.H != after.Bounds.H || !tt.HasText(tc.short) || !tt.HasText(tc.weekly) ||
				!strings.Contains(previous.Description, a.recordedResetDescription(row.Usage.Windows[0].ResetsAt, exactForm)) {
				t.Fatalf("inactive stale row changed height or lost its recorded countdown: %v → %v, %q, %v",
					after.Bounds, previous.Bounds, previous.Description, tt.Texts())
			}
		})
	}
}

// The overview redraws the shared Claude reading at its display deadline, also
// after its recheck deadline has passed.
func TestSharedClaudeFrameDelayReachesDisplayDeadline(t *testing.T) {
	a := testApp()
	a.live, a.Accounts = true, nil
	reading := &Reading{
		Source: "cache", ObservedAt: testNow.Add(-quotaDisplayFreshness + 15*time.Second),
		Windows: []Window{{ID: "seven_day", Minutes: 10080, Used: 62, ResetsAt: testNow.Add(76 * time.Hour)}},
	}
	withCLIDeadlines(reading, testNow)
	a.sharedClaudeUsage = reading
	if got := a.overviewFrameDelay(testNow); got != 15*time.Second {
		t.Fatalf("frame delay does not reach the shared reading's display deadline: %v", got)
	}
}

func TestDisplayAgeKeepsPeriodEvidenceSeparate(t *testing.T) {
	a := testApp()
	a.live, a.collectionState = true, "collecting"
	row := a.Accounts[0]
	reading := row.Usage
	reading.ObservedAt = testNow.Add(-50 * time.Minute)
	reading.Windows = []Window{
		{ID: "five_hour", Minutes: 300, Used: 34},
		{ID: "seven_day", Minutes: 10080, Used: 62, ResetsAt: testNow.Add(76 * time.Hour)},
	}
	withCLIDeadlines(reading, testNow)
	if !a.displayWindowStale(row, reading.Windows[0], testNow) || a.displayWindowStale(row, reading.Windows[1], testNow) {
		t.Fatal("a window with no reset must not borrow another window's display allowance")
	}
	reading.Windows[0].ResetsAt = testNow
	if got := currentWindows(row, testNow); len(got) != 1 || a.displayReadingStale(row, got, testNow) {
		t.Fatalf("a reset must retire only its own window: %+v", got)
	}
	if update := a.quotaRowUpdate(row, testNow); update.icon != "" {
		t.Fatalf("a due refresh must not show a previous-reading indicator: %+v", update)
	}
	detail := ui.NewTester(func(c *ui.Context) { a.quotaDetail(c, row, testNow) }, 450, 320)
	if _, ok := detail.AccessByRole(ui.RoleHeading, "7d · 62% used"); !ok {
		t.Fatalf("the detail must show observed usage while a refresh is due: %v", detail.Texts())
	}
	if got := a.overviewFrameDelay(reading.ObservedAt.Add(quotaDisplayFreshness - 15*time.Second)); got != 15*time.Second {
		t.Fatalf("frame delay does not reach the display boundary: %v", got)
	}
	reading.ObservedAt = testNow.Add(-readingFreshness + 15*time.Second)
	reading.Observation = &Observation{Delivery: "cache_replay", TimeBasis: "unknown", AppServerReceivedAt: quotaRecordTime{reading.ObservedAt}}
	withCLIDeadlines(reading, testNow)
	if got := a.overviewFrameDelay(testNow); got != 15*time.Second {
		t.Fatalf("frame delay misses the App Server replay boundary after a sibling window elapsed: %v", got)
	}
	a.failed = true
	if !a.displayWindowStale(row, reading.Windows[1], testNow) {
		t.Fatal("refresh failure must remain visible during the display allowance")
	}
	a.failed = false
	reading.Windows = reading.Windows[1:]
	reading.ObservedAt = time.Time{}
	withCLIDeadlines(reading, testNow)
	if !a.displayWindowStale(row, reading.Windows[0], testNow) {
		t.Fatal("a reading without an observation time must not appear current")
	}
	detail.Frame()
	if _, ok := detail.AccessByRole(ui.RoleHeading, "7d · "+fmt.Sprintf(a.text("previousValue"), "62%")); !ok {
		t.Fatalf("the detail must describe usage without claiming current capacity: %v", detail.Texts())
	}
}

func TestOverviewKeepsAttributedMeterColorWhileReadingIsOld(t *testing.T) {
	a := testApp()
	row := Account{Tool: "claude", Name: "side"}
	window := Window{ID: "five_hour", Minutes: 300, Used: 82}
	old := false
	view := ui.NewTester(func(c *ui.Context) { a.overviewMeter(c, row, window, true, old, testNow) }, 220, 70)
	bar, ok := view.Find("claude/side 5h 82% used")
	if !ok {
		t.Fatal("the measured five-hour value did not render")
	}
	x, y := int(bar.X+bar.W/2), int(bar.Y+bar.H/2)
	freshPixel := view.Image().RGBAAt(x, y)
	old = true
	view.Frame()
	if view.Image().RGBAAt(x, y) != freshPixel {
		t.Fatal("age alone changed the meter's usage color")
	}
	a.switchApplying = true
	view.Frame()
	if view.Image().RGBAAt(x, y) == freshPixel {
		t.Fatal("the meter retained its usage color while the account was changing")
	}
}

func TestOverviewElapsedResetKeepsCappedSibling(t *testing.T) {
	a := testApp()
	a.live, a.collectionState = true, "collecting"
	row := Account{Tool: "codex", Name: "main", QuotaState: "sampled", Usage: &Reading{
		ObservedAt: testNow.Add(-time.Minute), Windows: []Window{
			{ID: "five_hour", Minutes: 300, Used: 34, ResetsAt: testNow},
			{ID: "seven_day", Minutes: 10080, Used: 100, ResetsAt: testNow.Add(76 * time.Hour)},
		},
	}}
	tt := ui.NewTester(func(c *ui.Context) { a.overviewMeters(c, row, testNow) }, 220, 160)
	reset, found := tt.AccessByRole(ui.RoleImage, "5h "+a.text("quotaResetElapsed"))
	if !found || !strings.Contains(reset.Description, a.exactMinuteTime(testNow)) {
		t.Fatalf("elapsed period lacks accessible recorded reset: %+v", reset)
	}
	resetLabel := a.text("resetHeading") + " " + a.localResetTime(row.Usage.Windows[1].ResetsAt, false)
	if _, hasZero := tt.Find("0%"); tt.HasText("34%") || hasZero || tt.HasText("—") || !tt.HasText("100%") || !tt.HasText(resetLabel) {
		t.Fatal("elapsed usage must disappear independently of the capped sibling", tt.Texts())
	}
	if missing := overviewMissingPeriods(row, currentWindows(row, testNow), testNow); len(missing) > 0 {
		t.Fatalf("the elapsed period was reported missing: %v", missing)
	}
}

func TestOverviewCompactUnsupportedProvider(t *testing.T) {
	a := testApp()
	row := Account{Tool: "opencode", Name: "main"}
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
