package cmd

import (
	"strings"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/testutil/l10ntest"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

func withTerminalColumns(t *testing.T, columns int) {
	t.Helper()
	prev := terminalColumns
	terminalColumns = func() int { return columns }
	t.Cleanup(func() { terminalColumns = prev })
}

func withLocalTimezone(t *testing.T, zone *time.Location) {
	t.Helper()
	previous := time.Local
	time.Local = zone
	t.Cleanup(func() { time.Local = previous })
}

func TestPrintTableAlignsCellsByDisplayWidth(t *testing.T) {
	withTerminalColumns(t, 0)
	_, out := captureStdout(t, func() int {
		printTable([]string{"Tool", "Limit", "Notes"}, [][]string{
			{"claude", "5h 16% · 7d 95%", "x"},
			{"codex", "-", "y"},
		}, false)
		return 0
	})
	want := "Tool    Limit            Notes\n" +
		"claude  5h 16% · 7d 95%  x\n" +
		"codex   -                y\n"
	if out != want {
		t.Fatalf("table =\n%s\nwant\n%s", out, want)
	}
}

func TestPrintTableStacksRowsWhenTheTerminalIsNarrow(t *testing.T) {
	header := []string{"Tool", "Account", "Active", "Limit"}
	rows := [][]string{
		{"claude", "main", "*", "5h 16% (2h13m) · 7d 95% (3d4h)"},
		{"codex", "side", "", "-"},
	}
	withTerminalColumns(t, 40)
	_, out := captureStdout(t, func() int { printTable(header, rows, false); return 0 })
	want := "claude  main\n" +
		"  Active  *\n" +
		"  Limit   5h 16% (2h13m) · 7d 95% (3d4h)\n" +
		"codex  side\n" +
		"  Limit   -\n"
	if out != want {
		t.Fatalf("stacked =\n%s\nwant\n%s", out, want)
	}
	withTerminalColumns(t, 80)
	_, out = captureStdout(t, func() int { printTable(header, rows, false); return 0 })
	if out[:4] != "Tool" {
		t.Fatalf("a table that fits stays a table:\n%s", out)
	}
}

func TestDisplayWidthCountsWideRunesTwice(t *testing.T) {
	if got := displayWidth("\x1b[33m日本·a\x1b[0m"); got != 6 {
		t.Fatalf("displayWidth = %d, want 6", got)
	}
	if got := displayWidth("\u30d5\u309a e\u0301"); got != 4 {
		t.Fatalf("combining marks take no column: displayWidth = %d, want 4", got)
	}
}

// limitCellNow and limitCellWindows are the shared subscription fixture:
// a five-hour window resetting in 2h13m and a seven-day one in 3d4h.
var limitCellNow = time.Date(2026, 9, 29, 10, 0, 0, 0, time.UTC)

func limitCellWindows() []usagelimit.Window {
	return []usagelimit.Window{
		{ID: constants.UsageWindowFiveHour, UsedPercent: 16, ResetsAt: limitCellNow.Add(2*time.Hour + 13*time.Minute)},
		{ID: constants.UsageWindowSevenDay, UsedPercent: 95, ResetsAt: limitCellNow.Add(76 * time.Hour)},
	}
}

func TestPrintTableStackedWithColorDimsLabelsAndPlaceholders(t *testing.T) {
	withTerminalColumns(t, 10)
	_, out := captureStdout(t, func() int {
		printTable([]string{"Tool", "Account", "Limit"}, [][]string{{"codex", "side", "-"}}, true)
		return 0
	})
	want := "\x1b[1mcodex  side\x1b[0m\n  \x1b[2mLimit\x1b[0m  \x1b[2m-\x1b[0m\n"
	if out != want {
		t.Fatalf("stacked = %q, want %q", out, want)
	}
}

func subscriptionUsageFixture() []accountItem {
	return []accountItem{
		{Tool: "claude", Account: "main", Active: true, Identity: mainToken, Driver: sideToken, Usage: &usageJSON{
			Source: mainToken, ObservedAt: limitCellNow.Add(-22*time.Hour - 13*time.Minute).Format(time.RFC3339), Windows: limitCellWindows(),
		}},
		{Tool: "claude", Account: "side", Usage: &usageJSON{Windows: []usagelimit.Window{
			{ID: "window_90", Minutes: 90, UsedPercent: 100},
		}}},
		{Tool: "codex", Account: "main"},
	}
}

func TestSubscriptionUsageComparesWindowsOnOneAccountRow(t *testing.T) {
	// The compact formatter and listing rows describe the same windows.
	if got := usagelimit.FormatAt(limitCellWindows(), limitCellNow); got != "5h 16% (2h13m) · 7d 95% (3d4h)" {
		t.Fatalf("fixture = %q", got)
	}
	for _, language := range []string{"en", "ja"} {
		t.Run(language, func(t *testing.T) {
			age, unknown, heading := "22h13m ago", "no reading", "Subscription usage: used % (time to reset)"
			untimed := "time unknown"
			if language == "ja" {
				l10ntest.UseJapanese(t)
				age, unknown, heading = "22h13m 前", "記録なし", "利用枠: 使用率（リセットまで）"
				untimed = "時刻未確認"
			}
			for _, columns := range []int{0, 80, 120} {
				withTerminalColumns(t, columns)
				_, out := captureStdout(t, func() int {
					printSubscriptionUsage(subscriptionUsageFixture(), limitCellNow, false, false)
					return 0
				})
				lines := strings.Split(strings.TrimSpace(out), "\n")
				if len(lines) != 5 || lines[0] != heading {
					t.Fatalf("width %d: expected heading/header/three account rows:\n%s", columns, out)
				}
				want := []string{"claude main * 16% (2h13m) 95% (3d4h) " + age, "claude side - - 90m 100% " + untimed, "codex main - - " + unknown}
				if !strings.Contains(strings.Join(strings.Fields(lines[1]), " "), "5h 7d") {
					t.Fatalf("expected adjacent 5h/7d columns:\n%s", out)
				}
				for i, line := range lines[2:] {
					if got := strings.Join(strings.Fields(line), " "); got != want[i] {
						t.Errorf("width %d row %d = %q, want %q", columns, i, got, want[i])
					}
				}
				for _, line := range lines {
					if columns > 0 && displayWidth(line) > columns {
						t.Fatalf("width %d: line exceeds terminal: %q", columns, line)
					}
				}
				if strings.Contains(out, "\x1b[") || strings.Count(out, age) != 1 || strings.Contains(out, mainToken) || strings.Contains(out, sideToken) {
					t.Fatalf("plain output must have one account age, no ANSI and no private fields:\n%s", out)
				}
				t.Logf("%s / width %d\n%s", language, columns, out)
			}
		})
	}
}

func TestSubscriptionUsageCodexOnlyPrimaryColumns(t *testing.T) {
	windows := limitCellWindows()
	short, weekly := windows[0], windows[1]
	other := usagelimit.Window{ID: "window_90", Minutes: 90, UsedPercent: 50}
	for _, tc := range []struct {
		name       string
		main, side []usagelimit.Window
		otherTool  bool
		want       string
		mainValue  string
	}{
		{name: "weekly only", main: []usagelimit.Window{weekly, other}, side: []usagelimit.Window{weekly}, want: "Tool Account 7d Other windows Reading age"},
		{name: "five hours only", main: []usagelimit.Window{short}, want: "Tool Account 5h Reading age", mainValue: "16% (2h13m)"},
		{name: "both across rows", main: []usagelimit.Window{short}, side: []usagelimit.Window{weekly}, want: "Tool Account 5h 7d Reading age"},
		{name: "neither", main: []usagelimit.Window{other}, want: "Tool Account 5h 7d Other windows Reading age"},
		{name: "mixed tools", main: []usagelimit.Window{weekly}, otherTool: true, want: "Tool Account 5h 7d Reading age"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withTerminalColumns(t, 0)
			items := []accountItem{
				{Tool: constants.ToolCodex, Account: "main", Active: true, Usage: &usageJSON{Windows: tc.main}},
				{Tool: constants.ToolCodex, Account: "side"},
				{Tool: constants.ToolCodex, Account: "alt"},
			}
			if len(tc.side) > 0 {
				items[1].Usage = &usageJSON{Windows: tc.side}
			}
			if tc.otherTool {
				items[2].Tool = constants.ToolClaude
			}
			_, out := captureStdout(t, func() int { printSubscriptionUsage(items, limitCellNow, false, false); return 0 })
			lines := strings.Split(strings.TrimSpace(out), "\n")
			if len(lines) != 5 || strings.Join(strings.Fields(lines[1]), " ") != tc.want || !strings.Contains(lines[4], "no reading") {
				t.Fatalf("want columns %q and retained unread account:\n%s", tc.want, out)
			}
			if !strings.Contains(lines[2], tc.mainValue) {
				t.Errorf("missing %q in the first account row: %s", tc.mainValue, lines[2])
			}
		})
	}
}

