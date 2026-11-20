package cmd

import (
	"context"
	"net/http"
	"sort"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/secret"
	"github.com/webkaz-labs/kagikae/internal/state"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

type quotaSnapshot struct {
	SchemaVersion  int                     `json:"schema_version"`
	Phase          string                  `json:"phase,omitempty"`
	Event          string                  `json:"event"`
	ObservedAt     time.Time               `json:"observed_at"`
	Accounts       []quotaAccount          `json:"accounts"`
	SelectionState string                  `json:"selection_state"`
	GlobalIsolated *[]globalIsolatedStatus `json:"global_isolated,omitempty"`
}

type quotaAccount struct {
	Tool                  string                `json:"tool"`
	Account               string                `json:"account"`
	Active                *bool                 `json:"active,omitempty"`
	Credential            string                `json:"credential,omitempty"`
	ReloginBy             string                `json:"relogin_by,omitempty"`
	State                 string                `json:"state"`
	RequestAuthentication string                `json:"request_authentication,omitempty"`
	Usage                 *usageJSON            `json:"usage,omitempty"`
	Forecasts             []usagelimit.Forecast `json:"forecasts"`
}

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
	scope         quotaRequestScope
	generation    string
	seedHistory   bool
	historySeeded map[quotaWindowKey]bool
	windows       map[quotaWindowKey][]usagelimit.Sample
}
type quotaCollector struct {
	app      *App
	history  []quotaHistorySample
	series   map[toolAccount]*quotaSeries
	attempts map[toolAccount]time.Time
	lastTick time.Time
}

func newQuotaCollector(app *App) *quotaCollector {
	return newQuotaCollectorWithHistory(app, nil)
}

func newQuotaCollectorWithHistory(app *App, history []quotaHistorySample) *quotaCollector {
	return &quotaCollector{app: app, history: history, series: map[toolAccount]*quotaSeries{}, attempts: map[toolAccount]time.Time{}}
}

// tick explicitly probes captured credentials without consulting local usage
// files. Cache replay can delay a request but cannot add a forecast sample.
func (c *quotaCollector) tick(ctx context.Context) (quotaSnapshot, []quotaHistorySample, error) {
	return c.tickWithUsage(ctx, false, nil)
}

