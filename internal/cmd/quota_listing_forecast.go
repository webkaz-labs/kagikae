package cmd

import (
	"slices"
	"strings"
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
	resetAt     time.Time
	usedPercent float64
}

type listingForecastEstimate struct {
	forecast   usagelimit.Forecast
	responseAt time.Time
	saved      bool
}

type listingForecasts map[listingForecastWindow]listingForecastEstimate

const (
	quotaPaceETA      = "!"
	quotaPaceReset    = "R"
	quotaPaceSteady   = "="
	quotaPaceWaiting  = "?"
	quotaPaceAverage  = "a"
	quotaPacePrevious = "p"
)

type listingPace struct {
	mark              string
	average, previous bool
}

func (p listingPace) cell(legend map[string]bool, color bool) string {
	if p.mark == "" {
		return ""
	}
	symbol := p.mark[:1]
	legend[symbol] = true
	mark := dim(p.mark, color)
	if symbol == quotaPaceETA {
		mark = paint(constants.StatusError, p.mark, color)
	}
	var qualifiers string
	if p.average {
		legend[quotaPaceAverage] = true
		qualifiers += quotaPaceAverage
	}
	if p.previous {
		legend[quotaPacePrevious] = true
		qualifiers += quotaPacePrevious
	}
	if qualifiers == "" {
		return mark
	}
	return mark + " " + dim(qualifiers, color)
}

func printListingPaceLegend(legend map[string]bool, color bool) {
	entries := []struct{ mark, meaning string }{
		{quotaPaceETA, l10n.Sprintf("limit before reset")},
		{quotaPaceReset, l10n.Sprintf("reset first")},
		{quotaPaceSteady, l10n.Sprintf("usage steady")},
		{quotaPaceWaiting, l10n.Sprintf("awaiting pace")},
		{quotaPaceAverage, l10n.Sprintf("window average")},
		{quotaPacePrevious, l10n.Sprintf("previous observation")},
	}
	var labels []string
	for _, entry := range entries {
		if legend[entry.mark] {
			labels = append(labels, entry.mark+" "+entry.meaning)
		}
	}
	title := l10n.Sprintf("Forecast:")
	printStackedCell(title, strings.Join(labels, " / "), color, displayWidth(title), terminalColumns())
}

func (estimates listingForecasts) pace(part usagelimit.Part, now time.Time) listingPace {
	key := listingForecastWindow{quotaWindowKey{part.ID, part.Minutes}, part.ResetsAt.UTC(), part.UsedPercent}
	estimate, ok := estimates[key]
	if !ok || now.Before(estimate.responseAt) || now.Sub(estimate.responseAt) >= usagelimit.ForecastMaxAge || !estimate.forecast.ResetsAt.After(now) {
		return listingPace{}
	}
	return listingPace{
		mark:     listingForecastMark(estimate.forecast, now),
		previous: estimate.saved || usageOld(estimate.responseAt, now),
	}
}

// A single attributed reading can describe the average since the window
// opened. Keep this weaker estimate on the human listing.
func listingAveragePace(part usagelimit.Part, observedAt, now time.Time, previous bool) listingPace {
	if part.ID != constants.UsageWindowFiveHour && part.ID != constants.UsageWindowSevenDay || part.UsedPercent >= 100 ||
		!part.ResetsAt.IsZero() && !part.ResetsAt.After(now) {
		return listingPace{}
	}
	if !observedAt.IsZero() && !observedAt.After(now) && now.Sub(observedAt) < usagelimit.ForecastMaxAge {
		if mark := listingWindowAverage(part, observedAt, now); mark != "" {
			return listingPace{mark, true, previous || usageOld(observedAt, now)}
		}
	}
	return listingPace{mark: quotaPaceWaiting}
}

func listingWindowAverage(p usagelimit.Part, at, now time.Time) string {
	_, minutes := claudeQuotaPeriod(p.ID)
	if p.Minutes != minutes || minutes == 0 || !usagelimit.ValidPercent(p.UsedPercent) || p.UsedPercent <= 0 || p.UsedPercent >= 100 || !p.ResetsAt.After(now) {
		return ""
	}
	start := p.ResetsAt.Add(-time.Duration(minutes) * time.Minute)
	elapsed := at.Sub(start)
	if elapsed <= 0 {
		return ""
	}
	toLimit := float64(elapsed) * (100 - p.UsedPercent) / p.UsedPercent
	if toLimit >= float64(p.ResetsAt.Sub(at)) {
		return quotaPaceReset
	}
	return listingLimitMark(at.Add(time.Duration(toLimit)).Sub(now))
}

func canProjectListingForecast(item accountItem) bool {
	u := item.Usage
	return u != nil && u.Observation != nil && (item.Tool == constants.ToolClaude || item.Tool == constants.ToolCodex) &&
		(u.Observation.Delivery == constants.UsageDeliveryRemoteResponse || u.cacheOrigin == constants.UsageOriginRemote)
}