func TestSubscriptionUsageCodexOnlyWeeklyKeepsReadingDetails(t *testing.T) {
	withLocalTimezone(t, time.FixedZone("JST", 9*60*60))
	items := []accountItem{
		{Tool: constants.ToolCodex, Account: "main", Active: true, Usage: &usageJSON{
			recordedAt: limitCellNow.Add(-22*time.Hour - 13*time.Minute),
			Windows:    append(limitCellWindows()[1:], usagelimit.Window{ID: "window_90", Minutes: 90, UsedPercent: 50}),
		}},
		{Tool: constants.ToolCodex, Account: "side"},
	}
	for _, tc := range []struct {
		name    string
		columns int
		full    bool
		want    []string
	}{
		{name: "wide full", full: true, want: []string{"Tool Account 7d Other windows Reading age", "95% (3d4h, 2026-10-02 Fri 23:00 +09:00)"}},
		{name: "narrow default", columns: 34, want: []string{"7d 95% (3d4h)"}},
		{name: "narrow full", columns: 34, full: true, want: []string{"7d 95% (3d4h)", "7d reset 2026-10-02 Fri 23:00 +09:00"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withTerminalColumns(t, tc.columns)
			_, out := captureStdout(t, func() int { printSubscriptionUsage(items, limitCellNow, true, tc.full); return 0 })
			plain := stripANSI(out)
			if strings.Contains(plain, "5h") || !strings.Contains(out, "\x1b[33m95%\x1b[0m") {
				t.Fatalf("expected only the weekly column and a colored reading:\n%s", out)
			}
			normalized := strings.Join(strings.Fields(plain), " ")
			for _, want := range append(tc.want, "codex main *", "90m 50%", "22h13m ago", "no reading") {
				if !strings.Contains(normalized, want) {
					t.Errorf("missing %q:\n%s", want, plain)
				}
			}
			for _, line := range strings.Split(plain, "\n")[2:] {
				if tc.columns > 0 && displayWidth(line) > tc.columns {
					t.Errorf("line exceeds %d columns: %q", tc.columns, line)
				}
			}
		})
	}
}

