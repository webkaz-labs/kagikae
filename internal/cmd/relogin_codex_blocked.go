package cmd

import (
	"context"
	"errors"
	"path/filepath"
	"slices"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

// automaticCheckCurrent is how long doctor takes a Codex check for the present
// state. A running job checks every reloginWatchInterval.
const automaticCheckCurrent = 10 * reloginWatchInterval

// codexRenewalBlocked is why the watch could not renew a login, from the error
// of the refused renewal.
func codexRenewalBlocked(err error) constants.ReloginAutomaticCheckReason {
	var refused *cmdError
	switch {
	case errors.As(err, &refused) && refused.reason == constants.ReloginReasonOwnershipUnverified:
		return constants.ReloginAutomaticOwnershipUnverified
	case exitOf(err) == constants.ExitLockBusy:
		return constants.ReloginAutomaticStoreInUse
	}
	return constants.ReloginAutomaticStoreUnverified
}

// codexRenewalBlockedMessage says what keeps the automatic job from renewing the
// login of codex/name and what to do. ok is false for a reason that is not Codex's.
func (app *App) codexRenewalBlockedMessage(ctx context.Context, name string, reason constants.ReloginAutomaticCheckReason) (m message, ok bool) {
	switch reason {
	case constants.ReloginAutomaticOwnershipUnverified:
		step := app.codexAppReloginStep(name, app.codexLoginRenewal(ctx, name, app.sharedCodexCapture(ctx, name)))
		return msgf("kae does not renew the login of codex/%s because it could not verify that it is separate from the saved login and the ordinary Codex login; to renew it, %s", name, step), true
	case constants.ReloginAutomaticStoreInUse:
		if home := app.codexSharedRunHome(name); codexQuotaResidentWriter(codex.Codex{}, home) {
			return msgf("kae could not renew the login of codex/%s because the socket of a Codex daemon is at %s; stop that daemon, or if none runs, delete that socket", name,
				app.displayPath(codexDaemonSocket(codex.Codex{}, home))), true
		}
		return msgf("kae could not renew the login of codex/%s because Codex or another kae command still uses it, or an earlier Codex server is not confirmed stopped; quit Codex for that account, or if none is open and this remains, restart the Mac", name), true
	case constants.ReloginAutomaticStoreUnverified:
		return msgf("kae could not renew the login of codex/%s because it could not verify the login or its store; for the cause or a new sign-in, run: kae relogin codex %s", name, name), true
	case constants.ReloginAutomaticRetryRecordUnusable:
		return msgf("kae could not renew the login of codex/%s because it cannot read or write %s; check its permissions, or delete it if it is damaged", name,
			app.displayPath(filepath.Join(app.Paths.StateDir, reloginWatchRetryFile))), true
	}
	return message{}, false
}

// printCodexRenewalBlocked follows the text status of a job that runs. The last checks
// of a job that does not are no news.
func (app *App) printCodexRenewalBlocked(ctx context.Context, report automaticReloginReport) {
	if report.Status != constants.ReloginAutomaticEnabled || !report.Running {
		return
	}
	for _, check := range report.LastChecks {
		if m, ok := app.codexRenewalBlockedMessage(ctx, check.Account, check.Reason); ok {
			reportMessage(m)
		}
	}
}

// codexRenewalBlockedChecks is doctor's login_not_renewed finding: automatic login
// maintenance is on, and its last check could not renew an account's login. An old
// check says nothing, because the login can have changed since, and neither does the
// check of a job that reported, doctor's earlier findings, has as stopped.
func (app *App) codexRenewalBlockedChecks(ctx context.Context, toolFilter string, reported []adapter.Check) []adapter.Check {
	if toolFilter != "" && toolFilter != constants.ToolCodex ||
		app.Config.AutomaticLoginMaintenance == nil || !*app.Config.AutomaticLoginMaintenance ||
		slices.ContainsFunc(reported, func(check adapter.Check) bool {
			return check.Tool == constants.ToolCodex && check.Code == constants.CheckLoginMaintenanceStopped
		}) {
		return nil
	}
	var checks []adapter.Check
	for _, check := range app.readAutomaticChecks(ctx, constants.ToolCodex).Accounts {
		if app.Now().Sub(check.CheckedAt) > automaticCheckCurrent {
			continue
		}
		if m, ok := app.codexRenewalBlockedMessage(ctx, check.Account, check.Reason); ok {
			checks = append(checks, adapter.Check{
				Tool: constants.ToolCodex, Code: constants.CheckLoginNotRenewed, Status: constants.StatusWarn, Message: m,
			})
		}
	}
	return checks
}
