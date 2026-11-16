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
		{Tool: "claude", Account: "main", Identity: mainToken, Driver: sideToken, Usage: &usageJSON{
			Source: mainToken, ObservedAt: limitCellNow.Add(-22*time.Hour - 13*time.Minute).Format(time.RFC3339), Windows: limitCellWindows(),
		}},
		{Tool: "claude", Account: "side", Usage: &usageJSON{Windows: []usagelimit.Window{
			{ID: "window_90", Minutes: 90, UsedPercent: 100},
		}}},
		{Tool: "codex", Account: "main"},
	}
}

func TestSubscriptionUsageSeparatesWindowsAndAgeAtListingWidths(t *testing.T) {
	// The compact formatter and listing rows describe the same windows.
	if got := usagelimit.FormatAt(limitCellWindows(), limitCellNow); got != "5h 16% (2h13m) · 7d 95% (3d4h)" {
		t.Fatalf("fixture = %q", got)
	}
	for _, language := range []string{"en", "ja"} {
		t.Run(language, func(t *testing.T) {
			age, unknown, heading := "22h13m ago", "no reading", "Subscription usage:"
			if language == "ja" {
				l10ntest.UseJapanese(t)
				age, unknown, heading = "22h13m 前", "記録なし", "利用枠:"
			}
			for _, columns := range []int{0, 80, 120} {
				withTerminalColumns(t, columns)
				_, out := captureStdout(t, func() int {
					printSubscriptionUsage(subscriptionUsageFixture(), limitCellNow, false, false)
					return 0
				})
				lines := strings.Split(strings.TrimSpace(out), "\n")
				if len(lines) != 6 || lines[0] != heading {
					t.Fatalf("width %d: expected heading/header/four window rows:\n%s", columns, out)
				}
				want := []string{"claude main 5h 16% 2h13m " + age, "claude main 7d 95% 3d4h", "claude side 90m 100% -", "codex main - " + unknown + " -"}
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

func TestSubscriptionUsageColorsPercentAndDimsResetAndAge(t *testing.T) {
	withTerminalColumns(t, 0)
	_, out := captureStdout(t, func() int {
		printSubscriptionUsage(subscriptionUsageFixture(), limitCellNow, true, false)
		return 0
	})
	for _, want := range []string{
		"\x1b[32m16%\x1b[0m", "\x1b[33m95%\x1b[0m", "\x1b[31m100%\x1b[0m",
		"\x1b[2m2h13m\x1b[0m", "\x1b[2m22h13m ago\x1b[0m", "\x1b[2mno reading\x1b[0m",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
}

func TestSubscriptionUsageShowsAgeOnlyForOldOrFullReadings(t *testing.T) {
	withTerminalColumns(t, 0)
	stamp := func(d time.Duration) string { return limitCellNow.Add(-d).Format(time.RFC3339) }
	for _, tc := range []struct {
		name, observed string
		full           bool
		want           string
	}{
		{"young default", stamp(9*time.Minute + 59*time.Second), false, ""},
		{"ten minutes default", stamp(10 * time.Minute), false, "10m ago"},
		{"old default", stamp(22*time.Hour + 13*time.Minute), false, "22h13m ago"},
		{"young full", stamp(5 * time.Minute), true, "5m ago"},
		{"under a minute", stamp(30 * time.Second), true, "1m ago"},
		{"days", stamp(4*24*time.Hour + 8*time.Hour + 59*time.Minute), true, "4d8h ago"},
		{"future", stamp(-time.Hour), true, "1m ago"},
		{"missing observed", "", true, ""},
		{"invalid observed", "yesterday", true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			items := subscriptionUsageFixture()[:1]
			items[0].Usage.ObservedAt = tc.observed
			_, out := captureStdout(t, func() int {
				printSubscriptionUsage(items, limitCellNow, false, tc.full)
				return 0
			})
			if tc.want == "" {
				if strings.Contains(out, " ago") {
					t.Fatalf("unexpected age:\n%s", out)
				}
			} else if strings.Count(out, tc.want) != 1 {
				t.Fatalf("expected age %q once:\n%s", tc.want, out)
			}
		})
	}
}
