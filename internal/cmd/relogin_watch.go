package cmd

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
)

const (
	reloginWatchLock         = "relogin-watch"
	reloginWatchReportLock   = "relogin-watch-report"
	reloginWatchBusy         = "another kae relogin watcher is already running"
	reloginWatchInterval     = time.Minute
	reloginWatchCodexLead    = 5 * time.Minute
	reloginWatchRetryWait    = 15 * time.Minute
	reloginWatchClaudeBudget = 5 * time.Second
	reloginWatchCodexBudget  = 45 * time.Second
)

type reloginWatchReport struct {
	SchemaVersion int               `json:"schema_version"`
	CheckedAt     time.Time         `json:"checked_at"`
	Accounts      []reloginWatchRow `json:"accounts"`
}

type reloginWatchRow struct {
	Tool               string    `json:"tool"`
	Account            string    `json:"account"`
	Status             string    `json:"status"`
	Scope              string    `json:"scope,omitempty"`
	SnapshotCredential string    `json:"snapshot_credential,omitempty"`
	SnapshotReloginBy  time.Time `json:"snapshot_relogin_by,omitzero"`
}

type reloginWatchAttempt struct {
	token [sha256.Size]byte
	next  time.Time
}

var errReloginWatchPending = l10n.Errorf("manual Codex login operation is in progress")

type runningCodexRefresh func(context.Context, string, func([]byte) bool) (managedCodexReloginReport, error)

func runReloginWatch(ctx context.Context, app *App, opts commonOpts, ticks <-chan time.Time) int {
	return runReloginWatchWithConsent(ctx, app, opts, ticks, nil)
}

func runReloginWatchWithConsent(ctx context.Context, app *App, opts commonOpts, ticks <-chan time.Time, consented func() bool) int {
	if consented != nil && !consented() {
		return constants.ExitOK
	}

	if err := app.requireConfig(); err != nil {
		return finishWatch(opts, err)
	}
	lockName := reloginWatchLock
	if consented == nil {
		lockName = reloginWatchReportLock
	}
	held, err := app.acquireNamedLock(lockName, reloginWatchBusy)
	if err != nil {
		return finishWatch(opts, err)
	}
	defer held.Release()

	encoder := json.NewEncoder(os.Stdout)
	encoder.SetEscapeHTML(false)
	attempts := make(map[string]reloginWatchAttempt)
	nextCodex := 0
	for ctx.Err() == nil {
		if consented != nil && !consented() {
			return constants.ExitOK
		}
		var report reloginWatchReport
		if consented == nil {
			report, err = app.foregroundReloginWatchPass(ctx, attempts, &nextCodex)
		} else {
			report, err = app.checkReloginWatchMode(ctx, attempts, &nextCodex, consented, "")
		}
		if ctx.Err() != nil {
			break
		}
		if err != nil {
			return finishWatch(opts, err)
		}
		if consented == nil {
			if opts.Format == formatJSON {
				if err := encoder.Encode(report); err != nil {
					return constants.ExitError
				}
			} else {
				report.print(opts)
			}
		}

		select {
		case <-ctx.Done():
			return constants.ExitOK
		case _, open := <-ticks:
			if !open {
				return constants.ExitOK
			}
		}
	}
	return constants.ExitOK
}

func (app *App) foregroundReloginWatchPass(ctx context.Context, attempts map[string]reloginWatchAttempt, nextCodex *int) (reloginWatchReport, error) {
	supported := app.automaticReloginSupported()
	if supported {
		cfg, _, err := config.Load(app.ConfigPath)
		if err != nil {
			return reloginWatchReport{}, errInvalidConfig(app.ConfigPath, err)
		}
		app.Config = cfg
		if cfg.AutomaticLoginMaintenance != nil && *cfg.AutomaticLoginMaintenance {
			return app.checkReloginWatchMode(ctx, attempts, nextCodex, nil, constants.ReloginWatchAutomatic)
		}
	}
	held, err := app.acquireNamedLock(reloginWatchLock, reloginWatchBusy)
	if supported && exitOf(err) == constants.ExitLockBusy {
		return app.checkReloginWatchMode(ctx, attempts, nextCodex, nil, constants.ReloginWatchRetryLater)
	}
	if err != nil {
		return reloginWatchReport{}, err
	}
	defer held.Release()
	return app.checkReloginWatch(ctx, attempts, nextCodex)
}

func (app *App) checkReloginWatch(ctx context.Context, attempts map[string]reloginWatchAttempt, nextCodex *int) (reloginWatchReport, error) {
	return app.checkReloginWatchMode(ctx, attempts, nextCodex, nil, "")
}

