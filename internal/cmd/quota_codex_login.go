package cmd

import (
	"context"
	"slices"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

// codexAppServerQuotaScope names the forecast series of verified managed App
// Server responses. Each read verifies the server's login against the capture,
// so the series follows the capture generation rather than a server instance.
const codexAppServerQuotaScope = "kae:codex-app-server"

type managedCodexQuotaReading struct {
	generation  string
	lastCheck   time.Time
	view        usageView
	retryFailed bool
	// forecasts were computed when view's response was admitted.
	forecasts []usagelimit.Forecast
}

// project shows the reading as a current response or, with replay, as a
// replay. A current response carries its admitted forecasts when forecasts is
// set, for the windows still open at now.
func (r managedCodexQuotaReading) project(row *quotaAccount, now time.Time, replay, forecasts bool) {
	if row.Tool != constants.ToolCodex || r.generation != row.generation ||
		r.view.ResponseAt.IsZero() || now.Before(r.view.ResponseAt) || usageOld(r.view.ResponseAt, now) {
		return
	}
	if !r.view.ResponseAt.After(row.Usage.codexQuotaEvidenceAt()) {
		return
	}
	view := r.view
	view.Windows = usagelimit.Fresh(r.view.Windows, now)
	current := view.Windows
	if len(current) == 0 {
		return
	}
	fileUnverified := row.State == constants.QuotaWatchUnavailable && row.liveFileFailure == quotaLiveFileUnverified
	sampled := !replay && !fileUnverified && !r.retryFailed
	if sampled {
		view.retainElapsedCodexWindows(string(row.Tool), r.view.Windows, now)
		row.State = constants.QuotaSampled
	} else {
		receipt := managedCodexReceipt{ReceivedAt: view.ResponseAt, Windows: r.view.Windows}
		view = receipt.replay(view.Windows, now)
		view.codexRateLimit = r.view.codexRateLimit
		if r.retryFailed && !fileUnverified && row.State == constants.QuotaWatchUnavailable {
			row.State = constants.QuotaCacheReplay
		}
	}
	row.keepReasonWithState()
	row.Usage = view.report()
	row.Forecasts, row.SampledSnapshotAt = []usagelimit.Forecast{}, ""
	if sampled && forecasts {
		// A window that has reset since the response loses its forecast.
		for _, f := range r.forecasts {
			if slices.ContainsFunc(current, func(w usagelimit.Window) bool {
				return w.ID == f.ID && w.Minutes == f.Minutes && w.ResetsAt.Equal(f.ResetsAt)
			}) {
				row.Forecasts = append(row.Forecasts, f)
			}
		}
	}
	if !fileUnverified {
		row.liveFileFailure = ""
	}
}

// applyManagedCodexReading admits the response this tick verified, if any,
// then shows the account's reading at the completed snapshot time now.
func (c *quotaCollector) applyManagedCodexReading(row *quotaAccount, receivedAt, now time.Time, samples []quotaHistorySample) []quotaHistorySample {
	reading := c.managedCodexReadings[row.Account]
	if row.Tool == constants.ToolCodex && row.managedQuotaAttempted && !receivedAt.IsZero() &&
		reading.generation == row.generation && reading.view.ResponseAt.Equal(receivedAt) {
		samples = c.admitManagedCodexReading(row, &reading, samples)
		c.managedCodexReadings[row.Account] = reading
	}
	reading.project(row, now, row.managedQuotaAttempted && receivedAt.IsZero(), true)
	return samples
}

// projectManagedCodexRefresh shows retained readings on a stdin refresh. A
// refresh that detected a clock rollback keeps no forecast of them.
func (c *quotaCollector) projectManagedCodexRefresh(report *quotaSnapshot) {
	for i := range report.Accounts {
		row := &report.Accounts[i]
		c.managedCodexReadings[row.Account].project(row, report.ObservedAt, false, !report.clockReversed)
	}
}

// admitManagedCodexReading adds a verified response to the App Server series
// once, with the windows open when it was received. The GET series and its
// history samples never seed this series, or the reverse.
func (c *quotaCollector) admitManagedCodexReading(row *quotaAccount, reading *managedCodexQuotaReading, samples []quotaHistorySample) []quotaHistorySample {
	capturedAt, err := time.Parse(time.RFC3339Nano, row.generation)
	if err != nil {
		return samples
	}
	key := toolAccount{constants.ToolCodex, row.Account}
	if c.appServerSeries == nil {
		c.appServerSeries = make(map[toolAccount]*quotaSeries)
	}
	series := c.appServerSeries[key]
	if series == nil || series.generation != row.generation {
		series = &quotaSeries{
			scope: quotaRequestScope{endpoint: codexAppServerQuotaScope}, generation: row.generation,
			seedHistory: c.appServerSeed[key], historyCutoff: capturedAt.Add(-time.Nanosecond),
			windows: map[quotaWindowKey][]usagelimit.Sample{},
		}
		c.appServerSeries[key] = series
	}
	delete(c.appServerSeed, key)
	view := reading.view
	view.Windows = usagelimit.Normalize(usagelimit.Fresh(reading.view.Windows, view.ResponseAt))
	reading.forecasts, samples = c.appendSamples(key, series, view, samples)
	return samples
}

func (c *quotaCollector) observeManagedCodex(ctx context.Context, report *quotaSnapshot, reportLogin bool) (map[string]managedCodexReceipt, bool) {
	app := c.app
	if app.ConfigErr != nil {
		return nil, false
	}
	var receipts map[string]managedCodexReceipt
	clockReversed := false
	ctx, cancel := context.WithTimeout(ctx, app.residentProbeLimit())
	defer cancel()
	deadline, _ := ctx.Deadline()
	readings := c.managedCodexReadings
	allowQuota := readings != nil && app.managedCodexQuotaConsented()
	quotaDue := func(row *quotaAccount, now time.Time) bool {
		prior := readings[row.Account]
		key := toolAccount{string(row.Tool), row.Account}
		return allowQuota && row.managedQuotaDue && !clockReversed &&
			usageOld(c.attemptedAt(key, row.generation), now) &&
			(prior.generation != row.generation || usageOld(prior.lastCheck, now))
	}
	type candidate struct {
		row        *quotaAccount
		home       string
		capturedAt time.Time
	}
	var candidates []candidate
	scanAt := app.Now()
	for i := range report.Accounts {
		if ctx.Err() != nil {
			break
		}
		row := &report.Accounts[i]
		if row.Tool != constants.ToolCodex || !config.ValidFileName(row.Account) || row.generation == "" {
			continue
		}
		capturedAt, err := time.Parse(time.RFC3339Nano, row.generation)
		if err != nil || capturedAt.After(scanAt) {
			continue
		}
		clockReversed = clockReversed || allowQuota && scanAt.Before(report.ObservedAt)
		if !reportLogin && !quotaDue(row, scanAt) {
			continue
		}
		home := app.codexSharedRunHome(row.Account)
		// Budget from the reference. The locked probe verifies the route again.
		ref, err := readCodexTUIReference(ctx, home)
		eligibleMode := ref.mode == constants.RunConnectionTerminalLocal || reportLogin && ref.mode == constants.RunConnectionShared
		if err != nil || !eligibleMode || validateCodexTUIDir(ref.socket) != nil {
			continue
		}
		candidates = append(candidates, candidate{row: row, home: home, capturedAt: capturedAt})
	}
	for i, candidate := range candidates {
		if ctx.Err() != nil {
			break
		}
		row, capturedAt := candidate.row, candidate.capturedAt
		key := toolAccount{string(row.Tool), row.Account}
		now := app.Now()
		if capturedAt.After(now) {
			continue
		}
		clockReversed = clockReversed || allowQuota && now.Before(report.ObservedAt)
		useQuota := quotaDue(row, now)
		if !reportLogin && !useQuota {
			continue
		}
		prior := readings[row.Account]
		if prior.generation != row.generation {
			prior = managedCodexQuotaReading{generation: row.generation}
		}
		var begin func() bool
		if useQuota {
			begin = func() bool {
				start := app.Now()
				if start.Before(now) {
					clockReversed = true
					return false
				}
				row.managedQuotaAttempted = true
				c.attempts[key], c.scheduleFrom = quotaAttempt{at: start, generation: row.generation}, start
				return true
			}
		}
		// Later candidates share any time an earlier observation did not use.
		probeCtx, cancelProbe := context.WithTimeout(ctx, time.Until(deadline)/time.Duration(len(candidates)-i))
		login, quota, checked := app.readManagedCodexStatus(probeCtx, candidate.home, row.Account, row.generation, reportLogin, begin)
		cancelProbe()
		if checked {
			prior.lastCheck = now
		}
		received := app.Now().UTC()
		loginObserved := reportLogin && login != ""
		if (useQuota || loginObserved) && (received.Before(now) || received.Before(report.ObservedAt) ||
			row.managedQuotaAttempted && received.Before(c.attempts[key].at)) {
			clockReversed = true
		}
		if loginObserved && !clockReversed {
			row.ManagedLogin = login
			report.ObservedAt = received
		}
		if row.managedQuotaAttempted && !clockReversed && !received.Before(capturedAt) {
			receipt := newManagedCodexReceipt(capturedAt, received, quota)
			prior.retryFailed = receipt.ReceivedAt.IsZero()
			prior.forecasts = nil
			if !prior.retryFailed {
				prior.view = usageView{
					Source: constants.UsageSourceAppServer, ObservedAt: received,
					ResponseAt: received, Delivery: constants.UsageDeliveryRemoteResponse, Windows: receipt.Windows,
					codexRateLimit: receipt.rateLimit(),
				}
			}
			if !receipt.ReceivedAt.IsZero() || receipt.OrdinaryUsage != nil {
				report.ObservedAt = received
				if receipts == nil {
					receipts = make(map[string]managedCodexReceipt)
				}
				receipts[row.Account] = receipt
			}
		}
		if readings != nil {
			if login != constants.QuotaManagedLoginSignedIn {
				prior.view, prior.forecasts = usageView{}, nil
			}
			readings[row.Account] = prior
		}
	}
	return receipts, clockReversed
}

func (app *App) managedCodexQuotaConsented() bool {
	cfg, _, err := config.Load(app.ConfigPath)
	return err == nil && cfg.AutomaticLoginMaintenance != nil && *cfg.AutomaticLoginMaintenance
}

func (app *App) readManagedCodexStatus(ctx context.Context, home, label, generation string, reportLogin bool, beginQuota func() bool) (constants.QuotaManagedLogin, codex.OfficialQuota, bool) {
	locks, err := app.acquireLocks([]string{constants.ToolCodex})
	if err != nil {
		return "", codex.OfficialQuota{}, false
	}
	defer releaseLocks(locks)

	captures, err := account.ListForTool(app.Paths.AccountsDir(), constants.ToolCodex)
	if err != nil || !slices.ContainsFunc(captures, func(capture account.Account) bool {
		return capture.Name == label && accountGeneration(capture.CapturedAt) == generation
	}) {
		return "", codex.OfficialQuota{}, false
	}

	ad := codex.Codex{}
	route, err := app.codexQuotaRouteForHome(ctx, ad, home, label)
	if err != nil {
		return "", codex.OfficialQuota{}, false
	}
	defer route.client.Release()
	if !reportLogin && route.mode != constants.RunConnectionTerminalLocal {
		return "", codex.OfficialQuota{}, false
	}

	principal, ok := route.storedPrincipal(ctx, ad)
	if !ok {
		return "", codex.OfficialQuota{}, false
	}
	backend, err := app.secretBackend()
	if err != nil || matchOfficialCodexCapture(ctx, backend, captures, ad, principal) != label {
		return "", codex.OfficialQuota{}, false
	}

	var authorize func(codex.OfficialQuotaPrincipal) bool
	if beginQuota != nil && route.mode == constants.RunConnectionTerminalLocal {
		authorize = func(held codex.OfficialQuotaPrincipal) bool {
			return held.Same(principal) && route.matches(ctx, ad, held) && app.managedCodexQuotaConsented()
		}
	}
	status, err := codex.ReadManagedCodexStatus(ctx, app.codexAppServerDialer(route.generation), route.socket, authorize, beginQuota)
	// Count an opened exchange even when its reply is unusable.
	checked := authorize != nil && status.Connected
	if ctx.Err() != nil || !route.matches(ctx, ad, principal) {
		return "", codex.OfficialQuota{}, checked
	}
	if status.Principal.Same(principal) {
		if err != nil {
			return constants.QuotaManagedLoginSignedIn, codex.OfficialQuota{}, checked
		}
		return constants.QuotaManagedLoginSignedIn, status.Quota, checked
	}
	if err == nil && status.LoginRequired {
		return constants.QuotaManagedLoginRequired, codex.OfficialQuota{}, checked
	}
	return "", codex.OfficialQuota{}, checked
}
