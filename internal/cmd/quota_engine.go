package cmd

import (
	"context"
	"net/http"
	"os"
	"slices"
	"sort"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/secret"
	"github.com/webkaz-labs/kagikae/internal/state"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

type quotaSnapshot struct {
	SchemaVersion     int                     `json:"schema_version"`
	Phase             string                  `json:"phase,omitempty"`
	RefreshProjection bool                    `json:"refresh_projection,omitempty"`
	Event             string                  `json:"event"`
	ObservedAt        time.Time               `json:"observed_at"`
	Accounts          []quotaAccount          `json:"accounts"`
	SharedClaudeUsage *usageJSON              `json:"shared_claude_usage,omitempty"`
	SelectionState    string                  `json:"selection_state"`
	GlobalIsolated    *[]globalIsolatedStatus `json:"global_isolated,omitempty"`

	cacheUnreadable      bool
	managedFallback      map[toolAccount]managedCodexReceipt
	managedCodexReceipts map[string]managedCodexReceipt
}

type quotaAccount struct {
	Tool                   string                  `json:"tool"`
	Account                string                  `json:"account"`
	Active                 *bool                   `json:"active,omitempty"`
	Credential             string                  `json:"credential,omitempty"`
	ReloginBy              string                  `json:"relogin_by,omitempty"`
	SharedLoginObservation *claudeLoginObservation `json:"shared_config_login_observation,omitempty"`
	SharedConfigLoginAt    time.Time               `json:"shared_config_login_at,omitzero"`
	State                  string                  `json:"state"`
	UnavailableReason      string                  `json:"unavailable_reason,omitempty"`
	RequestAuthentication  string                  `json:"request_authentication,omitempty"`
	ManagedLogin           string                  `json:"managed_login,omitempty"`
	LiveFileStatus         string                  `json:"live_file_status,omitempty"`
	SampledSnapshotAt      string                  `json:"sampled_snapshot_at,omitempty"`
	Usage                  *usageJSON              `json:"usage,omitempty"`
	Forecasts              []usagelimit.Forecast   `json:"forecasts"`
	QuotaHistory           []usagelimit.Forecast   `json:"quota_history,omitempty"`
	QuotaGeneration        string                  `json:"quota_generation,omitempty"`

	generation            string
	managedQuotaDue       bool
	managedQuotaAttempted bool
	liveFileFailure       quotaLiveFileFailure
	liveFileSampledAt     time.Time
}

type quotaLiveFileFailure string

const (
	quotaLiveFileNotSelected quotaLiveFileFailure = constants.QuotaLiveFileNotSelected
	quotaLiveFileUnverified  quotaLiveFileFailure = constants.QuotaLiveFileUnverified
)

// quotaRequestScope retains only the request fields needed for continuity.
// It must never be serialized, hashed, logged, or persisted.
type (
	quotaRequestScope struct{ endpoint, authorization, accountHeader string }
	quotaWindowKey    struct {
		id      string
		minutes int
	}
)

type quotaSeries struct {
	scope           quotaRequestScope
	generation      string
	live            bool
	seedHistory     bool
	firstResponseAt time.Time
	windows         map[quotaWindowKey][]usagelimit.Sample
}
type quotaProbe struct {
	prober               adapter.UsageProber
	saved                *http.Request
	readLive             func(createLock bool) (req *http.Request, checkResponse func([]byte) bool, resolvedAt time.Time, attempted bool)
	liveFileFailure      quotaLiveFileFailure
	liveCandidate        bool
	savedChecked         bool
	savedAccessExpiredAt time.Time
}

type quotaCollector struct {
	reportClaudeDeadline  bool
	reportManagedLogin    bool
	managedCodexReadings  map[string]managedCodexQuotaReading
	readLiveQuota         func(context.Context, *state.State, account.Account, bool) ([]byte, bool)
	readManagedCodexQuota func(context.Context, *state.State, account.Account, bool) ([]byte, bool)
	sharedCodexAccount    string
	sharedFullInventory   bool
	selectedCodexFile     bool
	reportForecastTrend   bool
	revokeHistorySeed     func(toolAccount, string) error
	app                   *App
	history               []quotaHistorySample
	canSeed               map[toolAccount]bool
	series                map[toolAccount]*quotaSeries
	attempts              map[toolAccount]time.Time
	lastTick              time.Time
	scheduleFrom          time.Time
	owners                *sharedUsageOwners
	displayOwners         sharedUsageOwners
	retained              map[toolAccount]quotaSampledRow
}

type quotaSampledRow struct {
	live          bool
	scope         quotaRequestScope
	generation    string
	snapshotAt    time.Time
	responseAt    time.Time
	revalidatedAt time.Time
	usage         usageJSON
	forecasts     []usagelimit.Forecast
}

func newQuotaCollector(app *App) *quotaCollector {
	return newQuotaCollectorWithHistory(app, nil)
}

func newQuotaCollectorWithHistory(app *App, history []quotaHistorySample) *quotaCollector {
	canSeed := map[toolAccount]bool{}
	for _, sample := range history {
		canSeed[toolAccount{sample.Tool, sample.Account}] = true
	}
	return &quotaCollector{
		app: app, history: history, canSeed: canSeed,
		series: map[toolAccount]*quotaSeries{}, attempts: map[toolAccount]time.Time{},
	}
}

// tick explicitly probes captured credentials without consulting local usage
// files. Cache replay can delay a request but cannot add a forecast sample.
func (c *quotaCollector) tick(ctx context.Context) (quotaSnapshot, []quotaHistorySample, error) {
	return c.tickWithUsage(ctx, false, nil)
}

func (c *quotaCollector) tickWithUsage(ctx context.Context, includeLocalUsage bool, publishBaseline func(quotaSnapshot) error) (quotaSnapshot, []quotaHistorySample, error) {
	return c.collectUsage(ctx, includeLocalUsage, false, publishBaseline)
}

func (c *quotaCollector) collectUsage(ctx context.Context, includeLocalUsage, gapsOnly bool, publishBaseline func(quotaSnapshot) error) (quotaSnapshot, []quotaHistorySample, error) {
	start := c.app.Now()
	now := start.UTC()
	report, captured, st, err := c.app.quotaInventory(ctx, now)
	if err != nil {
		return report, nil, err
	}
	inventory := captured
	probeAccounts := c.watchAccounts(inventory)
	if !c.sharedFullInventory {
		captured = probeAccounts
	}
	initial := c.lastTick.IsZero()
	clockReversed := false
	reverseClock := func() {
		clockReversed = true
		clear(c.series)
		clear(c.canSeed)
	}
	if !initial && now.Before(c.lastTick) {
		reverseClock()
	}
	c.lastTick = start
	c.scheduleFrom = start
	cache, writable := loadUsageCache(c.app.Paths.UsageCacheFile())
	cache.discardObsoleteProviderReadings(inventory, now)
	report.cacheUnreadable = !writable
	be, backendErr := c.app.secretBackend()
	if backendErr == nil {
		be = secret.Cached(be)
	}
	observationParent := ctx
	if gapsOnly {
		ctx = secret.WithReadAttemptCache(ctx)
	} else {
		ctx = secret.WithReadCache(ctx)
	}
	var credentials map[toolAccount]credentialState
	if backendErr == nil {
		credentials = c.app.credentialStates(ctx, be, probeAccounts)
	}
	// Preserve GET eligibility before the local resolver updates working entries.
	remoteCache := usageCache{Entries: append([]usageEntry(nil), cache.Entries...)}
	fallback := map[toolAccount]usageView{}
	localReset := map[toolAccount]bool{}
	if includeLocalUsage {
		report.Phase = constants.QuotaPhaseComplete
		displayCache := usageCache{Entries: append([]usageEntry(nil), cache.Entries...)}
		fallback, report.SharedClaudeUsage, report.managedFallback = c.projectLocalUsage(ctx, inventory, st, now, &displayCache, &cache)
		for _, working := range cache.Entries {
			key := toolAccount{working.Tool, working.Account}
			if fallback[key].empty() && working.Origin == constants.UsageOriginLocal {
				localReset[key] = true
			}
		}
		for _, entry := range remoteCache.Entries {
			if quotaRemoteCacheCurrent(entry, now) {
				// A current remote record must survive a local display projection,
				// or the next tick would forget why this GET was delayed.
				cache.upsert(entry)
			} else if entry.ProbedAt != nil && !usageOld(*entry.ProbedAt, now) {
				working, found := cache.byAccount(entry.Tool, entry.Account)
				if !found {
					working = usageEntry{Tool: entry.Tool, Account: entry.Account, Origin: constants.UsageOriginRemote, Windows: []usagelimit.Window{}}
				}
				working.ProbedAt = entry.ProbedAt
				cache.upsert(working)
			}
		}
	}
	baselineDue := includeLocalUsage && initial && publishBaseline != nil
	for _, acc := range captured {
		if err := ctx.Err(); err != nil {
			return report, nil, err
		}
		key := toolAccount{acc.Tool, acc.Name}
		row := newQuotaAccount(acc, st, report.SelectionState)
		cred := credentials[key]
		row.Credential, row.ReloginBy = cred.State, stampOrEmpty(cred.ReloginBy)
		if baselineDue && backendErr == nil {
			probe := c.prepareQuotaProbe(ctx, be, acc, st, func() time.Time { return now }, true)
			if quotaProbeScope(probe.saved, acc.Tool) != (quotaRequestScope{}) || probe.liveCandidate {
				row.State = constants.QuotaPending
			}
		}
		if c.sharedCodexAccount != "" && !c.watchesAccount(acc) && fallback[key].Delivery == constants.UsageDeliveryCacheReplay {
			row.State = constants.QuotaCacheReplay
		}
		row.Usage = fallback[key].report()
		if c.managedCodexReadings != nil && acc.Tool == constants.ToolCodex && c.watchesAccount(acc) {
			entry, _ := remoteCache.byAccount(acc.Tool, acc.Name)
			gapCovered := gapsOnly && quotaGapCovered(acc.Tool, fallback[key], entry, now)
			prior := c.managedCodexReadings[acc.Name]
			row.managedQuotaDue = !clockReversed && writable && (!gapCovered || prior.generation != row.generation || prior.lastCheck.IsZero()) &&
				(entry.ProbedAt == nil || usageOld(*entry.ProbedAt, now))
		}
		report.Accounts = append(report.Accounts, row)
	}
	if baselineDue {
		baseline := report
		baseline.Accounts = append([]quotaAccount{}, report.Accounts...)
		baseline.Phase = constants.QuotaPhaseBaseline
		baseline.ObservedAt = c.app.Now().UTC()
		if clockReversed || baseline.ObservedAt.Before(now) {
			baseline.managedFallback = nil
			for i := range baseline.Accounts {
				baseline.Accounts[i].discardFuturePreviousVerified(baseline.ObservedAt)
			}
		}
		if err := ctx.Err(); err != nil {
			return report, nil, err
		}
		if err := publishBaseline(baseline); err != nil {
			return report, nil, err
		}
	}
	if c.managedCodexReadings != nil {
		var managedClockReversed bool
		report.managedCodexReceipts, managedClockReversed = c.observeManagedCodex(observationParent, &report, c.reportManagedLogin && !gapsOnly)
		if managedClockReversed {
			reverseClock()
		}
	}
	managedObservedAt := report.ObservedAt
	present := map[toolAccount]bool{}
	samples := []quotaHistorySample{}
	latestEvidenceAt := managedObservedAt
	cacheChanged := false
	savedResponses := map[toolAccount]bool{}
	previous := c.retained
	if includeLocalUsage {
		c.retained = make(map[toolAccount]quotaSampledRow, len(previous))
	}
	for i, acc := range captured {
		if !c.watchesAccount(acc) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return report, nil, err
		}
		key := toolAccount{acc.Tool, acc.Name}
		generation := accountGeneration(acc.CapturedAt)
		present[key] = true
		row := report.Accounts[i]
		entry, cached := remoteCache.byAccount(acc.Tool, acc.Name)
		local := fallback[key]
		if cached && includeLocalUsage && !clockReversed && (localReset[key] || quotaLocalResetChanged(local, entry)) {
			c.discardQuotaContinuity(key)
			delete(previous, key)
			if !gapsOnly && c.revokeHistorySeed != nil {
				if err := c.revokeHistorySeed(key, generation); err != nil {
					return report, nil, err
				}
			}
		}
		if row.managedQuotaAttempted {
			row.State = constants.QuotaRequestFailed
			if prior, ok := previous[key]; ok && prior.generation == generation {
				c.retained[key] = prior
			}
			report.Accounts[i] = row
			continue
		}
		if gapsOnly && quotaGapCovered(acc.Tool, local, entry, now) {
			if local.Delivery == constants.UsageDeliveryCacheReplay {
				row.State = constants.QuotaCacheReplay
			}
			prior, known := previous[key]
			series := c.series[key]
			if !clockReversed && backendErr == nil && (series != nil || c.canSeed[key]) {
				probe := c.prepareQuotaProbe(ctx, be, acc, st, c.app.Now, false)
				c.checkProjectedQuotaScope(key, probe, generation, entry, now, writable)
				if known && writable && c.retainProjectedQuota(key, probe, generation, &prior, &row, local, entry, now) {
					c.retained[key] = prior
				}
			}
			report.Accounts[i] = row
			continue
		}
		row.State = constants.QuotaUnavailable
		// The baseline and earlier requests can outlast this capture's expiry.
		var probe quotaProbe
		if backendErr == nil {
			probe = c.prepareQuotaProbe(ctx, be, acc, st, c.app.Now, false)
		}
		if err := ctx.Err(); err != nil {
			return report, nil, err
		}
		req := probe.saved
		scope := quotaProbeScope(req, acc.Tool)
		live := scope == (quotaRequestScope{}) && probe.readLive != nil
		var checkLiveResponse func([]byte) bool
		probeStart := c.app.Now()
		probeAt := probeStart.UTC()
		if !clockReversed && (probeAt.Before(managedObservedAt) || probeAt.Before(probe.savedAccessExpiredAt)) {
			reverseClock()
		}
		revokeUnavailableSeed := func(at time.Time) error {
			if !gapsOnly && probe.savedChecked && !clockReversed && !at.Before(probeAt) && !at.Before(latestEvidenceAt) && c.revokeHistorySeed != nil {
				return c.revokeHistorySeed(key, generation)
			}
			return nil
		}
		if scope == (quotaRequestScope{}) && !live {
			row.liveFileFailure = probe.liveFileFailure
			if probe.savedChecked && !probe.savedAccessExpiredAt.IsZero() && !clockReversed {
				row.UnavailableReason = constants.QuotaSavedAccessExpired
				if probe.savedAccessExpiredAt.After(latestEvidenceAt) {
					latestEvidenceAt = probe.savedAccessExpiredAt
				}
			}
			if err := revokeUnavailableSeed(probeAt); err != nil {
				return report, nil, err
			}
			c.discardQuotaContinuity(key)
			delete(c.series, key)
			report.Accounts[i] = row
			continue
		}
		series := c.series[key]
		series.discardLiveCacheConflicts(entry, probeAt)
		var view usageView
		if cached && entry.Origin == constants.UsageOriginRemote {
			view = usageView{Source: constants.UsageSourceCache, ObservedAt: entry.ObservedAt, Windows: usagelimit.Fresh(entry.Windows, probeAt), Delivery: constants.UsageDeliveryCacheReplay}
		}
		blocked := ""
		switch {
		case clockReversed:
			blocked = constants.ForecastClockReversed
		case !writable:
			blocked = constants.QuotaUnavailable
		case cached && quotaRemoteCacheCurrent(entry, probeAt):
			blocked = constants.QuotaCacheReplay
		case cached && entry.ProbedAt != nil && probeAt.Sub(*entry.ProbedAt) < usageReadingTTL:
			blocked = constants.QuotaCooldown
		case !c.attempts[key].IsZero() && probeStart.Sub(c.attempts[key]) < usageReadingTTL:
			blocked = constants.QuotaCooldown
		}
		if live {
			if blocked == "" && (gapsOnly || c.app.usageClient == nil) {
				blocked = constants.QuotaUnavailable
			}
			if blocked != "" {
				// A skipped acquisition adds no evidence about the current live scope.
				if series != nil && (!series.live || series.generation != generation) {
					c.discardQuotaContinuity(key)
					delete(c.series, key)
				}
				if !includeLocalUsage {
					row.Usage = view.report()
				}
				row.State = blocked
				if prior, ok := previous[key]; gapsOnly && ok && writable && !clockReversed && !localReset[key] &&
					c.retainProjectedQuota(key, probe, generation, &prior, &row, local, entry, probeAt) {
					c.retained[key] = prior
				}
				report.Accounts[i] = row
				continue
			}
			var resolvedAt time.Time
			var attemptedRead bool
			req, checkLiveResponse, resolvedAt, attemptedRead = probe.readLive(true)
			if err := ctx.Err(); err != nil {
				return report, nil, err
			}
			scope = quotaProbeScope(req, acc.Tool)
			if !resolvedAt.IsZero() && resolvedAt.UTC().Before(probeAt) {
				reverseClock()
				row.State = constants.ForecastClockReversed
				scope = quotaRequestScope{}
			}
			if scope == (quotaRequestScope{}) || checkLiveResponse == nil {
				if !attemptedRead && c.sharedCodexAccount == "" {
					if err := revokeUnavailableSeed(c.app.Now().UTC()); err != nil {
						return report, nil, err
					}
				}
				if row.State == constants.QuotaUnavailable && attemptedRead {
					row.liveFileFailure = quotaLiveFileUnverified
				}
				c.discardQuotaContinuity(key)
				delete(c.series, key)
				report.Accounts[i] = row
				continue
			}
			probeStart, probeAt = resolvedAt, resolvedAt.UTC()
		}
		changed := series != nil && (series.scope != scope || series.live != live)
		generationChanged := series != nil && series.generation != generation
		if changed && !generationChanged && (!gapsOnly || blocked == "") && c.revokeHistorySeed != nil {
			if err := c.revokeHistorySeed(key, generation); err != nil {
				return report, nil, err
			}
		}
		if changed || generationChanged || live {
			delete(c.canSeed, key)
		}
		if series == nil || changed || generationChanged {
			seedHistory := series == nil && c.canSeed[key]
			series = &quotaSeries{
				scope: scope, generation: generation, live: live, seedHistory: seedHistory,
				windows: map[quotaWindowKey][]usagelimit.Sample{},
			}
			c.series[key] = series
		}
		responseRejected := false
		switch {
		case blocked != "":
			row.State = blocked
		default:
			c.attempts[key] = probeStart
			// Earlier accounts may finish faster on the following tick.
			c.scheduleFrom = probeStart
			reading, ok, status, rejected := c.app.doUsageProbe(ctx, probe.prober, req, probeAt, checkLiveResponse)
			responseRejected = rejected
			// Commit revocation even if cancellation arrived after the response.
			if status == http.StatusUnauthorized && c.revokeHistorySeed != nil {
				if err := c.revokeHistorySeed(key, generation); err != nil {
					return report, nil, err
				}
			}
			if err := ctx.Err(); err != nil {
				return report, nil, err
			}
			if responseRejected || status == http.StatusUnauthorized {
				c.discardQuotaContinuity(key)
			}
			if status == http.StatusUnauthorized {
				row.RequestAuthentication = constants.QuotaRequestAuthRejected
			}
			completed := c.app.Now().UTC()
			if completed.Before(probeAt) {
				reverseClock()
				clear(series.windows)
				row.State = constants.ForecastClockReversed
				break
			}
			windows := usagelimit.Normalize(usagelimit.Fresh(reading.Windows, completed))
			if ok && len(windows) > 0 {
				if completed.After(latestEvidenceAt) {
					latestEvidenceAt = completed
				}
				view = usageView{Source: constants.UsageSourceCache, ObservedAt: probeAt, Windows: windows, Delivery: constants.UsageDeliveryRemoteResponse, ResponseAt: completed}
				row.State = constants.QuotaSampled
				if live {
					row.liveFileSampledAt = completed
				}
				row.Forecasts, samples = c.appendSamples(key, series, view, samples)
				entry := usageEntry{Tool: acc.Tool, Account: acc.Name, Origin: constants.UsageOriginRemote, ObservedAt: probeAt, CapturedAt: acc.CapturedAt, Windows: windows}
				if !live {
					entry.ResponseAt = completed
					savedResponses[key] = true
				}
				cache.upsert(entry)
			} else {
				row.State = constants.QuotaRequestFailed
				entry, _ = cache.byAccount(acc.Tool, acc.Name)
				entry.Tool, entry.Account, entry.ProbedAt = acc.Tool, acc.Name, &probeAt
				cache.upsert(entry)
			}
			cacheChanged = true
		}
		if changed {
			row.State = constants.QuotaCredentialChanged
		}
		displayProjection := includeLocalUsage && view.Delivery != constants.UsageDeliveryRemoteResponse
		if displayProjection {
			view = fallback[key]
		} else {
			view = view.withStatusline(local)
		}
		row.Usage = view.report()
		if !view.empty() && !live && !clockReversed && row.State == constants.QuotaCacheReplay {
			prior, known := previous[key]
			if !known && series.seedHistory && view.Delivery == constants.UsageDeliveryCacheReplay && view.ObservedAt.Equal(entry.ObservedAt) {
				prior, known = c.restoreSavedQuotaResponse(key, series, entry, probeAt, displayProjection)
			}
			if known && !prior.live && prior.scope == scope && prior.generation == generation {
				if !displayProjection {
					row.Forecasts = prior.forecasts
				} else if (prior.hasCurrentNumericForecast(probeAt) || slices.ContainsFunc(prior.forecasts, func(f usagelimit.Forecast) bool { return len(f.Trend) >= 2 })) &&
					prior.project(&row, view, entry, probeAt) {
					c.retained[key] = prior
				}
				if len(row.Forecasts) > 0 && probeAt.After(latestEvidenceAt) {
					latestEvidenceAt = probeAt
				}
			}
		}
		if !displayProjection && !responseRejected && row.RequestAuthentication == "" && len(row.Forecasts) == 0 {
			for _, w := range usagelimit.Normalize(view.Windows) {
				estimateAt := c.app.Now().UTC()
				if estimateAt.After(latestEvidenceAt) {
					latestEvidenceAt = estimateAt
				}
				window := quotaWindowKey{w.ID, w.Minutes}
				points := series.windows[window]
				clockBeforeResponse := false
				if len(points) > 0 {
					last := points[len(points)-1]
					// A replay can come from another writer to the shared cache.
					if last.Window.UsedPercent != w.UsedPercent || !last.Window.ResetsAt.Equal(w.ResetsAt) {
						clockBeforeResponse = estimateAt.Before(last.At)
						points = nil
					}
				}
				f := usagelimit.EstimateWithResetRange(points, estimateAt, series.resetTolerance(key, window, points))
				f.ID, f.Minutes = w.ID, w.Minutes
				if clockReversed || row.State == constants.ForecastClockReversed || clockBeforeResponse {
					f.State, f.SecondsToLimit = constants.ForecastClockReversed, nil
				}
				row.Forecasts = append(row.Forecasts, f)
			}
		}
		report.Accounts[i] = row
		if c.retained != nil && row.State == constants.QuotaSampled && series.generation != "" &&
			view.Delivery == constants.UsageDeliveryRemoteResponse && !view.ResponseAt.IsZero() {
			c.retained[key] = quotaSampledRow{
				live: live, scope: scope, generation: series.generation, responseAt: view.ResponseAt,
				usage: *row.Usage, forecasts: row.Forecasts,
			}
		}
	}
	c.discardAbsentQuotaContinuity(present)
	if err := ctx.Err(); err != nil {
		return report, nil, err
	}
	report.ObservedAt = c.app.Now().UTC()
	if clockReversed || report.ObservedAt.Before(latestEvidenceAt) {
		samples = c.discardQuotaClockEvidence(&report, samples)
	} else if c.managedCodexReadings != nil {
		for i := range report.Accounts {
			row := &report.Accounts[i]
			_, received := report.managedCodexReceipts[row.Account]
			c.managedCodexReadings[row.Account].project(row, report.ObservedAt, row.managedQuotaAttempted && !received)
		}
	}
	if writable && (cacheChanged || includeLocalUsage && !gapsOnly && c.sharedCodexAccount == "") {
		for i := range cache.Entries {
			entry := &cache.Entries[i]
			if savedResponses[toolAccount{entry.Tool, entry.Account}] {
				if clockReversed || report.ObservedAt.Before(latestEvidenceAt) {
					entry.ResponseAt = time.Time{}
				} else {
					entry.SnapshotAt = report.ObservedAt
				}
			}
		}
		saveUsageCache(c.app.Paths.UsageCacheFile(), cache)
	}
	if c.reportForecastTrend {
		// Retained rows share these forecasts, so they cannot revive expired evidence.
		for i := range report.Accounts {
			for j := range report.Accounts[i].Forecasts {
				f := &report.Accounts[i].Forecasts[j]
				if len(f.Trend) > 0 && (!f.ResetsAt.After(report.ObservedAt) ||
					report.ObservedAt.Sub(f.Trend[len(f.Trend)-1].ObservedAt) >= usagelimit.ForecastMaxAge) {
					f.Trend = nil
				}
			}
		}
	}
	for key, prior := range c.retained {
		if prior.snapshotAt.IsZero() {
			prior.snapshotAt = report.ObservedAt
			c.retained[key] = prior
		}
	}
	observationCtx, cancelObservation := context.WithTimeout(ctx, c.app.residentProbeLimit())
	defer cancelObservation()
	for i, acc := range captured {
		report.Accounts[i].SharedConfigLoginAt = c.app.claudeSharedLoginAt(ctx, acc, report.ObservedAt)
		if c.reportClaudeDeadline && !gapsOnly {
			report.Accounts[i].SharedLoginObservation = c.app.readClaudeLoginObservation(observationCtx, acc, report.ObservedAt)
		}
	}
	return report, samples, ctx.Err()
}