func projectListingQuotaForecasts(items []accountItem, cache usageCache, history []quotaHistorySample, now time.Time) {
	byAccount := make(map[toolAccount][]quotaHistorySample)
	for _, sample := range history {
		key := toolAccount{string(sample.Tool), sample.Account}
		byAccount[key] = append(byAccount[key], sample)
	}
	for i := range items {
		item := &items[i]
		if !canProjectListingForecast(*item) {
			continue
		}
		key := toolAccount{string(item.Tool), item.Account}
		entry, _ := cache.byAccount(key.tool, key.account)
		if key.tool == constants.ToolCodex && item.Usage.appServerReading() {
			if receipt, ok := cache.managedCodex[key.account]; ok &&
				(!entry.codexBackedOff(item.capturedAt, now) || entry.ProbedAt.Before(receipt.ReceivedAt)) {
				item.forecasts = listingAppServerForecasts(*item, receipt, byAccount[key], now)
			}
			continue
		}
		item.forecasts = listingWindowForecasts(*item, entry, byAccount[key], now)
	}
}

// appServerReading reports a Codex App Server response, received in this
// listing or replayed from its stored receipt.
func (u *usageJSON) appServerReading() bool {
	return u != nil && (u.Source == constants.UsageSourceAppServer || u.managedCodexReplay)
}

// listingAppServerForecasts matches a displayed App Server response with its
// stored receipt and the App Server samples a watch recorded for it.
func listingAppServerForecasts(item accountItem, receipt managedCodexReceipt, history []quotaHistorySample, now time.Time) listingForecasts {
	u, responseAt := item.Usage, receipt.ReceivedAt
	if u.Observation == nil || item.capturedAt.IsZero() || !receipt.valid(item.capturedAt, now) ||
		now.Sub(responseAt) >= usagelimit.ForecastMaxAge || !u.readingAt().Equal(responseAt) {
		return nil
	}
	saved := u.managedCodexReplay
	if saved {
		if u.Observation.Delivery != constants.UsageDeliveryCacheReplay || u.cacheOrigin != constants.UsageOriginRemote {
			return nil
		}
	} else if u.Observation.Delivery != constants.UsageDeliveryRemoteResponse {
		return nil
	}
	// A listing can receive a verified response between watch samples. Add the
	// receipt as an endpoint for this estimate without writing to watch history.
	const source = constants.QuotaHistoryCodexAppServer
	if !slices.ContainsFunc(history, func(sample quotaHistorySample) bool {
		return sample.CodexSource == source && sample.At.Equal(responseAt)
	}) {
		history = slices.Clone(history)
		for _, window := range receipt.Windows {
			history = append(history, quotaHistorySample{
				Tool: constants.Must[constants.QuotaTool](string(item.Tool)), Account: item.Account, AccountGeneration: accountGeneration(item.capturedAt), CodexSource: source,
				Sample: usagelimit.Sample{At: responseAt, Window: window},
			})
		}
	}
	return listingHistoryForecasts(item, receipt.Windows, history, responseAt, item.capturedAt.Add(-time.Nanosecond), source, saved, now)
}

func listingWindowForecasts(item accountItem, entry usageEntry, history []quotaHistorySample, now time.Time) listingForecasts {
	u, responseAt := item.Usage, entry.ResponseAt
	if u == nil || u.Observation == nil || (item.Tool != constants.ToolClaude && item.Tool != constants.ToolCodex) || u.appServerReading() ||
		entry.Origin != constants.UsageOriginRemote || item.capturedAt.IsZero() || !entry.CapturedAt.Equal(item.capturedAt) ||
		entry.ObservedAt.Before(item.capturedAt) || responseAt.Before(entry.ObservedAt) ||
		entry.SnapshotAt.Before(responseAt) || entry.SnapshotAt.After(now) ||
		now.Sub(responseAt) >= usagelimit.ForecastMaxAge || entry.ProbedAt != nil && !entry.ProbedAt.Before(responseAt) ||
		item.Tool == constants.ToolClaude && !verifiedClaudeReceipt(entry, now) {
		return nil
	}
	saved := u.Observation.Delivery == constants.UsageDeliveryCacheReplay
	at := u.readingAt()
	if saved {
		if u.cacheOrigin != constants.UsageOriginRemote ||
			(!at.Equal(entry.ObservedAt) && !at.Equal(responseAt)) {
			return nil
		}
	} else if u.Observation.Delivery != constants.UsageDeliveryRemoteResponse ||
		u.Observation.TimeBasis != constants.UsageTimeBasisClientResponse || !at.Equal(responseAt) {
		return nil
	}

	return listingHistoryForecasts(item, entry.Windows, history, responseAt, entry.claudeHistoryCutoff(item.capturedAt), "", saved, now)
}

