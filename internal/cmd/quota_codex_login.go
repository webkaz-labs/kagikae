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

type managedCodexQuotaReading struct {
	generation string
	lastCheck  time.Time
	view       usageView
}

func (r managedCodexQuotaReading) project(row *quotaAccount, now time.Time, replay bool) {
	if row.Tool != constants.ToolCodex || r.generation != row.generation ||
		r.view.ResponseAt.IsZero() || now.Before(r.view.ResponseAt) || usageOld(r.view.ResponseAt, now) {
		return
	}
	if !r.view.ResponseAt.After(row.Usage.codexQuotaEvidenceAt()) {
		return
	}
	view := r.view
	view.Windows = usagelimit.Fresh(r.view.Windows, now)
	if len(view.Windows) == 0 {
		return
	}
	fileUnverified := row.State == constants.QuotaUnavailable && row.liveFileFailure == quotaLiveFileUnverified
	if replay || fileUnverified {
		receipt := managedCodexReceipt{ReceivedAt: view.ResponseAt, Windows: r.view.Windows}
		view = receipt.replay(view.Windows, now)
	} else {
		view.retainElapsedCodexWindows(row.Tool, r.view.Windows, now)
		row.State = constants.QuotaSampled
	}
	row.Usage = view.report()
	row.Forecasts, row.SampledSnapshotAt = []usagelimit.Forecast{}, ""
	if !fileUnverified {
		row.liveFileFailure = ""
	}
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
		key := toolAccount{row.Tool, row.Account}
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
		key := toolAccount{row.Tool, row.Account}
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
		windows := quota.Windows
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
		if row.managedQuotaAttempted && !clockReversed && len(usagelimit.Fresh(windows, received)) > 0 {
			prior.view = usageView{
				Source: constants.UsageSourceAppServer, ObservedAt: received,
				ResponseAt: received, Delivery: constants.UsageDeliveryRemoteResponse, Windows: windows,
			}
			report.ObservedAt = received
			if !received.Before(capturedAt) {
				if receipts == nil {
					receipts = make(map[string]managedCodexReceipt)
				}
				receipts[row.Account] = managedCodexReceipt{CapturedAt: capturedAt, ReceivedAt: received, Windows: windows, ordinaryUsage: quota.OrdinaryUsage}
			}
		}
		if readings != nil {
			if login != constants.QuotaManagedLoginSignedIn {
				prior.view = usageView{}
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

func (app *App) readManagedCodexStatus(ctx context.Context, home, label, generation string, reportLogin bool, beginQuota func() bool) (string, codex.OfficialQuota, bool) {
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