func quotaLocalResetChanged(local usageView, cached usageEntry) bool {
	var tolerance time.Duration
	if cached.Tool == constants.ToolClaude {
		tolerance = time.Second
	}
	return local.Delivery == constants.UsageDeliveryLocalFile && cached.Origin == constants.UsageOriginRemote &&
		slices.ContainsFunc(local.Windows, func(current usagelimit.Window) bool {
			return !current.ResetsAt.IsZero() && slices.ContainsFunc(cached.Windows, func(prior usagelimit.Window) bool {
				return current.ID == prior.ID && current.Minutes == prior.Minutes &&
					current.ResetsAt.Sub(prior.ResetsAt).Abs() > tolerance
			})
		})
}

func (c *quotaCollector) restoreSavedQuotaResponse(key toolAccount, series *quotaSeries, entry usageEntry, now time.Time, preserveResponseTime bool) (quotaSampledRow, bool) {
	responseAt := entry.ResponseAt
	if responseAt.IsZero() || responseAt.Before(entry.ObservedAt) || entry.SnapshotAt.Before(responseAt) || entry.SnapshotAt.After(now) ||
		accountGeneration(entry.CapturedAt) != series.generation || now.Sub(responseAt) >= usagelimit.ForecastMaxAge ||
		(entry.ProbedAt != nil && !entry.ProbedAt.Before(responseAt)) {
		return quotaSampledRow{}, false
	}
	recordedWindows := make(map[quotaWindowKey]bool, len(entry.Windows))
	for _, point := range c.history {
		if point.Tool == key.tool && point.Account == key.account && point.At.Equal(responseAt) {
			window := quotaWindowKey{point.Window.ID, point.Window.Minutes}
			if recordedWindows[window] {
				return quotaSampledRow{}, false
			}
			recordedWindows[window] = true
		}
	}
	if len(recordedWindows) != len(entry.Windows) {
		return quotaSampledRow{}, false
	}
	estimateAt := now
	if preserveResponseTime {
		estimateAt = responseAt
	}
	forecasts := []usagelimit.Forecast{}
	for _, window := range entry.Windows {
		if !window.ResetsAt.After(now) {
			return quotaSampledRow{}, false
		}
		wk := quotaWindowKey{window.ID, window.Minutes}
		if !recordedWindows[wk] {
			return quotaSampledRow{}, false
		}
		delete(recordedWindows, wk)
		points := recentQuotaSamples(c.history, key, series.generation, wk, window.ResetsAt, responseAt.Add(time.Nanosecond))
		if len(points) == 0 {
			return quotaSampledRow{}, false
		}
		last := points[len(points)-1]
		if !last.At.Equal(responseAt) || last.Window.UsedPercent != window.UsedPercent {
			return quotaSampledRow{}, false
		}
		f := usagelimit.Estimate(points, estimateAt)
		if c.reportForecastTrend {
			f.Trend = quotaForecastTrend(points)
		}
		forecasts = append(forecasts, f)
	}
	view := usageView{
		Source: constants.UsageSourceCache, ObservedAt: entry.ObservedAt,
		Windows: entry.Windows, Delivery: constants.UsageDeliveryRemoteResponse, ResponseAt: responseAt,
	}
	return quotaSampledRow{
		scope: series.scope, generation: series.generation, snapshotAt: entry.SnapshotAt, responseAt: responseAt,
		usage: *view.report(), forecasts: forecasts,
	}, true
}

