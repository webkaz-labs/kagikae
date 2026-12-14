package cmd

import (
	"context"
	"slices"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

type quotaHistoryOwner struct {
	toolAccount
	generation string
}

type quotaPreviousPeriod struct {
	Window     usagelimit.Window `json:"window"`
	ObservedAt time.Time         `json:"observed_at"`
	// Supersedes names the delivery of a current window this newer saved
	// provider observation replaces for display. Only the projection sets it.
	Supersedes constants.UsageDelivery `json:"supersedes,omitempty"`
}

type claudePreviousReceipt struct {
	quotaPreviousPeriod
	CapturedAt time.Time `json:"captured_at"`
}

type claudeHistoryCutoff struct {
	CapturedAt       time.Time `json:"captured_at"`
	ObservedAt       time.Time `json:"observed_at"`
	LatestResponseAt time.Time `json:"latest_response_at,omitzero"`
}

func (entry usageEntry) claudeHistoryCutoff(capturedAt time.Time) time.Time {
	cutoff := entry.ClaudeHistoryCutoff
	if entry.Tool == constants.ToolClaude && cutoff != nil && !capturedAt.IsZero() &&
		cutoff.CapturedAt.Equal(capturedAt) && !cutoff.ObservedAt.Before(capturedAt) {
		return cutoff.ObservedAt
	}
	return time.Time{}
}

func (entry usageEntry) claudeAcquisitionFrontier(capturedAt time.Time) time.Time {
	frontier := entry.claudeHistoryCutoff(capturedAt)
	if !frontier.IsZero() && entry.ClaudeHistoryCutoff.LatestResponseAt.After(frontier) {
		frontier = entry.ClaudeHistoryCutoff.LatestResponseAt
	}
	if entry.CapturedAt.Equal(capturedAt) && verifiedClaudeReceipt(entry, entry.SnapshotAt) && entry.ResponseAt.After(frontier) {
		frontier = entry.ResponseAt
	}
	add := func(p *claudePreviousReceipt) {
		if p == nil || !p.CapturedAt.Equal(capturedAt) || !p.ObservedAt.After(frontier) {
			return
		}
		validationAt := p.ObservedAt
		if entry.SnapshotAt.After(validationAt) {
			validationAt = entry.SnapshotAt
		}
		if entry.validClaudePreviousReceipt(p, validationAt) {
			frontier = p.ObservedAt
		}
	}
	add(entry.ClaudePreviousPeriod)
	for i := range entry.ClaudePreviousPeriods {
		add(&entry.ClaudePreviousPeriods[i])
	}
	return frontier
}

func claudeQuotaPeriod(id string) (slot, minutes int) {
	minutes = int(usagelimit.Window{ID: id}.Length() / time.Minute)
	if id == constants.UsageWindowSevenDay {
		slot = 1
	}
	return slot, minutes
}

func (p *quotaPreviousPeriod) usableAt(now time.Time) bool {
	return p != nil && !p.ObservedAt.IsZero() && !p.ObservedAt.After(now) && now.Sub(p.ObservedAt) < quotaHistoryRetention
}

func (entry usageEntry) validClaudePreviousReceipt(p *claudePreviousReceipt, now time.Time) bool {
	if entry.Tool != constants.ToolClaude || p == nil || p.CapturedAt.IsZero() ||
		p.ObservedAt.Before(p.CapturedAt) || !p.usableAt(now) {
		return false
	}
	if entry.Origin == constants.UsageOriginRemote &&
		(!verifiedClaudeReceipt(entry, now) || !p.CapturedAt.Equal(entry.CapturedAt) || p.ObservedAt.After(entry.ResponseAt)) {
		return false
	}
	_, minutes := claudeQuotaPeriod(p.Window.ID)
	return minutes != 0 && p.Window.Minutes == minutes && usagelimit.ValidPercent(p.Window.UsedPercent) && !p.Window.ResetsAt.IsZero()
}

func (entry usageEntry) previousClaudePeriods(capturedAt, now time.Time) (periods [2]quotaPreviousPeriod) {
	add := func(p *claudePreviousReceipt) {
		if entry.validClaudePreviousReceipt(p, now) && p.CapturedAt.Equal(capturedAt) {
			slot, _ := claudeQuotaPeriod(p.Window.ID)
			if !p.ObservedAt.Before(periods[slot].ObservedAt) {
				periods[slot] = p.quotaPreviousPeriod
			}
		}
	}
	add(entry.ClaudePreviousPeriod)
	for i := range entry.ClaudePreviousPeriods {
		add(&entry.ClaudePreviousPeriods[i])
	}
	return periods
}

func (cache *usageCache) previousClaudePeriods(acc account.Account, now time.Time) [2]quotaPreviousPeriod {
	if acc.Tool != constants.ToolClaude || !canonicalClaudeQuotaCapture(acc) {
		return [2]quotaPreviousPeriod{}
	}
	entry, _ := cache.byAccount(acc.Tool, acc.Name)
	periods := entry.previousClaudePeriods(acc.CapturedAt, now)
	for _, window := range entry.Windows {
		if window.ResetsAt.After(now) {
			continue
		}
		slot, minutes := claudeQuotaPeriod(window.ID)
		receipt := claudePreviousReceipt{
			quotaPreviousPeriod: quotaPreviousPeriod{Window: window, ObservedAt: entry.ResponseAt},
			CapturedAt:          acc.CapturedAt,
		}
		if minutes != 0 && entry.Origin == constants.UsageOriginRemote && entry.validClaudePreviousReceipt(&receipt, now) &&
			!receipt.ObservedAt.Before(periods[slot].ObservedAt) {
			periods[slot] = receipt.quotaPreviousPeriod
		}
	}
	return periods
}

func (entry *usageEntry) recordClaudePreviousPeriods(prior usageEntry, received []usagelimit.Window) {
	now := entry.ResponseAt
	if !verifiedClaudeReceipt(*entry, entry.SnapshotAt) {
		return
	}
	if len(entry.Windows) == 0 {
		entry.ClaudeHistoryCutoff = &claudeHistoryCutoff{CapturedAt: entry.CapturedAt, ObservedAt: now}
	} else if cutoff := prior.claudeHistoryCutoff(entry.CapturedAt); !cutoff.IsZero() {
		entry.ClaudeHistoryCutoff = &claudeHistoryCutoff{
			CapturedAt: entry.CapturedAt, ObservedAt: cutoff, LatestResponseAt: now,
		}
	}
	periods := prior.previousClaudePeriods(entry.CapturedAt, now)
	if entry.CapturedAt.Equal(prior.CapturedAt) && verifiedClaudeReceipt(prior, now) && now.After(prior.ResponseAt) {
		for _, w := range prior.Windows {
			slot, minutes := claudeQuotaPeriod(w.ID)
			if minutes != 0 && w.Minutes == minutes && usagelimit.ValidPercent(w.UsedPercent) &&
				!w.ResetsAt.IsZero() &&
				now.Sub(prior.ResponseAt) < quotaHistoryRetention {
				periods[slot] = quotaPreviousPeriod{Window: w, ObservedAt: prior.ResponseAt}
			}
		}
	}
	for _, w := range received {
		slot, minutes := claudeQuotaPeriod(w.ID)
		if minutes == 0 {
			continue
		}
		periods[slot] = quotaPreviousPeriod{}
		if !w.ResetsAt.IsZero() && !w.ResetsAt.After(now) {
			periods[slot] = quotaPreviousPeriod{Window: w, ObservedAt: now}
		}
	}
	entry.setClaudePreviousPeriods(periods, entry.CapturedAt)
}

func (entry *usageEntry) setClaudePreviousPeriods(periods [2]quotaPreviousPeriod, capturedAt time.Time) {
	var receipts []claudePreviousReceipt
	for _, period := range periods {
		if !period.ObservedAt.IsZero() {
			receipts = append(receipts, claudePreviousReceipt{quotaPreviousPeriod: period, CapturedAt: capturedAt})
		}
	}
	entry.ClaudePreviousPeriod, entry.ClaudePreviousPeriods = nil, nil
	if len(receipts) == 1 {
		entry.ClaudePreviousPeriod = &receipts[0]
	} else {
		entry.ClaudePreviousPeriods = receipts
	}
}

// projectClaudeConfigReceipt reconciles a verified provider receipt with the
// account-owned config reading, keeping each complementary window's timestamp.
func (entry usageEntry) projectClaudeConfigReceipt(acc account.Account, local, provider usageView, observedAt, now time.Time) (usageView, bool) {
	if observedAt.After(entry.ResponseAt) {
		// A newer config reading follows the early-reset rules against the
		// receipt (PRODUCT.md § Early provider resets); a rejected window
		// leaves the receipt in place.
		kept, early, rejected := claudeEarlyResets(local.Windows, nil, observedAt, entry.Windows, entry.ResponseAt, now)
		if len(kept) != len(local.Windows) {
			local.displayWindows = withoutWindowIDs(local.displayWindows, droppedWindowIDs(local.Windows, kept))
			local.Windows, local.claudeDisplay = kept, nil
		}
		local.Conflicts = append(slices.Clone(local.Conflicts), early...)
		if len(rejected) == 0 {
			return local, len(early) != 0 // keep the receipt the unconfirmed reset is compared with
		}
		provider.ObservedAt = entry.ResponseAt
		return rejectedEarlyResetView(provider, local, rejected, true, entry.ResponseAt, now), true
	}
	beforeCapture := observedAt.Before(acc.CapturedAt)
	previous := entry.previousClaudePeriods(acc.CapturedAt, now)
	hidesReset := func(window usagelimit.Window) bool {
		slot, minutes := claudeQuotaPeriod(window.ID)
		return minutes != 0 && !previous[slot].ObservedAt.IsZero() &&
			!previous[slot].ObservedAt.Before(observedAt) && !previous[slot].Window.ResetsAt.After(previous[slot].ObservedAt)
	}
	resetSuperseded := slices.ContainsFunc(local.Windows, hidesReset)
	switch {
	case beforeCapture:
		local = usageView{}
	case resetSuperseded:
		local.Windows = slices.DeleteFunc(slices.Clone(local.Windows), hidesReset)
	}

	if provider.empty() {
		return local.withoutClaudeProviderReplay(), beforeCapture || resetSuperseded
	}
	provider.ObservedAt = entry.ResponseAt
	if provider.Delivery == constants.UsageDeliveryCacheReplay {
		provider.claudeReplay = currentClaudeReplay
	}
	for _, window := range local.Windows {
		if slot, minutes := claudeQuotaPeriod(window.ID); minutes != 0 &&
			!previous[slot].ObservedAt.Equal(entry.ResponseAt) &&
			!slices.ContainsFunc(entry.Windows, func(w usagelimit.Window) bool { return w.ID == window.ID }) {
			provider.statuslineFallback = &statuslineFallback{Window: window, ObservedAt: observedAt, currentOnly: true}
			break
		}
	}
	local.claudeDisplay = &claudeQuotaDisplay{reading: provider, replay: true}
	return local, true
}

func (cache *usageCache) keepClaudeProviderSiblings(acc account.Account, provider usageEntry, now time.Time) {
	for i := range cache.Entries {
		local := &cache.Entries[i]
		if local.Tool != acc.Tool || local.Account != acc.Name || local.Origin != constants.UsageOriginLocal {
			continue
		}
		periods := local.previousClaudePeriods(acc.CapturedAt, now)
		for _, window := range provider.Windows {
			if slices.ContainsFunc(local.Windows, func(w usagelimit.Window) bool {
				if w.ID != window.ID {
					return false
				}
				sameReset := matchesStatuslineReset(window, w.ID, w.ResetsAt)
				if sameReset && !w.ResetsAt.After(now) && !window.ResetsAt.After(now) {
					return false
				}
				return w.ResetsAt.IsZero() || w.ResetsAt.After(now) || sameReset ||
					!w.ResetsAt.Before(provider.ResponseAt) || !w.ResetsAt.Before(window.ResetsAt)
			}) {
				continue
			}
			receipt := claudePreviousReceipt{
				quotaPreviousPeriod: quotaPreviousPeriod{Window: window, ObservedAt: provider.ResponseAt},
				CapturedAt:          acc.CapturedAt,
			}
			slot, _ := claudeQuotaPeriod(window.ID)
			if provider.validClaudePreviousReceipt(&receipt, now) && !receipt.ObservedAt.Before(periods[slot].ObservedAt) {
				periods[slot] = receipt.quotaPreviousPeriod
			}
		}
		local.setClaudePreviousPeriods(periods, acc.CapturedAt)
		return
	}
}

func withClaudePreviousPeriods(history, receipts [2]quotaPreviousPeriod, now time.Time) [2]quotaPreviousPeriod {
	for slot, receipt := range receipts {
		if receipt.usableAt(now) && !receipt.ObservedAt.Before(history[slot].ObservedAt) {
			history[slot] = receipt
		}
	}
	return history
}

// Previous periods carry saved provider evidence for display. A newer
// observation of the same window also supersedes an older, later reset.
func previousClaudePeriods(samples []quotaHistorySample, now time.Time) map[quotaHistoryOwner][2]quotaPreviousPeriod {
	result := make(map[quotaHistoryOwner][2]quotaPreviousPeriod)
	for _, point := range samples {
		if point.Tool != constants.ToolClaude || point.AccountGeneration == "" || point.At.After(now) ||
			now.Sub(point.At) >= quotaHistoryRetention {
			continue
		}
		capturedAt, err := time.Parse(time.RFC3339Nano, point.AccountGeneration)
		if err != nil || capturedAt.IsZero() || point.At.Before(capturedAt) {
			continue
		}
		window := point.Window
		slot, minutes := claudeQuotaPeriod(window.ID)
		if minutes == 0 {
			continue
		}
		window.Minutes = minutes
		key := quotaHistoryOwner{toolAccount{string(point.Tool), point.Account}, point.AccountGeneration}
		periods := result[key]
		if point.At.After(periods[slot].ObservedAt) {
			periods[slot] = quotaPreviousPeriod{Window: window, ObservedAt: point.At.UTC()}
			result[key] = periods
		}
	}
	return result
}

func missingPreviousClaudePeriods(periods [2]quotaPreviousPeriod, statuslineResets []quotaPreviousPeriod, usage *usageJSON, now time.Time, human, reconciled bool) []quotaPreviousPeriod {
	// Only saved provider evidence can supersede a replay, so decide before
	// callbacks fill the copy. Clearing drops a qualifier from stored input.
	var superseding [2]bool
	for slot := range periods {
		periods[slot].Supersedes = ""
		superseding[slot] = usage.supersededClaudeReplay(periods[slot], now)
	}
	for _, statuslineReset := range statuslineResets {
		if !statuslineReset.usableAt(now) || statuslineReset.Window.ResetsAt.After(now) {
			continue
		}
		slot, _ := claudeQuotaPeriod(statuslineReset.Window.ID)
		if periods[slot].ObservedAt.IsZero() {
			periods[slot] = statuslineReset
		}
	}
	usage = usage.withCurrentStatuslineFallback(now)
	var missing []quotaPreviousPeriod
	if !human && reconciled {
		missing = []quotaPreviousPeriod{}
	}
	for slot, period := range periods {
		if superseding[slot] {
			period.Supersedes = constants.UsageDeliveryCacheReplay
			missing = append(missing, period)
			continue
		}
		if !period.usableAt(now) || human && period.Window.ResetsAt.IsZero() {
			continue
		}
		id := period.Window.ID
		if usage != nil && (slices.ContainsFunc(usage.Windows, func(w usagelimit.Window) bool { return w.ID == id }) ||
			slices.ContainsFunc(usage.Conflicts, func(c usagelimit.WindowConflict) bool {
				return c.ID == id && c.ResetsAt.After(now) &&
					(!human || !period.Window.ResetsAt.After(now) || !matchesStatuslineReset(period.Window, id, c.ResetsAt))
			}) ||
			usage.StatuslineFallback != nil && usage.StatuslineFallback.ID == id) {
			continue
		}
		missing = append(missing, period)
	}
	return missing
}

// supersededClaudeReplay reports whether period is a saved provider
// observation strictly newer than the replayed provider window with the same
// id, minutes and exact open reset. Statusline, conflicted and unattributed windows keep
// their current reading.
func (u *usageJSON) supersededClaudeReplay(period quotaPreviousPeriod, now time.Time) bool {
	if u == nil || u.Observation == nil || u.Observation.Delivery != constants.UsageDeliveryCacheReplay || !period.usableAt(now) {
		return false
	}
	replayAt, err := time.Parse(time.RFC3339Nano, u.Observation.ClaudeProviderReceivedAt)
	if err != nil || replayAt.IsZero() || !period.ObservedAt.After(replayAt) {
		return false
	}
	id := period.Window.ID
	_, statuslineWindow := u.windowRecordedAt[id]
	if statuslineWindow || u.StatuslineFallback != nil && u.StatuslineFallback.ID == id ||
		slices.ContainsFunc(u.Conflicts, func(c usagelimit.WindowConflict) bool { return c.ID == id }) {
		return false
	}
	return slices.ContainsFunc(u.Windows, func(w usagelimit.Window) bool {
		return w.ID == id && w.Minutes == period.Window.Minutes && w.ResetsAt.After(now) && w.ResetsAt.Equal(period.Window.ResetsAt)
	})
}

// displayQuotaEvidence returns the text view of current usage, open conflicts
// and previous periods. A previous period that supersedes a replayed window
// takes that window's place.
func displayQuotaEvidence(usage *usageJSON, previous []quotaPreviousPeriod, now time.Time) (*usageJSON, []usagelimit.WindowConflict, []quotaPreviousPeriod) {
	if usage == nil {
		return nil, nil, previous
	}
	if superseded := supersededWindowIDs(previous); len(superseded) != 0 {
		shown := *usage
		shown.Windows = slices.DeleteFunc(slices.Clone(usage.Windows), func(w usagelimit.Window) bool { return superseded[w.ID] })
		usage = &shown
	}
	if len(usage.Conflicts) == 0 || len(previous) == 0 {
		return usage, usage.Conflicts, previous
	}
	previous = slices.Clone(previous)
	conflicts := slices.DeleteFunc(slices.Clone(usage.Conflicts), func(conflict usagelimit.WindowConflict) bool {
		index := slices.IndexFunc(previous, func(period quotaPreviousPeriod) bool {
			return period.usableAt(now) && matchesStatuslineReset(period.Window, conflict.ID, conflict.ResetsAt)
		})
		if index < 0 {
			return false
		}
		window := &previous[index].Window
		if !conflict.ResetsAt.After(now) && conflict.ResetsAt.Before(window.ResetsAt) {
			window.ResetsAt = conflict.ResetsAt
		}
		return true
	})
	return usage, conflicts, previous
}

func supersededWindowIDs(previous []quotaPreviousPeriod) map[string]bool {
	var ids map[string]bool
	for _, p := range previous {
		if p.Supersedes != "" {
			if ids == nil {
				ids = map[string]bool{}
			}
			ids[p.Window.ID] = true
		}
	}
	return ids
}

type accountQuotaHistoryOptions struct {
	generation, trend, listingPace bool
}

func (app *App) projectAccountQuotaHistory(ctx context.Context, items []accountItem, captured []account.Account, usages map[toolAccount]usageView,
	cache usageCache, now time.Time, opts accountQuotaHistoryOptions,
) {
	human, _ := ctx.Value(statuslineLineageKey{}).(bool)
	var projected map[quotaHistoryOwner][]usagelimit.Forecast
	var previous map[quotaHistoryOwner][2]quotaPreviousPeriod
	historyRead := false
	listingPace := opts.listingPace && human && slices.ContainsFunc(items, canProjectListingForecast)
	if opts.trend || listingPace || slices.ContainsFunc(captured, func(acc account.Account) bool { return acc.Tool == constants.ToolClaude }) {
		if history, err := loadQuotaHistory(app.quotaHistoryFile()); err == nil {
			historyRead = true
			if listingPace && len(history.Samples) != 0 {
				// A probe can fail after the listing selected its reading.
				// Match the evidence against the final persisted receipt.
				finalCache, _ := loadUsageCache(app.Paths.UsageCacheFile())
				if slices.ContainsFunc(items, func(item accountItem) bool {
					return item.Tool == constants.ToolCodex && item.Usage.appServerReading() && canProjectListingForecast(item)
				}) {
					finalCache.managedCodex, _ = app.loadManagedCodexReceipts(ctx)
				}
				projectListingQuotaForecasts(items, finalCache, history.Samples, now)
			}
			history.prune(now, false)
			if opts.trend {
				projected = overviewQuotaHistory(history.Samples, now, capturedQuotaGenerations(captured))
			}
			previous = previousClaudePeriods(history.Samples, now)
		}
	}
	for i, acc := range captured {
		key := quotaHistoryOwner{toolAccount{acc.Tool, acc.Name}, accountGeneration(acc.CapturedAt)}
		items[i].QuotaHistory = projected[key]
		items[i].showQuotaPace = opts.listingPace && human && (acc.Tool == constants.ToolClaude || acc.Tool == constants.ToolCodex)
		if acc.Tool == constants.ToolClaude && key.generation != "" && !acc.CapturedAt.After(now) {
			periods := withClaudePreviousPeriods(previous[key], cache.previousClaudePeriods(acc, now), now)
			items[i].QuotaPreviousPeriods = missingPreviousClaudePeriods(periods, usages[key.toolAccount].statuslineResets, items[i].Usage, now, human, historyRead)
		}
		if opts.generation || items[i].QuotaPreviousPeriods != nil {
			items[i].QuotaGeneration = key.generation
		}
	}
}

func (r *quotaSnapshot) addPreviousClaudePeriods(samples []quotaHistorySample, human, historyReadable bool) {
	if r.clockReversed {
		return
	}
	previous := previousClaudePeriods(samples, r.ObservedAt)
	for i := range r.Accounts {
		row := &r.Accounts[i]
		if row.Tool != constants.ToolClaude || row.State == constants.QuotaWatchClockReversed || row.State == constants.QuotaCredentialChanged {
			continue
		}
		capturedAt, err := time.Parse(time.RFC3339Nano, row.generation)
		if err != nil || capturedAt.After(r.ObservedAt) {
			continue
		}
		key := quotaHistoryOwner{toolAccount{string(row.Tool), row.Account}, row.generation}
		periods := withClaudePreviousPeriods(previous[key], row.claudePreviousPeriods, r.ObservedAt)
		row.QuotaPreviousPeriods = missingPreviousClaudePeriods(periods, row.statuslineResets, row.Usage, r.ObservedAt, human, historyReadable)
		if row.QuotaPreviousPeriods != nil {
			row.QuotaGeneration = row.generation
		}
	}
}

// capturedQuotaGenerations maps each captured account to its quota generations,
// the input of overviewQuotaHistory's lineage.
func capturedQuotaGenerations(captured []account.Account) map[toolAccount]quotaGenerations {
	lineage := make(map[toolAccount]quotaGenerations, len(captured))
	for _, acc := range captured {
		lineage[toolAccount{acc.Tool, acc.Name}] = accountQuotaGenerations(acc)
	}
	return lineage
}

// overviewQuotaHistory projects each registration's trend. With lineage, a
// sample of an earlier generation of the same registration, observed within its
// span (quotaGenerations.within), joins the current generation's series, so a
// verified same-account capture does not cut the chart.
func overviewQuotaHistory(samples []quotaHistorySample, now time.Time, lineage map[toolAccount]quotaGenerations) map[quotaHistoryOwner][]usagelimit.Forecast {
	grouped := map[quotaHistoryOwner]map[quotaWindowKey][]quotaHistorySample{}
	for _, point := range samples {
		w := point.Window
		if point.AccountGeneration == "" || point.At.After(now) || now.Sub(point.At) > quotaHistoryRetention ||
			(w.ID != constants.UsageWindowFiveHour && w.ID != constants.UsageWindowSevenDay) {
			continue
		}
		if w.Minutes == 0 {
			w.Minutes = int(w.Length() / time.Minute)
			point.Window = w
		}
		label := toolAccount{string(point.Tool), point.Account}
		owner := quotaHistoryOwner{label, point.AccountGeneration}
		if generations := lineage[label]; generations.within(point) {
			owner.generation = accountGeneration(generations.current())
		}
		if grouped[owner] == nil {
			grouped[owner] = map[quotaWindowKey][]quotaHistorySample{}
		}
		key := quotaWindowKey{w.ID, w.Minutes}
		grouped[owner][key] = append(grouped[owner][key], point)
	}
	projected := make(map[quotaHistoryOwner][]usagelimit.Forecast, len(grouped))
	for owner, windows := range grouped {
		for _, records := range windows {
			projected[owner] = append(projected[owner], historicalQuotaForecast(owner.tool, latestCodexSourceRun(records)))
		}
		slices.SortFunc(projected[owner], func(a, b usagelimit.Forecast) int {
			return a.Minutes - b.Minutes
		})
	}
	return projected
}

// latestCodexSourceRun keeps the newest consecutive records from one Codex
// route, so a historical slope never joins a GET and an App Server response.
func latestCodexSourceRun(records []quotaHistorySample) []usagelimit.Sample {
	slices.SortStableFunc(records, func(a, b quotaHistorySample) int { return a.At.Compare(b.At) })
	start := len(records) - 1
	for start > 0 && (records[start-1].Tool != constants.ToolCodex || records[start-1].CodexSource == records[start].CodexSource) {
		start--
	}
	points := make([]usagelimit.Sample, 0, len(records)-start)
	for _, record := range records[start:] {
		points = append(points, record.Sample)
	}
	return points
}

func historicalQuotaForecast(tool string, points []usagelimit.Sample) usagelimit.Forecast {
	slices.SortFunc(points, func(a, b usagelimit.Sample) int { return a.At.Compare(b.At) })
	last := points[len(points)-1]
	start := len(points) - 1
	var tolerance time.Duration
	if tool == constants.ToolClaude {
		tolerance = usagelimit.ResetTolerance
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
	if rough := forecast.RoughEstimate(); !rough.ResetAt.IsZero() {
		forecast.Rough = &rough
	}
	return forecast
}

func (r *quotaSnapshot) addOverviewHistory(samples []quotaHistorySample) {
	lineage := make(map[toolAccount]quotaGenerations, len(r.Accounts))
	for _, row := range r.Accounts {
		lineage[toolAccount{string(row.Tool), row.Account}] = row.lineage
	}
	projected := overviewQuotaHistory(samples, r.ObservedAt, lineage)
	for i := range r.Accounts {
		row := &r.Accounts[i]
		row.QuotaGeneration = row.generation
		row.QuotaHistory = projected[quotaHistoryOwner{toolAccount{string(row.Tool), row.Account}, row.generation}]
	}
}
