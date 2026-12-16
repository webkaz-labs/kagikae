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
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
	"github.com/webkaz-labs/kagikae/internal/secret"
	"github.com/webkaz-labs/kagikae/internal/state"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

type quotaSnapshot struct {
	SchemaVersion     int                                      `json:"schema_version"`
	Phase             constants.QuotaPhase                     `json:"phase,omitempty"`
	RefreshProjection bool                                     `json:"refresh_projection,omitempty"`
	Event             constants.QuotaEvent                     `json:"event"`
	ObservedAt        time.Time                                `json:"observed_at"`
	Accounts          reportschema.List[quotaAccount]          `json:"accounts"`
	SharedClaudeUsage *usageJSON                               `json:"shared_claude_usage,omitempty"`
	SelectionState    constants.QuotaSelectionState            `json:"selection_state"`
	GlobalIsolated    *reportschema.List[globalIsolatedStatus] `json:"global_isolated,omitempty"`
	GlobalSelection   *reportschema.List[globalSelection]      `json:"global_selection,omitempty"`
	LaunchCandidates  *quotaLaunchCandidates                   `json:"launch_candidates,omitempty"`
	// ClaudePlaintextFallback is set by quotaInventory for every snapshot
	// (claudeKeychainOnlyFallbacks).
	ClaudePlaintextFallback *reportschema.List[string] `json:"claude_plaintext_fallback,omitempty"`
	// ClaudePlaintextMoves is set on the complete snapshot of a scheduled tick
	// that decided about a plaintext Claude credential (watchClaudePlaintextMoves).
	ClaudePlaintextMoves []claudePlaintextMove `json:"claude_plaintext_moves,omitempty"`

	// userSettingsAccount is claudeUserSettingsReferenceAccount when the
	// selection is known; setAccountDecisions marks its row.
	userSettingsAccount  string
	cacheUnreadable      bool
	clockReversed        bool
	managedFallback      map[toolAccount]managedCodexReceipt
	managedCodexReceipts map[string]managedCodexReceipt
	managedCodexStored   map[string]managedCodexReceipt
}

type quotaAccount struct {
	Tool                   constants.ToolName                     `json:"tool"`
	Account                string                                 `json:"account"`
	Active                 *bool                                  `json:"active,omitempty"`
	Credential             constants.CredentialState              `json:"credential,omitempty"`
	ReloginBy              string                                 `json:"relogin_by,omitempty"`
	SharedLoginObservation *claudeLoginObservation                `json:"shared_config_login_observation,omitempty"`
	SharedConfigLoginAt    time.Time                              `json:"shared_config_login_at,omitzero"`
	ReloginWarningStore    constants.ReloginWarningStore          `json:"relogin_warning_store,omitempty"`
	ReloginCommand         []string                               `json:"relogin_command,omitempty"`
	UserSettingsReference  bool                                   `json:"user_settings_reference,omitempty"`
	State                  constants.QuotaWatchState              `json:"state"`
	UnavailableReason      string                                 `json:"unavailable_reason,omitempty"`
	RequestAuthentication  constants.QuotaRequestAuthentication   `json:"request_authentication,omitempty"`
	ManagedLogin           constants.QuotaManagedLogin            `json:"managed_login,omitempty"`
	LiveFileStatus         constants.QuotaLiveFileStatus          `json:"live_file_status,omitempty"`
	SampledSnapshotAt      string                                 `json:"sampled_snapshot_at,omitempty"`
	Usage                  *usageJSON                             `json:"usage,omitempty"`
	Forecasts              reportschema.List[usagelimit.Forecast] `json:"forecasts"`
	QuotaHistory           []usagelimit.Forecast                  `json:"quota_history,omitempty"`
	QuotaGeneration        string                                 `json:"quota_generation,omitempty"`
	QuotaPreviousPeriods   []quotaPreviousPeriod                  `json:"quota_previous_periods,omitzero"`

	generation               string
	lineage                  quotaGenerations
	launchEvidence           *quotaLaunchEvidence
	claudePreviousPeriods    [2]quotaPreviousPeriod
	statuslineResets         []quotaPreviousPeriod
	managedQuotaDue          bool
	managedQuotaAttempted    bool
	liveFileFailure          quotaLiveFileFailure
	liveFileSampledAt        time.Time
	savedReadFailureReplayAt time.Time
}

// quotaLiveFileFailure is why a row's live credential file was not sampled: a
// QuotaLiveFileStatus other than sampled.
type quotaLiveFileFailure constants.QuotaLiveFileStatus

const (
	quotaLiveFileNotSelected = quotaLiveFileFailure(constants.QuotaLiveFileNotSelected)
	quotaLiveFileUnverified  = quotaLiveFileFailure(constants.QuotaLiveFileUnverified)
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
	historyCutoff   time.Time
	firstResponseAt time.Time
	windows         map[quotaWindowKey][]usagelimit.Sample
	// lineage is set for a canonical Claude saved-login series whose capture
	// continues earlier ones (quotaChainGenerations).
	lineage quotaGenerations
	// carried holds a replaced capture's chains until this capture's first
	// accepted saved-login response extends them (quotaSeries.carry).
	carried map[quotaWindowKey][]usagelimit.Sample
	// continued reports that the latest accepted response extended a carried
	// chain, so the credential change did not restart its forecast.
	continued bool
}
type quotaProbe struct {
	prober               adapter.UsageProber
	saved                *http.Request
	readLive             func(createLock bool) (req *http.Request, checkResponse func([]byte) bool, resolvedAt time.Time, attempted bool)
	liveFileFailure      quotaLiveFileFailure
	liveCandidate        bool
	savedChecked         bool
	savedAccessExpiredAt time.Time
	savedReadFailed      bool
	store                *claudeStoreProbe
	// savedFinding is what the saved read itself established: an unreadable
	// own credential or a confirmed expiry (docs/CLI.md § Watch stream, ranks 2
	// and 5).
	savedFinding string
	// noRequestReason is the lower-ranked reason when the probe forms no
	// request and no saved finding applies.
	noRequestReason string
}

// requestScope identifies the credential a saved or store probe would use.
func (p quotaProbe) requestScope(tool string) quotaRequestScope {
	if p.store != nil {
		return p.store.scope
	}
	return quotaProbeScope(p.saved, tool)
}

type quotaAttempt struct {
	at         time.Time
	generation string
}

type quotaCollector struct {
	reportClaudeDeadline   bool
	reportManagedLogin     bool
	replayManagedCodex     bool
	managedCodexReadings   map[string]managedCodexQuotaReading
	launchRejections       map[toolAccount]quotaLaunchRejection
	claudeLogins           claudeLoginChecks
	readLiveQuota          func(context.Context, *state.State, account.Account, bool) ([]byte, bool)
	readManagedCodexQuota  func(context.Context, *state.State, account.Account, bool) ([]byte, bool)
	sharedCodexAccount     string
	sharedFullInventory    bool
	selectedCodexFile      bool
	reportForecastTrend    bool
	reportLaunchCandidates bool
	revokeHistorySeed      func(toolAccount, string) error
	app                    *App
	history                []quotaHistorySample
	canSeed                map[toolAccount]bool
	series                 map[toolAccount]*quotaSeries
	attempts               map[toolAccount]quotaAttempt
	lastTick               time.Time
	scheduleFrom           time.Time
	owners                 *sharedUsageOwners
	displayOwners          sharedUsageOwners
	retained               map[toolAccount]quotaSampledRow
	claudeStoreStart       int
	// appServerSeries keeps verified managed App Server responses apart from
	// the GET series in series, so a request on either route cannot reset or
	// extend the other. appServerSeed allows one restart seed per account.
	appServerSeries map[toolAccount]*quotaSeries
	appServerSeed   map[toolAccount]bool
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
	appServerSeed := map[toolAccount]bool{}
	if len(history) > 0 {
		cutoff := app.Now().Add(-quotaHistoryRetention)
		for _, sample := range history {
			if sample.At.Before(cutoff) {
				continue
			}
			key := toolAccount{string(sample.Tool), sample.Account}
			if sample.CodexSource == "" {
				canSeed[key] = true
			} else if sample.canSeedCodexAppServer() {
				appServerSeed[key] = true
			}
		}
	}
	return &quotaCollector{
		app: app, history: history, canSeed: canSeed, appServerSeed: appServerSeed,
		series: map[toolAccount]*quotaSeries{}, attempts: map[toolAccount]quotaAttempt{},
	}
}