func (c *quotaCollector) discardQuotaClockEvidence(report *quotaSnapshot, samples []quotaHistorySample) []quotaHistorySample {
	clear(c.series)
	clear(c.canSeed)
	clear(c.retained)
	clear(c.managedCodexReadings)
	report.managedFallback = nil
	report.managedCodexReceipts = nil
	for i := range report.Accounts {
		row := &report.Accounts[i]
		row.managedQuotaDue = false
		row.ManagedLogin = ""
		if row.managedQuotaAttempted {
			row.State = constants.ForecastClockReversed
		}
		row.UnavailableReason = ""
		if row.SharedLoginObservation != nil {
			row.SharedLoginObservation = unverifiedClaudeLoginObservation(constants.ForecastClockReversed)
		}
		row.discardFuturePreviousVerified(report.ObservedAt)
		if row.Usage != nil && row.Usage.StatuslineFallback != nil && row.Usage.StatuslineFallback.ObservedAt.After(report.ObservedAt) {
			if row.Usage.StatuslineFallback.PriorCallback {
				row.Usage = row.Usage.withCurrentStatuslineFallback(report.ObservedAt)
			} else {
				row.Usage.StatuslineFallback = nil
			}
		}
		if row.Usage != nil && (row.Usage.Source == constants.UsageSourceAppServer ||
			row.managedQuotaAttempted && row.Usage.readingAt().After(report.ObservedAt)) {
			row.Usage, row.State = nil, constants.ForecastClockReversed
		}
		if row.SharedConfigLoginAt.After(report.ObservedAt) {
			row.SharedConfigLoginAt = time.Time{}
		}
		if row.liveFileSampledAt.After(report.ObservedAt) {
			row.liveFileSampledAt = time.Time{}
		}
		if row.SampledSnapshotAt != "" {
			row.State, row.SampledSnapshotAt = constants.ForecastClockReversed, ""
			row.Usage.Observation = &usageObservation{Delivery: constants.UsageDeliveryCacheReplay, TimeBasis: constants.UsageTimeBasisUnknown}
		}
		for j := range row.Forecasts {
			f := &row.Forecasts[j]
			f.State, f.Basis, f.SecondsToLimit = constants.ForecastClockReversed, constants.UsageTimeBasisUnknown, nil
			f.Trend = nil
		}
	}
	// A rollback detected here can disappear before the history write.
	return slices.DeleteFunc(samples, func(sample quotaHistorySample) bool {
		return sample.At.After(report.ObservedAt)
	})
}

