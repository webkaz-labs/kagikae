package cmd

import (
	"context"
	"os"
	"path/filepath"
	"slices"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

func (app *App) reportManagedCodexLogins(ctx context.Context, report *quotaSnapshot) {
	if app.ConfigErr != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, app.residentProbeLimit())
	defer cancel()
	for i := range report.Accounts {
		row := &report.Accounts[i]
		if ctx.Err() != nil {
			break
		}
		if row.Tool != constants.ToolCodex || !config.ValidFileName(row.Account) || row.generation == "" {
			continue
		}
		home := app.codexSharedRunHome(row.Account)
		if _, err := os.Lstat(filepath.Join(home, codexTUIReference)); err == nil {
			row.ManagedLogin = app.readManagedCodexLogin(ctx, home, row.Account, row.generation)
		}
	}
}

func (app *App) readManagedCodexLogin(ctx context.Context, home, label, generation string) string {
	locks, err := app.acquireLocks([]string{constants.ToolCodex})
	if err != nil {
		return ""
	}
	defer releaseLocks(locks)

	captures, err := account.ListForTool(app.Paths.AccountsDir(), constants.ToolCodex)
	if err != nil || !slices.ContainsFunc(captures, func(capture account.Account) bool {
		return capture.Name == label && accountGeneration(capture.CapturedAt) == generation
	}) {
		return ""
	}

	ad := codex.Codex{}
	route, err := app.codexQuotaRouteForHome(ctx, ad, home, label)
	if err != nil {
		return ""
	}
	defer route.client.Release()

	principal, ok := route.storedPrincipal(ctx, ad)
	if !ok {
		return ""
	}
	backend, err := app.secretBackend()
	if err != nil || matchOfficialCodexCapture(ctx, backend, captures, ad, principal) != label {
		return ""
	}

	held, required, err := codex.ReadManagedCodexLogin(ctx, app.codexAppServerDialer(route.generation), route.socket)
	if err != nil || ctx.Err() != nil || !route.matches(ctx, ad, principal) {
		return ""
	}
	if held.Same(principal) {
		return constants.QuotaManagedLoginSignedIn
	}
	if required {
		return constants.QuotaManagedLoginRequired
	}
	return ""
}
