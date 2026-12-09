package cmd

import (
	"slices"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

func addHistoricalRoughForecasts(forecasts []usagelimit.Forecast) {
	for i := range forecasts {
		rough := forecasts[i].RoughEstimate()
		forecasts[i].Rough = &rough
	}
}

func (snapshot *quotaSnapshot) addRoughForecasts() {
	for _, row := range snapshot.Accounts {
		for i := range row.Forecasts {
			f := &row.Forecasts[i]
			rough := roughForecastForResponse(row, *f, snapshot.ObservedAt)
			f.Rough = &rough
		}
		addHistoricalRoughForecasts(row.QuotaHistory)
	}
}

func roughForecastForResponse(row quotaAccount, f usagelimit.Forecast, now time.Time) usagelimit.RoughForecast {
	u := row.Usage
	if row.State != constants.QuotaSampled || row.RequestAuthentication != "" || u == nil || u.Observation == nil ||
		u.Observation.Delivery != constants.UsageDeliveryRemoteResponse ||
		u.Observation.TimeBasis != constants.UsageTimeBasisClientResponse || len(f.Trend) < 2 {
		return usagelimit.RoughForecast{}
	}
	at, last := u.readingAt(), f.Trend[len(f.Trend)-1]
	if !last.ObservedAt.Equal(at) || now.Before(at) || now.Sub(at) >= usagelimit.ForecastMaxAge ||
		!slices.ContainsFunc(u.Windows, func(w usagelimit.Window) bool {
			return w.ID == f.ID && w.Minutes == f.Minutes && w.ResetsAt.Equal(f.ResetsAt) && w.UsedPercent == last.UsedPercent
		}) {
		return usagelimit.RoughForecast{}
	}
	rough := f.RoughEstimate()
	if !rough.ResetAt.After(now) || !rough.LimitAt.IsZero() && !rough.LimitAt.After(now) {
		return usagelimit.RoughForecast{}
	}
	return rough
}

type listingForecastWindow struct {
	quotaWindowKey
	resetAt time.Time
}

type listingForecastEstimate struct {
	forecast   usagelimit.Forecast
	responseAt time.Time
	saved      bool
}

type listingForecasts map[listingForecastWindow]listingForecastEstimate

func (estimates listingForecasts) suffix(part usagelimit.Part, now time.Time, color bool) string {
	key := listingForecastWindow{quotaWindowKey{part.ID, part.Minutes}, part.ResetsAt.UTC()}
	estimate, ok := estimates[key]
	if !ok || now.Before(estimate.responseAt) || usageOld(estimate.responseAt, now) || !part.ResetsAt.After(now) {
		return ""
	}
	label := listingForecastLabel(estimate.forecast, now)
	if label == "" {
		return ""
	}
	if estimate.saved {
		label = l10n.Sprintf("saved: %s", label)
	}
	return " " + dim("["+label+"]", color)
}

func canProjectListingForecast(item accountItem) bool {
	u := item.Usage
	return u != nil && u.Observation != nil && (item.Tool == constants.ToolClaude || item.Tool == constants.ToolCodex) &&
		(u.Observation.Delivery == constants.UsageDeliveryRemoteResponse || u.cacheOrigin == constants.UsageOriginRemote)
}

func projectListingQuotaForecasts(items []accountItem, cache usageCache, history []quotaHistorySample, now time.Time) {
	byAccount := make(map[toolAccount][]quotaHistorySample)
	for _, sample := range history {
		key := toolAccount{sample.Tool, sample.Account}
		byAccount[key] = append(byAccount[key], sample)
	}
	for i := range items {
		item := &items[i]
		if canProjectListingForecast(*item) {
			key := toolAccount{item.Tool, item.Account}
			entry, _ := cache.byAccount(key.tool, key.account)
			item.forecasts = listingWindowForecasts(*item, entry, byAccount[key], now)
		}
	}
}

func listingWindowForecasts(item accountItem, entry usageEntry, history []quotaHistorySample, now time.Time) listingForecasts {
	u, responseAt := item.Usage, entry.ResponseAt
	if u == nil || u.Observation == nil || (item.Tool != constants.ToolClaude && item.Tool != constants.ToolCodex) ||
		entry.Origin != constants.UsageOriginRemote || item.capturedAt.IsZero() || !entry.CapturedAt.Equal(item.capturedAt) ||
		entry.ObservedAt.Before(item.capturedAt) || responseAt.Before(entry.ObservedAt) ||
		entry.SnapshotAt.Before(responseAt) || entry.SnapshotAt.After(now) ||
		usageOld(responseAt, now) || entry.ProbedAt != nil && !entry.ProbedAt.Before(responseAt) ||
		item.Tool == constants.ToolClaude && !verifiedClaudeReceipt(entry, now) {
		return nil
	}
	saved := u.Observation.Delivery == constants.UsageDeliveryCacheReplay
	at := u.readingAt()
	if saved {
		if u.cacheOrigin != constants.UsageOriginRemote || u.managedCodexReplay ||
			(!at.Equal(entry.ObservedAt) && !at.Equal(responseAt)) {
			return nil
		}
	} else if u.Observation.Delivery != constants.UsageDeliveryRemoteResponse ||
		u.Observation.TimeBasis != constants.UsageTimeBasisClientResponse || !at.Equal(responseAt) {
		return nil
	}

	cutoff := entry.claudeHistoryCutoff(item.capturedAt)
	if captureCutoff := item.capturedAt.Add(-time.Nanosecond); cutoff.Before(captureCutoff) {
		cutoff = captureCutoff
	}
	estimates := listingForecasts{}
	for _, w := range usagelimit.Normalize(u.Windows) {
		if (w.ID != constants.UsageWindowFiveHour && w.ID != constants.UsageWindowSevenDay) ||
			!w.ResetsAt.After(now) || w.UsedPercent >= 100 || !u.windowRecordedAt[w.ID].IsZero() ||
			slices.ContainsFunc(u.Conflicts, func(c usagelimit.WindowConflict) bool { return c.ID == w.ID && c.ResetsAt.After(now) }) ||
			!slices.ContainsFunc(entry.Windows, func(recorded usagelimit.Window) bool {
				return recorded.ID == w.ID && recorded.Minutes == w.Minutes &&
					recorded.ResetsAt.Equal(w.ResetsAt) && recorded.UsedPercent == w.UsedPercent
			}) {
			continue
		}
		key := quotaWindowKey{w.ID, w.Minutes}
		points := recentQuotaSamples(history, toolAccount{item.Tool, item.Account}, accountGeneration(item.capturedAt),
			key, w.ResetsAt, responseAt.Add(time.Nanosecond), cutoff)
		if len(points) == 0 {
			continue
		}
		last := points[len(points)-1]
		if !last.At.Equal(responseAt) || last.Window.UsedPercent != w.UsedPercent {
			continue
		}
		forecast := usagelimit.Estimate(points, responseAt)
		forecast.Trend = quotaForecastTrend(points)
		if listingForecastLabel(forecast, now) != "" {
			estimates[listingForecastWindow{key, w.ResetsAt.UTC()}] = listingForecastEstimate{forecast, responseAt, saved}
		}
	}
	return estimates
}

func listingForecastLabel(f usagelimit.Forecast, now time.Time) string {
	var remaining time.Duration
	switch f.State {
	case constants.ForecastResetFirst:
		return l10n.Sprintf("reset first")
	case constants.ForecastNumeric:
		remaining = f.RemainingAt(now)
	default:
		rough := f.RoughEstimate()
		if rough.ResetAt.After(now) {
			if rough.LimitAt.IsZero() {
				return l10n.Sprintf("reset first")
			}
			remaining = rough.LimitAt.Sub(now)
		}
	}
	if remaining > 0 {
		eta := usagelimit.CompactDuration(remaining)
		if remaining < time.Minute {
			eta = "<1m"
		}
		return l10n.Sprintf("about %s to limit", eta)
	}
	return ""
}