func TestSubscriptionUsageCodexOnlyFitsVeryNarrowTerminal(t *testing.T) {
	withLocalTimezone(t, time.UTC)
	items := []accountItem{{Tool: constants.ToolCodex, Account: "main", Usage: &usageJSON{Windows: []usagelimit.Window{{
		ID: constants.UsageWindowSevenDay, Minutes: 10080, UsedPercent: 0, ResetsAt: limitCellNow.Add(time.Minute),
	}}}}}
	for _, tc := range []struct {
		language string
		columns  int
	}{{"en", 12}, {"ja", 15}} {
		t.Run(tc.language, func(t *testing.T) {
			if tc.language == "ja" {
				l10ntest.UseJapanese(t)
			}
			withTerminalColumns(t, tc.columns)
			for _, full := range []bool{false, true} {
				_, out := captureStdout(t, func() int { printSubscriptionUsage(items, limitCellNow, false, full); return 0 })
				for _, line := range strings.Split(strings.TrimSpace(out), "\n")[1:] {
					if displayWidth(line) > tc.columns {
						t.Errorf("full=%t: line exceeds %d columns: %q", full, tc.columns, line)
					}
				}
				if strings.Contains(out, "5h") || !strings.Contains(out, "0%") || full && !strings.Contains(out, "+00:00") {
					t.Fatalf("full=%t: expected only the weekly reading:\n%s", full, out)
				}
			}
		})
	}
}

