package usagelimit

import (
	"math"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
)

// Sample is one successful client response. Callers verify continuity before
// combining live and retained responses. Cache replays are not samples.
type Sample struct {
	At     time.Time `json:"observed_at"`
	Window Window    `json:"window"`
}

type ForecastPoint struct {
	ObservedAt  time.Time `json:"observed_at"`
	UsedPercent float64   `json:"used_percent"`
}

// Forecast is a conditional endpoint pace, not a provider freshness guarantee.
type Forecast struct {
	ID             string                   `json:"id"`
	Minutes        int                      `json:"minutes,omitempty"`
	State          constants.ForecastState  `json:"state"`
	Basis          constants.UsageTimeBasis `json:"basis"`
	SecondsToLimit *int64                   `json:"seconds_to_limit,omitempty"`
	ResetsAt       time.Time                `json:"resets_at,omitempty"`
	LatestResetsAt time.Time                `json:"latest_resets_at,omitzero"`
	Trend          []ForecastPoint          `json:"trend,omitempty"`
	Rough          *RoughForecast           `json:"rough,omitempty"`
	responseAt     time.Time
	rough          RoughForecast
	limitAt        time.Time
	resetBound     time.Time
}

// RoughForecast supplements a warmup or uneven forecast without changing its state.
// An uneven forecast's estimate uses the estimator's endpoint pace; a warmup's
// uses the projected trend.
type RoughForecast struct {
	ResetAt time.Time `json:"reset_at,omitzero"`
	LimitAt time.Time `json:"limit_at,omitzero"`
}

func (f Forecast) RoughEstimate() RoughForecast {
	if f.State == constants.ForecastUnstable {
		// Only an adjacent-rate spread has one; a decrease or invalid reading does not.
		return f.rough
	}
	if f.Basis != constants.UsageTimeBasisClientResponse || len(f.Trend) < 2 || f.State != constants.ForecastInsufficientHistory {
		return RoughForecast{}
	}
	first, last := f.Trend[0], f.Trend[len(f.Trend)-1]
	span, increase := last.ObservedAt.Sub(first.ObservedAt), last.UsedPercent-first.UsedPercent
	reset := f.resetBound
	if span < 5*time.Minute || increase <= 0 || last.UsedPercent >= 100 || !reset.After(last.ObservedAt) {
		return RoughForecast{}
	}
	seconds := (100 - last.UsedPercent) * span.Seconds() / increase
	if seconds >= reset.Sub(last.ObservedAt).Seconds() {
		return RoughForecast{ResetAt: reset}
	}
	return RoughForecast{ResetAt: reset, LimitAt: last.ObservedAt.Add(time.Duration(seconds * float64(time.Second)))}
}

const (
	forecastSpan = 20 * time.Minute
	// forecastPercentStep is the providers' reporting resolution. Each adjacent
	// change can be off by up to one step, so a slow window that steps by one
	// percent between flat readings is not uneven.
	forecastPercentStep = 1.0
	// ForecastMaxAge bounds use of a response as current forecast evidence.
	ForecastMaxAge = 15 * time.Minute
)

// RoughAt is an uneven forecast's rough estimate while its response is
// current evidence and the estimate has not elapsed.
func (f Forecast) RoughAt(now time.Time) (RoughForecast, bool) {
	rough := f.RoughEstimate()
	if f.State != constants.ForecastUnstable || rough.ResetAt.IsZero() || f.responseAt.IsZero() || now.Before(f.responseAt) ||
		now.Sub(f.responseAt) >= ForecastMaxAge || !rough.ResetAt.After(now) || !rough.LimitAt.IsZero() && !rough.LimitAt.After(now) {
		return RoughForecast{}, false
	}
	return rough, true
}

// RemainingAt ages an in-process estimate for display without changing its report values.
func (f Forecast) RemainingAt(now time.Time) time.Duration {
	if f.State != constants.ForecastNumeric || f.responseAt.IsZero() || now.Before(f.responseAt) ||
		now.Sub(f.responseAt) >= ForecastMaxAge {
		return 0
	}
	return max(0, f.limitAt.Sub(now))
}

// Estimate uses the nearest endpoint at least twenty minutes before the last
// response, with at least three distinct responses. Reset continuity is exact;
// a relative reset that moves between responses is unavailable for estimation.
// Adjacent rates may spread by up to the endpoint pace after allowing one
// percent of reporting resolution in each change; a wider spread is unstable
// with a rough estimate at the endpoint pace.
func Estimate(samples []Sample, now time.Time) Forecast {
	return EstimateWithResetRange(samples, now, 0)
}

