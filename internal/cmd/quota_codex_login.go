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

func (r managedCodexQuotaReading) project(row *quotaAccount, now time.Time) {
	if row.Tool != constants.ToolCodex || r.generation != row.generation ||
		r.view.ResponseAt.IsZero() || now.Before(r.view.ResponseAt) || usageOld(r.view.ResponseAt, now) {
		return
	}
	if current := row.Usage; current != nil {
		at := current.recordedAt
		if at.IsZero() {
			at = current.observedAt
		}
		if current.Observation != nil && current.Observation.At != "" {
			at, _ = time.Parse(time.RFC3339Nano, current.Observation.At)
		}
		if !r.view.ResponseAt.After(at) && (!current.managedCodexReplay || !r.view.ResponseAt.Equal(at)) {
			return
		}
	}
	view := r.view
	view.Windows = usagelimit.Fresh(view.Windows, now)
	if usage := view.report(); usage != nil {
		row.State, row.Usage = constants.QuotaSampled, usage
		row.Forecasts, row.SampledSnapshotAt = []usagelimit.Forecast{}, ""
		row.liveFileFailure = ""
	}
}

func (c *quotaCollector) observeManagedCodex(ctx context.Context, report *quotaSnapshot, reportLogin bool) map[string]managedCodexReceipt {
	app := c.app
	if app.ConfigErr != nil {
		return nil
	}
	var receipts map[string]managedCodexReceipt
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
		useQuota := allowQuota && row.managedQuotaDue && !now.Before(report.ObservedAt) &&
			usageOld(c.attempts[key], now) && usageOld(prior.lastCheck, now)
		if ctx.Err() != nil || !reportLogin && !useQuota {
			prior.project(row, report.ObservedAt)
			continue
		}
		home := app.codexSharedRunHome(row.Account)
		if _, err := os.Lstat(filepath.Join(home, codexTUIReference)); err != nil {
			prior.project(row, report.ObservedAt)
			continue
		}
		var begin func()
		if useQuota {
			prior.lastCheck = now
			begin = func() {
				start := app.Now()
				c.attempts[key], c.scheduleFrom = start, start
			}
		}
		login, windows := app.readManagedCodexStatus(ctx, home, row.Account, row.generation, begin)
		if reportLogin {
			row.ManagedLogin = login
		}
		received := app.Now().UTC()
		if useQuota && !received.Before(now) && len(windows) > 0 {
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
		prior.project(row, report.ObservedAt)
	}
	return receipts
}

func (app *App) managedCodexQuotaConsented() bool {
	cfg, _, err := config.Load(app.ConfigPath)
	return err == nil && cfg.AutomaticLoginMaintenance != nil && *cfg.AutomaticLoginMaintenance
}

func (app *App) readManagedCodexStatus(ctx context.Context, home, label, generation string, beginQuota func()) (string, []usagelimit.Window) {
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
			beginQuota()
			return true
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