func (c *quotaCollector) attemptedAt(key toolAccount, generation string) time.Time {
	attempt := c.attempts[key]
	if key.tool == constants.ToolCodex && attempt.generation != generation {
		return time.Time{}
	}
	return attempt.at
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
	acquisition := make(quotaAcquisition)
	defer acquisition.release()
	return c.collectUsageWithAcquisition(ctx, includeLocalUsage, gapsOnly, publishBaseline, acquisition, nil)
}

func (c *quotaCollector) collectUsageWithAcquisition(ctx context.Context, includeLocalUsage, gapsOnly bool, publishBaseline func(quotaSnapshot) error, acquisition quotaAcquisition, stageClaudeCache func(func())) (quotaSnapshot, []quotaHistorySample, error) {
	start := c.app.Now()
	now := start.UTC()
	if !gapsOnly {
		// Reuse only checks made since this scheduled tick.
		c.claudeLogins = claudeLoginChecks{}
	}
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
		clear(c.appServerSeries)
		clear(c.appServerSeed)
	}
	if !initial && now.Before(c.lastTick) {
		reverseClock()
	}
	c.lastTick = start
	c.scheduleFrom = start
	baselineDue := includeLocalUsage && initial && publishBaseline != nil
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
	if !baselineDue {
		acquisition.take(ctx, c.app, probeAccounts)
	}
	var cache, remoteCache, displayHistory usageCache
	var base []usageEntry
	var writable bool
	var fallback map[toolAccount]usageView
	var localReset map[toolAccount]bool
	projectCache := func() {
		cache, writable = loadUsageCache(c.app.Paths.UsageCacheFile())
		base = slices.Clone(cache.Entries)
		cache.discardObsoleteProviderReadings(inventory, now)
		report.cacheUnreadable = !writable
		// Preserve GET eligibility before the local resolver updates working entries.
		remoteCache = usageCache{Entries: slices.Clone(cache.Entries)}
		displayHistory = remoteCache
		if !includeLocalUsage {
			return
		}
		localReset = map[toolAccount]bool{}
		report.Phase = constants.QuotaPhaseComplete
		displayCache := usageCache{Entries: append([]usageEntry(nil), cache.Entries...)}
		fallback, report.SharedClaudeUsage, report.managedFallback = c.projectLocalUsage(ctx, inventory, st, now, &displayCache, &cache)
		report.managedCodexStored = displayCache.managedCodex
		displayHistory = displayCache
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
				working.ProbedAt, working.ProbeCapturedAt = entry.ProbedAt, entry.ProbeCapturedAt
				cache.upsert(working)
			}
		}
	}
	projectCache()
	for _, acc := range captured {
		if err := ctx.Err(); err != nil {
			return report, nil, err
		}
		key := toolAccount{acc.Tool, acc.Name}
		row := newQuotaAccount(acc, st, report.SelectionState)
		cred := credentials[key]
		row.Credential, row.ReloginBy = cred.State, stampOrEmpty(cred.ReloginBy)
		if baselineDue && (acc.Tool != constants.ToolCodex || !acc.CapturedAt.After(now)) {
			probe := c.prepareQuotaProbe(ctx, be, acc, st, func() time.Time { return now }, true)
			if probe.requestScope(acc.Tool) != (quotaRequestScope{}) || probe.liveCandidate {
				row.State = constants.QuotaPending
			}
		}
		if c.sharedCodexAccount != "" && !c.watchesAccount(acc) && fallback[key].Delivery == constants.UsageDeliveryCacheReplay {
			row.State = constants.QuotaCacheReplay
		}
		row.Usage = fallback[key].report()
		row.statuslineResets = fallback[key].statuslineResets
		if c.reportLaunchCandidates {
			row.launchEvidence = &quotaLaunchEvidence{capturedAt: acc.CapturedAt, credential: cred, usage: fallback[key]}
		}
		row.claudePreviousPeriods = displayHistory.previousClaudePeriods(acc, now)
		report.Accounts = append(report.Accounts, row)
	}
	if baselineDue {
		baseline := report
		baseline.Accounts = append([]quotaAccount{}, report.Accounts...)
		baseline.Phase = constants.QuotaPhaseBaseline
		baseline.ObservedAt = c.app.Now().UTC()
		if clockReversed || baseline.ObservedAt.Before(now) {
			baseline.clockReversed = true
			baseline.managedFallback = nil
			for i := range baseline.Accounts {
				baseline.Accounts[i].discardFutureQuotaReplay(baseline.ObservedAt)
			}
		}
		if err := ctx.Err(); err != nil {
			return report, nil, err
		}
		if err := publishBaseline(baseline); err != nil {
			return report, nil, err
		}
		if acquisition.take(ctx, c.app, probeAccounts) {
			afterBaseline := c.app.Now().UTC()
			if afterBaseline.Before(baseline.ObservedAt) {
				reverseClock()
			} else {
				now, report.ObservedAt = afterBaseline, afterBaseline
			}
			projectCache()
			for i := range report.Accounts {
				row := &report.Accounts[i]
				view := fallback[toolAccount{string(row.Tool), row.Account}]
				row.Usage = view.report()
				row.statuslineResets = view.statuslineResets
				if row.launchEvidence != nil {
					row.launchEvidence.usage = view
				}
				row.claudePreviousPeriods = displayHistory.previousClaudePeriods(captured[i], now)
			}
		}
	}
	if c.managedCodexReadings != nil {
		for i, acc := range captured {
			if acc.Tool != constants.ToolCodex || !c.watchesAccount(acc) || acc.CapturedAt.After(now) {
				continue
			}
			row := &report.Accounts[i]
			entry, _ := remoteCache.byAccount(acc.Tool, acc.Name)
			gapCovered := gapsOnly && quotaGapCovered(acc.Tool, fallback[toolAccount{acc.Tool, acc.Name}], entry, now)
			prior := c.managedCodexReadings[acc.Name]
			row.managedQuotaDue = !clockReversed && writable && !acquisition.blocked(acc.Tool) &&
				(!gapCovered || prior.generation != row.generation || prior.lastCheck.IsZero()) &&
				!entry.codexBackedOff(acc.CapturedAt, now)
		}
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
	savedClaudeResponses := map[toolAccount]usageEntry{}
	admissionCache := usageCache{Entries: base}
	previous := c.retained
	if includeLocalUsage {
		c.retained = make(map[toolAccount]quotaSampledRow, len(previous))
	}
	var captureLease *lock.Lock
	defer func() { captureLease.Release() }()
	var claudeStoreDeadline time.Time
	var claudeStoreRows []int
	if c.sharedCodexAccount == "" && c.app.claudeStoreQuotaEnabled() {
		for i, acc := range captured {
			if claudeStoreQuotaCandidate(acc) {
				claudeStoreRows = append(claudeStoreRows, i)
			}
		}
	}
	var claudeStoreOffset, claudeStoreIndex int
	if len(claudeStoreRows) > 1 {
		claudeStoreOffset = c.claudeStoreStart % len(claudeStoreRows)
	}
	for index := range captured {
		i := index
		if claudeStoreIndex < len(claudeStoreRows) && index == claudeStoreRows[claudeStoreIndex] {
			// The report keeps its original order even when a slow account used
			// the SDK budget and the next pass starts with a different account.
			i = claudeStoreRows[(claudeStoreIndex+claudeStoreOffset)%len(claudeStoreRows)]
			claudeStoreIndex++
		}
		acc := captured[i]
		captureLease.Release()
		captureLease = nil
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
		historyCutoff := entry.claudeHistoryCutoff(acc.CapturedAt)
		if series := c.series[key]; series != nil && series.generation == generation {
			series.applyHistoryCutoff(historyCutoff)
		}
		if prior, ok := previous[key]; ok && !prior.responseAt.After(historyCutoff) {
			delete(previous, key)
		}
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
			if report.managedCodexReceipts[acc.Name].ReceivedAt.IsZero() && !clockReversed {
				cache.markFailedProbe(key, acc.CapturedAt, c.attempts[key].at.UTC())
				cacheChanged = true
			}
			if prior, ok := previous[key]; ok && prior.generation == generation {
				c.retained[key] = prior
			}
			report.Accounts[i] = row
			continue
		}
		gapCovered := gapsOnly && quotaGapCovered(acc.Tool, local, entry, now)
		canonicalClaude := acc.Tool == constants.ToolClaude && canonicalClaudeQuotaCapture(acc)
		var claudeFrontier time.Time
		if canonicalClaude {
			admissionEntry, _ := admissionCache.byAccount(acc.Tool, acc.Name)
			claudeFrontier = admissionEntry.claudeAcquisitionFrontier(acc.CapturedAt)
			if claudeFrontier.After(now) {
				cache.upsert(admissionEntry)
			}
		}
		deferRequest := acquisition.blocked(acc.Tool) || (canonicalClaude || acc.Tool == constants.ToolCodex) && acc.CapturedAt.After(now)
		if acc.Tool == constants.ToolCodex && !deferRequest && !gapCovered && backendErr == nil {
			captureLease, deferRequest = c.app.lockQuotaCapture(ctx, acc)
			if captureLease == nil && !deferRequest && row.launchEvidence != nil {
				row.launchEvidence.capturedAt = time.Time{}
			}
		}
		keepDeferred := func() {
			row.State = constants.QuotaCooldown
			if !includeLocalUsage && cached && entry.Origin == constants.UsageOriginRemote {
				row.Usage = cachedUsageView(entry, usagelimit.Fresh(entry.Windows, now), now).report()
			}
			if prior, ok := previous[key]; ok && prior.generation == generation {
				c.retained[key] = prior
			}
			report.Accounts[i] = row
		}
		if deferRequest {
			keepDeferred()
			continue
		}
		if gapCovered {
			if local.Delivery == constants.UsageDeliveryCacheReplay {
				row.State = constants.QuotaCacheReplay
			}
			prior, known := previous[key]
			series := c.series[key]
			canCheckScope := backendErr == nil || c.app.claudeStoreQuotaEnabled() && claudeStoreQuotaCandidate(acc)
			if !clockReversed && !claudeFrontier.After(now) && canCheckScope && (series != nil || c.canSeed[key]) {
				probe := c.prepareQuotaProbe(ctx, be, acc, st, c.app.Now, false)
				c.checkProjectedQuotaScope(key, probe, generation, quotaChainGenerations(acc), entry, now, writable, true)
				if known && writable && c.retainProjectedQuota(key, probe, generation, &prior, &row, local, entry, now) {
					c.retained[key] = prior
				}
			}
			report.Accounts[i] = row
			continue
		}
		row.State = constants.QuotaWatchUnavailable
		// The baseline and earlier requests can outlast this capture's expiry.
		var probe quotaProbe
		if acc.Tool == constants.ToolCodex {
			if captureLease != nil {
				probe = c.prepareQuotaProbe(secret.WithReadCache(ctx), be, acc, st, c.app.Now, false)
				if probe.saved == nil {
					captureLease.Release()
				}
			} else if backendErr == nil {
				probe.noRequestReason = constants.QuotaCaptureUnverified
			} else {
				probe.noRequestReason = constants.QuotaSavedCredentialUnreadable
			}
		} else {
			probe = c.prepareQuotaProbe(ctx, be, acc, st, c.app.Now, false)
		}
		if err := ctx.Err(); err != nil {
			return report, nil, err
		}
		req := probe.saved
		scope := probe.requestScope(acc.Tool)
		live := scope == (quotaRequestScope{}) && probe.readLive != nil
		var checkLiveResponse func([]byte) bool
		probeStart := c.app.Now()
		probeAt := probeStart.UTC()
		if !clockReversed && (probeAt.Before(managedObservedAt) || probeAt.Before(probe.savedAccessExpiredAt)) {
			reverseClock()
		}
		lastAttempt := c.attemptedAt(key, generation)
		admissionBlock := func() constants.QuotaWatchState {
			switch {
			case clockReversed:
				return constants.QuotaWatchClockReversed
			case !writable, canonicalClaude && c.app.usageClient == nil:
				return constants.QuotaWatchUnavailable
			case cached && quotaRemoteCacheCurrent(entry, probeAt):
				return constants.QuotaCacheReplay
			case claudeFrontier.After(now) || claudeFrontier.After(probeAt):
				return constants.QuotaWatchClockReversed
			case acc.Tool == constants.ToolCodex && entry.codexBackedOff(acc.CapturedAt, probeAt),
				acc.Tool != constants.ToolCodex && cached && entry.ProbedAt != nil && probeAt.Sub(*entry.ProbedAt) < usageReadingTTL,
				!lastAttempt.IsZero() && probeStart.Sub(lastAttempt) < usageReadingTTL:
				return constants.QuotaCooldown
			}
			return ""
		}
		blocked := admissionBlock()
		blockedReason := func(blocked constants.QuotaWatchState) string {
			if blocked == constants.QuotaWatchUnavailable && !writable && !gapsOnly {
				return constants.QuotaUsageCacheUnreadable
			}
			return ""
		}
		if canonicalClaude && scope != (quotaRequestScope{}) && blocked == "" {
			var busy bool
			captureLease, busy = c.app.lockQuotaCapture(ctx, acc)
			switch {
			case busy:
				keepDeferred()
				continue
			case captureLease == nil:
				probe = quotaProbe{noRequestReason: constants.QuotaCaptureUnverified}
				req, scope = nil, quotaRequestScope{}
				if row.launchEvidence != nil {
					row.launchEvidence.capturedAt = time.Time{}
				}
			default:
				priorProbeAt := probeAt
				probe = c.prepareQuotaProbe(secret.WithReadCache(ctx), be, acc, st, func() time.Time {
					checkedAt := c.app.Now()
					if checkedAt.Before(priorProbeAt) {
						reverseClock()
					}
					return checkedAt
				}, false)
				req = probe.saved
				scope = probe.requestScope(acc.Tool)
				probeStart = c.app.Now()
				probeAt = probeStart.UTC()
				if probeAt.Before(priorProbeAt) || probeAt.Before(probe.savedAccessExpiredAt) {
					reverseClock()
				}
				blocked = admissionBlock()
			}
			if err := ctx.Err(); err != nil {
				return report, nil, err
			}
		}
		revokeUnavailableSeed := func(at time.Time) error {
			if !gapsOnly && probe.savedChecked && !clockReversed && !at.Before(probeAt) && !at.Before(latestEvidenceAt) && c.revokeHistorySeed != nil {
				return c.revokeHistorySeed(key, generation)
			}
			return nil
		}
		if scope == (quotaRequestScope{}) && !live {
			row.liveFileFailure = probe.liveFileFailure
			var reason string
			if !gapsOnly && !clockReversed {
				reason = probe.noRequestReason
			}
			if probe.savedFinding == constants.QuotaSavedAccessExpired && !clockReversed && reason == "" {
				// A store reason found before any read began outranks the expiry.
				// A gap refresh omits store reasons and still names an expiry its
				// own saved read found.
				reason = constants.QuotaSavedAccessExpired
				if probe.savedAccessExpiredAt.After(latestEvidenceAt) {
					latestEvidenceAt = probe.savedAccessExpiredAt
				}
			}
			if probe.savedReadFailed {
				replayAt := entry.ObservedAt
				if entry.SnapshotAt.After(replayAt) {
					replayAt = entry.SnapshotAt
				}
				if !includeLocalUsage && cached && entry.Origin == constants.UsageOriginRemote &&
					entry.CapturedAt.Equal(acc.CapturedAt) && !replayAt.After(probeAt) {
					row.Usage = cachedUsageView(entry, usagelimit.Fresh(entry.Windows, probeAt), probeAt).report()
					if row.Usage != nil {
						row.savedReadFailureReplayAt = replayAt
						if replayAt.After(latestEvidenceAt) {
							latestEvidenceAt = replayAt
						}
					}
				}
				// Only a tick that admits a request confirms the failure; otherwise the
				// lower-ranked reason stands.
				if !gapsOnly && blocked == "" && !probeAt.Before(now) {
					// The first read preceded the lease. Confirm that it still names this capture.
					if captureLease == nil {
						captureLease, _ = c.app.lockQuotaCapture(ctx, acc)
					}
					if captureLease == nil {
						reason = constants.QuotaCaptureUnverified
					} else {
						reason = constants.QuotaSavedCredentialUnreadable
						if probeAt.After(latestEvidenceAt) {
							latestEvidenceAt = probeAt
						}
					}
				}
			}
			row.setUnavailableReason(reason, generation)
			captureLease.Release()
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
			view = usageView{
				Source: constants.UsageSourceCache, ObservedAt: entry.ObservedAt, Windows: usagelimit.Fresh(entry.Windows, probeAt),
				Delivery: constants.UsageDeliveryCacheReplay, claudeProviderAt: entry.claudeProviderReceiptAt(probeAt),
			}
		}
		if blocked != "" {
			captureLease.Release()
		}
		if live {
			allowFileRequest := !gapsOnly || c.selectedCodexFile || c.readManagedCodexQuota != nil
			if blocked == "" && (!allowFileRequest || c.app.usageClient == nil) {
				blocked = constants.QuotaWatchUnavailable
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
				row.UnavailableReason = blockedReason(blocked)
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
				row.State = constants.QuotaWatchClockReversed
				scope = quotaRequestScope{}
			}
			if scope == (quotaRequestScope{}) || checkLiveResponse == nil {
				if !attemptedRead && c.sharedCodexAccount == "" {
					if err := revokeUnavailableSeed(c.app.Now().UTC()); err != nil {
						return report, nil, err
					}
				}
				if !attemptedRead && !gapsOnly && row.State == constants.QuotaWatchUnavailable {
					// The saved capture was not an expired one the file could replace.
					row.UnavailableReason = constants.QuotaSavedCredentialUnusable
				}
				if row.State == constants.QuotaWatchUnavailable && attemptedRead {
					checkedAt := c.app.Now().UTC()
					if checkedAt.Before(probeAt) {
						reverseClock()
						row.State = constants.QuotaWatchClockReversed
					} else {
						row.liveFileFailure = quotaLiveFileUnverified
						if !gapsOnly {
							// The file trial applies only to an expired capture.
							row.UnavailableReason = constants.QuotaSavedAccessExpired
						}
						if checkedAt.After(latestEvidenceAt) {
							latestEvidenceAt = checkedAt
						}
					}
				}
				c.discardQuotaContinuity(key)
				delete(c.series, key)
				report.Accounts[i] = row
				continue
			}
			probeStart, probeAt = resolvedAt, resolvedAt.UTC()
		}
		if !clockReversed {
			c.observeLaunchRequestScope(key, generation, scope)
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
			seedHistory := series == nil && c.canSeed[key] && scope.endpoint != claudeStoreQuotaScope &&
				(acc.Tool != constants.ToolClaude || canonicalClaude)
			next := &quotaSeries{
				scope: scope, generation: generation, live: live, seedHistory: seedHistory, historyCutoff: historyCutoff,
				windows: map[quotaWindowKey][]usagelimit.Sample{},
			}
			if !live && canonicalClaude && scope.endpoint != claudeStoreQuotaScope {
				next.lineage = quotaChainGenerations(acc)
				if generationChanged && next.lineage.continuesSeries(series, scope) {
					next.carry(series)
				}
			}
			series = next
			c.series[key] = series
		}
		if len(series.carried) > 0 {
			// entry already dropped the replaced capture's provider readings;
			// base still holds what another process recorded.
			stored := usageCache{Entries: base}
			recorded, _ := stored.byAccount(acc.Tool, acc.Name)
			newest := recorded.newestProviderEvidence()
			if at := entry.newestProviderEvidence(); at.After(newest) {
				newest = at
			}
			series.dropOutdatedCarry(newest)
		}
		responseRejected := false
		switch {
		case blocked != "":
			row.State = blocked
			row.UnavailableReason = blockedReason(blocked)
		default:
			savedReceipt := !live && (acc.Tool != constants.ToolClaude || captureLease != nil)
			var reading usagelimit.Reading
			var ok, rejected bool
			var storeFailure claudeStoreQuotaFailure
			var status int
			attempted := true
			if probe.store == nil {
				reading, ok, status, rejected = c.app.doUsageProbe(ctx, probe.prober, req, probeAt, checkLiveResponse)
				if status == http.StatusUnauthorized {
					// Invalidate the rejected scope before attempting SDK recovery.
					if c.revokeHistorySeed != nil {
						if err := c.revokeHistorySeed(key, generation); err != nil {
							captureLease.Release()
							return report, nil, err
						}
					}
					if canonicalClaude && captureLease != nil && ctx.Err() == nil {
						probe.store = c.app.claudeStoreQuotaProbe(ctx, acc)
					}
				}
			}
			if probe.store != nil {
				if claudeStoreDeadline.IsZero() {
					claudeStoreDeadline = time.Now().Add(claudeStoreQuotaBudget)
					if len(claudeStoreRows) > 1 {
						c.claudeStoreStart = (claudeStoreIndex + claudeStoreOffset) % len(claudeStoreRows)
					}
				}
				storeContext, cancel := context.WithDeadline(ctx, claudeStoreDeadline)
				var started bool
				reading, ok, started, storeFailure = probe.store.read(storeContext)
				cancel()
				attempted = started || status == http.StatusUnauthorized
			}
			if attempted {
				c.attempts[key] = quotaAttempt{at: probeStart, generation: generation}
				// Earlier accounts may finish faster on the following tick.
				c.scheduleFrom = probeStart
			}
			captureLease.Release()
			responseRejected = rejected
			if err := ctx.Err(); err != nil {
				return report, nil, err
			}
			if responseRejected || status == http.StatusUnauthorized {
				c.discardQuotaContinuity(key)
			}
			if status == http.StatusUnauthorized {
				row.RequestAuthentication = constants.QuotaRequestAuthRejected
				c.recordLaunchRejection(key, generation, scope)
			}
			completed := c.app.Now().UTC()
			if completed.Before(probeAt) {
				reverseClock()
				clear(series.windows)
				row.State = constants.QuotaWatchClockReversed
				break
			}
			windows := usagelimit.Normalize(usagelimit.Fresh(reading.Windows, completed))
			if status == http.StatusUnauthorized {
				ok = ok && len(windows) > 0
				if ok {
					scope = probe.store.scope
					series = &quotaSeries{scope: scope, generation: generation, historyCutoff: probeAt, windows: map[quotaWindowKey][]usagelimit.Sample{}}
					c.series[key] = series
					row.RequestAuthentication = ""
				}
			}
			showStoreFallback := status != http.StatusUnauthorized && storeFailure == claudeStoreQuotaCredentialFallback && !gapsOnly
			if ok && len(windows) > 0 {
				if row.launchEvidence != nil {
					row.launchEvidence.acceptedResponse = true
				}
				if completed.After(latestEvidenceAt) {
					latestEvidenceAt = completed
				}
				view = usageView{Source: constants.UsageSourceCache, ObservedAt: probeAt, Windows: windows, Delivery: constants.UsageDeliveryRemoteResponse, ResponseAt: completed}
				view.elapsedCodexFiveHour = acc.Tool == constants.ToolCodex && hasElapsedFiveHour(reading.Windows, completed)
				view.savedClaudeResponse = acc.Tool == constants.ToolClaude && savedReceipt
				row.State = constants.QuotaSampled
				if live {
					row.liveFileSampledAt = completed
				}
				row.Forecasts, samples = c.appendSamples(key, series, view, samples)
				updated := usageEntry{
					Tool: acc.Tool, Account: acc.Name, Origin: constants.UsageOriginRemote,
					ObservedAt: probeAt, CapturedAt: acc.CapturedAt, Windows: windows, providerResponse: true,
					CodexFiveHourElapsed: view.elapsedCodexFiveHour,
				}
				row.claudePreviousPeriods = [2]quotaPreviousPeriod{}
				if view.savedClaudeResponse {
					updated.recordClaudeReceipt(completed, completed)
					updated.recordClaudePreviousPeriods(entry, reading.Windows)
					row.claudePreviousPeriods = updated.previousClaudePeriods(acc.CapturedAt, completed)
					savedClaudeResponses[key] = updated
				} else {
					if savedReceipt {
						updated.ResponseAt = completed
						savedResponses[key] = true
					}
					cache.upsert(updated)
				}
			} else if ok && canonicalClaude && savedReceipt {
				if completed.After(latestEvidenceAt) {
					latestEvidenceAt = completed
				}
				updated := usageEntry{
					Tool: acc.Tool, Account: acc.Name, Origin: constants.UsageOriginRemote,
					ObservedAt: probeAt, CapturedAt: acc.CapturedAt, Windows: []usagelimit.Window{}, ProbedAt: &probeAt,
					providerResponse: true,
				}
				updated.recordClaudeReceipt(completed, completed)
				updated.recordClaudePreviousPeriods(entry, reading.Windows)
				row.claudePreviousPeriods = updated.previousClaudePeriods(acc.CapturedAt, completed)
				savedClaudeResponses[key] = updated
				row.State = constants.QuotaWatchUnavailable
				if !gapsOnly {
					row.UnavailableReason = constants.QuotaNoWindows
				}
				view = usageView{}
				if fallback != nil { // a provider-only watch projects no local usage
					fallback[key] = local.withoutClaudeProviderReplay()
				}
				c.discardQuotaContinuity(key)
				series.applyHistoryCutoff(completed)
			} else if attempted || showStoreFallback {
				row.State = constants.QuotaRequestFailed
				if showStoreFallback {
					row.UnavailableReason = constants.QuotaClaudeCredentialFallback
				}
				if status != http.StatusUnauthorized && storeFailure == claudeStoreQuotaCredentialChanged && !gapsOnly {
					row.UnavailableReason = constants.QuotaClaudeRevisionChanged
				}
				if status != http.StatusUnauthorized && storeFailure == claudeStoreQuotaWorkerWaitEnded && !gapsOnly {
					row.UnavailableReason = constants.QuotaClaudeWorkerWaitEnded
				}
				if attempted {
					series.carried = nil
					cache.markFailedProbe(key, acc.CapturedAt, probeAt)
				}
			} else {
				// The store read ended before its client started.
				row.State = constants.QuotaWatchUnavailable
				// The store was this row's recovery path; its reason is the actionable one.
				reason := claudeStoreFailureReasons[storeFailure]
				if reason == "" || gapsOnly {
					reason = probe.savedFinding
					if reason == constants.QuotaSavedCredentialUnreadable && (gapsOnly || captureLease == nil) {
						reason = ""
					}
				}
				row.setUnavailableReason(reason, generation)
			}
			cacheChanged = cacheChanged || attempted
		}
		if changed && (probe.store == nil || row.State == constants.QuotaSampled) && (row.State != constants.QuotaSampled || !series.continued) {
			row.State = constants.QuotaCredentialChanged
			row.keepReasonWithState()
		}
		displayProjection := includeLocalUsage && view.Delivery != constants.UsageDeliveryRemoteResponse
		if displayProjection {
			view = fallback[key]
		} else if acc.Tool == constants.ToolClaude {
			view = view.withClaudeStatusline(local, view.savedClaudeResponse, view.ResponseAt, view.ResponseAt)
			displayProjection = includeLocalUsage && view.Delivery != constants.UsageDeliveryRemoteResponse
			row.Forecasts = slices.DeleteFunc(row.Forecasts, func(f usagelimit.Forecast) bool {
				return !slices.ContainsFunc(view.Windows, func(w usagelimit.Window) bool { return f.ID == w.ID && f.Minutes == w.Minutes })
			})
		} else {
			view = view.withStatusline(local)
		}
		row.Usage = view.report()
		if row.launchEvidence != nil {
			row.launchEvidence.usage = view
		}
		claudeReplayClockReversed := claudeFrontier.After(now) || claudeFrontier.After(probeAt)
		if !view.empty() && !live && !clockReversed && !claudeReplayClockReversed && row.State == constants.QuotaCacheReplay {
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
				if clockReversed || row.State == constants.QuotaWatchClockReversed || clockBeforeResponse || claudeReplayClockReversed {
					f.State, f.Basis, f.SecondsToLimit = constants.ForecastClockReversed, constants.UsageTimeBasisUnknown, nil
				}
				row.Forecasts = append(row.Forecasts, f)
			}
		}
		report.Accounts[i] = row
		if c.retained != nil && row.Usage != nil && row.State == constants.QuotaSampled && series.generation != "" &&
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
	clockEvidenceInvalid := clockReversed || report.ObservedAt.Before(latestEvidenceAt)
	if clockEvidenceInvalid {
		samples = c.discardQuotaClockEvidence(&report, samples)
	} else if c.managedCodexReadings != nil {
		for i := range report.Accounts {
			row := &report.Accounts[i]
			samples = c.applyManagedCodexReading(row, report.managedCodexReceipts[row.Account].ReceivedAt, report.ObservedAt, samples)
		}
	}
	if writable && (cacheChanged || includeLocalUsage && !gapsOnly && c.sharedCodexAccount == "") {
		cachePath := c.app.Paths.UsageCacheFile()
		if !clockEvidenceInvalid {
			for _, entry := range savedClaudeResponses {
				entry.recordClaudeReceipt(entry.ResponseAt, report.ObservedAt)
				cache.upsert(entry)
			}
			if stageClaudeCache != nil && len(savedClaudeResponses) > 0 {
				isStaged := func(entry usageEntry) bool {
					_, ok := savedClaudeResponses[toolAccount{entry.Tool, entry.Account}]
					return ok
				}
				isUnstaged := func(entry usageEntry) bool { return !isStaged(entry) }
				claudeBase := slices.DeleteFunc(slices.Clone(base), isUnstaged)
				claudeCache := usageCache{Entries: slices.DeleteFunc(slices.Clone(cache.Entries), isUnstaged)}
				stageClaudeCache(func() { claudeCache.commit(cachePath, claudeBase, acquisition) })
				base = slices.DeleteFunc(base, isStaged)
				cache.Entries = slices.DeleteFunc(cache.Entries, isStaged)
			}
		}
		for i := range cache.Entries {
			entry := &cache.Entries[i]
			if clockEvidenceInvalid {
				entry.providerResponse = false
			}
			if savedResponses[toolAccount{entry.Tool, entry.Account}] {
				if clockEvidenceInvalid {
					entry.ResponseAt = time.Time{}
					entry.discardUnverifiedClaudeReceipt()
				} else {
					entry.SnapshotAt = report.ObservedAt
				}
			}
		}
		cache.commit(cachePath, base, acquisition)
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
		row := &report.Accounts[i]
		row.SharedConfigLoginAt = c.app.claudeSharedLoginAt(ctx, acc, report.ObservedAt)
		if c.reportClaudeDeadline && !gapsOnly {
			row.SharedLoginObservation = c.claudeLogins.observe(observationCtx, c.app, acc, report.ObservedAt, false)
		}
		c.app.recordLaunchManagedLogin(observationCtx, &report, row, acc, &c.claudeLogins, gapsOnly)
	}
	return report, samples, ctx.Err()
}