// ContinuousReset returns the earliest reported reset in a bounded range.
// An unknown reset matches only other unknown resets.
func ContinuousReset(samples []Sample, reset time.Time, tolerance time.Duration) (time.Time, bool) {
	earliest, latest := reset, reset
	for _, sample := range samples {
		at := sample.Window.ResetsAt
		if at.IsZero() != reset.IsZero() {
			return time.Time{}, false
		}
		if at.Before(earliest) {
			earliest = at
		}
		if at.After(latest) {
			latest = at
		}
		if latest.Sub(earliest) > tolerance {
			return time.Time{}, false
		}
	}
	return earliest, true
}

// EstimateWithResetRange bounds the estimate by the earliest reported reset.
// The forecast still identifies the last sample by its original deadline.
func EstimateWithResetRange(samples []Sample, now time.Time, tolerance time.Duration) Forecast {
	f := Forecast{State: constants.ForecastInsufficientHistory, Basis: constants.UsageTimeBasisUnknown}
	if len(samples) == 0 {
		return f
	}
	f.Basis = constants.UsageTimeBasisClientResponse
	last := samples[len(samples)-1]
	w := last.Window
	f.ID, f.Minutes, f.ResetsAt = w.ID, w.Minutes, w.ResetsAt
	if now.Before(last.At) {
		f.State = constants.ForecastClockReversed
		return f
	}
	if now.Sub(last.At) >= ForecastMaxAge {
		f.State = constants.ForecastStale
		return f
	}
	reset := w.ResetsAt
	if !reset.IsZero() && !reset.After(now) {
		f.State = constants.ForecastResetContinuityUnknown
		return f
	}
	for i, s := range samples {
		if !ValidPercent(s.Window.UsedPercent) {
			f.State = constants.ForecastUnstable
			return f
		}
		if s.Window.ID != w.ID || s.Window.Minutes != w.Minutes || tolerance == 0 && !s.Window.ResetsAt.Equal(reset) {
			f.State = constants.ForecastResetContinuityUnknown
			return f
		}
		if i > 0 && !s.At.After(samples[i-1].At) {
			f.State = constants.ForecastClockReversed
			return f
		}
	}
	if tolerance > 0 {
		var continuous bool
		reset, continuous = ContinuousReset(samples, reset, tolerance)
		if !continuous || !reset.IsZero() && !reset.After(now) {
			f.State = constants.ForecastResetContinuityUnknown
			return f
		}
	}
	f.resetBound = reset
	if w.UsedPercent >= 100 {
		f.State = constants.ForecastReached
		return f
	}
	if w.ResetsAt.IsZero() && !NotStarted(w.UsedPercent, w.ResetsAt) {
		f.State = constants.ForecastMissingReset
		return f
	}
	start := 0
	for start+1 < len(samples) && last.At.Sub(samples[start+1].At) >= forecastSpan {
		start++
	}
	samples = samples[start:]
	if len(samples) < 3 || last.At.Sub(samples[0].At) < forecastSpan {
		return f
	}
	rate := (w.UsedPercent - samples[0].Window.UsedPercent) / last.At.Sub(samples[0].At).Seconds()
	// Each adjacent rate is a range widened by the reporting resolution; the
	// spread is how far the ranges fail to overlap.
	highestFloor, lowestCeiling := math.Inf(-1), math.Inf(1)
	for i := 1; i < len(samples); i++ {
		delta := samples[i].Window.UsedPercent - samples[i-1].Window.UsedPercent
		if delta < 0 {
			f.State = constants.ForecastUnstable
			return f
		}
		interval := samples[i].At.Sub(samples[i-1].At).Seconds()
		highestFloor = math.Max(highestFloor, (delta-forecastPercentStep)/interval)
		lowestCeiling = math.Min(lowestCeiling, (delta+forecastPercentStep)/interval)
	}
	if rate <= 0 {
		f.State = constants.ForecastFlat
		return f
	}
	seconds := (100 - w.UsedPercent) / rate
	if highestFloor-lowestCeiling > rate {
		f.State, f.responseAt = constants.ForecastUnstable, last.At
		if !reset.IsZero() {
			f.rough.ResetAt = reset
			if seconds < reset.Sub(last.At).Seconds() {
				f.rough.LimitAt = last.At.Add(time.Duration(seconds * float64(time.Second)))
			}
		}
		return f
	}
	if seconds >= reset.Sub(last.At).Seconds() {
		f.State = constants.ForecastResetFirst
		return f
	}
	remaining := seconds - now.Sub(last.At).Seconds()
	if remaining <= 0 {
		f.State = constants.ForecastStale
		return f
	}
	rounded := math.Ceil(remaining)
	// The response and replay ETAs use different anchors. Both must round to before reset.
	if math.Ceil(seconds) >= reset.Sub(last.At).Seconds() || rounded >= reset.Sub(now).Seconds() {
		f.State = constants.ForecastResetFirst
		return f
	}
	eta := int64(rounded)
	f.State, f.SecondsToLimit = constants.ForecastNumeric, &eta
	f.responseAt, f.limitAt = last.At, now.Add(time.Duration(eta)*time.Second)
	return f
}
