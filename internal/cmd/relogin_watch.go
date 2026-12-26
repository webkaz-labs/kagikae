package cmd

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
)

const (
	reloginWatchLock         = "relogin-watch"
	reloginWatchReportLock   = "relogin-watch-report"
	reloginWatchBusy         = "another kae relogin watcher is already running"
	reloginWatchInterval     = time.Minute
	reloginWatchClaudeBudget = 5 * time.Second
	// reloginWatchCodexBudget fits one renewal that takes its whole wait after
	// quick checks of other accounts. A pass starts no account it could not
	// wait out, and the next pass begins there.
	reloginWatchCodexBudget = managedCodexIdleRefreshTimeout + 15*time.Second
)

type reloginWatchReport struct {
	SchemaVersion int                                `json:"schema_version"`
	CheckedAt     time.Time                          `json:"checked_at"`
	Accounts      reportschema.List[reloginWatchRow] `json:"accounts"`
}

type reloginWatchRow struct {
	Tool                 string    `json:"tool"`
	Account              string    `json:"account"`
	Status               string    `json:"status"`
	Scope                string    `json:"scope,omitempty"`
	SnapshotCredential   string    `json:"snapshot_credential,omitempty"`
	SnapshotReloginBy    time.Time `json:"snapshot_relogin_by,omitzero"`
	ManagedRenewalStatus string    `json:"managed_renewal_status,omitempty"`
	// ManagedRenewalRejected accompanies a relogin_needed renewal that the
	// provider rejected.
	ManagedRenewalRejected *claudeRenewalRejection `json:"managed_renewal_rejected,omitempty"`
	// blocked is why an unavailable Codex row was not renewed, for the automatic
	// job's record.
	blocked constants.ReloginAutomaticCheckReason
}

var errReloginWatchPending = l10n.Errorf("manual Codex login operation is in progress")

type scheduledBrowserApprovalError struct{}

func (scheduledBrowserApprovalError) Error() string { return "scheduled login needs browser approval" }

var errScheduledBrowserApproval error = scheduledBrowserApprovalError{}

type watchedCodexRefresh func(context.Context, string, func([]byte) bool, func(context.Context) bool) (managedCodexReloginReport, error)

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

	nextCodex := 0
	return runReloginWatchLoop(ctx, opts, ticks, consented, func(ctx context.Context) (reloginWatchReport, error) {
		if consented == nil {
			return app.foregroundReloginWatchPass(ctx, &nextCodex)
		}
		report, err := app.checkReloginWatchMode(ctx, &nextCodex, consented, "")
		if err == nil {
			app.recordCodexAutomaticChecks(ctx, report)
			resumeStoppedAutomaticJob(app, ctx, constants.ToolClaude, false)
		}
		return report, err
	})
}

// recordCodexAutomaticChecks keeps the automatic job's result for each Codex
// account of a completed pass.
func (app *App) recordCodexAutomaticChecks(ctx context.Context, report reloginWatchReport) {
	registered := make([]string, 0, len(report.Accounts))
	checks := make([]automaticAccountCheck, 0, len(report.Accounts))
	for _, row := range report.Accounts {
		if row.Tool != constants.ToolCodex {
			continue
		}
		registered = append(registered, row.Account)
		checks = append(checks, automaticAccountCheck{Account: row.Account, CheckedAt: report.CheckedAt, Result: constants.ReloginAutomaticCheckResult(row.Status), Reason: row.blocked})
	}
	app.recordAutomaticChecks(ctx, constants.ToolCodex, registered, checks)
}