func (row *quotaAccount) discardFuturePreviousVerified(now time.Time) {
	usage := row.Usage.withoutFuturePreviousVerified(now)
	if usage == nil && row.Usage != nil {
		row.State = constants.QuotaUnavailable
	}
	row.Usage = usage
}

func quotaRemoteCacheCurrent(entry usageEntry, now time.Time) bool {
	fresh := usagelimit.Fresh(entry.Windows, now)
	return entry.Origin == constants.UsageOriginRemote && !usageOld(entry.ObservedAt, now) && len(fresh) > 0 && len(fresh) == len(entry.Windows)
}

func quotaReadingTime(view usageView) time.Time {
	if !view.RecordedAt.IsZero() {
		return view.RecordedAt
	}
	return view.ObservedAt
}

func quotaGapCovered(tool string, view usageView, entry usageEntry, now time.Time) bool {
	at := quotaReadingTime(view)
	if view.empty() || at.IsZero() || at.After(now) || usageOld(at, now) {
		return false
	}
	if view.Delivery == constants.UsageDeliveryCacheReplay {
		if entry.Origin == constants.UsageOriginRemote {
			return quotaRemoteCacheCurrent(entry, now)
		}
		return tool != constants.ToolCodex || entry.Origin != constants.UsageOriginLocal
	}
	if view.hasElapsedCodexWindow {
		return false
	}
	return tool != constants.ToolClaude || view.Delivery != constants.UsageDeliveryLocalFile || quotaHasClaudeWindows(view.Windows)
}

