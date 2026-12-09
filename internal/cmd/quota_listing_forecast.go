package cmd

import (
	"slices"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

func (snapshot *quotaSnapshot) addLiveRoughForecasts() {
	for r := range snapshot.Accounts {
		row := &snapshot.Accounts[r]
		// The collector retains the original forecasts for subsequent refreshes.
		row.Forecasts = slices.Clone(row.Forecasts)
		for i := range row.Forecasts {
			f := &row.Forecasts[i]
			f.Rough = nil
			if rough := roughForecastForResponse(*row, *f, snapshot.ObservedAt); !rough.ResetAt.IsZero() {
				f.Rough = &rough
			}
		}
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

// A single attributed reading can describe the average since the window
// opened. Keep this weaker estimate on the human listing.
func listingAveragePaceSuffix(usage *usageJSON, part usagelimit.Part, now time.Time, color bool) string {
	if part.ID != constants.UsageWindowFiveHour && part.ID != constants.UsageWindowSevenDay ||
		!part.ResetsAt.IsZero() && !part.ResetsAt.After(now) {
		return ""
	}
	i := slices.IndexFunc(usage.Windows, func(w usagelimit.Window) bool {
		return w.ID == part.ID && w.Minutes == part.Minutes && w.ResetsAt.Equal(part.ResetsAt)
	})
	if i < 0 || usage.Windows[i].UsedPercent >= 100 ||
		slices.ContainsFunc(usage.Conflicts, func(c usagelimit.WindowConflict) bool { return c.ID == part.ID && c.ResetsAt.After(now) }) {
		return ""
	}
	at := usage.windowRecordedAt[part.ID]
	if at.IsZero() {
		at = usage.readingAt()
	}
	label := l10n.Sprintf("awaiting pace")
	if !at.IsZero() && !at.After(now) && now.Sub(at) < usagelimit.ForecastMaxAge {
		if average := listingWindowAverage(usage.Windows[i], at, now); average != "" {
			label = l10n.Sprintf("window avg: %s", average)
			if usageOld(at, now) || usage.Observation != nil && usage.Observation.Delivery == constants.UsageDeliveryCacheReplay {
				label = l10n.Sprintf("saved window avg: %s", average)
			}
		}
	}
	return " " + dim("["+label+"]", color)
}

func listingWindowAverage(w usagelimit.Window, at, now time.Time) string {
	_, minutes := claudeQuotaPeriod(w.ID)
	if w.Minutes != minutes || minutes == 0 || !usagelimit.ValidPercent(w.UsedPercent) || w.UsedPercent <= 0 || w.UsedPercent >= 100 || !w.ResetsAt.After(now) {
		return ""
	}
	start := w.ResetsAt.Add(-time.Duration(minutes) * time.Minute)
	elapsed := at.Sub(start)
	if elapsed <= 0 {
		return ""
	}
	toLimit := float64(elapsed) * (100 - w.UsedPercent) / w.UsedPercent
	if toLimit >= float64(w.ResetsAt.Sub(at)) {
		return l10n.Sprintf("reset first")
	}
	return listingLimitTime(at.Add(time.Duration(toLimit)).Sub(now))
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
		owner, generation := toolAccount{item.Tool, item.Account}, accountGeneration(item.capturedAt)
		bound := responseAt.Add(time.Nanosecond)
		allows, resetTolerance := quotaHistorySample.canSeed, time.Duration(0)
		if item.Tool == constants.ToolClaude && slices.ContainsFunc(history, func(s quotaHistorySample) bool {
			return s.AccountGeneration == generation && s.At.Equal(responseAt) && s.ClaudeSource == constants.QuotaHistoryClaudeManaged &&
				s.Window.ID == w.ID && s.Window.Minutes == w.Minutes && s.Window.ResetsAt.Equal(w.ResetsAt) && s.Window.UsedPercent == w.UsedPercent
		}) {
			// These endpoints are for a human historical estimate. They never
			// seed the live watch or cross from the saved-token source.
			allows = func(s quotaHistorySample) bool { return s.ClaudeSource == constants.QuotaHistoryClaudeManaged }
			resetTolerance = time.Second
		}
		points := comparableQuotaSamples(history, owner, generation, key, w.ResetsAt, bound, cutoff, allows, resetTolerance)
		if len(points) == 0 {
			continue
		}
		last := points[len(points)-1]
		if !last.At.Equal(responseAt) || last.Window.UsedPercent != w.UsedPercent {
			continue
		}
		var forecast usagelimit.Forecast
		if resetTolerance != 0 {
			forecast = historicalQuotaForecast(item.Tool, points)
		} else {
			forecast = usagelimit.Estimate(points, responseAt)
			forecast.Trend = quotaForecastTrend(points)
		}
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
	case constants.ForecastFlat:
		return l10n.Sprintf("usage steady")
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
	return listingLimitTime(remaining)
}

func listingLimitTime(remaining time.Duration) string {
	if remaining <= 0 {
		return ""
	}
	eta := usagelimit.CompactDuration(remaining)
	if remaining < time.Minute {
		eta = "<1m"
	}
	return l10n.Sprintf("about %s to limit", eta)
}