func TestSubscriptionUsageShowsKnownResetBesideWeekly(t *testing.T) {
	l10ntest.UseJapanese(t)
	withTerminalColumns(t, 48)
	windows := limitCellWindows()
	items := []accountItem{{Tool: "claude", Account: "main", Usage: &usageJSON{
		Windows: windows[1:],
		Conflicts: []usagelimit.WindowConflict{{
			ID: windows[0].ID, Reason: constants.QuotaStatuslineConflict, ResetsAt: windows[0].ResetsAt,
			LastCallback: &usagelimit.CallbackReading{UsedPercent: 38, ObservedAt: limitCellNow.Add(-20 * time.Minute)},
		}},
	}}}
	_, out := captureStdout(t, func() int {
		printSubscriptionUsage(items, limitCellNow, false, true)
		return 0
	})
	if strings.Contains(out, "不一致") || !strings.Contains(out, "5h (20m 前) · 7d (時刻未確認)") {
		t.Fatalf("expected callback age and compact account display:\n%s", out)
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "38% · 前回 (2h13m)") && strings.Contains(line, "95% (3d4h)") {
			return
		}
	}
	t.Fatalf("the disputed and weekly windows should share a line:\n%s", out)
}

func TestSubscriptionUsageDoesNotDateAnUnmeasuredWindow(t *testing.T) {
	withTerminalColumns(t, 0)
	items := []accountItem{{Tool: "claude", Account: "main", Usage: &usageJSON{
		ObservedAt: limitCellNow.Add(-time.Minute).Format(time.RFC3339),
		Conflicts: []usagelimit.WindowConflict{{
			ID: constants.UsageWindowFiveHour, Reason: constants.QuotaStatuslineConflict, ResetsAt: limitCellNow.Add(time.Hour),
		}},
	}}}
	_, out := captureStdout(t, func() int { printSubscriptionUsage(items, limitCellNow, false, false); return 0 })
	if !strings.Contains(out, "no reading") || strings.Contains(out, "1m ago") || !strings.Contains(out, "(1h0m)") {
		t.Fatalf("the reset evidence must keep its countdown without dating a missing measurement:\n%s", out)
	}
}

func TestSubscriptionUsageLabelsSeparateWindowAgesWithoutWideningQuotaCells(t *testing.T) {
	l10ntest.UseJapanese(t)
	withLocalTimezone(t, time.FixedZone("JST", 9*60*60))
	withTerminalColumns(t, 0)
	windows := limitCellWindows()
	items := []accountItem{{Tool: "claude", Account: "main", Usage: &usageJSON{
		ObservedAt: limitCellNow.Add(-14 * time.Minute).Format(time.RFC3339),
		Windows:    windows[1:],
		StatuslineFallback: &statuslineFallback{
			Window: windows[0], ObservedAt: limitCellNow.Add(-3 * time.Minute),
		},
	}}}
	_, brief := captureStdout(t, func() int {
		printSubscriptionUsage(items, limitCellNow, false, false)
		return 0
	})
	// A fourteen-minute weekly reading with a future reset is still current
	// under its one-hour display deadline (docs/CLI.md § Quota freshness deadlines).
	if got := strings.Join(strings.Fields(strings.TrimSpace(brief)), " "); !strings.Contains(got, "claude main 16% (2h13m) 95% (3d4h) 直近の記録") {
		t.Fatalf("brief quota cells and age =\n%s", brief)
	}
	items[0].Usage.ObservedAt = limitCellNow.Add(-74 * time.Minute).Format(time.RFC3339)
	_, brief = captureStdout(t, func() int {
		printSubscriptionUsage(items, limitCellNow, false, false)
		return 0
	})
	if got := strings.Join(strings.Fields(strings.TrimSpace(brief)), " "); !strings.Contains(got, "claude main 16% (2h13m) 95% (3d4h) 7d (1h14m 前)") {
		t.Fatalf("brief quota cells and previous age =\n%s", brief)
	}
	items[0].Usage.ObservedAt = limitCellNow.Add(-14 * time.Minute).Format(time.RFC3339)
	_, full := captureStdout(t, func() int {
		printSubscriptionUsage(items, limitCellNow, false, true)
		return 0
	})
	if !strings.Contains(full, "5h (3m 前) · 7d (14m 前)") || strings.Contains(full, "端末内の利用枠の記録") {
		t.Fatalf("full quota ages =\n%s", full)
	}
}