// listingHistoryForecasts estimates each displayed window from the history
// that ends at the recorded response. App Server responses use only App Server
// samples and GET responses only GET samples.
func listingHistoryForecasts(item accountItem, recordedWindows []usagelimit.Window, history []quotaHistorySample, responseAt, cutoff time.Time, codexSource constants.QuotaHistoryCodexSource, saved bool, now time.Time) listingForecasts {
	u := item.Usage
	codexAllows := quotaHistorySample.canSeed
	if codexSource == constants.QuotaHistoryCodexAppServer {
		codexAllows = quotaHistorySample.canSeedCodexAppServer
	}
	estimates := listingForecasts{}
	for _, w := range usagelimit.Normalize(u.Windows) {
		if (w.ID != constants.UsageWindowFiveHour && w.ID != constants.UsageWindowSevenDay) ||
			!w.ResetsAt.After(now) || w.UsedPercent >= 100 || !u.windowRecordedAt[w.ID].IsZero() ||
			slices.ContainsFunc(u.Conflicts, func(c usagelimit.WindowConflict) bool { return c.ID == w.ID && c.ResetsAt.After(now) }) ||
			!slices.ContainsFunc(recordedWindows, func(recorded usagelimit.Window) bool {
				return recorded.ID == w.ID && recorded.Minutes == w.Minutes &&
					recorded.ResetsAt.Equal(w.ResetsAt) && recorded.UsedPercent == w.UsedPercent
			}) {
			continue
		}
		key := quotaWindowKey{w.ID, w.Minutes}
		owner, generation := toolAccount{string(item.Tool), item.Account}, accountGeneration(item.capturedAt)
		bound := responseAt.Add(time.Nanosecond)
		allows, resetTolerance, lineage := codexAllows, time.Duration(0), item.quotaLineage
		if item.Tool == constants.ToolClaude && slices.ContainsFunc(history, func(s quotaHistorySample) bool {
			return s.AccountGeneration == generation && s.At.Equal(responseAt) && s.ClaudeSource == constants.QuotaHistoryClaudeManaged &&
				s.Window.ID == w.ID && s.Window.Minutes == w.Minutes && s.Window.ResetsAt.Equal(w.ResetsAt) && s.Window.UsedPercent == w.UsedPercent
		}) {
			// These endpoints are for a human historical estimate. They never
			// seed the live watch or cross from the saved-token source.
			allows = func(s quotaHistorySample) bool { return s.ClaudeSource == constants.QuotaHistoryClaudeManaged }
			resetTolerance, lineage = usagelimit.ResetTolerance, nil
		}
		// A chain starts no earlier than the oldest capture it may use; lineage
		// spans bound each earlier generation's samples.
		floor := item.capturedAt
		if lineage != nil {
			floor = lineage.earliest()
		}
		windowCutoff := cutoff
		if captureCutoff := floor.Add(-time.Nanosecond); windowCutoff.Before(captureCutoff) {
			windowCutoff = captureCutoff
		}
		points := comparableQuotaSamples(history, owner, generation, lineage, key, w.ResetsAt, bound, windowCutoff, codexSource, allows, resetTolerance)
		if len(points) == 0 {
			continue
		}
		last := points[len(points)-1]
		if !last.At.Equal(responseAt) || last.Window.UsedPercent != w.UsedPercent {
			continue
		}
		var forecast usagelimit.Forecast
		if resetTolerance != 0 {
			forecast = historicalQuotaForecast(string(item.Tool), points)
		} else {
			forecast = usagelimit.Estimate(points, responseAt)
			forecast.Trend = quotaForecastTrend(points)
		}
		if listingForecastMark(forecast, now) != "" {
			estimates[listingForecastWindow{key, w.ResetsAt.UTC(), w.UsedPercent}] = listingForecastEstimate{forecast, responseAt, saved}
		}
	}
	return estimates
}

func listingForecastMark(f usagelimit.Forecast, now time.Time) string {
	var remaining time.Duration
	switch f.State {
	case constants.ForecastResetFirst:
		return quotaPaceReset
	case constants.ForecastFlat:
		return quotaPaceSteady
	case constants.ForecastNumeric:
		remaining = f.RemainingAt(now)
	default:
		rough := f.RoughEstimate()
		if rough.ResetAt.After(now) {
			if rough.LimitAt.IsZero() {
				return quotaPaceReset
			}
			remaining = rough.LimitAt.Sub(now)
		}
	}
	return listingLimitMark(remaining)
}

func listingLimitMark(remaining time.Duration) string {
	if remaining <= 0 {
		return ""
	}
	eta := usagelimit.CompactDuration(remaining)
	if remaining < time.Minute {
		eta = "<1m"
	}
	return quotaPaceETA + eta
}