func quotaHasClaudeWindows(windows []usagelimit.Window) bool {
	for _, id := range [...]string{constants.UsageWindowFiveHour, constants.UsageWindowSevenDay} {
		if !slices.ContainsFunc(windows, func(window usagelimit.Window) bool { return window.ID == id }) {
			return false
		}
	}
	return true
}

func (app *App) quotaInventory(ctx context.Context, now time.Time) (quotaSnapshot, []account.Account, *state.State, error) {
	report := quotaSnapshot{SchemaVersion: constants.SchemaVersion, Event: constants.QuotaEventSnapshot, ObservedAt: now, Accounts: []quotaAccount{}}
	if err := ctx.Err(); err != nil {
		return report, nil, nil, err
	}
	captured, err := account.List(app.Paths.AccountsDir())
	if err != nil {
		return report, nil, nil, l10n.Errorf("cannot read quota accounts")
	}
	st, err := app.loadState()
	report.SelectionState = constants.QuotaSelectionUnknown
	if err == nil {
		report.SelectionState = constants.QuotaSelectionKnown
		isolated := globalIsolatedStatuses(app, st.Synced)
		report.GlobalIsolated = &isolated
	}
	return report, captured, st, nil
}

func newQuotaAccount(acc account.Account, st *state.State, selection string) quotaAccount {
	row := quotaAccount{Tool: acc.Tool, Account: acc.Name, State: constants.QuotaUnavailable, Forecasts: []usagelimit.Forecast{}, generation: accountGeneration(acc.CapturedAt)}
	if selection == constants.QuotaSelectionKnown {
		active := st.Active[acc.Tool] == acc.Name
		row.Active = &active
	}
	return row
}

func (app *App) localQuotaSnapshot(ctx context.Context, owners *sharedUsageOwners) (quotaSnapshot, error) {
	if owners != nil {
		owners.matchRecords = true
	}
	return app.projectQuotaSnapshot(ctx, owners, nil)
}

func configuredClaudeUsageMode(tool string) claudeUsageMode {
	if tool != "" && tool != constants.ToolClaude {
		return claudeUsageExcluded
	}
	if os.Getenv(constants.ClaudeSharedQuotaEnv) == "1" {
		return claudeUsageSeparate
	}
	return claudeUsageOwned
}

func (c *quotaCollector) projectLocalUsage(ctx context.Context, captured []account.Account, st *state.State, now time.Time, displayCache, savedCache *usageCache) (map[toolAccount]usageView, *usageJSON, map[toolAccount]managedCodexReceipt) {
	var displayOwners *sharedUsageOwners
	if c.owners != nil || len(c.app.quotaHandoff) != 0 {
		c.displayOwners.matchRecords = true
		displayOwners = &c.displayOwners
	}
	claudeMode := configuredClaudeUsageMode("")
	var saved *localUsageProjection
	if c.sharedCodexAccount == "" {
		projection := newLocalUsageProjection(savedCache, c.owners)
		saved = &projection
	} else if !c.sharedFullInventory {
		// Keep other registered Codex accounts available for creator attribution,
		// while projecting these local readings in memory only.
		claudeMode = claudeUsageExcluded
	}
	var managedFallback map[toolAccount]managedCodexReceipt
	if c.managedCodexReadings != nil {
		displayCache.managedCodex, _ = c.app.loadManagedCodexReceipts(ctx)
		if len(displayCache.managedCodex) > 0 {
			managedFallback = make(map[toolAccount]managedCodexReceipt)
		}
	}
	views, shared := c.app.projectLocalReadings(ctx, captured, st, now, displayCache, displayOwners, saved, claudeMode, managedFallback)
	replayCachedUsage(views, captured, now, displayCache)
	return views, shared, managedFallback
}

func (app *App) projectQuotaLocalUsage(ctx context.Context, captured []account.Account, st *state.State, now time.Time, cache *usageCache, owners *sharedUsageOwners, saved *localUsageProjection, claudeMode claudeUsageMode) (map[toolAccount]usageView, *usageJSON) {
	views, shared := app.projectLocalReadings(ctx, captured, st, now, cache, owners, saved, claudeMode, nil)
	replayCachedUsage(views, captured, now, cache)
	return views, shared
}