func TestSubscriptionUsageKeepsEachWindowsReadingAge(t *testing.T) {
	withTerminalColumns(t, 0)
	windows := limitCellWindows()
	hourAgo := limitCellNow.Add(-time.Hour)
	fiveMinutesAgo := limitCellNow.Add(-5 * time.Minute)
	for _, tc := range []struct {
		name  string
		view  usageView
		prior []quotaPreviousPeriod
	}{
		{
			name: "independently recorded statusline windows",
			view: usageView{Windows: windows, ObservedAt: hourAgo, statuslineWindowAt: map[string]time.Time{
				constants.UsageWindowFiveHour: fiveMinutesAgo,
				constants.UsageWindowSevenDay: hourAgo,
			}},
		},
		{
			name:  "current five hour with earlier weekly reading",
			view:  usageView{Windows: windows[:1], ObservedAt: fiveMinutesAgo},
			prior: []quotaPreviousPeriod{{Window: windows[1], ObservedAt: hourAgo}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			items := []accountItem{{Tool: constants.ToolClaude, Account: "main", Usage: tc.view.report(), QuotaPreviousPeriods: tc.prior}}
			_, brief := captureStdout(t, func() int {
				printSubscriptionUsage(items, limitCellNow, false, false)
				return 0
			})
			if !strings.Contains(brief, "7d (1h0m ago)") || strings.Contains(brief, "5h (5m ago)") {
				t.Fatalf("compact reading ages are not scoped to their windows:\n%s", brief)
			}
			_, full := captureStdout(t, func() int {
				printSubscriptionUsage(items, limitCellNow, false, true)
				return 0
			})
			if !strings.Contains(full, "5h (5m ago) · 7d (1h0m ago)") {
				t.Fatalf("both windows need their original age:\n%s", full)
			}
		})
	}
}

func TestSubscriptionUsageColorsPercentAndDimsResetAndAge(t *testing.T) {
	withLocalTimezone(t, time.FixedZone("JST", 9*60*60))
	withTerminalColumns(t, 0)
	for _, full := range []bool{false, true} {
		_, out := captureStdout(t, func() int {
			printSubscriptionUsage(subscriptionUsageFixture(), limitCellNow, true, full)
			return 0
		})
		want := []string{
			"\x1b[32m16%\x1b[0m", "\x1b[33m95%\x1b[0m", "\x1b[31m100%\x1b[0m",
			"\x1b[2m22h13m ago\x1b[0m", "\x1b[2mno reading\x1b[0m",
		}
		reset := "\x1b[2m(2h13m)\x1b[0m"
		if full {
			reset = "\x1b[2m(2h13m, 2026-09-29 Tue 21:13 +09:00)\x1b[0m"
		}
		want = append(want, reset)
		for _, fragment := range want {
			if !strings.Contains(out, fragment) {
				t.Errorf("full %t: missing %q:\n%s", full, fragment, out)
			}
		}
	}
}

func TestSubscriptionUsageShowsAgeOrMarksTimeUnknown(t *testing.T) {
	withTerminalColumns(t, 0)
	stamp := func(d time.Duration) string { return limitCellNow.Add(-d).Format(time.RFC3339) }
	for _, tc := range []struct {
		name, observed string
		full           bool
		want           string
	}{
		{"young default", stamp(9*time.Minute + 59*time.Second), false, "9m ago"},
		{"ten minutes default", stamp(10 * time.Minute), false, "10m ago"},
		{"old default", stamp(22*time.Hour + 13*time.Minute), false, "22h13m ago"},
		{"young full", stamp(5 * time.Minute), true, "5m ago"},
		{"under a minute", stamp(30 * time.Second), true, "1m ago"},
		{"days", stamp(4*24*time.Hour + 8*time.Hour + 59*time.Minute), true, "4d8h ago"},
		{"future", stamp(-time.Hour), true, "time unknown"},
		{"missing observed", "", true, "time unknown"},
		{"invalid observed", "yesterday", true, "time unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			items := subscriptionUsageFixture()[:1]
			items[0].Usage.ObservedAt = tc.observed
			_, out := captureStdout(t, func() int {
				printSubscriptionUsage(items, limitCellNow, false, tc.full)
				return 0
			})
			if strings.Count(out, tc.want) != 1 {
				t.Fatalf("expected age %q once:\n%s", tc.want, out)
			}
		})
	}
}

