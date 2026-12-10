package cmd

import (
	"context"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/secret"
	"github.com/webkaz-labs/kagikae/internal/state"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

func listingCodexFallback(view usageView, entry usageEntry, now time.Time) usageView {
	if view.empty() {
		if fresh := usagelimit.Fresh(entry.Windows, now); len(fresh) > 0 {
			return cachedUsageView(entry, fresh, now)
		}
	}
	return view
}

func listingCodexQuotaDue(view usageView, now time.Time) bool {
	return view.empty() || view.hasElapsedCodexWindow || view.untimedCodexRollout() ||
		usageOld(quotaReadingTime(view), now)
}

func (app *App) tryListingCodexServers(ctx context.Context, captured []account.Account, now time.Time, cache *usageCache) ([]account.Account, time.Time, map[string]managedCodexReceipt) {
	collector := quotaCollector{app: app, managedCodexReadings: map[string]managedCodexQuotaReading{}, attempts: map[toolAccount]quotaAttempt{}}
	report := quotaSnapshot{ObservedAt: now}
	for _, acc := range captured {
		row := newQuotaAccount(acc, nil, "")
		row.managedQuotaDue = true
		report.Accounts = append(report.Accounts, row)
	}
	receipts, reversed := collector.observeManagedCodex(ctx, &report, false)
	if reversed {
		return nil, now, nil
	}
	cancelled := ctx.Err() != nil
	var remaining []account.Account
	for i, acc := range captured {
		key := toolAccount{acc.Tool, acc.Name}
		if report.Accounts[i].managedQuotaAttempted {
			if receipts[acc.Name].ReceivedAt.IsZero() || cancelled {
				cache.markFailedProbe(key, acc.CapturedAt, collector.attempts[key].at.UTC())
			}
			continue
		}
		remaining = append(remaining, acc)
	}
	if cancelled {
		return nil, now, nil
	}
	return remaining, report.ObservedAt, receipts
}

func (app *App) finishListingCodexReceipts(ctx context.Context, receipts map[string]managedCodexReceipt, cache *usageCache, views map[toolAccount]usageView) {
	if len(receipts) == 0 {
		return
	}
	now := app.Now().UTC()
	if ctx.Err() != nil {
		for label, receipt := range receipts {
			if receipt.valid(receipt.CapturedAt, now) {
				cache.markFailedProbe(toolAccount{constants.ToolCodex, label}, receipt.CapturedAt, receipt.ReceivedAt)
			}
		}
		return
	}
	for label, receipt := range receipts {
		view := receipt.liveView(now)
		if receipt.valid(receipt.CapturedAt, now) && !view.empty() {
			key := toolAccount{constants.ToolCodex, label}
			prior := views[key]
			view.appServerFallback = &prior
			views[key] = view
		}
	}
	app.rememberManagedCodexReceipts(ctx, receipts, now)
}

func (c *quotaCollector) probeListingCodexGET(ctx context.Context, backend secret.Backend, acc account.Account, st *state.State, notBefore time.Time) (usageView, time.Time) {
	held, _ := c.app.lockQuotaCapture(ctx, acc)
	if held == nil {
		return usageView{}, time.Time{}
	}
	defer held.Release()
	started := c.app.Now().UTC()
	if started.Before(notBefore) || acc.CapturedAt.After(started) {
		return usageView{}, time.Time{}
	}
	probe := c.prepareQuotaProbe(secret.WithReadCache(ctx), backend, acc, st, c.app.Now, false)
	request := probe.saved
	var verify func([]byte) bool
	if request == nil && probe.readLive != nil {
		request, verify, started, _ = probe.readLive(true)
		if verify == nil || started.Before(notBefore) || quotaProbeScope(request, acc.Tool) == (quotaRequestScope{}) {
			return usageView{}, time.Time{}
		}
	}
	if !usageRequestAllowed(request) || ctx.Err() != nil || c.app.Now().Before(started) {
		return usageView{}, time.Time{}
	}
	reading, ok, _, _ := c.app.doUsageProbe(ctx, probe.prober, request, started, verify)
	received := c.app.Now().UTC()
	if received.Before(started) {
		return usageView{}, time.Time{}
	}
	windows := usagelimit.Normalize(usagelimit.Fresh(reading.Windows, received))
	if ctx.Err() != nil || !ok || len(windows) == 0 {
		return usageView{}, started.UTC()
	}
	view := usageView{Source: constants.UsageSourceCache, ObservedAt: started.UTC(), Windows: windows, Delivery: constants.UsageDeliveryRemoteResponse, ResponseAt: received}
	view.elapsedCodexFiveHour = hasElapsedFiveHour(reading.Windows, received)
	return view, started.UTC()
}