func (app *App) projectQuotaSnapshot(ctx context.Context, owners *sharedUsageOwners, collector *quotaCollector) (quotaSnapshot, error) {
	now := app.Now().UTC()
	report, captured, st, err := app.quotaInventory(ctx, now)
	if err != nil {
		return report, err
	}
	inventory := captured
	ctx = secret.WithReadAttemptCache(ctx)
	cache, cacheReadable := loadUsageCache(app.Paths.UsageCacheFile())
	if collector == nil {
		cache.managedCodex, _ = app.loadManagedCodexReceipts(ctx)
	}
	cache.discardObsoleteProviderReadings(inventory, now)
	var be secret.Backend
	var credentials map[toolAccount]credentialState
	var originalCache usageCache
	if collector != nil {
		probeAccounts := collector.watchAccounts(inventory)
		if !collector.sharedFullInventory {
			captured = probeAccounts
		}
		// The projection may remove cache entries or replace local copies in memory.
		originalCache.Entries = append([]usageEntry(nil), cache.Entries...)
		if backend, err := app.secretBackend(); err == nil {
			be = secret.Cached(backend)
			credentials = app.credentialStates(ctx, be, probeAccounts)
		}
	}
	var views map[toolAccount]usageView
	if collector != nil && (collector.sharedCodexAccount != "" || owners != nil || collector.managedCodexReadings != nil || configuredClaudeUsageMode("") == claudeUsageSeparate) {
		// Advance the saved-cache ownership on refresh as on a scheduled tick.
		savedCache := usageCache{Entries: append([]usageEntry(nil), cache.Entries...)}
		views, report.SharedClaudeUsage, report.managedFallback = collector.projectLocalUsage(ctx, inventory, st, now, &cache, &savedCache)
	} else {
		views, report.SharedClaudeUsage = app.projectQuotaLocalUsage(ctx, captured, st, now, &cache, owners, nil, configuredClaudeUsageMode(""))
	}
	report.Phase = constants.QuotaPhaseComplete
	report.ObservedAt = app.Now().UTC()
	if report.ObservedAt.Before(now) || collector != nil && report.ObservedAt.Before(collector.lastTick) {
		report.managedFallback = nil
	}
	next := map[toolAccount]quotaSampledRow{}
	var present map[toolAccount]bool
	if collector != nil {
		present = make(map[toolAccount]bool, len(captured))
	}
	for _, acc := range captured {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		key := toolAccount{acc.Tool, acc.Name}
		if present != nil {
			present[key] = true
		}
		row := newQuotaAccount(acc, st, report.SelectionState)
		cred := credentials[key]
		row.Credential, row.ReloginBy = cred.State, stampOrEmpty(cred.ReloginBy)
		view := views[key]
		row.Usage = view.report()
		if row.Usage != nil && row.Usage.Observation != nil && row.Usage.Observation.Delivery == constants.UsageDeliveryCacheReplay {
			row.State = constants.QuotaCacheReplay
		}
		row.discardFuturePreviousVerified(report.ObservedAt)
		if collector != nil && (collector.series[key] != nil || collector.canSeed[key]) {
			generation := accountGeneration(acc.CapturedAt)
			var probe quotaProbe
			if be != nil {
				probe = collector.prepareQuotaProbe(ctx, be, acc, st, func() time.Time { return report.ObservedAt }, false)
			}
			entry, _ := originalCache.byAccount(key.tool, key.account)
			collector.checkProjectedQuotaScope(key, probe, generation, entry, report.ObservedAt, cacheReadable)
			if prior, ok := collector.retained[key]; ok && prior.generation == generation {
				projected, _ := cache.byAccount(key.tool, key.account)
				// The local resolver can replace a remote entry with a fully elapsed
				// local reading. A missing view here is affirmative reset evidence.
				localReset := projected.Origin == constants.UsageOriginLocal && len(view.Windows) == 0
				var restored bool
				switch {
				case localReset:
				case !prior.live || cacheReadable:
					restored = collector.retainProjectedQuota(key, probe, generation, &prior, &row, view, entry, report.ObservedAt)
				}
				if restored {
					next[key] = prior
				}
			}
		}
		report.Accounts = append(report.Accounts, row)
	}
	if collector != nil {
		collector.discardAbsentQuotaContinuity(present)
		collector.retained = next
	}
	for i, acc := range captured {
		report.Accounts[i].SharedConfigLoginAt = app.claudeSharedLoginAt(ctx, acc, report.ObservedAt)
	}
	return report, ctx.Err()
}

func (c *quotaCollector) checkProjectedQuotaScope(key toolAccount, probe quotaProbe, generation string, entry usageEntry, now time.Time, cacheReadable bool) {
	scope := quotaProbeScope(probe.saved, key.tool)
	series := c.series[key]
	if series != nil && series.live {
		if series.generation != generation || scope != (quotaRequestScope{}) || probe.readLive == nil {
			c.discardQuotaContinuity(key)
		} else if cacheReadable {
			series.discardLiveCacheConflicts(entry, now)
		}
	} else if scope == (quotaRequestScope{}) || (series != nil && (series.generation != generation || series.scope != scope)) {
		c.discardQuotaContinuity(key)
	}
}

func (c *quotaCollector) retainProjectedQuota(key toolAccount, probe quotaProbe, generation string, prior *quotaSampledRow, row *quotaAccount, view usageView, entry usageEntry, now time.Time) bool {
	if prior.generation != generation {
		return false
	}
	scope := quotaProbeScope(probe.saved, key.tool)
	if !prior.live {
		return prior.scope == scope && prior.project(row, view, entry, now)
	}
	series := c.series[key]
	return c.sharedCodexAccount == "" && !c.selectedCodexFile && c.readManagedCodexQuota == nil &&
		scope == (quotaRequestScope{}) && probe.readLive != nil &&
		series != nil && series.live && series.generation == generation && series.scope == prior.scope &&
		c.projectRetainedLiveQuota(key, probe, prior, row, view, entry, now)
}

// A newer cache entry can invalidate a live window, but it cannot supply a sample.
func (series *quotaSeries) discardLiveCacheConflicts(entry usageEntry, now time.Time) {
	if series == nil || !series.live || entry.Origin != constants.UsageOriginRemote || entry.ObservedAt.After(now) || len(entry.Windows) == 0 {
		return
	}
	for key, points := range series.windows {
		if len(points) == 0 || !entry.ObservedAt.After(points[len(points)-1].At) {
			continue
		}
		last := points[len(points)-1].Window
		if !slices.ContainsFunc(entry.Windows, func(w usagelimit.Window) bool {
			return key == (quotaWindowKey{w.ID, w.Minutes}) && w.ResetsAt.Equal(last.ResetsAt) && w.UsedPercent >= last.UsedPercent
		}) {
			delete(series.windows, key)
		}
	}
}

func (c *quotaCollector) projectRetainedLiveQuota(key toolAccount, probe quotaProbe, prior *quotaSampledRow, row *quotaAccount, view usageView, entry usageEntry, now time.Time) bool {
	if now.Before(prior.snapshotAt) || now.Before(prior.revalidatedAt) {
		c.discardQuotaContinuity(key)
		return false
	}
	projected := *row
	if !prior.project(&projected, view, entry, now) || !prior.hasCurrentNumericForecast(now) {
		return false
	}
	req, checkResponse, checkedAt, _ := probe.readLive(false)
	if checkResponse == nil || checkedAt.Before(now) || quotaProbeScope(req, key.tool) != prior.scope {
		c.discardQuotaContinuity(key)
		return false
	}
	if !prior.project(&projected, view, entry, checkedAt) || !prior.hasCurrentNumericForecast(checkedAt) {
		return false
	}
	for i := range projected.Forecasts {
		f := &projected.Forecasts[i]
		if f.State == constants.ForecastNumeric && !prior.numericForecastIsCurrent(*f, checkedAt) {
			f.State, f.SecondsToLimit = constants.ForecastStale, nil
		}
	}
	prior.revalidatedAt = checkedAt
	*row = projected
	return true
}

func (prior quotaSampledRow) hasCurrentNumericForecast(now time.Time) bool {
	return slices.ContainsFunc(prior.forecasts, func(f usagelimit.Forecast) bool {
		return prior.numericForecastIsCurrent(f, now)
	})
}

func (prior quotaSampledRow) numericForecastIsCurrent(f usagelimit.Forecast, now time.Time) bool {
	return f.State == constants.ForecastNumeric && f.SecondsToLimit != nil &&
		*f.SecondsToLimit > int64(now.Sub(prior.responseAt)/time.Second) &&
		*f.SecondsToLimit <= int64((1<<63-1)/time.Second) &&
		prior.responseAt.Add(time.Duration(*f.SecondsToLimit)*time.Second).Before(f.ResetsAt)
}

