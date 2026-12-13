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

func TestEstimateConditionalPace(t *testing.T) {
	start := time.Date(2026, 6, 11, 1, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name   string
		values []float64
		state  string
		change func([]Sample) time.Time
	}{
		{"steady", []float64{10, 20, 30}, string(constants.ForecastNumeric), nil},
		{"burst-stop", []float64{10, 40, 40}, string(constants.ForecastUnstable), nil},
		{"accelerate", []float64{10, 15, 40}, string(constants.ForecastUnstable), nil},
		{"flat", []float64{10, 10, 10}, string(constants.ForecastFlat), nil},
		{"missing", []float64{10, 20}, string(constants.ForecastInsufficientHistory), nil},
		{"reached", []float64{100}, string(constants.ForecastReached), nil},
		{"reached-missing-reset", []float64{100}, string(constants.ForecastReached), func(s []Sample) time.Time { s[0].Window.ResetsAt = time.Time{}; return s[0].At }},
		{"stale", []float64{10, 20, 30}, string(constants.ForecastStale), func(s []Sample) time.Time { return s[2].At.Add(15 * time.Minute) }},
		{"missing-reset", []float64{10, 20, 30}, string(constants.ForecastMissingReset), func(s []Sample) time.Time {
			for i := range s {
				s[i].Window.ResetsAt = time.Time{}
			}
			return s[2].At
		}},
		{"not-started", []float64{0, 0, 0}, string(constants.ForecastFlat), clearResets},
		{"not-started-warmup", []float64{0}, string(constants.ForecastInsufficientHistory), clearResets},
		{"reset", []float64{10, 20, 30}, string(constants.ForecastResetContinuityUnknown), func(s []Sample) time.Time {
			s[2].Window.ResetsAt = s[2].Window.ResetsAt.Add(time.Second)
			return s[2].At
		}},
		{"percent-decrease", []float64{40, 20, 30}, string(constants.ForecastUnstable), nil},
		{"clock-reverse", []float64{10, 20, 30}, string(constants.ForecastClockReversed), func(s []Sample) time.Time { s[1].At = s[0].At; return s[2].At }},
		{"reset-first", []float64{10, 20, 30}, string(constants.ForecastResetFirst), func(s []Sample) time.Time {
			for i := range s {
				s[i].Window.ResetsAt = start.Add(time.Hour)
			}
			return s[2].At
		}},
		{"rounded-weekly-eta-passes-reset", []float64{30, 35, 40}, string(constants.ForecastResetFirst), func(s []Sample) time.Time {
			latest := s[2].At.Add(50 * time.Millisecond)
			reset := latest.Add(2*time.Hour + 500*time.Millisecond)
			for i := range s {
				s[i].At = s[i].At.Add(time.Duration(i) * 25 * time.Millisecond)
				s[i].Window.ID, s[i].Window.Minutes = constants.UsageWindowSevenDay, 10080
				s[i].Window.ResetsAt = reset
			}
			return latest
		}},
		{"elapsed-eta-before-reset", []float64{4.4, 49.2, 94}, string(constants.ForecastStale), func(s []Sample) time.Time {
			latest := s[2].At
			for i := range s {
				s[i].Window.ResetsAt = latest.Add(80*time.Second + 600*time.Millisecond)
			}
			return latest.Add(80*time.Second + 500*time.Millisecond)
		}},
		{"rounded-replay-eta-passes-reset", []float64{4.4, 49.2, 94}, string(constants.ForecastResetFirst), func(s []Sample) time.Time {
			latest := s[2].At
			for i := range s {
				s[i].Window.ResetsAt = latest.Add(81*time.Second + 200*time.Millisecond)
			}
			return latest.Add(300 * time.Millisecond)
		}},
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
				if got.SecondsToLimit == nil || *got.SecondsToLimit != 4200 {
					t.Fatalf("ETA=%v want 4200", got.SecondsToLimit)
				}
				replay := Estimate(samples, now.Add(time.Minute))
				if remaining := replay.RemainingAt(now.Add(5 * time.Minute)); remaining != 65*time.Minute {
					t.Fatalf("remaining after replay = %s, want 65m", remaining)
				}
				if remaining := replay.RemainingAt(now.Add(ForecastMaxAge)); remaining != 0 {
					t.Fatalf("remaining at response expiry = %s, want 0", remaining)
				}
			} else if got.SecondsToLimit != nil {
				t.Fatalf("unavailable state carries ETA: %+v", got)
			}
		})
	}
}
