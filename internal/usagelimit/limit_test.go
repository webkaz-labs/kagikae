package usagelimit

import (
	"math"
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
)

func TestFormatOrdersTheShortWindowFirst(t *testing.T) {
	windows := []Window{
		{ID: constants.UsageWindowSevenDay, UsedPercent: 95, Minutes: 10080},
		{ID: constants.UsageWindowFiveHour, UsedPercent: 16, Minutes: 300},
	}
	if got, want := Format(windows), "5h 16% · 7d 95%"; got != want {
		t.Fatalf("Format = %q, want %q", got, want)
	}
	if windows[0].Level() != LevelHigh || windows[1].Level() != LevelOK {
		t.Fatalf("levels = %d %d, want high and ok", windows[0].Level(), windows[1].Level())
	}
	windows[0].UsedPercent = 100
	if windows[0].Level() != LevelFull {
		t.Fatalf("100%% must read as full, got %d", windows[0].Level())
	}
}

func TestFreshKeepsValidWindowsUntilTheirReset(t *testing.T) {
	now := time.Date(2026, 6, 11, 0, 0, 0, 0, time.UTC)
	windows := Fresh([]Window{
		{ID: constants.UsageWindowFiveHour, UsedPercent: 10, ResetsAt: now.Add(-time.Minute)},
		{ID: constants.UsageWindowSevenDay, UsedPercent: 4, ResetsAt: now.Add(time.Hour)},
		{ID: "kept", UsedPercent: 1},
		{ID: "negative", UsedPercent: -1},
		{ID: "above-limit", UsedPercent: 101},
		{ID: "not-a-number", UsedPercent: math.NaN()},
	}, now)
	if len(windows) != 2 || windows[0].ID != constants.UsageWindowSevenDay || windows[1].ID != "kept" {
		t.Fatalf("fresh windows = %+v", windows)
	}
}

func TestFormatAtShowsTheTimeLeftUntilEachReset(t *testing.T) {
	now := time.Date(2026, 9, 29, 10, 0, 0, 0, time.UTC)
	windows := []Window{
		{ID: constants.UsageWindowSevenDay, UsedPercent: 95, ResetsAt: now.Add(3*24*time.Hour + 4*time.Hour + 59*time.Minute)},
		{ID: constants.UsageWindowFiveHour, UsedPercent: 16, ResetsAt: now.Add(2*time.Hour + 13*time.Minute + 30*time.Second)},
		{ID: "window_60", UsedPercent: 1},
	}
	if got, want := FormatAt(windows, now), "5h 16% (2h13m) · 7d 95% (3d4h) · window_60 1%"; got != want {
		t.Fatalf("FormatAt = %q, want %q", got, want)
	}
	if got, want := FormatAt(windows, time.Time{}), "5h 16% · 7d 95% · window_60 1%"; got != want {
		t.Fatalf("FormatAt without now = %q, want %q", got, want)
	}
	parts := Parts(windows, now)
	if len(parts) != 3 || !parts[0].ResetsAt.Equal(windows[1].ResetsAt) || !parts[1].ResetsAt.Equal(windows[0].ResetsAt) || !parts[2].ResetsAt.IsZero() {
		t.Fatalf("parts must keep each original deadline in display order: %+v", parts)
	}
}

func TestCompactDurationKeepsTheTwoLargestUnits(t *testing.T) {
	for _, tc := range []struct {
		d    time.Duration
		want string
	}{
		{-time.Hour, "1m"},
		{20 * time.Second, "1m"},
		{45 * time.Minute, "45m"},
		{time.Hour, "1h0m"},
		{23*time.Hour + 59*time.Minute, "23h59m"},
		{24 * time.Hour, "1d0h"},
		{6*24*time.Hour + 23*time.Hour + 59*time.Minute, "6d23h"},
	} {
		if got := CompactDuration(tc.d); got != tc.want {
			t.Errorf("CompactDuration(%s) = %q, want %q", tc.d, got, tc.want)
		}
	}
}

func TestFormatDistinguishesNearLimitFromReached(t *testing.T) {
	windows := []Window{
		{ID: constants.UsageWindowFiveHour, UsedPercent: 99.8},
		{ID: constants.UsageWindowSevenDay, UsedPercent: 100},
	}
	if got, want := FormatAt(windows, time.Time{}), "5h <100% · 7d 100%"; got != want {
		t.Fatalf("FormatAt = %q, want %q", got, want)
	}
}

// A later reset interrupts a period only when its window would have started
// before that period's reset beyond the tolerance (PRODUCT.md § Early
// provider resets).
func TestWindowInterruptedByUsesTheResetTolerance(t *testing.T) {
	reset := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	w := Window{ID: constants.UsageWindowSevenDay, Minutes: 10080, ResetsAt: reset}
	week := 7 * 24 * time.Hour
	for _, tc := range []struct {
		name      string
		later     time.Time
		tolerance time.Duration
		want      bool
	}{
		{"next period starting at the reset", reset.Add(week), ResetTolerance, false},
		{"next period starting within the tolerance before the reset", reset.Add(week - 500*time.Millisecond), ResetTolerance, false},
		{"next period starting beyond the tolerance before the reset", reset.Add(week - 2*time.Second), ResetTolerance, true},
		{"later reset within the tolerance", reset.Add(500 * time.Millisecond), ResetTolerance, false},
		{"later reset beyond the tolerance", reset.Add(1400 * time.Millisecond), ResetTolerance, true},
		{"later reset within the statusline tolerance", reset.Add(1400 * time.Millisecond), StatuslineResetTolerance, false},
		{"later reset beyond the statusline tolerance", reset.Add(1600 * time.Millisecond), StatuslineResetTolerance, true},
		{"earlier reset", reset.Add(-time.Hour), ResetTolerance, false},
	} {
		if got := w.InterruptedBy(tc.later, tc.tolerance); got != tc.want {
			t.Errorf("%s: InterruptedBy = %v, want %v", tc.name, got, tc.want)
		}
	}
}