func runReloginWatchLoop(ctx context.Context, opts commonOpts, ticks <-chan time.Time, consented func() bool,
	pass func(context.Context) (reloginWatchReport, error),
) int {
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetEscapeHTML(false)
	for ctx.Err() == nil {
		if consented != nil && !consented() {
			return constants.ExitOK
		}
		report, err := pass(ctx)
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

func (app *App) foregroundReloginWatchPass(ctx context.Context, nextCodex *int) (reloginWatchReport, error) {
	supported := app.automaticReloginSupported()
	if supported {
		cfg, _, err := config.Load(app.ConfigPath)
		if err != nil {
			return reloginWatchReport{}, errInvalidConfig(app.ConfigPath, err)
		}
		app.Config = cfg
	}
	held, err := app.acquireNamedLock(reloginWatchLock, reloginWatchBusy)
	if supported && exitOf(err) == constants.ExitLockBusy {
		status := constants.ReloginWatchRetryLater
		if app.Config.AutomaticLoginMaintenance != nil && *app.Config.AutomaticLoginMaintenance {
			status = constants.ReloginWatchAutomatic
		}
		return app.checkReloginWatchMode(ctx, nextCodex, nil, status)
	}
	if err != nil {
		return reloginWatchReport{}, err
	}
	defer held.Release()
	return app.checkReloginWatchMode(ctx, nextCodex, nil, "")
}

func (app *App) checkReloginWatchMode(ctx context.Context, nextCodex *int, consented func() bool, reportedCodexStatus string) (reloginWatchReport, error) {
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
	var claudePending map[string]string
	if len(claudeAccounts) != 0 {
		if retries, err := app.readWatchRetries(ctx, reloginWatchBrowserFile); err == nil {
			claudePending = retries.ClaudeBrowserTarget
		}
	}
	for _, acc := range claudeAccounts {
		credential := claudeStates[toolAccount{acc.Tool, acc.Name}]
		row := watchClaudeSnapshot(acc.Name, credential)
		if target := claudePending[acc.Name]; target != "" && app.claudeBrowserApprovalPending(ctx, acc.Name, target) {
			row.Status = constants.ReloginWatchReloginNeeded
			row.ManagedRenewalStatus = constants.ReloginWatchReloginNeeded
		}
		report.Accounts = append(report.Accounts, row)
	}
	if reportedCodexStatus != "" {
		var retries, browser codexWatchRetries
		if reportedCodexStatus == constants.ReloginWatchAutomatic && len(codexAccounts) != 0 {
			var err error
			retries, err = app.readCodexWatchRetries(ctx)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				reportedCodexStatus = constants.ReloginWatchUnavailable
			} else {
				browser, err = app.readWatchRetries(ctx, reloginWatchBrowserFile)
				if err != nil && !errors.Is(err, os.ErrNotExist) {
					reportedCodexStatus = constants.ReloginWatchUnavailable
				}
			}
		}
		for _, name := range codexAccounts {
			status := reportedCodexStatus
			if target := browser.BrowserTarget[name]; target != "" && app.codexBrowserApprovalPending(ctx, name, target) {
				status = constants.ReloginWatchReloginNeeded
			} else if retries.waiting(name, now) {
				status = constants.ReloginWatchRetryLater
			}
			report.Accounts = append(report.Accounts, runningCodexWatchRow(name, status))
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

	refresh := func(ctx context.Context, name string, eligible func([]byte) bool, begin func(context.Context) bool) (managedCodexReloginReport, error) {
		return app.refreshManagedCodexForWatch(ctx, name, eligible, begin, consented)
	}
	for offset := range codexAccounts {
		i := (start + offset) % len(codexAccounts)
		name := codexAccounts[i]
		if codexCtx.Err() != nil || time.Until(deadline) < managedCodexIdleRefreshTimeout {
			codexRows[i] = runningCodexWatchRow(name, constants.ReloginWatchRetryLater)
			continue
		}
		codexRows[i] = app.watchCodex(codexCtx, name, refresh)
		*nextCodex = (i + 1) % len(codexAccounts)
	}
	report.Accounts = append(report.Accounts, codexRows...)
	// After the renewals, so a copy gets a login renewed in this pass.
	app.replaceCodexAppLogins(ctx, consented)
	app.replaceCodexRunCopies(ctx, consented)
	return report, nil
}

func watchClaudeSnapshot(name string, credential credentialState) reloginWatchRow {
	row := reloginWatchRow{
		Tool: constants.ToolClaude, Account: name, Status: constants.ReloginWatchUnavailable,
		SnapshotCredential: cmp.Or(string(credential.State), constants.ReloginDueUnknown),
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

func (app *App) refreshManagedCodexForWatch(ctx context.Context, name string, eligible func([]byte) bool, begin func(context.Context) bool, consented func() bool) (managedCodexReloginReport, error) {
	if consented != nil && !consented() {
		return managedCodexReloginReport{}, errManagedCodexRefreshNotDue
	}
	store, held, err := app.lockPreparedCodexStore(ctx, name)
	if err != nil {
		if exitOf(err) == constants.ExitLockBusy {
			return managedCodexReloginReport{}, errReloginWatchPending
		}
		return managedCodexReloginReport{}, err
	}
	defer held.Close()
	defer store.close()
	if consented != nil {
		hasConsent := consented
		consented = func() bool { return hasConsent() && store.check(ctx) == nil }
	}
	// A server that ended without cleanup, as after a crash or a restart of the
	// Mac, left its reference. Remove it as a launch does, only when the server
	// is confirmed gone.
	leases, fence, err := app.acquireCodexSharedCredentialLocksChecked(ctx, name, func(fence *codexStoreFence) error {
		return ensureCodexTUIStopped(ctx, fence)
	})
	if err != nil {
		if exitOf(err) == constants.ExitLockBusy && app.hasRunningCodexReference(name) {
			return app.refreshRunningManagedCodexRoute(ctx, name, runningManagedCodexOptions{eligible: eligible, consented: consented, begin: begin, store: store})
		}
		return managedCodexReloginReport{}, err
	}
	fence.close()
	for _, lease := range leases {
		defer lease.Close()
	}
	var qualifying [sha256.Size]byte
	var qualified bool
	qualify := func(live []byte) bool {
		qualified = eligible(live)
		if qualified {
			qualifying = sha256.Sum256(live)
		}
		return qualified
	}
	reserved := false
	reserveOnce := func(ctx context.Context) bool {
		if !reserved {
			reserved = begin(ctx)
		}
		return reserved
	}
	report, err := app.refreshIdleManagedCodex(ctx, name, append(leases, held), store, qualify, consented, reserveOnce)
	if !errors.Is(err, errManagedCodexBrowserNeeded) || consented == nil || ctx.Err() != nil || !consented() {
		return report, err
	}
	return app.watchCodexBrowserRelogin(ctx, name, store, consented, codex.VerifyBrowserLogin, func(live []byte) bool {
		return qualified && qualifying == sha256.Sum256(live)
	}, func(ctx context.Context) bool {
		return store.check(ctx) == nil && reserveOnce(ctx)
	})
}

func (app *App) watchCodexBrowserRelogin(ctx context.Context, name string, store preparedCodexStore, consented func() bool,
	run codexBrowserVerification, stillDue func([]byte) bool, begin func(context.Context) bool,
) (managedCodexReloginReport, error) {
	profile := app.reloginChromeProfile(constants.ToolCodex, name)
	profileCurrent := func(ctx context.Context) bool {
		return ctx.Err() == nil && consented != nil && consented() &&
			profile != nil && profile.Dedicated && app.reloginProfileStillSelected(profile) &&
			app.allowsBackgroundRelogin(profile.dedicatedID)
	}
	if !profileCurrent(ctx) {
		return managedCodexReloginReport{}, errScheduledBrowserApproval
	}
	return app.applyManagedCodexLogin(ctx, name, nil, func(observed preservationObservation, capture []byte) (managedBrowserCredential, error) {
		authorize := func(ctx context.Context) bool {
			return profileCurrent(ctx) && (store.backend == nil ||
				app.checkPendingCodexReloginForWatch(ctx, store, observed.source, observed.live.Data, capture) == nil)
		}
		if !authorize(ctx) {
			return managedBrowserCredential{}, errScheduledBrowserApproval
		}
		if stillDue == nil || !stillDue(observed.live.Data) {
			return managedBrowserCredential{}, errManagedCodexRefreshNotDue
		}
		target := codexWatchBrowserTarget(profile, observed.live.Data)
		if reservations, err := app.readWatchRetries(ctx, reloginWatchBrowserFile); err == nil && reservations.BrowserTarget[name] == target {
			return managedBrowserCredential{}, errScheduledBrowserApproval
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			return managedBrowserCredential{}, err
		}
		reserve := func(ctx context.Context) error {
			if !authorize(ctx) {
				return errScheduledBrowserApproval
			}
			switch app.reserveWatchBrowser(ctx, constants.ToolCodex, name, target) {
			case "":
				return nil
			case constants.ReloginWatchReloginNeeded:
				return errScheduledBrowserApproval
			case constants.ReloginWatchRetryLater:
				return errReloginWatchPending
			default:
				return os.ErrInvalid
			}
		}
		if begin == nil || !begin(ctx) {
			return managedBrowserCredential{}, errReloginWatchPending
		}
		staged, err := app.codexBrowserRelogin(ctx, name, constants.ToolCodex, run,
			codexBrowserLoginOptions{stage: true, scheduled: &scheduledBrowserRelogin{authorize: authorize, reserve: reserve, release: func(ctx context.Context) bool {
				return app.releaseWatchBrowser(ctx, constants.ToolCodex, name, target)
			}}})
		if exitOf(err) == constants.ExitLockBusy {
			return managedBrowserCredential{}, errReloginWatchPending
		}
		if err != nil {
			return managedBrowserCredential{}, err
		}
		profileCurrent := staged.authorize
		staged.authorize = func(ctx context.Context) bool {
			return authorize(ctx) && (profileCurrent == nil || profileCurrent(ctx))
		}
		return staged, nil
	})
}

func codexWatchBrowserTarget(profile *reloginChromeProfile, live []byte) string {
	digest := sha256.New()
	_, _ = digest.Write([]byte(profile.dedicatedID))
	_, _ = digest.Write(live)
	return hex.EncodeToString(digest.Sum(nil))
}

func (app *App) codexBrowserApprovalPending(ctx context.Context, name, target string) bool {
	profile := app.reloginChromeProfile(constants.ToolCodex, name)
	if profile == nil || !profile.Dedicated || profile.DirectoryStatus != constants.ReloginChromeDirectoryPresent || !app.reloginProfileStillSelected(profile) {
		return false
	}
	_, spec, err := app.codexSharedStoreOrigin(ctx, name)
	if err != nil {
		return false
	}
	var source quotaSourceFile
	live, err := source.read(ctx, spec.Target, true)
	return err == nil && source.current(ctx) && codexWatchBrowserTarget(profile, live) == target
}

func (app *App) checkPendingCodexReloginForWatch(ctx context.Context, store preparedCodexStore, original *quotaSourceFile, live, capture []byte) error {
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

func (app *App) pendingBrowserAccounts(ctx context.Context, tool, onlyAccount string) []string {
	reservations, err := app.readWatchRetries(ctx, reloginWatchBrowserFile)
	if err != nil {
		return nil
	}
	targets, pending := reservations.BrowserTarget, app.codexBrowserApprovalPending
	if tool == constants.ToolClaude {
		targets, pending = reservations.ClaudeBrowserTarget, app.claudeBrowserApprovalPending
	}
	if onlyAccount != "" {
		if target, ok := targets[onlyAccount]; ok && pending(ctx, onlyAccount, target) {
			return []string{onlyAccount}
		}
		return nil
	}
	var accounts []string
	for name, target := range targets {
		if pending(ctx, name, target) {
			accounts = append(accounts, name)
		}
	}
	slices.Sort(accounts)
	return accounts
}

func runningCodexWatchRow(name, status string) reloginWatchRow {
	return reloginWatchRow{Tool: constants.ToolCodex, Account: name, Scope: constants.ReloginScopeSharedRun, Status: status}
}

func (app *App) watchCodex(ctx context.Context, name string, refresh watchedCodexRefresh) reloginWatchRow {
	row := runningCodexWatchRow(name, constants.ReloginWatchUnavailable)
	// A login that is not due needs nothing, whatever would keep it from being
	// renewed now.
	if (codex.Codex{}).ManagedLoginRefreshStart(app.readCodexSharedRunLogin(ctx, name)).After(app.Now()) {
		row.Status = constants.ReloginWatchNotDue
		return row
	}
	var deferred string
	eligible := func(live []byte) bool {
		now := app.Now()
		due := (codex.Codex{}).ManagedLoginRefreshStart(live)
		switch {
		case due.IsZero():
			row.blocked = constants.ReloginAutomaticStoreUnverified
			return false
		case due.After(now):
			row.Status = constants.ReloginWatchNotDue
			return false
		}
		deferred = app.codexWatchRetryStatus(ctx, name, now)
		return deferred == ""
	}
	_, err := refresh(ctx, name, eligible, func(ctx context.Context) bool {
		deferred = app.updateCodexWatchRetries(ctx, name, true)
		return deferred == ""
	})
	var refused *cmdError
	switch {
	case deferred != "":
		row.Status = deferred
		if deferred == constants.ReloginWatchUnavailable {
			row.blocked = constants.ReloginAutomaticRetryRecordUnusable
		}
	case err == nil:
		row.Status = constants.ReloginWatchRefreshed
	case errors.Is(err, errScheduledBrowserApproval):
		row.Status = constants.ReloginWatchReloginNeeded
	case errors.Is(err, errManagedCodexRefreshNotDue):
		return row
	case errors.Is(err, errReloginWatchPending):
		row.Status = constants.ReloginWatchRetryLater
		return row
	case errors.As(err, &refused) && refused.reason == constants.ReloginReasonManagedRefreshUnconfirmed:
		row.Status = constants.ReloginWatchRefreshUnconfirmed
	default:
		row.Status, row.blocked = constants.ReloginWatchUnavailable, codexRenewalBlocked(err)
	}
	if row.Status == constants.ReloginWatchUnavailable && ctx.Err() != nil {
		// The pass ran out of time, which says nothing about the store.
		row.Status, row.blocked = constants.ReloginWatchRetryLater, ""
	}
	return row
}

func (report reloginWatchReport) print(opts commonOpts) {
	reportf("Login check at %s", localMinute(report.CheckedAt))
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
			deadline = localMinute(row.SnapshotReloginBy)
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
	case constants.ReloginWatchNotCovered:
		return l10n.Sprintf("Not covered")
	default:
		return l10n.Sprintf("Unknown")
	}
}