func quotaLocalResetChanged(local usageView, cached usageEntry) bool {
	var tolerance time.Duration
	if cached.Tool == constants.ToolClaude {
		// The local file holds statusline resets; the cache holds provider ones.
		tolerance = usagelimit.StatuslineResetTolerance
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
		if string(point.Tool) == key.tool && point.Account == key.account && point.CodexSource == "" && point.At.Equal(responseAt) {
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
		points := recentQuotaSamples(c.history, key, series.generation, series.lineage, wk, window.ResetsAt, responseAt.Add(time.Nanosecond), series.historyCutoff)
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
		savedClaudeResponse: verifiedClaudeReceipt(entry, now),
	}
	return quotaSampledRow{
		scope: series.scope, generation: series.generation, snapshotAt: entry.SnapshotAt, responseAt: responseAt,
		usage: *view.report(), forecasts: forecasts,
	}, true
}

func (c *quotaCollector) discardQuotaClockEvidence(report *quotaSnapshot, samples []quotaHistorySample) []quotaHistorySample {
	report.clockReversed = true
	clear(c.series)
	clear(c.canSeed)
	clear(c.appServerSeries)
	clear(c.appServerSeed)
	clear(c.retained)
	clear(c.managedCodexReadings)
	report.managedFallback = nil
	report.managedCodexReceipts = nil
	report.managedCodexStored = nil
	for i := range report.Accounts {
		row := &report.Accounts[i]
		row.managedQuotaDue = false
		row.ManagedLogin = ""
		if row.managedQuotaAttempted {
			row.State = constants.QuotaWatchClockReversed
		}
		if row.UnavailableReason == constants.QuotaSavedCredentialUnreadable {
			row.QuotaGeneration = ""
		}
		row.UnavailableReason = ""
		if row.liveFileFailure == quotaLiveFileUnverified {
			row.liveFileFailure = ""
		}
		if row.SharedLoginObservation != nil {
			row.SharedLoginObservation = unverifiedClaudeLoginObservation(constants.ClaudeLoginReasonClockReversed)
		}
		row.discardFutureQuotaReplay(report.ObservedAt)
		if row.Usage != nil && row.Usage.StatuslineFallback != nil && row.Usage.StatuslineFallback.ObservedAt.After(report.ObservedAt) {
			if row.Usage.StatuslineFallback.PriorCallback {
				row.Usage = row.Usage.withCurrentStatuslineFallback(report.ObservedAt)
			} else {
				row.Usage.StatuslineFallback = nil
			}
		}
		if row.Usage != nil && (row.Usage.Source == constants.UsageSourceAppServer ||
			row.managedQuotaAttempted && row.Usage.readingAt().After(report.ObservedAt)) {
			// A forecast without its windows would invalidate the whole snapshot.
			row.Usage, row.State, row.Forecasts = nil, constants.QuotaWatchClockReversed, []usagelimit.Forecast{}
		}
		if row.SharedConfigLoginAt.After(report.ObservedAt) {
			row.SharedConfigLoginAt = time.Time{}
		}
		if row.liveFileSampledAt.After(report.ObservedAt) {
			row.liveFileSampledAt = time.Time{}
		}
		if row.SampledSnapshotAt != "" {
			row.State, row.SampledSnapshotAt = constants.QuotaWatchClockReversed, ""
			row.Usage.Observation = &usageObservation{Delivery: constants.UsageDeliveryCacheReplay, TimeBasis: constants.UsageTimeBasisUnknown}
		}
		for j := range row.Forecasts {
			f := &row.Forecasts[j]
			f.State, f.Basis, f.SecondsToLimit = constants.ForecastClockReversed, constants.UsageTimeBasisUnknown, nil
			f.Trend = nil
		}
	}
	// A rollback detected here can disappear before the history write. App
	// Server admissions of this tick go too: their receipt time cannot be trusted.
	return slices.DeleteFunc(samples, func(sample quotaHistorySample) bool {
		return sample.At.After(report.ObservedAt) || sample.CodexSource == constants.QuotaHistoryCodexAppServer
	})
}

func (row *quotaAccount) discardFutureQuotaReplay(now time.Time) {
	if !row.savedReadFailureReplayAt.IsZero() && row.savedReadFailureReplayAt.After(now) {
		row.Usage = nil
	}
	usage := row.Usage.withoutFutureRolloutTime(now).withoutFutureClaudeReplay(now)
	if usage == nil && row.Usage != nil {
		row.State = constants.QuotaWatchUnavailable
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
	if view.hasElapsedCodexWindow || tool == constants.ToolCodex && view.untimedCodexRollout() {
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
	report.ClaudePlaintextFallback = reportschema.ListPtr(claudeKeychainOnlyFallbacks(app, captured, accountToolName))
	st, err := app.loadState()
	report.SelectionState = constants.QuotaSelectionUnknown
	if err == nil {
		report.SelectionState = constants.QuotaSelectionKnown
		report.GlobalIsolated = reportschema.ListPtr(globalIsolatedStatuses(app, st.Synced))
		report.userSettingsAccount = claudeUserSettingsReferenceAccount(app, st, captured, accountToolName)
	}
	return report, captured, st, nil
}

func newQuotaAccount(acc account.Account, st *state.State, selection constants.QuotaSelectionState) quotaAccount {
	row := quotaAccount{Tool: constants.Must[constants.ToolName](acc.Tool), Account: acc.Name, State: constants.QuotaWatchUnavailable, Forecasts: []usagelimit.Forecast{}, generation: accountGeneration(acc.CapturedAt), lineage: accountQuotaGenerations(acc)}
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
	if (c.replayManagedCodex || c.managedCodexReadings != nil) && slices.ContainsFunc(captured, func(acc account.Account) bool {
		return acc.Tool == constants.ToolCodex
	}) {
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
	originalCache := usageCache{Entries: slices.Clone(cache.Entries)}
	if collector != nil {
		probeAccounts := collector.watchAccounts(inventory)
		if !collector.sharedFullInventory {
			captured = probeAccounts
		}
		if backend, err := app.secretBackend(); err == nil {
			be = secret.Cached(backend)
			credentials = app.credentialStates(ctx, be, probeAccounts)
		}
	}
	var views map[toolAccount]usageView
	if collector != nil && (collector.sharedCodexAccount != "" || owners != nil || collector.replayManagedCodex || collector.managedCodexReadings != nil || configuredClaudeUsageMode("") == claudeUsageSeparate) {
		// Advance the saved-cache ownership on refresh as on a scheduled tick.
		savedCache := usageCache{Entries: append([]usageEntry(nil), cache.Entries...)}
		views, report.SharedClaudeUsage, report.managedFallback = collector.projectLocalUsage(ctx, inventory, st, now, &cache, &savedCache)
	} else {
		views, report.SharedClaudeUsage = app.projectQuotaLocalUsage(ctx, captured, st, now, &cache, owners, nil, configuredClaudeUsageMode(""))
	}
	report.managedCodexStored = cache.managedCodex
	report.Phase = constants.QuotaPhaseComplete
	report.ObservedAt = app.Now().UTC()
	if report.ObservedAt.Before(now) || collector != nil && report.ObservedAt.Before(collector.lastTick) {
		report.clockReversed = true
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
		if collector != nil && collector.reportLaunchCandidates {
			row.launchEvidence = &quotaLaunchEvidence{capturedAt: acc.CapturedAt, credential: cred, usage: view}
		}
		row.Usage = view.report()
		row.statuslineResets = view.statuslineResets
		row.claudePreviousPeriods = cache.previousClaudePeriods(acc, now)
		if row.Usage != nil && row.Usage.Observation != nil && row.Usage.Observation.Delivery == constants.UsageDeliveryCacheReplay {
			row.State = constants.QuotaCacheReplay
		}
		row.discardFutureQuotaReplay(report.ObservedAt)
		if collector != nil && (collector.series[key] != nil || collector.canSeed[key]) {
			generation := accountGeneration(acc.CapturedAt)
			probe := collector.prepareQuotaProbe(ctx, be, acc, st, func() time.Time { return report.ObservedAt }, false)
			entry, _ := originalCache.byAccount(key.tool, key.account)
			collector.checkProjectedQuotaScope(key, probe, generation, quotaChainGenerations(acc), entry, report.ObservedAt, cacheReadable, !report.clockReversed)
			historyCutoff := entry.claudeHistoryCutoff(acc.CapturedAt)
			if series := collector.series[key]; series != nil && series.generation == generation {
				series.applyHistoryCutoff(historyCutoff)
			}
			if prior, ok := collector.retained[key]; ok && prior.generation == generation && prior.responseAt.After(historyCutoff) {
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
	var checks *claudeLoginChecks
	if collector != nil {
		checks = &collector.claudeLogins
	}
	observationCtx, cancelObservation := context.WithTimeout(ctx, app.residentProbeLimit())
	defer cancelObservation()
	for i, acc := range captured {
		row := &report.Accounts[i]
		row.SharedConfigLoginAt = app.claudeSharedLoginAt(ctx, acc, report.ObservedAt)
		app.recordLaunchManagedLogin(observationCtx, &report, row, acc, checks, true)
	}
	return report, ctx.Err()
}

func (c *quotaCollector) checkProjectedQuotaScope(key toolAccount, probe quotaProbe, generation string, lineage quotaGenerations, entry usageEntry, now time.Time, cacheReadable, clockKnown bool) {
	scope := probe.requestScope(key.tool)
	if clockKnown {
		c.observeLaunchRequestScope(key, generation, scope)
	}
	series := c.series[key]
	if series != nil && series.generation != generation && lineage.continuesSeries(series, scope) {
		return // the next request carries this series into the re-login's capture
	}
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
	scope := probe.requestScope(key.tool)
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
		series.carried = nil
	}
}

// continuesSeries reports a saved-login series of an earlier capture in these
// generations, which the current capture's series can carry. The re-login's
// credential proof stands in for the request-scope match.
func (g quotaGenerations) continuesSeries(replaced *quotaSeries, scope quotaRequestScope) bool {
	if replaced == nil || replaced.live || scope == (quotaRequestScope{}) || scope.endpoint == claudeStoreQuotaScope ||
		replaced.scope.endpoint != scope.endpoint {
		return false
	}
	span, ok := g[replaced.generation]
	return ok && !span.successor.IsZero()
}

// carry holds the in-memory chains of a replaced series that the lineage
// continues (continuesSeries) until this capture's first accepted saved-login
// response. The chains already passed this watch's barriers. A chain holding
// a response completed after the replaced capture's successor stays behind,
// and dropOutdatedCarry removes one older than newer provider evidence: a
// failure, a reading by another process or a replay cannot use it.
func (series *quotaSeries) carry(replaced *quotaSeries) {
	successor := series.lineage[replaced.generation].successor
	for window, points := range replaced.windows {
		if len(points) > 0 && points[len(points)-1].At.Before(successor) {
			if series.carried == nil {
				series.carried = map[quotaWindowKey][]usagelimit.Sample{}
			}
			series.carried[window] = slices.Clone(points)
		}
	}
}

// dropOutdatedCarry discards carried chains older than the newest provider
// outcome the usage cache records, including this watch's own failed request
// or another process's reading of the new capture.
func (series *quotaSeries) dropOutdatedCarry(newestEvidence time.Time) {
	for window, points := range series.carried {
		if newestEvidence.After(points[len(points)-1].At) {
			delete(series.carried, window)
		}
	}
}

// newestProviderEvidence is the latest time the usage cache records a
// provider outcome for the account: a response, a failed request or a
// response without open windows, from this or another process.
func (entry usageEntry) newestProviderEvidence() time.Time {
	var newest time.Time
	later := func(at time.Time) {
		if at.After(newest) {
			newest = at
		}
	}
	if entry.Origin == constants.UsageOriginRemote {
		later(entry.ObservedAt)
		later(entry.ResponseAt)
	}
	if entry.ProbedAt != nil {
		later(*entry.ProbedAt)
	}
	if cutoff := entry.ClaudeHistoryCutoff; cutoff != nil {
		later(cutoff.ObservedAt)
		later(cutoff.LatestResponseAt)
	}
	return newest
}

func (series *quotaSeries) applyHistoryCutoff(cutoff time.Time) {
	if !cutoff.After(series.historyCutoff) {
		return
	}
	series.historyCutoff = cutoff
	for window, points := range series.windows {
		i := 0
		for i < len(points) && !points[i].At.After(cutoff) {
			i++
		}
		series.windows[window] = points[i:]
	}
}

func (c *quotaCollector) discardAbsentQuotaContinuity(present map[toolAccount]bool) {
	for key := range c.launchRejections {
		if !present[key] {
			delete(c.launchRejections, key)
		}
	}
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
	for key := range c.appServerSeries {
		if !present[key] {
			delete(c.appServerSeries, key)
		}
	}
	for key := range c.appServerSeed {
		if !present[key] {
			delete(c.appServerSeed, key)
		}
	}
}

func (prior *quotaSampledRow) project(row *quotaAccount, view usageView, entry usageEntry, now time.Time) bool {
	display := view.claudeDisplay
	displayedWindows := view.Windows
	if display != nil {
		displayedWindows = display.reading.Windows
	}
	compared := display != nil && !display.replay
	if compared {
		comparison := display.reading
		// Keep a retained forecast only if it still describes the displayed
		// primary windows. Carry the comparison's independent sibling below.
		if comparison.ObservedAt.After(prior.responseAt) ||
			!sameUsageWindows(usagelimit.Fresh(comparison.Windows, now), usagelimit.Fresh(prior.usage.Windows, now)) {
			return false
		}
		view = comparison
	}
	if prior.responseAt.After(prior.snapshotAt) || now.Before(prior.snapshotAt) ||
		now.Sub(prior.responseAt) >= usagelimit.ForecastMaxAge ||
		(entry.ProbedAt != nil && !entry.ProbedAt.Before(prior.responseAt)) {
		return false
	}
	// A window whose record is newer than the retained response and reports
	// another value ends the carry: the view's reading time can predate that
	// record, so quotaProjectionContradicts would not compare it. Resets are
	// compared there regardless of time, except for a replay view, whose
	// windows are dropped below and whose resets are not compared at all.
	if slices.ContainsFunc(view.Windows, func(w usagelimit.Window) bool {
		return view.statuslineWindowAt[w.ID].After(prior.responseAt) && slices.ContainsFunc(prior.usage.Windows, func(p usagelimit.Window) bool {
			return p.ID == w.ID && p.UsedPercent != w.UsedPercent
		})
	}) {
		return false
	}
	if view.claudeReplay != noClaudeReplay {
		view.Windows = nil
	}

	windows := []usagelimit.Window{}
	live := map[quotaWindowKey]usagelimit.Window{}
	conflicts, _ := quotaConflictsThrough(unresolvedStatuslineConflicts(view.Conflicts, view.Windows), now)
	for _, w := range prior.usage.Windows {
		conflicted := slices.ContainsFunc(conflicts, func(c usagelimit.WindowConflict) bool { return c.ID == w.ID })
		undated := w.ResetsAt.IsZero() && (compared || row.Tool == constants.ToolClaude && slices.Contains(displayedWindows, w))
		if !conflicted && (w.ResetsAt.After(now) || undated) {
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

	// Keep the original observation time for dated windows and verified undated values.
	prior.usage.Windows = windows
	prior.usage.Conflicts = conflicts
	prior.usage.StatuslineFallback = view.fallbackFor(windows)
	forecasts := []usagelimit.Forecast{}
	for _, f := range prior.forecasts {
		w, found := live[quotaWindowKey{f.ID, f.Minutes}]
		if found && !w.ResetsAt.IsZero() && w.ResetsAt.Equal(f.ResetsAt) {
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
		if !found && w.ResetElapsed(now) {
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

func (c *quotaCollector) setQuotaCodexFileSources(selected, managed bool) {
	if selected {
		c.selectedCodexFile = true
		c.readLiveQuota = c.app.readQuotaSelectedCodexFile
	}
	if managed {
		c.readManagedCodexQuota = c.app.readQuotaManagedCodexFile
	}
}

// quotaCaptureExpiry is an adapter that can tell an expired saved quota
// credential from an unusable one.
type quotaCaptureExpiry interface {
	HasExpiredQuotaCapture([]byte, time.Time) bool
}

// prepareQuotaProbe reads the capture and defers the live read to the caller.
func (c *quotaCollector) prepareQuotaProbe(ctx context.Context, be secret.Backend, acc account.Account, st *state.State, now func() time.Time, baseline bool) quotaProbe {
	shared := c.sharedCodexAccount != ""
	if shared && (!c.watchesAccount(acc) || !quotaSharedSelected(st, acc.Name)) {
		return quotaProbe{}
	}
	ad, err := adapter.ForTool(acc.Tool)
	if err != nil {
		return quotaProbe{noRequestReason: constants.QuotaSourceUnsupported}
	}
	prober, ok := ad.(adapter.UsageProber)
	if !ok {
		return quotaProbe{noRequestReason: constants.QuotaSourceUnsupported}
	}
	if be == nil && (shared || !c.app.claudeStoreQuotaEnabled() || !claudeStoreQuotaCandidate(acc)) {
		// The secret store could not be opened, so no saved credential was read.
		return quotaProbe{noRequestReason: constants.QuotaSavedCredentialUnreadable}
	}
	var savedAuth []byte
	var savedAccessExpiredAt time.Time
	var savedReadFailed, savedFound, otherReadFailed bool
	savedChecked := be != nil
	primary := credentialArtifactName(acc.Tool)
	canonicalClaude := acc.Tool == constants.ToolClaude && canonicalClaudeQuotaCapture(acc)
	if canonicalClaude && !shared && !baseline {
		prior := c.series[toolAccount{acc.Tool, acc.Name}]
		if prior != nil && !prior.firstResponseAt.IsZero() && prior.generation == accountGeneration(acc.CapturedAt) && prior.scope.endpoint == claudeStoreQuotaScope {
			if store := c.app.claudeStoreQuotaProbe(ctx, acc); store != nil && store.scope == prior.scope {
				return quotaProbe{prober: prober, store: store}
			}
		}
	}
	for _, name := range acc.ArtifactNames() {
		if be == nil {
			break
		}
		if canonicalClaude && name != primary || acc.Tool == constants.ToolClaude && name == claude.OAuthIdentityArtifact {
			continue
		}
		art := acc.Artifacts[name]
		isAuth := name == "auth" && art.SecretRef == account.SecretRef(acc.Tool, acc.Name, name)
		if !art.Present || acc.Tool == constants.ToolCodex && !isAuth {
			continue
		}
		data, found, err := be.Get(ctx, art.SecretRef)
		if err != nil {
			savedChecked = false
			// A registration's own credential: Claude's canonical item or Codex's auth.
			readFailed := canonicalClaude && name == primary || acc.Tool == constants.ToolCodex && isAuth
			savedReadFailed = savedReadFailed || readFailed && !baseline
			otherReadFailed = otherReadFailed || !readFailed
			continue
		}
		if !found {
			continue
		}
		savedFound = true
		if !shared {
			checkedAt := now()
			if req, ok := prober.ProbeUsage(data, checkedAt); ok {
				return quotaProbe{prober: prober, saved: req, savedChecked: savedChecked}
			}
			ownClaude := acc.Tool == constants.ToolClaude && name == primary && art.SecretRef == account.SecretRef(acc.Tool, acc.Name, name)
			ownCodex := acc.Tool == constants.ToolCodex && isAuth
			if expiry, ok := ad.(quotaCaptureExpiry); ok && !baseline && (ownClaude || ownCodex) && expiry.HasExpiredQuotaCapture(data, checkedAt) {
				savedAccessExpiredAt = checkedAt.UTC()
			}
		}
		if isAuth {
			savedAuth = data
		}
	}
	// Precedence: docs/CLI.md § Watch stream.
	var savedFinding, noRequestReason string
	switch {
	case savedReadFailed:
		savedFinding = constants.QuotaSavedCredentialUnreadable
	case savedChecked && !savedAccessExpiredAt.IsZero():
		savedFinding = constants.QuotaSavedAccessExpired
	}
	switch {
	case savedReadFailed || !savedAccessExpiredAt.IsZero():
		// The saved read decided; only the store can name its own reason,
		// which outranks an expiry.
	case be == nil:
		noRequestReason = constants.QuotaSavedCredentialUnreadable
	case otherReadFailed, acc.Tool == constants.ToolClaude && !canonicalClaude && acc.Artifacts[primary].Present:
		// The registration names a credential that is not its own.
		noRequestReason = constants.QuotaCaptureUnverified
	case !savedFound:
		noRequestReason = constants.QuotaSavedCredentialMissing
	default:
		noRequestReason = constants.QuotaSavedCredentialUnusable
	}
	if canonicalClaude && !shared {
		store, storeReason := c.app.claudeStoreQuotaProbeWithReason(ctx, acc)
		if store != nil {
			// A store that cannot start falls back only to the saved finding.
			return quotaProbe{
				prober: prober, store: store, savedChecked: savedChecked,
				savedAccessExpiredAt: savedAccessExpiredAt, savedReadFailed: savedReadFailed, savedFinding: savedFinding,
			}
		}
		if storeReason != "" && noRequestReason != constants.QuotaCaptureUnverified && noRequestReason != constants.QuotaSavedCredentialUnreadable {
			noRequestReason = storeReason
		}
	}
	noRequest := quotaProbe{
		savedChecked: savedChecked, savedAccessExpiredAt: savedAccessExpiredAt, savedReadFailed: savedReadFailed,
		savedFinding: savedFinding, noRequestReason: noRequestReason,
	}
	if acc.Tool != constants.ToolCodex || st == nil || acc.CapturedAt.IsZero() || len(savedAuth) == 0 {
		return noRequest
	}
	readLive := c.readLiveQuota
	managed := c.readManagedCodexQuota != nil && quotaManagedCodexInactive(st, acc.Name) && codexSharedAuthAllowed(savedAuth)
	if managed {
		readLive = c.readManagedCodexQuota
	}
	if readLive == nil {
		return noRequest
	}
	liveProber, ok := ad.(interface {
		quotaCaptureExpiry
		ProbeUsageWithLiveCredential([]byte, func() time.Time, func() ([]byte, bool)) (*http.Request, func([]byte) bool)
	})
	if !ok {
		return noRequest
	}
	selectedFile := st.Synced[constants.ToolCodex] == acc.Name ||
		(c.selectedCodexFile && quotaSharedSelected(st, acc.Name))
	if !shared && !selectedFile && !managed {
		if checkedAt := now(); !baseline && liveProber.HasExpiredQuotaCapture(savedAuth, checkedAt) {
			// The file trial applies only to an expired capture. The reason alone
			// names it: the saved read stays unchecked for history and clock evidence.
			return quotaProbe{liveFileFailure: quotaLiveFileNotSelected, noRequestReason: constants.QuotaSavedAccessExpired}
		}
		return noRequest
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
	var claudeSource constants.QuotaHistoryClaudeSource
	var codexSource constants.QuotaHistoryCodexSource
	allows := quotaHistorySample.canSeed
	if series.scope.endpoint == codexAppServerQuotaScope {
		codexSource, allows = constants.QuotaHistoryCodexAppServer, quotaHistorySample.canSeedCodexAppServer
	}
	if key.tool == constants.ToolClaude {
		switch {
		case series.scope.endpoint == claudeStoreQuotaScope:
			claudeSource = constants.QuotaHistoryClaudeManaged
		case view.savedClaudeResponse:
			claudeSource = constants.QuotaHistoryClaudeSaved
		}
	}
	// Chain points before the current capture come from earlier captures.
	var continuedBefore time.Time
	if claudeSource == constants.QuotaHistoryClaudeSaved {
		continuedBefore = series.lineage.current()
	}
	forecasts := []usagelimit.Forecast{}
	present := map[quotaWindowKey]bool{}
	series.continued = false
	for _, w := range view.Windows {
		wk := quotaWindowKey{w.ID, w.Minutes}
		present[wk] = true
		buffer := series.windows[wk]
		carried := false
		if len(buffer) == 0 && claudeSource == constants.QuotaHistoryClaudeSaved && len(series.carried[wk]) > 0 {
			buffer, carried = series.carried[wk], true
		} else if len(buffer) == 0 && series.seedHistory {
			buffer = comparableQuotaSamples(c.history, key, series.generation, series.lineage, wk, w.ResetsAt, view.ResponseAt, series.historyCutoff, codexSource, allows, 0)
		}
		var state constants.ForecastState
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
		series.continued = series.continued || carried && len(buffer) > 0
		sample := usagelimit.Sample{At: view.ResponseAt, Window: w}
		buffer = append(buffer, sample)
		// Keep one endpoint before twenty minutes, plus later responses.
		for len(buffer) > 3 && view.ResponseAt.Sub(buffer[1].At) >= 20*time.Minute {
			buffer = buffer[1:]
		}
		series.windows[wk] = buffer
		var continuedFrom time.Time
		if len(buffer) > 1 && buffer[0].At.Before(continuedBefore) {
			continuedFrom = buffer[0].At.UTC()
		}
		f := usagelimit.EstimateWithResetRange(buffer, view.ResponseAt, series.resetTolerance(key, wk, buffer))
		if state != "" {
			f.State, f.SecondsToLimit = state, nil
		} else if c.reportForecastTrend && !w.ResetsAt.IsZero() {
			f.Trend = quotaForecastTrend(buffer)
		}
		forecasts = append(forecasts, f)
		if state != constants.ForecastClockReversed {
			history = append(history, quotaHistorySample{
				Tool: constants.Must[constants.QuotaTool](key.tool), Account: key.account, AccountGeneration: series.generation, Sample: sample,
				ClaudeSource: claudeSource, CodexSource: codexSource, ContinuedFrom: continuedFrom,
			})
		}
	}
	// A window missing from this response cannot seed from pre-response history later.
	series.seedHistory = false
	series.carried = nil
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

func recentQuotaSamples(history []quotaHistorySample, key toolAccount, generation string, lineage quotaGenerations, window quotaWindowKey, resetAt, before, cutoff time.Time) []usagelimit.Sample {
	return comparableQuotaSamples(history, key, generation, lineage, window, resetAt, before, cutoff, "", quotaHistorySample.canSeed, 0)
}

// comparableQuotaSamples considers only Codex records of codexSource, so the
// other route's responses neither break nor bridge the chain. Records of that
// source the chain cannot use still end it. With lineage (quotaChainGenerations
// of the generation's capture), each sample must lie within its generation's
// span, and a sample of an earlier generation joins only at or after the
// ContinuedFrom of a later sample already in the chain: only a running watch
// that carried the chain across the re-login can vouch that no barrier left
// in memory alone lies between them.
func comparableQuotaSamples(history []quotaHistorySample, key toolAccount, generation string, lineage quotaGenerations, window quotaWindowKey, resetAt, before, cutoff time.Time,
	codexSource constants.QuotaHistoryCodexSource, allows func(quotaHistorySample) bool, resetTolerance time.Duration,
) []usagelimit.Sample {
	if generation == "" {
		return nil
	}
	oldest := before.Add(-quotaHistoryRetention)
	var points []int
	responses := map[time.Time]bool{}
	for index, record := range history {
		if string(record.Tool) != key.tool || record.Account != key.account || record.At.Before(oldest) || !record.At.After(cutoff) ||
			key.tool == constants.ToolCodex && record.CodexSource != codexSource {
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
	firstReset, lastReset := resetAt, resetAt
	var continuedFrom time.Time
	for i := start - 1; i >= 0; i-- {
		point := history[points[i]]
		gap := before.Sub(point.At)
		pointReset := point.Window.ResetsAt
		outsideSpan := lineage != nil && !lineage.within(point)
		uncarried := point.AccountGeneration != generation &&
			(lineage == nil || continuedFrom.IsZero() || point.At.Before(continuedFrom))
		if pointReset.Before(firstReset) {
			firstReset = pointReset
		}
		if pointReset.After(lastReset) {
			lastReset = pointReset
		}
		if gap <= 0 || gap > quotaForecastMaxGap || !point.At.After(omittedAt) ||
			!allows(point) || outsideSpan || uncarried ||
			pointReset.IsZero() != resetAt.IsZero() || lastReset.Sub(firstReset) > resetTolerance ||
			(i > 0 && point.At.Equal(history[points[i-1]].At)) {
			break
		}
		start, before = i, point.At
		if from := point.ContinuedFrom; lineage != nil && !from.IsZero() && (continuedFrom.IsZero() || from.Before(continuedFrom)) {
			continuedFrom = from
		}
	}
	var samples []usagelimit.Sample
	for _, index := range points[start:] {
		samples = append(samples, history[index].Sample)
	}
	return samples
}