// Keep the barrier even if the same request scope returns before the next GET.
func (c *quotaCollector) discardQuotaContinuity(key toolAccount) {
	delete(c.canSeed, key)
	if series := c.series[key]; series != nil {
		clear(series.windows)
		series.seedHistory = false
	}
}

func (c *quotaCollector) discardAbsentQuotaContinuity(present map[toolAccount]bool) {
	for name := range c.managedCodexReadings {
		if !present[toolAccount{constants.ToolCodex, name}] {
			delete(c.managedCodexReadings, name)
		}
	}
	for key := range c.canSeed {
		if !present[key] {
			delete(c.canSeed, key)
		}
	}
	for key := range c.series {
		if !present[key] {
			delete(c.series, key)
		}
	}
}

func (prior *quotaSampledRow) project(row *quotaAccount, view usageView, entry usageEntry, now time.Time) bool {
	if prior.responseAt.After(prior.snapshotAt) || now.Before(prior.snapshotAt) ||
		now.Sub(prior.responseAt) >= usagelimit.ForecastMaxAge ||
		(entry.ProbedAt != nil && !entry.ProbedAt.Before(prior.responseAt)) {
		return false
	}
	if view.previousVerified {
		view.Windows = nil
	}

	windows := []usagelimit.Window{}
	live := map[quotaWindowKey]usagelimit.Window{}
	conflicts := unresolvedStatuslineConflicts(view.Conflicts, view.Windows)
	for _, w := range prior.usage.Windows {
		conflicted := slices.ContainsFunc(conflicts, func(c usagelimit.WindowConflict) bool { return c.ID == w.ID })
		if !conflicted && w.ResetsAt.After(now) {
			windows = append(windows, w)
			live[quotaWindowKey{w.ID, w.Minutes}] = w
		}
	}
	if len(live) == 0 || quotaProjectionContradicts(live, view.Windows, quotaReadingTime(view), prior.responseAt, now) {
		return false
	}
	if entry.Origin == constants.UsageOriginRemote {
		remote := usagelimit.Fresh(entry.Windows, now)
		if quotaProjectionContradicts(live, remote, entry.ObservedAt, prior.responseAt, now) {
			return false
		}
		if prior.live && !entry.ObservedAt.Before(prior.responseAt) {
			windows = slices.DeleteFunc(windows, func(window usagelimit.Window) bool {
				key := quotaWindowKey{window.ID, window.Minutes}
				present := slices.ContainsFunc(remote, func(w usagelimit.Window) bool {
					return key == (quotaWindowKey{w.ID, w.Minutes})
				})
				if !present {
					delete(live, key)
				}
				return !present
			})
			if len(windows) == 0 {
				return false
			}
		}
	}

	// Keep only original evidence for windows whose reset is still ahead.
	prior.usage.Windows = windows
	prior.usage.Conflicts = conflicts
	prior.usage.StatuslineFallback = view.fallbackFor(windows)
	forecasts := []usagelimit.Forecast{}
	for _, f := range prior.forecasts {
		w, found := live[quotaWindowKey{f.ID, f.Minutes}]
		if found && w.ResetsAt.Equal(f.ResetsAt) {
			forecasts = append(forecasts, f)
		}
	}
	prior.forecasts = forecasts
	row.State, row.Usage, row.Forecasts = constants.QuotaSampled, &prior.usage, forecasts
	row.SampledSnapshotAt = prior.snapshotAt.Format(time.RFC3339Nano)
	return true
}

func quotaProjectionContradicts(live map[quotaWindowKey]usagelimit.Window, windows []usagelimit.Window, observedAt, responseAt, now time.Time) bool {
	for _, w := range windows {
		saved, found := live[quotaWindowKey{w.ID, w.Minutes}]
		// A window can expire between reading the view and publishing it. A
		// different deadline for a retained window is still reset evidence.
		if !found && !w.ResetsAt.IsZero() && !w.ResetsAt.After(now) {
			continue
		}
		if found && !w.ResetsAt.IsZero() && !w.ResetsAt.Equal(saved.ResetsAt) {
			return true
		}
		if !observedAt.Before(responseAt) && (!found || w.UsedPercent != saved.UsedPercent) {
			return true
		}
	}
	return false
}

func quotaProbeScope(req *http.Request, tool string) quotaRequestScope {
	if !usageRequestAllowed(req) {
		return quotaRequestScope{}
	}
	scope := quotaRequestScope{req.URL.String(), req.Header.Get("Authorization"), req.Header.Get("ChatGPT-Account-Id")}
	if scope.authorization == "" || (tool == constants.ToolCodex && scope.accountHeader == "") {
		return quotaRequestScope{}
	}
	return scope
}

func (c *quotaCollector) watchAccounts(accounts []account.Account) []account.Account {
	if c.sharedCodexAccount == "" {
		return accounts
	}
	for _, a := range accounts {
		if c.watchesAccount(a) {
			return []account.Account{a}
		}
	}
	return nil
}

func (c *quotaCollector) watchesAccount(acc account.Account) bool {
	return c.sharedCodexAccount == "" || acc.Tool == constants.ToolCodex && acc.Name == c.sharedCodexAccount
}

func quotaSharedSelected(st *state.State, name string) bool {
	if st == nil || name == "" || st.Active[constants.ToolCodex] != name {
		return false
	}
	_, isolated := st.Synced[constants.ToolCodex]
	return !isolated
}

// prepareQuotaProbe reads the capture and defers the live read to the caller.
func (c *quotaCollector) prepareQuotaProbe(ctx context.Context, be secret.Backend, acc account.Account, st *state.State, now func() time.Time, baseline bool) quotaProbe {
	shared := c.sharedCodexAccount != ""
	if shared && (!c.watchesAccount(acc) || !quotaSharedSelected(st, acc.Name)) {
		return quotaProbe{}
	}
	ad, err := adapter.ForTool(acc.Tool)
	if err != nil {
		return quotaProbe{}
	}
	prober, ok := ad.(adapter.UsageProber)
	if !ok {
		return quotaProbe{}
	}
	var savedAuth []byte
	var savedAccessExpiredAt time.Time
	savedChecked := true
	for _, name := range acc.ArtifactNames() {
		if acc.Tool == constants.ToolClaude && name == claude.OAuthIdentityArtifact {
			continue
		}
		art := acc.Artifacts[name]
		isAuth := name == "auth" && art.SecretRef == account.SecretRef(acc.Tool, acc.Name, name)
		if !art.Present || shared && !isAuth {
			continue
		}
		data, found, err := be.Get(ctx, art.SecretRef)
		if err != nil {
			savedChecked = false
			continue
		}
		if !found {
			continue
		}
		if !shared {
			checkedAt := now()
			if req, ok := prober.ProbeUsage(data, checkedAt); ok {
				return quotaProbe{prober: prober, saved: req, savedChecked: savedChecked}
			}
			if !baseline && acc.Tool == constants.ToolClaude && name == credentialArtifactName(acc.Tool) &&
				art.SecretRef == account.SecretRef(acc.Tool, acc.Name, name) &&
				(claude.Claude{}).HasExpiredQuotaCapture(data, checkedAt) {
				savedAccessExpiredAt = checkedAt.UTC()
			}
		}
		if isAuth {
			savedAuth = data
		}
	}
	if acc.Tool != constants.ToolCodex || st == nil || acc.CapturedAt.IsZero() || len(savedAuth) == 0 {
		return quotaProbe{savedChecked: savedChecked, savedAccessExpiredAt: savedAccessExpiredAt}
	}
	readLive := c.readLiveQuota
	managed := c.readManagedCodexQuota != nil && quotaManagedCodexInactive(st, acc.Name) && codexSharedAuthAllowed(savedAuth)
	if managed {
		readLive = c.readManagedCodexQuota
	}
	if readLive == nil {
		return quotaProbe{savedChecked: savedChecked}
	}
	liveProber, ok := ad.(interface {
		HasExpiredQuotaCapture([]byte, time.Time) bool
		ProbeUsageWithLiveCredential([]byte, func() time.Time, func() ([]byte, bool)) (*http.Request, func([]byte) bool)
	})
	if !ok {
		return quotaProbe{savedChecked: savedChecked}
	}
	selectedFile := st.Synced[constants.ToolCodex] == acc.Name ||
		(c.selectedCodexFile && quotaSharedSelected(st, acc.Name))
	if !shared && !selectedFile && !managed {
		if !baseline && liveProber.HasExpiredQuotaCapture(savedAuth, now()) {
			return quotaProbe{liveFileFailure: quotaLiveFileNotSelected}
		}
		return quotaProbe{savedChecked: savedChecked}
	}
	if baseline {
		return quotaProbe{liveCandidate: liveProber.HasExpiredQuotaCapture(savedAuth, now())}
	}
	return quotaProbe{prober: prober, savedChecked: savedChecked, readLive: func(createLock bool) (*http.Request, func([]byte) bool, time.Time, bool) {
		var checkedAt time.Time
		attemptedRead := false
		req, checkResponse := liveProber.ProbeUsageWithLiveCredential(savedAuth, func() time.Time {
			checkedAt = c.app.Now()
			return checkedAt
		}, func() ([]byte, bool) {
			if ctx.Err() != nil {
				return nil, false
			}
			attemptedRead = true
			return readLive(ctx, st, acc, createLock)
		})
		return req, checkResponse, checkedAt, attemptedRead
	}}
}