func (app *App) checkReloginWatchMode(ctx context.Context, attempts map[string]reloginWatchAttempt, nextCodex *int, consented func() bool, reportedCodexStatus string) (reloginWatchReport, error) {
	var tools []string
	if consented != nil {
		tools = []string{constants.ToolCodex}
	}
	captured, err := app.reloginDueAccounts(ctx, true, tools...)
	if err != nil {
		return reloginWatchReport{}, err
	}
	// Only Claude uses snapshot evidence here. Codex eligibility comes from
	// its live managed file.
	var claudeAccounts []account.Account
	var codexAccounts []string
	for _, acc := range captured {
		switch acc.Tool {
		case constants.ToolClaude:
			if consented == nil {
				claudeAccounts = append(claudeAccounts, acc)
			}
		case constants.ToolCodex:
			codexAccounts = append(codexAccounts, acc.Name)
		}
	}
	var claudeStates map[toolAccount]credentialState
	if len(claudeAccounts) != 0 {
		claudeCtx, cancel := context.WithTimeout(ctx, reloginWatchClaudeBudget)
		claudeStates = app.capturedCredentialStates(claudeCtx, claudeAccounts)
		cancel()
	}
	now := app.Now()
	report := reloginWatchReport{
		SchemaVersion: constants.SchemaVersion,
		CheckedAt:     now.UTC(),
		Accounts:      make([]reloginWatchRow, 0, len(captured)),
	}
	for name, attempt := range attempts {
		if !now.Before(attempt.next) {
			delete(attempts, name)
		}
	}
	for _, acc := range claudeAccounts {
		credential := claudeStates[toolAccount{acc.Tool, acc.Name}]
		report.Accounts = append(report.Accounts, watchClaudeSnapshot(acc.Name, credential))
	}
	if reportedCodexStatus != "" {
		for _, name := range codexAccounts {
			report.Accounts = append(report.Accounts, runningCodexWatchRow(name, reportedCodexStatus))
		}
		return report, nil
	}
	codexCtx, cancel := context.WithTimeout(ctx, reloginWatchCodexBudget)
	defer cancel()
	deadline, _ := codexCtx.Deadline()
	codexRows := make([]reloginWatchRow, len(codexAccounts))
	start := *nextCodex
	if start >= len(codexAccounts) {
		start = 0
	}

	refresh := func(ctx context.Context, name string, eligible func([]byte) bool) (managedCodexReloginReport, error) {
		return app.refreshManagedCodexForWatch(ctx, name, eligible, consented)
	}
	for offset := range codexAccounts {
		i := (start + offset) % len(codexAccounts)
		name := codexAccounts[i]
		if codexCtx.Err() != nil || time.Until(deadline) < managedCodexRefreshTimeout {
			codexRows[i] = runningCodexWatchRow(name, constants.ReloginWatchRetryLater)
			continue
		}
		codexRows[i] = watchRunningCodex(codexCtx, name, app.Now, attempts, refresh)
		*nextCodex = (i + 1) % len(codexAccounts)
	}
	report.Accounts = append(report.Accounts, codexRows...)
	return report, nil
}

func watchClaudeSnapshot(name string, credential credentialState) reloginWatchRow {
	row := reloginWatchRow{
		Tool: constants.ToolClaude, Account: name, Status: constants.ReloginWatchUnavailable,
		SnapshotCredential: cmp.Or(credential.State, constants.ReloginDueUnknown),
		SnapshotReloginBy:  credential.ReloginBy,
	}
	switch credential.State {
	case constants.CredentialOK:
		row.Status = constants.ReloginWatchNotDue
	case constants.CredentialExpiring:
		row.Status = constants.ReloginWatchReloginSoon
	case constants.CredentialStale:
		row.Status = constants.ReloginWatchReloginNeeded
	}
	return row
}

func (app *App) refreshManagedCodexForWatch(ctx context.Context, name string, eligible func([]byte) bool, consented func() bool) (managedCodexReloginReport, error) {
	if consented != nil && !consented() {
		return managedCodexReloginReport{}, errManagedCodexRefreshNotDue
	}
	held, err := app.acquirePreparedCodexLock(name)
	if err != nil {
		if exitOf(err) == constants.ExitLockBusy {
			return managedCodexReloginReport{}, errReloginWatchPending
		}
		return managedCodexReloginReport{}, err
	}
	defer held.Close()
	leases, err := app.acquireCodexSharedCredentialLocks(name)
	if err != nil {
		if exitOf(err) == constants.ExitLockBusy && app.hasRunningCodexReference(name) {
			return app.refreshRunningManagedCodexRoute(ctx, name, runningManagedCodexOptions{eligible: eligible, consented: consented})
		}
		return managedCodexReloginReport{}, err
	}
	for _, lease := range leases {
		defer lease.Close()
	}
	return app.refreshIdleManagedCodex(ctx, name, append(leases, held), eligible, consented)
}