func TestSubscriptionUsageFullShowsLocalDatesAtListingWidths(t *testing.T) {
	withLocalTimezone(t, time.FixedZone("JST", 9*60*60))
	for _, language := range []string{"en", "ja"} {
		t.Run(language, func(t *testing.T) {
			dates := []string{"2026-09-29 Tue 21:13 +09:00", "2026-10-02 Fri 23:00 +09:00"}
			age, unknown := "22h13m ago", "no reading"
			reset := "reset"
			if language == "ja" {
				l10ntest.UseJapanese(t)
				dates = []string{"2026-09-29 火 21:13 +09:00", "2026-10-02 金 23:00 +09:00"}
				age, unknown = "22h13m 前", "記録なし"
				reset = "リセット"
			}
			for _, longNames := range []bool{false, true} {
				items := subscriptionUsageFixture()
				if longNames {
					items[0].Account, items[1].Account, items[2].Account = "main-subscription-personal", "side-subscription-personal", "alt-subscription-personal"
				}
				for _, columns := range []int{0, 52, 80, 96, 120} {
					withTerminalColumns(t, columns)
					_, out := captureStdout(t, func() int { printSubscriptionUsage(items, limitCellNow, false, true); return 0 })
					want := []string{"90m 100% (-)", unknown, age}
					if columns == 52 || columns == 80 {
						if !strings.Contains(out, "5h 16% (2h13m) · 7d 95% (3d4h)") {
							t.Errorf("width %d: primary windows must share one line:\n%s", columns, out)
						}
						want = append(want, "5h "+reset+" "+dates[0], "7d "+reset+" "+dates[1])
					} else {
						want = append(want, "16% (2h13m, "+dates[0]+")", "95% (3d4h, "+dates[1]+")")
					}
					normalized := strings.Join(strings.Fields(out), " ")
					for _, label := range want {
						if !strings.Contains(normalized, label) {
							t.Errorf("width %d: missing %q:\n%s", columns, label, out)
						}
					}
					lines := strings.Split(strings.TrimSpace(out), "\n")
					if columns == 96 {
						for _, label := range []string{"claude  " + items[0].Account + " *", "5h 16% (2h13m, " + dates[0] + ") · 7d 95% (3d4h, " + dates[1] + ")"} {
							if strings.Count(out, label) != 1 {
								t.Fatalf("width %d: expected one %q:\n%s", columns, label, out)
							}
						}
					}
					if strings.Count(out, age) != 1 || strings.Contains(out, "\x1b[") || strings.Contains(out, mainToken) || strings.Contains(out, sideToken) {
						t.Fatalf("width %d: expected plain/redacted lines and one reading age:\n%s", columns, out)
					}
					for _, line := range lines {
						if columns > 0 && displayWidth(line) > columns {
							t.Fatalf("width %d: line exceeds terminal: %q", columns, line)
						}
					}
				}
			}
		})
	}
}

func TestSubscriptionUsageKeepsCompactWindowsTogetherWhenOtherColumnsDoNotFit(t *testing.T) {
	withTerminalColumns(t, 52)
	items := subscriptionUsageFixture()
	items[0].Account = "main-subscription-personal-long"
	_, out := captureStdout(t, func() int { printSubscriptionUsage(items, limitCellNow, true, false); return 0 })
	plain := stripANSI(out)
	for _, want := range []string{
		"claude  main-subscription-personal-long *\n  5h 16% (2h13m) · 7d 95% (3d4h)",
		"claude  side  5h - · 7d -", "90m 100%", "22h13m ago", "no reading",
	} {
		if !strings.Contains(plain, want) {
			t.Errorf("missing %q:\n%s", want, plain)
		}
	}
	for _, line := range strings.Split(plain, "\n") {
		if columns := displayWidth(line); columns > 52 {
			t.Errorf("line uses %d of 52 columns: %q", columns, line)
		}
	}
}