func (c *quotaCollector) appendSamples(key toolAccount, series *quotaSeries, view usageView, history []quotaHistorySample) ([]usagelimit.Forecast, []quotaHistorySample) {
	if series.firstResponseAt.IsZero() {
		series.firstResponseAt = view.ResponseAt
	}
	forecasts := []usagelimit.Forecast{}
	present := map[quotaWindowKey]bool{}
	for _, w := range view.Windows {
		wk := quotaWindowKey{w.ID, w.Minutes}
		present[wk] = true
		buffer := series.windows[wk]
		if len(buffer) == 0 && series.seedHistory {
			buffer = recentQuotaSamples(c.history, key, series.generation, wk, w.ResetsAt, view.ResponseAt)
		}
		state := ""
		if len(buffer) > 0 {
			prev := buffer[len(buffer)-1]
			earliest, continuous := usagelimit.ContinuousReset(buffer, w.ResetsAt, series.resetTolerance(key, wk, buffer))
			switch {
			case !view.ResponseAt.After(prev.At):
				state = constants.ForecastClockReversed
			case !continuous || !earliest.IsZero() && !earliest.After(view.ResponseAt):
				state = constants.ForecastResetContinuityUnknown
			case w.UsedPercent < prev.Window.UsedPercent:
				state = constants.ForecastUnstable
			}
			if state != "" || view.ResponseAt.Sub(prev.At) > quotaForecastMaxGap {
				buffer = nil
			}
		}
		sample := usagelimit.Sample{At: view.ResponseAt, Window: w}
		buffer = append(buffer, sample)
		// Keep one endpoint before twenty minutes, plus later responses.
		for len(buffer) > 3 && view.ResponseAt.Sub(buffer[1].At) >= 20*time.Minute {
			buffer = buffer[1:]
		}
		series.windows[wk] = buffer
		f := usagelimit.EstimateWithResetRange(buffer, view.ResponseAt, series.resetTolerance(key, wk, buffer))
		if state != "" {
			f.State, f.SecondsToLimit = state, nil
		} else if c.reportForecastTrend && !w.ResetsAt.IsZero() {
			f.Trend = quotaForecastTrend(buffer)
		}
		forecasts = append(forecasts, f)
		if state != constants.ForecastClockReversed {
			history = append(history, quotaHistorySample{
				Tool: key.tool, Account: key.account, AccountGeneration: series.generation, Sample: sample,
			})
		}
	}
	// A window missing from this response cannot seed from pre-response history later.
	series.seedHistory = false
	for wk := range series.windows {
		if !present[wk] {
			delete(series.windows, wk)
		}
	}
	return forecasts, history
}

func quotaForecastTrend(buffer []usagelimit.Sample) []usagelimit.ForecastPoint {
	start := max(0, len(buffer)-quotaForecastTrendMaxPoints)
	// Restored history can contain a decrease from before the watch restarted.
	for i := len(buffer) - 1; i > start; i-- {
		if buffer[i].Window.UsedPercent < buffer[i-1].Window.UsedPercent {
			start = i
			break
		}
	}
	if len(buffer)-start < 2 {
		return nil
	}
	trend := make([]usagelimit.ForecastPoint, len(buffer)-start)
	for i, point := range buffer[start:] {
		trend[i] = usagelimit.ForecastPoint{ObservedAt: point.At.UTC(), UsedPercent: point.Window.UsedPercent}
	}
	return trend
}

func (s *quotaSeries) resetTolerance(key toolAccount, window quotaWindowKey, points []usagelimit.Sample) time.Duration {
	// Restored points do not carry in-memory request-scope evidence.
	if key.tool != constants.ToolClaude || len(points) == 0 ||
		s.firstResponseAt.IsZero() || points[0].At.Before(s.firstResponseAt) {
		return 0
	}
	switch window {
	case quotaWindowKey{id: constants.UsageWindowFiveHour, minutes: 300},
		quotaWindowKey{id: constants.UsageWindowSevenDay, minutes: 10080}:
		return time.Second
	}
	return 0
}

const (
	quotaForecastMaxGap         = 20 * time.Minute
	quotaForecastTrendMaxPoints = 12
)

func accountGeneration(capturedAt time.Time) string {
	if capturedAt.IsZero() {
		return ""
	}
	return capturedAt.UTC().Format(time.RFC3339Nano)
}

func recentQuotaSamples(history []quotaHistorySample, key toolAccount, generation string, window quotaWindowKey, resetAt, before time.Time) []usagelimit.Sample {
	if generation == "" {
		return nil
	}
	oldest := before.Add(-quotaHistoryRetention)
	var points []int
	responses := map[time.Time]bool{}
	for index, record := range history {
		if record.Tool != key.tool || record.Account != key.account || record.At.Before(oldest) {
			continue
		}
		at := record.At.UTC()
		includesWindow := record.Window.ID == window.id && record.Window.Minutes == window.minutes
		responses[at] = responses[at] || includesWindow
		if includesWindow {
			points = append(points, index)
		}
	}
	// A successful response with other windows dropped this window's live series.
	var omittedAt time.Time
	for at, includesWindow := range responses {
		if !includesWindow && at.After(omittedAt) {
			omittedAt = at
		}
	}
	sort.Slice(points, func(i, j int) bool { return history[points[i]].At.Before(history[points[j]].At) })
	// Walk the immediate predecessors; filtering mismatches first could bridge a break.
	start := len(points)
	for i := start - 1; i >= 0; i-- {
		point := history[points[i]]
		gap := before.Sub(point.At)
		if gap <= 0 || gap > quotaForecastMaxGap || !point.At.After(omittedAt) ||
			point.AccountGeneration != generation || !point.Window.ResetsAt.Equal(resetAt) ||
			(i > 0 && point.At.Equal(history[points[i-1]].At)) {
			break
		}
		start, before = i, point.At
	}
	var samples []usagelimit.Sample
	for _, index := range points[start:] {
		samples = append(samples, history[index].Sample)
	}
	return samples
}
