package usagelimit

import (
	"testing"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
)

// clearResets gives every sample an unknown reset, as a window without one.
func clearResets(s []Sample) time.Time {
	for i := range s {
		s[i].Window.ResetsAt = time.Time{}
	}
	return s[len(s)-1].At
}

// weeklyEvery is weekly with the samples respaced to interval.
func weeklyEvery(interval time.Duration) func([]Sample) time.Time {
	return func(s []Sample) time.Time {
		for i := range s {
			s[i].At = s[0].At.Add(time.Duration(i) * interval)
		}
		return weekly(s)
	}
}

// weekly moves the samples into a seven-day window that resets a week after the first one.
func weekly(s []Sample) time.Time {
	reset := s[0].At.Add(7 * 24 * time.Hour)
	for i := range s {
		s[i].Window.ID, s[i].Window.Minutes, s[i].Window.ResetsAt = constants.UsageWindowSevenDay, 10080, reset
	}
	return s[len(s)-1].At
}

func TestEstimateConditionalPace(t *testing.T) {
	start := time.Date(2026, 6, 11, 1, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name   string
		values []float64
		state  string
		change func([]Sample) time.Time
		// eta is a numeric row's seconds_to_limit, or an unstable row's rough limit
		// in seconds after the last response: 0 for none and -1 for reset first.
		eta int64
	}{
		{"steady", []float64{10, 20, 30}, string(constants.ForecastNumeric), nil, 4200},
		// Whole-percent readings of a slow weekly window: the adjacent spread stays within one percentage point.
		{"weekly-whole-percent-step", []float64{83, 83, 84}, string(constants.ForecastNumeric), weekly, 19200},
		{"weekly-whole-percent-staircase", []float64{0, 0, 1, 1, 2}, string(constants.ForecastNumeric), weeklyEvery(5 * time.Minute), 58800},
		{"quantized-spread-at-pace", []float64{50, 54, 54}, string(constants.ForecastNumeric), nil, 13800},
		// 1024 s intervals keep the boundary rates exact in binary.
		{"weekly-quantized-spread-at-pace", []float64{0, 0, 4}, string(constants.ForecastNumeric), weeklyEvery(1024 * time.Second), 49152},
		// A wider spread is unstable with a rough estimate at the endpoint pace.
		{"weekly-quantized-spread-over-pace", []float64{0, 0, 5}, string(constants.ForecastUnstable), weeklyEvery(1024 * time.Second), 38912},
		{"quantized-spread-over-pace", []float64{50, 55, 55}, string(constants.ForecastUnstable), nil, 10800},
		{"weekly-jump", []float64{83, 83, 91}, string(constants.ForecastUnstable), weekly, 1350},
		{"weekly-stop", []float64{80, 85, 85}, string(constants.ForecastUnstable), weekly, 3600},
		{"uneven-reset-first", []float64{10, 40, 40}, string(constants.ForecastUnstable), func(s []Sample) time.Time {
			for i := range s {
				s[i].Window.ResetsAt = start.Add(time.Hour)
			}
			return s[2].At
		}, -1},
		{"burst-stop", []float64{10, 40, 40}, string(constants.ForecastUnstable), nil, 2400},
		{"accelerate", []float64{10, 15, 40}, string(constants.ForecastUnstable), nil, 2400},
		{"flat", []float64{10, 10, 10}, string(constants.ForecastFlat), nil, 0},
		{"missing", []float64{10, 20}, string(constants.ForecastInsufficientHistory), nil, 0},
		{"reached", []float64{100}, string(constants.ForecastReached), nil, 0},
		{"reached-missing-reset", []float64{100}, string(constants.ForecastReached), func(s []Sample) time.Time { s[0].Window.ResetsAt = time.Time{}; return s[0].At }, 0},
		{"stale", []float64{10, 20, 30}, string(constants.ForecastStale), func(s []Sample) time.Time { return s[2].At.Add(15 * time.Minute) }, 0},
		{"missing-reset", []float64{10, 20, 30}, string(constants.ForecastMissingReset), func(s []Sample) time.Time {
			for i := range s {
				s[i].Window.ResetsAt = time.Time{}
			}
			return s[2].At
		}, 0},
		{"not-started", []float64{0, 0, 0}, string(constants.ForecastFlat), clearResets, 0},
		{"not-started-warmup", []float64{0}, string(constants.ForecastInsufficientHistory), clearResets, 0},
		{"reset", []float64{10, 20, 30}, string(constants.ForecastResetContinuityUnknown), func(s []Sample) time.Time {
			s[2].Window.ResetsAt = s[2].Window.ResetsAt.Add(time.Second)
			return s[2].At
		}, 0},
		{"percent-decrease", []float64{40, 20, 30}, string(constants.ForecastUnstable), nil, 0},
		{"clock-reverse", []float64{10, 20, 30}, string(constants.ForecastClockReversed), func(s []Sample) time.Time { s[1].At = s[0].At; return s[2].At }, 0},
		{"reset-first", []float64{10, 20, 30}, string(constants.ForecastResetFirst), func(s []Sample) time.Time {
			for i := range s {
				s[i].Window.ResetsAt = start.Add(time.Hour)
			}
			return s[2].At
		}, 0},
		{"rounded-weekly-eta-passes-reset", []float64{30, 35, 40}, string(constants.ForecastResetFirst), func(s []Sample) time.Time {
			latest := s[2].At.Add(50 * time.Millisecond)
			reset := latest.Add(2*time.Hour + 500*time.Millisecond)
			for i := range s {
				s[i].At = s[i].At.Add(time.Duration(i) * 25 * time.Millisecond)
				s[i].Window.ID, s[i].Window.Minutes = constants.UsageWindowSevenDay, 10080
				s[i].Window.ResetsAt = reset
			}
			return latest
		}, 0},
		{"elapsed-eta-before-reset", []float64{4.4, 49.2, 94}, string(constants.ForecastStale), func(s []Sample) time.Time {
			latest := s[2].At
			for i := range s {
				s[i].Window.ResetsAt = latest.Add(80*time.Second + 600*time.Millisecond)
			}
			return latest.Add(80*time.Second + 500*time.Millisecond)
		}, 0},
		{"rounded-replay-eta-passes-reset", []float64{4.4, 49.2, 94}, string(constants.ForecastResetFirst), func(s []Sample) time.Time {
			latest := s[2].At
			for i := range s {
				s[i].Window.ResetsAt = latest.Add(81*time.Second + 200*time.Millisecond)
			}
			return latest.Add(300 * time.Millisecond)
		}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			samples := make([]Sample, len(tc.values))
			for i, value := range tc.values {
				samples[i] = Sample{At: start.Add(time.Duration(i) * 10 * time.Minute), Window: Window{ID: constants.UsageWindowFiveHour, Minutes: 300, UsedPercent: value, ResetsAt: start.Add(5 * time.Hour)}}
			}
			now := samples[len(samples)-1].At
			if tc.change != nil {
				now = tc.change(samples)
			}
			got := Estimate(samples, now)
			if got.State != constants.ForecastState(tc.state) {
				t.Fatalf("state=%s want=%s forecast=%+v", got.State, tc.state, got)
			}
			if constants.ForecastState(tc.state) == constants.ForecastNumeric {
				if got.SecondsToLimit == nil || *got.SecondsToLimit != tc.eta {
					t.Fatalf("ETA=%v want %d", got.SecondsToLimit, tc.eta)
				}
				replay := Estimate(samples, now.Add(time.Minute))
				if remaining, want := replay.RemainingAt(now.Add(5*time.Minute)), time.Duration(tc.eta-5*60)*time.Second; remaining != want {
					t.Fatalf("remaining after replay = %s, want %s", remaining, want)
				}
				if remaining := replay.RemainingAt(now.Add(ForecastMaxAge)); remaining != 0 {
					t.Fatalf("remaining at response expiry = %s, want 0", remaining)
				}
			} else if got.SecondsToLimit != nil {
				t.Fatalf("unavailable state carries ETA: %+v", got)
			}
			last := samples[len(samples)-1].At
			rough, ok := got.RoughAt(now)
			switch {
			case tc.eta == 0 || got.State != constants.ForecastUnstable:
				if got.State != constants.ForecastNumeric && (ok || got.RoughEstimate() != RoughForecast{}) {
					t.Fatalf("unexpected rough estimate: %+v", got.RoughEstimate())
				}
			case tc.eta < 0:
				if !ok || !rough.LimitAt.IsZero() || !rough.ResetAt.Equal(samples[0].Window.ResetsAt) {
					t.Fatalf("rough=%+v ok=%v, want reset first", rough, ok)
				}
			default:
				if !ok || rough.LimitAt.Sub(last).Round(time.Second) != time.Duration(tc.eta)*time.Second {
					t.Fatalf("rough=%+v ok=%v, want limit %ds after the last response", rough, ok, tc.eta)
				}
				if _, ok := got.RoughAt(last.Add(ForecastMaxAge)); ok {
					t.Fatal("rough estimate outlives its response")
				}
			}
		})
	}
}