func TestSubscriptionUsageWrapsAdditionalDatedWindows(t *testing.T) {
	withLocalTimezone(t, time.FixedZone("JST", 9*60*60))
	items := subscriptionUsageFixture()[:1]
	items[0].Usage.Windows = append(
		items[0].Usage.Windows,
		usagelimit.Window{ID: "window_90", Minutes: 90, UsedPercent: 55, ResetsAt: limitCellNow.Add(45 * time.Minute)},
		usagelimit.Window{ID: "window_125", Minutes: 125, UsedPercent: 60, ResetsAt: limitCellNow.Add(70 * time.Minute)},
	)
	for _, columns := range []int{48, 80} {
		withTerminalColumns(t, columns)
		_, out := captureStdout(t, func() int {
			printSubscriptionUsage(items, limitCellNow, true, true)
			return 0
		})
		for _, line := range strings.Split(out, "\n") {
			if got := displayWidth(line); got > columns {
				t.Errorf("line uses %d of %d columns: %q", got, columns, line)
			}
		}
		plain := strings.Join(strings.Fields(stripANSI(out)), " ")
		for _, want := range []string{"90m 55% (45m, 2026-09-29 Tue 19:45 +09:00)", "125m 60% (1h10m, 2026-09-29 Tue 20:10 +09:00)"} {
			if !strings.Contains(plain, want) {
				t.Errorf("width %d: missing %q:\n%s", columns, want, out)
			}
		}
	}
}

func TestSubscriptionUsageFullKeepsEachResetAcrossDSTAndYearBoundary(t *testing.T) {
	withTerminalColumns(t, 120)
	for _, tc := range []struct {
		name, zone  string
		now         time.Time
		short, long time.Time
		want        []string
	}{
		{
			"future DST offset", "America/New_York", time.Date(2026, 10, 31, 23, 0, 0, 0, time.UTC),
			time.Date(2026, 11, 1, 5, 13, 0, 0, time.UTC), time.Date(2026, 11, 1, 7, 13, 0, 0, time.UTC),
			[]string{"100% (6h13m, 2026-11-01 Sun 01:13 -04:00)", "100% (8h13m, 2026-11-01 Sun 02:13 -05:00)"},
		},
		{
			"local year boundary", "Asia/Tokyo", time.Date(2026, 12, 31, 14, 0, 0, 0, time.UTC),
			time.Date(2026, 12, 31, 16, 13, 0, 0, time.UTC), time.Date(2027, 1, 3, 18, 0, 0, 0, time.UTC),
			[]string{"100% (2h13m, 2027-01-01 Fri 01:13 +09:00)", "100% (3d4h, 2027-01-04 Mon 03:00 +09:00)"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			zone, err := time.LoadLocation(tc.zone)
			if err != nil {
				t.Fatal(err)
			}
			withLocalTimezone(t, zone)
			items := subscriptionUsageFixture()[:1]
			items[0].Usage.ObservedAt = tc.now.Add(-5 * time.Minute).Format(time.RFC3339)
			items[0].Usage.Windows = []usagelimit.Window{
				{ID: constants.UsageWindowSevenDay, UsedPercent: 100, ResetsAt: tc.long},
				{ID: constants.UsageWindowFiveHour, UsedPercent: 100, ResetsAt: tc.short},
			}
			_, out := captureStdout(t, func() int { printSubscriptionUsage(items, tc.now, false, true); return 0 })
			lines := strings.Split(strings.TrimSpace(out), "\n")
			if len(lines) != 3 || !strings.Contains(lines[2], tc.want[0]) || !strings.Contains(lines[2], tc.want[1]) {
				t.Fatalf("expected both independent windows on the account row:\n%s", out)
			}
		})
	}
}