func (app *App) checkPendingCodexReloginForWatch(ctx context.Context, name string, original *quotaSourceFile, live, capture []byte) error {
	store, err := app.preparedCodexStore(name)
	if err != nil {
		return err
	}
	pending, err := store.read(ctx)
	if preparedCodexUnavailable(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if app.Now().Before(pending.ExpiresAt) && pending.Identity == preparedCodexFileIdentity(original, live, capture) {
		return errReloginWatchPending
	}
	return nil
}

func runningCodexWatchRow(name, status string) reloginWatchRow {
	return reloginWatchRow{Tool: constants.ToolCodex, Account: name, Scope: constants.ReloginScopeSharedRun, Status: status}
}

func watchRunningCodex(ctx context.Context, name string, clock func() time.Time, attempts map[string]reloginWatchAttempt, refresh runningCodexRefresh) reloginWatchRow {
	row := runningCodexWatchRow(name, constants.ReloginWatchUnavailable)
	var attemptedToken [sha256.Size]byte
	var attempting bool
	previous := attempts[name]
	_, err := refresh(ctx, name, func(live []byte) bool {
		deadline, token := (codex.Codex{}).ManagedLoginRefreshSchedule(live)
		now := clock()
		switch {
		case deadline.IsZero():
			return false
		case deadline.After(now.Add(reloginWatchCodexLead)):
			row.Status = constants.ReloginWatchNotDue
			return false
		case previous.token == token && now.Before(previous.next):
			row.Status = constants.ReloginWatchRetryLater
			return false
		}
		attemptedToken, attempting = token, true
		return true
	})
	var refused *cmdError
	switch {
	case err == nil:
		row.Status = constants.ReloginWatchRefreshed
	case errors.Is(err, errManagedCodexRefreshNotDue):
		return row
	case errors.Is(err, errReloginWatchPending):
		row.Status = constants.ReloginWatchRetryLater
		return row
	case errors.As(err, &refused) && refused.reason == constants.ReloginReasonManagedRefreshUnconfirmed:
		row.Status = constants.ReloginWatchRefreshUnconfirmed
	default:
		row.Status = constants.ReloginWatchUnavailable
	}
	if attempting {
		attempts[name] = reloginWatchAttempt{token: attemptedToken, next: clock().Add(reloginWatchRetryWait)}
	}
	return row
}

func (report reloginWatchReport) print(opts commonOpts) {
	reportf("Login check at %s", report.CheckedAt.Local().Format("2006-01-02 15:04 MST"))
	if len(report.Accounts) == 0 {
		return
	}
	rows := make([][]string, 0, len(report.Accounts))
	for _, row := range report.Accounts {
		source := row.Scope
		if row.SnapshotCredential != "" {
			source = l10n.Sprintf("Saved login")
		}
		deadline := "-"
		if !row.SnapshotReloginBy.IsZero() {
			deadline = row.SnapshotReloginBy.Local().Format("2006-01-02 15:04 MST")
		}
		rows = append(rows, []string{row.Tool + "/" + row.Account, source, row.statusLabel(), deadline})
	}
	printTable([]string{l10n.Sprintf("Account"), l10n.Sprintf("Store"), l10n.Sprintf("Login status"), l10n.Sprintf("Saved expiry estimate")}, rows, colorEnabled(opts.NoColor))
}

func (row reloginWatchRow) statusLabel() string {
	switch row.Status {
	case constants.ReloginWatchNotDue:
		return l10n.Sprintf("Not due")
	case constants.ReloginWatchRefreshed:
		return l10n.Sprintf("Login refreshed")
	case constants.ReloginWatchRefreshUnconfirmed:
		return l10n.Sprintf("Refresh unconfirmed")
	case constants.ReloginWatchRetryLater:
		return l10n.Sprintf("Waiting to retry")
	case constants.ReloginWatchAutomatic:
		return l10n.Sprintf("Automatic renewal configured")
	case constants.ReloginWatchReloginSoon:
		return l10n.Sprintf("Re-login soon")
	case constants.ReloginWatchReloginNeeded:
		return l10n.Sprintf("Re-login needed")
	default:
		return l10n.Sprintf("Unknown")
	}
}
