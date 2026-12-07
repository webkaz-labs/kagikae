package cmd

import (
	"context"
	"os"
	"path/filepath"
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
	if current := row.Usage; current != nil {
		if !r.view.ResponseAt.After(current.readingAt()) {
			return
		}
	}
	view := r.view
	view.Windows = usagelimit.Fresh(r.view.Windows, now)
	if len(view.Windows) == 0 {
		return
	}
	if replay {
		receipt := managedCodexReceipt{ReceivedAt: view.ResponseAt, Windows: r.view.Windows}
		view = receipt.replay(view.Windows, now)
	} else {
		view.retainElapsedCodexWindows(row.Tool, r.view.Windows, now)
		row.State = constants.QuotaSampled
	}
	row.Usage = view.report()
	row.Forecasts, row.SampledSnapshotAt = []usagelimit.Forecast{}, ""
	row.liveFileFailure = ""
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
	readings := c.managedCodexReadings
	allowQuota := readings != nil && app.managedCodexQuotaConsented()
	for i := range report.Accounts {
		row := &report.Accounts[i]
		if row.Tool != constants.ToolCodex || !config.ValidFileName(row.Account) || row.generation == "" {
			continue
		}
		key := toolAccount{row.Tool, row.Account}
		now := app.Now()
		prior := readings[row.Account]
		if prior.generation != row.generation {
			prior = managedCodexQuotaReading{generation: row.generation}
		}
		clockReversed = clockReversed || allowQuota && now.Before(report.ObservedAt)
		useQuota := allowQuota && row.managedQuotaDue && !clockReversed &&
			usageOld(c.attempts[key], now) && usageOld(prior.lastCheck, now)
		if ctx.Err() != nil || !reportLogin && !useQuota {
			continue
		}
		home := app.codexSharedRunHome(row.Account)
		if _, err := os.Lstat(filepath.Join(home, codexTUIReference)); err != nil {
			continue
		}
		var begin func() bool
		if useQuota {
			prior.lastCheck = now
			begin = func() bool {
				start := app.Now()
				if start.Before(now) {
					clockReversed = true
					return false
				}
				row.managedQuotaAttempted = true
				c.attempts[key], c.scheduleFrom = start, start
				return true
			}
		}
		login, windows := app.readManagedCodexStatus(ctx, home, row.Account, row.generation, reportLogin, begin)
		received := app.Now().UTC()
		loginObserved := reportLogin && login != ""
		if (useQuota || loginObserved) && (received.Before(now) || received.Before(report.ObservedAt) ||
			row.managedQuotaAttempted && received.Before(c.attempts[key])) {
			clockReversed = true
		}
		if loginObserved && !clockReversed {
			row.ManagedLogin = login
			report.ObservedAt = received
		}
		if row.managedQuotaAttempted && !clockReversed && len(windows) > 0 {
			prior.view = usageView{
				Source: constants.UsageSourceAppServer, ObservedAt: received,
				ResponseAt: received, Delivery: constants.UsageDeliveryRemoteResponse, Windows: windows,
			}
			report.ObservedAt = received
			capturedAt, err := time.Parse(time.RFC3339Nano, row.generation)
			if err == nil && !received.Before(capturedAt) {
				if receipts == nil {
					receipts = make(map[string]managedCodexReceipt)
				}
				receipts[row.Account] = managedCodexReceipt{CapturedAt: capturedAt, ReceivedAt: received, Windows: windows}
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

func (app *App) readManagedCodexStatus(ctx context.Context, home, label, generation string, reportLogin bool, beginQuota func() bool) (string, []usagelimit.Window) {
	locks, err := app.acquireLocks([]string{constants.ToolCodex})
	if err != nil {
		return "", nil
	}
	defer releaseLocks(locks)

	captures, err := account.ListForTool(app.Paths.AccountsDir(), constants.ToolCodex)
	if err != nil || !slices.ContainsFunc(captures, func(capture account.Account) bool {
		return capture.Name == label && accountGeneration(capture.CapturedAt) == generation
	}) {
		return "", nil
	}

	ad := codex.Codex{}
	route, err := app.codexQuotaRouteForHome(ctx, ad, home, label)
	if err != nil {
		return "", nil
	}
	defer route.client.Release()
	if !reportLogin && route.mode != constants.RunConnectionTerminalLocal {
		return "", nil
	}

	principal, ok := route.storedPrincipal(ctx, ad)
	if !ok {
		return "", nil
	}
	backend, err := app.secretBackend()
	if err != nil || matchOfficialCodexCapture(ctx, backend, captures, ad, principal) != label {
		return "", nil
	}

	var authorize func(codex.OfficialQuotaPrincipal) bool
	if beginQuota != nil && route.mode == constants.RunConnectionTerminalLocal {
		authorize = func(held codex.OfficialQuotaPrincipal) bool {
			if !held.Same(principal) || !route.matches(ctx, ad, held) || !app.managedCodexQuotaConsented() {
				return false
			}
			return beginQuota()
		}
	}
	status, err := codex.ReadManagedCodexStatus(ctx, app.codexAppServerDialer(route.generation), route.socket, authorize)
	if ctx.Err() != nil || !route.matches(ctx, ad, principal) {
		return "", nil
	}
	if status.Principal.Same(principal) {
		if err != nil {
			return constants.QuotaManagedLoginSignedIn, nil
		}
		return constants.QuotaManagedLoginSignedIn, status.Windows
	}
	if err == nil && status.LoginRequired {
		return constants.QuotaManagedLoginRequired, nil
	}
	return "", nil
}