func (c *quotaCollector) tickWithUsage(ctx context.Context, includeLocalUsage bool, publishBaseline func(quotaSnapshot) error) (quotaSnapshot, []quotaHistorySample, error) {
	now := c.app.Now().UTC()
	report, captured, st, err := c.app.quotaInventory(ctx, now)
	if err != nil {
		return report, nil, err
	}
	initial := c.lastTick.IsZero()
	clockReversed := !c.lastTick.IsZero() && now.Before(c.lastTick)
	if clockReversed {
		c.series = map[toolAccount]*quotaSeries{}
	}
	c.lastTick = now
	cache, writable := loadUsageCache(c.app.Paths.UsageCacheFile())
	be, backendErr := c.app.secretBackend()
	if backendErr == nil {
		be = secret.Cached(be)
	}
	ctx = secret.WithReadCache(ctx)
	var credentials map[toolAccount]credentialState
	if backendErr == nil {
		credentials = c.app.credentialStates(ctx, be, captured)
	}
	// Preserve GET eligibility before the local resolver updates working entries.
	remoteCache := usageCache{Entries: append([]usageEntry(nil), cache.Entries...)}
	fallback := map[toolAccount]usageView{}
	if includeLocalUsage {
		report.Phase = constants.QuotaPhaseComplete
		fallback = c.app.cachedAccountUsages(ctx, captured, st, now, &cache, nil)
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
	type preparedRequest struct {
		prober adapter.UsageProber
		req    *http.Request
	}
	requests := make([]preparedRequest, len(captured))
	for i, acc := range captured {
		if err := ctx.Err(); err != nil {
			return report, nil, err
		}
		key := toolAccount{acc.Tool, acc.Name}
		row := newQuotaAccount(acc, st, report.SelectionState)
		cred := credentials[key]
		row.Credential, row.ReloginBy = cred.State, stampOrEmpty(cred.ReloginBy)
		if backendErr == nil {
			requests[i].prober, requests[i].req = quotaProbeRequest(ctx, be, acc, now)
		}
		req := requests[i].req
		if req != nil && usageRequestAllowed(req) && req.Header.Get("Authorization") != "" && (acc.Tool != constants.ToolCodex || req.Header.Get("ChatGPT-Account-Id") != "") {
			row.State = constants.QuotaPending
		} else {
			requests[i].req = nil
		}
		row.Usage = fallback[key].report()
		report.Accounts = append(report.Accounts, row)
	}
	if includeLocalUsage && initial && publishBaseline != nil {
		baseline := report
		baseline.Accounts = append([]quotaAccount{}, report.Accounts...)
		baseline.Phase = constants.QuotaPhaseBaseline
		baseline.ObservedAt = c.app.Now().UTC()
		if err := ctx.Err(); err != nil {
			return report, nil, err
		}
		if err := publishBaseline(baseline); err != nil {
			return report, nil, err
		}
	}
	present := map[toolAccount]bool{}
	samples := []quotaHistorySample{}
	cacheChanged := false
	for i, acc := range captured {
		if err := ctx.Err(); err != nil {
			return report, nil, err
		}
		key := toolAccount{acc.Tool, acc.Name}
		present[key] = true
		row := report.Accounts[i]
		row.State = constants.QuotaUnavailable
		prober, req := requests[i].prober, requests[i].req
		if req == nil {
			delete(c.series, key)
			report.Accounts[i] = row
			continue
		}
		scope := quotaRequestScope{req.URL.String(), req.Header.Get("Authorization"), req.Header.Get("ChatGPT-Account-Id")}
		series := c.series[key]
		generation := accountGeneration(acc.CapturedAt)
		changed := series != nil && series.scope != scope
		generationChanged := series != nil && series.generation != generation
		if series == nil || changed || generationChanged {
			seedHistory := series == nil
			series = &quotaSeries{
				scope: scope, generation: generation, seedHistory: seedHistory,
				historySeeded: map[quotaWindowKey]bool{}, windows: map[quotaWindowKey][]usagelimit.Sample{},
			}
			c.series[key] = series
		}
		entry, cached := remoteCache.byAccount(acc.Tool, acc.Name)
		var view usageView
		if cached && entry.Origin == constants.UsageOriginRemote {
			view = usageView{Source: constants.UsageSourceCache, ObservedAt: entry.ObservedAt, Windows: usagelimit.Fresh(entry.Windows, now), Delivery: constants.UsageDeliveryCacheReplay}
		}
		switch {
		case clockReversed:
			row.State = constants.ForecastClockReversed
		case !writable:
			row.State = constants.QuotaUnavailable
		case cached && quotaRemoteCacheCurrent(entry, now):
			row.State = constants.QuotaCacheReplay
		case cached && entry.ProbedAt != nil && now.Sub(*entry.ProbedAt) < usageReadingTTL:
			row.State = constants.QuotaCooldown
		case !c.attempts[key].IsZero() && now.Sub(c.attempts[key]) < usageReadingTTL:
			row.State = constants.QuotaCooldown
		default:
			c.attempts[key] = now
			reading, ok, status := c.app.doUsageProbe(ctx, prober, req, now)
			if err := ctx.Err(); err != nil {
				return report, nil, err
			}
			if status == http.StatusUnauthorized {
				row.RequestAuthentication = constants.QuotaRequestAuthRejected
			}
			completed := c.app.Now().UTC()
			if completed.Before(now) {
				delete(c.series, key)
				series.windows = map[quotaWindowKey][]usagelimit.Sample{}
				row.State = constants.ForecastClockReversed
				break
			}
			windows := usagelimit.Normalize(usagelimit.Fresh(reading.Windows, completed))
			if ok && len(windows) > 0 {
				view = usageView{Source: constants.UsageSourceCache, ObservedAt: now, Windows: windows, Delivery: constants.UsageDeliveryRemoteResponse, ResponseAt: completed}
				row.State = constants.QuotaSampled
				row.Forecasts, samples = c.appendSamples(key, series, view, samples)
				cache.upsert(usageEntry{Tool: acc.Tool, Account: acc.Name, Origin: constants.UsageOriginRemote, ObservedAt: now, Windows: windows})
			} else {
				row.State = constants.QuotaRequestFailed
				entry, _ = cache.byAccount(acc.Tool, acc.Name)
				entry.Tool, entry.Account, entry.ProbedAt = acc.Tool, acc.Name, &now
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
		}
		row.Usage = view.report()
		if !displayProjection && row.RequestAuthentication == "" && len(row.Forecasts) == 0 {
			for _, w := range usagelimit.Normalize(view.Windows) {
				f := usagelimit.Estimate(series.windows[quotaWindowKey{w.ID, w.Minutes}], c.app.Now().UTC())
				f.ID, f.Minutes = w.ID, w.Minutes
				if clockReversed || row.State == constants.ForecastClockReversed {
					f.State, f.SecondsToLimit = constants.ForecastClockReversed, nil
				}
				row.Forecasts = append(row.Forecasts, f)
			}
		}
		report.Accounts[i] = row
	}
	for key := range c.series {
		if !present[key] {
			delete(c.series, key)
		}
	}
	if err := ctx.Err(); err != nil {
		return report, nil, err
	}
	if writable && (cacheChanged || includeLocalUsage) {
		saveUsageCache(c.app.Paths.UsageCacheFile(), cache)
	}
	report.ObservedAt = c.app.Now().UTC()
	return report, samples, nil
}

func quotaRemoteCacheCurrent(entry usageEntry, now time.Time) bool {
	fresh := usagelimit.Fresh(entry.Windows, now)
	return entry.Origin == constants.UsageOriginRemote && !usageOld(entry.ObservedAt, now) && len(fresh) > 0 && len(fresh) == len(entry.Windows)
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
	row := quotaAccount{Tool: acc.Tool, Account: acc.Name, State: constants.QuotaUnavailable, Forecasts: []usagelimit.Forecast{}}
	if selection == constants.QuotaSelectionKnown {
		active := st.Active[acc.Tool] == acc.Name
		row.Active = &active
	}
	return row
}

func (app *App) localQuotaSnapshot(ctx context.Context, owners *sharedUsageOwners) (quotaSnapshot, error) {
	now := app.Now().UTC()
	report, captured, st, err := app.quotaInventory(ctx, now)
	if err != nil {
		return report, err
	}
	cache, _ := loadUsageCache(app.Paths.UsageCacheFile())
	views := app.cachedAccountUsages(secret.WithReadCache(ctx), captured, st, now, &cache, owners)
	report.Phase = constants.QuotaPhaseComplete
	for _, acc := range captured {
		row := newQuotaAccount(acc, st, report.SelectionState)
		view := views[toolAccount{acc.Tool, acc.Name}]
		row.Usage = view.report()
		if view.Delivery == constants.UsageDeliveryCacheReplay {
			row.State = constants.QuotaCacheReplay
		}
		report.Accounts = append(report.Accounts, row)
	}
	report.ObservedAt = app.Now().UTC()
	return report, ctx.Err()
}

// quotaProbeRequest reuses each adapter's GET construction; no identity or
// credential payload is retained after the tick's read cache is released.
func quotaProbeRequest(ctx context.Context, be secret.Backend, acc account.Account, now time.Time) (adapter.UsageProber, *http.Request) {
	ad, err := adapter.ForTool(acc.Tool)
	if err != nil {
		return nil, nil
	}
	prober, ok := ad.(adapter.UsageProber)
	if !ok {
		return nil, nil
	}
	for _, name := range acc.ArtifactNames() {
		art := acc.Artifacts[name]
		if !art.Present {
			continue
		}
		data, found, err := be.Get(ctx, art.SecretRef)
		if err != nil || !found {
			continue
		}
		if req, ok := prober.ProbeUsage(data, now); ok {
			return prober, req
		}
	}
	return nil, nil
}

func (c *quotaCollector) appendSamples(key toolAccount, series *quotaSeries, view usageView, history []quotaHistorySample) ([]usagelimit.Forecast, []quotaHistorySample) {
	forecasts := []usagelimit.Forecast{}
	present := map[quotaWindowKey]bool{}
	for _, w := range view.Windows {
		wk := quotaWindowKey{w.ID, w.Minutes}
		present[wk] = true
		buffer := series.windows[wk]
		if len(buffer) == 0 && series.seedHistory && !series.historySeeded[wk] {
			series.historySeeded[wk] = true
			buffer = recentQuotaSamples(c.history, key, series.generation, wk, w.ResetsAt, view.ResponseAt)
		}
		state := ""
		if len(buffer) > 0 {
			prev := buffer[len(buffer)-1]
			switch {
			case !view.ResponseAt.After(prev.At):
				state = constants.ForecastClockReversed
			case !w.ResetsAt.Equal(prev.Window.ResetsAt):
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
		f := usagelimit.Estimate(buffer, view.ResponseAt)
		if state != "" {
			f.State, f.SecondsToLimit = state, nil
		}
		forecasts = append(forecasts, f)
		if state != constants.ForecastClockReversed {
			history = append(history, quotaHistorySample{
				Tool: key.tool, Account: key.account, AccountGeneration: series.generation, Sample: sample,
			})
		}
	}
	for wk := range series.windows {
		if !present[wk] {
			delete(series.windows, wk)
		}
	}
	return forecasts, history
}

const quotaForecastMaxGap = 20 * time.Minute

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
	for index, record := range history {
		if record.Tool == key.tool && record.Account == key.account &&
			record.Window.ID == window.id && record.Window.Minutes == window.minutes && !record.At.Before(oldest) {
			points = append(points, index)
		}
	}
	sort.Slice(points, func(i, j int) bool { return history[points[i]].At.Before(history[points[j]].At) })
	// Walk the immediate predecessors; filtering mismatches first could bridge a break.
	start := len(points)
	for i := start - 1; i >= 0; i-- {
		point := history[points[i]]
		gap := before.Sub(point.At)
		if gap <= 0 || gap > quotaForecastMaxGap ||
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
