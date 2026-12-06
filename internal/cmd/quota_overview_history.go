package cmd

import (
	"slices"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

type quotaHistoryOwner struct {
	toolAccount
	generation string
}

func overviewQuotaHistory(samples []quotaHistorySample, now time.Time) map[quotaHistoryOwner][]usagelimit.Forecast {
	grouped := map[quotaHistoryOwner]map[quotaWindowKey][]usagelimit.Sample{}
	for _, point := range samples {
		w := point.Window
		if point.AccountGeneration == "" || point.At.After(now) || now.Sub(point.At) > quotaHistoryRetention ||
			(w.ID != constants.UsageWindowFiveHour && w.ID != constants.UsageWindowSevenDay) {
			continue
		}
		if w.Minutes == 0 {
			w.Minutes = 300
			if w.ID == constants.UsageWindowSevenDay {
				w.Minutes = 10080
			}
			point.Window = w
		}
		owner := quotaHistoryOwner{toolAccount{point.Tool, point.Account}, point.AccountGeneration}
		if grouped[owner] == nil {
			grouped[owner] = map[quotaWindowKey][]usagelimit.Sample{}
		}
		key := quotaWindowKey{w.ID, w.Minutes}
		grouped[owner][key] = append(grouped[owner][key], point.Sample)
	}
	projected := make(map[quotaHistoryOwner][]usagelimit.Forecast, len(grouped))
	for owner, windows := range grouped {
		for _, points := range windows {
			projected[owner] = append(projected[owner], historicalQuotaForecast(owner.tool, points))
		}
		slices.SortFunc(projected[owner], func(a, b usagelimit.Forecast) int {
			return a.Minutes - b.Minutes
		})
	}
	return projected
}

func historicalQuotaForecast(tool string, points []usagelimit.Sample) usagelimit.Forecast {
	slices.SortFunc(points, func(a, b usagelimit.Sample) int { return a.At.Compare(b.At) })
	last := points[len(points)-1]
	start := len(points) - 1
	var tolerance time.Duration
	if tool == constants.ToolClaude {
		tolerance = time.Second
	}
	for i := start - 1; i >= 0 && len(points)-i <= quotaForecastTrendMaxPoints && !last.Window.ResetsAt.IsZero(); i-- {
		point, next := points[i], points[i+1]
		gap := next.At.Sub(point.At)
		if gap <= 0 || gap > quotaForecastMaxGap || point.Window.UsedPercent > next.Window.UsedPercent {
			break
		}
		earliest, continuous := usagelimit.ContinuousReset(points[i:], last.Window.ResetsAt, tolerance)
		if !continuous || !earliest.After(last.At) {
			break
		}
		start = i
	}
	segment := points[start:]
	forecast := usagelimit.EstimateWithResetRange(segment, last.At, tolerance)
	forecast.LatestResetsAt = last.Window.ResetsAt.UTC()
	if earliest, ok := usagelimit.ContinuousReset(segment, last.Window.ResetsAt, tolerance); ok {
		forecast.ResetsAt = earliest
	}
	forecast.Trend = make([]usagelimit.ForecastPoint, len(segment))
	for i, sample := range segment {
		forecast.Trend[i] = usagelimit.ForecastPoint{ObservedAt: sample.At.UTC(), UsedPercent: sample.Window.UsedPercent}
	}
	return forecast
}

func (r *quotaSnapshot) addOverviewHistory(samples []quotaHistorySample) {
	projected := overviewQuotaHistory(samples, r.ObservedAt)
	for i := range r.Accounts {
		row := &r.Accounts[i]
		row.QuotaGeneration = row.generation
		row.QuotaHistory = projected[quotaHistoryOwner{toolAccount{row.Tool, row.Account}, row.generation}]
	}
}
