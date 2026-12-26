package cmd

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/paths"
)

const (
	claudeWatchCursor          = "claude-renewal-cursor"
	automaticCheckRecordBudget = 5 * time.Second
)

func runScheduledClaudeReloginWatch(ctx context.Context, app *App, ticks <-chan time.Time,
	maintenanceAllowed func(context.Context) bool, consented func(context.Context, string) bool,
) int {
	return runReloginWatchLoop(ctx, commonOpts{Format: formatJSON}, ticks, nil, func(ctx context.Context) (reloginWatchReport, error) {
		return app.scheduledClaudeWatchPass(ctx, maintenanceAllowed, consented)
	})
}

// maintenanceAllowed must verify the worker binding and Claude-wide consent.
// Account consent is checked separately at dispatch and before Claude Code starts.
func (app *App) scheduledClaudeWatchPass(ctx context.Context,
	maintenanceAllowed func(context.Context) bool, consented func(context.Context, string) bool,
) (reloginWatchReport, error) {
	return app.scheduledClaudeAccountPass(ctx, maintenanceAllowed, func(ctx context.Context, pinned *App, configured paths.Paths,
		acc account.Account, allowed func(context.Context) bool,
	) reloginWatchRow {
		return pinned.watchManagedClaude(ctx, configured, acc, app.Now(), func(ctx context.Context, name string) bool {
			return allowed(ctx) && consented != nil && consented(ctx, name)
		})
	})
}

// scheduledClaudeBrowserPass is the production pass. No account-scoped
// consent exists yet, so it starts no managed renewal.
func scheduledClaudeBrowserPass(ctx context.Context, app *App, allowed func() bool) error {
	return scheduledClaudeBrowserPassWithConsent(ctx, app, allowed, nil)
}

// scheduledClaudeBrowserPassWithConsent tries a managed renewal before the
// browser route only when accountConsented names the account.
func scheduledClaudeBrowserPassWithConsent(ctx context.Context, app *App, allowed func() bool,
	accountConsented func(context.Context, string) bool,
) error {
	var checks []automaticAccountCheck
	report, err := app.scheduledClaudeAccountPass(ctx, func(context.Context) bool { return allowed() },
		func(ctx context.Context, pinned *App, configured paths.Paths, acc account.Account, allowed func(context.Context) bool) reloginWatchRow {
			row, observed := pinned.claudeBrowserPassAccount(ctx, configured, acc, allowed, accountConsented)
			checks = append(checks, claudeAutomaticCheck(acc.Name, row.ManagedRenewalStatus, observed, app.Now()))
			return row
		})
	if err == nil {
		registered := make([]string, len(report.Accounts))
		for i, row := range report.Accounts {
			registered[i] = row.Account
		}
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			// A pass that used up its time still records why; a stopped job records nothing.
			record, cancel := context.WithTimeout(context.WithoutCancel(ctx), automaticCheckRecordBudget)
			defer cancel()
			ctx = record
		}
		app.recordAutomaticChecks(ctx, constants.ToolClaude, registered, checks)
	}
	return err
}

// claudePassObservation is what one account's scheduled pass observed of its
// selected login, beside the watch status.
type claudePassObservation struct {
	expires  time.Time // the login deadline, zero when none was observed
	rejected bool      // a recorded provider rejection still bound to the login
	// profileNotReady: the account has no initialized dedicated Chrome
	// profile, so a due login waits for --setup-browser.
	profileNotReady bool
	// signedOutUnverified: the official status reported the login signed
	// out without the evidence that records a rejection.
	signedOutUnverified bool
	// referenceStale: the user settings still name another generation than
	// the selected one (claudeReferenceStale).
	referenceStale bool
	// failure is why the check failed, "" when it did not or kae cannot tell.
	failure constants.ReloginAutomaticCheckReason
	// loginRead: the pass read the login, which can have no deadline, or its sign-out.
	loginRead bool
}

// claudeAutomaticCheck is the recorded result of one account's scheduled
// pass.
func claudeAutomaticCheck(name, status string, observed claudePassObservation, now time.Time) automaticAccountCheck {
	expires := observed.expires
	check := automaticAccountCheck{
		Account: name, CheckedAt: now.UTC(),
		Result:    constants.ReloginAutomaticCheckResult(cmp.Or(status, constants.ReloginWatchUnavailable)),
		loginRead: observed.loginRead,
		failure:   observed.failure,
	}
	if check.Result == constants.ReloginWatchNotCovered {
		check.Reason = constants.ReloginAutomaticManagedLoginMissing
		return check
	}
	if check.Result == constants.ReloginWatchUnavailable {
		check.Reason = observed.failure
		switch {
		case observed.signedOutUnverified:
			check.Reason = constants.ReloginAutomaticSignedOutUnverified
		case observed.referenceStale:
			check.Reason = constants.ReloginAutomaticReferenceStale
		}
		return check
	}
	// A rejected login the same pass renewed in the browser is fixed: the
	// check reports the renewal, not the rejection.
	if observed.rejected && check.Result != constants.ReloginWatchRefreshed && check.Result != constants.ReloginWatchRefreshUnconfirmed {
		check.Reason = constants.ReloginAutomaticLoginRejected
		return check
	}
	// Beside open conversations the pass ends in retry_later, not unavailable.
	if observed.signedOutUnverified {
		check.Reason = constants.ReloginAutomaticSignedOutUnverified
		return check
	}
	// Ordinary terminals read the generation the settings name, whose
	// deadline the pass did not read; the selected one's would mislead.
	if observed.referenceStale {
		check.Reason = constants.ReloginAutomaticReferenceStale
		return check
	}
	if check.Result == constants.ReloginWatchRetryLater {
		check.Reason = observed.failure
	}
	if !expires.IsZero() {
		check.LoginExpiresAt = expires.UTC()
		// A due login the pass left alone waits for a profile only when the
		// profile is what is missing, not when background relogin is off.
		if check.Result == constants.ReloginWatchNotDue && !expires.After(now.Add(reloginLeadTime)) && observed.profileNotReady {
			check.Reason = constants.ReloginAutomaticBrowserProfileNotReady
		}
	}
	return check
}

// claudeBrowserPassAccount runs one account's scheduled browser pass and
// returns its row with what it observed of the login.
func (app *App) claudeBrowserPassAccount(ctx context.Context, configured paths.Paths, acc account.Account,
	allowed func(context.Context) bool, accountConsented func(context.Context, string) bool,
) (reloginWatchRow, claudePassObservation) {
	if app.claudeOrdinaryObservationConsented() {
		app.observeOrdinaryClaudeDeadline(ctx, configured.DataDir, acc, func(ctx context.Context) bool {
			return allowed(ctx) && app.claudeOrdinaryObservationConsented()
		})
	}
	if refreshed, done := app.claudeBrowserPassRenewal(ctx, configured, acc, allowed, accountConsented); done {
		return refreshed, claudePassObservation{}
	}
	row := watchClaudeSnapshot(acc.Name, credentialState{})
	row.Scope = constants.ReloginScopeSharedRun
	loginKeychain := sync.OnceValue(func() string {
		login, err := app.ordinaryClaudeLoginUser(ordinaryLoginUID, user.LookupId)
		if err != nil {
			return ""
		}
		return ordinaryLoginKeychainPath(login)
	})
	schedule := &claudeBrowserSchedule{
		configuredData: configured.DataDir,
		capture:        acc,
		allowed: func(ctx context.Context) bool {
			return allowed(ctx) && app.checkClaudeConfiguredData(configured.DataDir) == nil
		},
		observe: claude.ObserveNativeConfigLoginDeadline,
		deadline: func(ctx context.Context, binary string, env adapter.Env, home string) (claude.LoginDeadline, error) {
			return claude.NativeConfigLoginDeadline(ctx, binary, env, home, loginKeychain())
		},
		revision: func(ctx context.Context, env adapter.Env, home string) (keychain.LoginItemRevision, error) {
			return claude.NativeConfigStoreRevision(ctx, env, home, loginKeychain())
		},
	}
	stage := func(ctx context.Context, binary string, env adapter.Env, home string, open func(context.Context, string) error) (claude.BrowserLoginIdentity, func(context.Context) error, error) {
		return claude.StageNativeConfigLoginForRenewal(ctx, binary, env, home, loginKeychain(), open)
	}
	err := app.reloginManagedClaudeWithSchedule(ctx, acc.Name, stage, false, schedule)
	row.ManagedRenewalStatus = claudeScheduledBrowserStatus(err)
	return row, app.claudePassObserved(ctx, acc.Name, schedule, row.ManagedRenewalStatus)
}

// claudePassObserved is what a pass that ended with status observed of name's login.
func (app *App) claudePassObserved(ctx context.Context, name string, schedule *claudeBrowserSchedule, status string) claudePassObservation {
	observed := claudePassObservation{
		expires: schedule.observed.latest, rejected: schedule.observed.rejected,
		signedOutUnverified: schedule.observed.signedOutUnverified,
		// Read after the re-login, whose re-render may have moved the settings.
		referenceStale: app.claudeReferenceStale(name),
		failure:        schedule.failure,
		loginRead:      schedule.observed.current != nil || schedule.observed.signedOutUnverified,
	}
	// A sign-out that kae could not confirm is no failure: its reason has the next step.
	if status == constants.ReloginWatchUnavailable && observed.failure == "" && !observed.signedOutUnverified {
		switch {
		case observed.loginRead:
			// Also when the pass ran out of time: what remained was the renewal.
			observed.failure = constants.ReloginAutomaticRenewalFailed
		case ctx.Err() != nil:
			observed.failure = constants.ReloginAutomaticCheckTimedOut
		default:
			observed.failure = constants.ReloginAutomaticStoreUnverified
		}
	}
	if status == constants.ReloginWatchNotDue && !observed.expires.IsZero() &&
		!observed.expires.After(app.Now().Add(reloginLeadTime)) {
		observed.profileNotReady = !app.dedicatedChromeProfileReady(ctx, constants.ToolClaude, name)
	}
	return observed
}

// claudeBrowserPassRenewal tries a managed renewal before the browser route
// when accountConsented names acc. done reports a row that ends the pass.
func (app *App) claudeBrowserPassRenewal(ctx context.Context, configured paths.Paths, acc account.Account,
	allowed func(context.Context) bool, accountConsented func(context.Context, string) bool,
) (row reloginWatchRow, done bool) {
	stores := app.claudeRenewal
	if accountConsented == nil || stores == nil || stores.namespaceVerified == nil || stores.replacementIdentityVerified == nil {
		return reloginWatchRow{}, false
	}
	row = app.watchManagedClaude(ctx, configured, acc, app.Now(), func(ctx context.Context, name string) bool {
		return allowed(ctx) && accountConsented(ctx, name)
	})
	switch row.ManagedRenewalStatus {
	case constants.ReloginWatchNotDue, constants.ReloginWatchUnavailable:
		// A subscription deadline can still need a fresh browser login.
		return reloginWatchRow{}, false
	}
	return row, true
}

func (app *App) scheduledClaudeAccountPass(ctx context.Context, maintenanceAllowed func(context.Context) bool,
	watch func(context.Context, *App, paths.Paths, account.Account, func(context.Context) bool) reloginWatchRow,
) (reloginWatchReport, error) {
	ctx, cancel := context.WithTimeout(ctx, claudeRenewalBudget)
	defer cancel()
	configured := app.Paths
	allowed := func(ctx context.Context) bool {
		return ctx.Err() == nil && maintenanceAllowed != nil && maintenanceAllowed(ctx) && ctx.Err() == nil
	}
	var pinned *App
	if allowed(ctx) {
		var err error
		pinned, err = app.withCanonicalClaudeData(ctx)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return reloginWatchReport{}, errf(constants.ExitUnsafeRefused, "cannot verify the selected Claude login directory")
		}
	}
	inventory := app
	if pinned != nil {
		pinned.claudeRevisionBudget = claudeScheduledRevisionBudget
		inventory = pinned
	}
	captured, err := inventory.reloginDueAccounts(ctx, true, constants.ToolClaude)
	if err != nil {
		return reloginWatchReport{}, err
	}
	now := app.Now()
	report := reloginWatchReport{
		SchemaVersion: constants.SchemaVersion,
		CheckedAt:     now.UTC(),
		Accounts:      make([]reloginWatchRow, len(captured)),
	}
	for i, acc := range captured {
		report.Accounts[i] = watchClaudeSnapshot(acc.Name, credentialState{})
	}
	if len(captured) == 0 || pinned == nil || !allowed(ctx) {
		return report, nil
	}
	i, err := pinned.reserveClaudeWatchTurn(ctx, configured.DataDir, captured, allowed)
	if errors.Is(err, lock.ErrBusy) {
		return reloginWatchReport{}, errf(constants.ExitLockBusy, reloginWatchBusy)
	}
	if err != nil {
		return reloginWatchReport{}, errf(constants.ExitUnsafeRefused, "cannot verify the Claude renewal cursor")
	}
	report.Accounts[i] = watch(ctx, pinned, configured, captured[i], allowed)
	return report, nil
}

func (app *App) reserveClaudeWatchTurn(ctx context.Context, configured string, captured []account.Account, allowed func(context.Context) bool) (int, error) {
	dir := app.Paths.DataDir
	lease := quotaSourceFile{root: app.claudeNativeData}
	f, err := lease.open(ctx, lock.Path(dir, claudeWatchCursor), true, nil, true)
	if err != nil {
		return 0, err
	}
	held, err := lock.AcquireFile(f)
	if err != nil {
		return 0, err
	}
	defer held.Close()
	cursor := quotaSourceFile{root: app.claudeNativeData}
	raw, err := cursor.readInParent(ctx, filepath.Join(dir, claudeWatchCursor), true, &lease.dir)
	missing := errors.Is(err, fs.ErrNotExist)
	last := string(raw)
	if !missing && (err != nil || !config.ValidFileName(last)) {
		return 0, quotaSourceUnsafe
	}
	// The inventory is sorted by name. Start after the saved name even when
	// that account has disappeared, wrapping when there is no successor.
	i := sort.Search(len(captured), func(i int) bool { return captured[i].Name > last })
	if i == len(captured) {
		i = 0
	}
	if err := syncCodexWatchRetryAncestors(dir, unix.Lstat); err != nil {
		return 0, err
	}
	fd, _, err := cursor.openParent(ctx, cursor.path)
	if err != nil {
		return 0, err
	}
	parent := os.NewFile(uintptr(fd), dir)
	defer parent.Close()
	verify := func() error {
		if !allowed(ctx) || app.checkClaudeConfiguredData(configured) != nil || !lease.current(ctx) || !cursor.current(ctx) {
			return quotaSourceUnsafe
		}
		return nil
	}
	if err := verify(); err != nil {
		return 0, err
	}
	if last != captured[i].Name {
		if err := publishClaudePrivateFile(ctx, parent, claudeWatchCursor, captured[i].Name, verify); err != nil {
			return 0, err
		}
	}
	if err := parent.Sync(); err != nil {
		return 0, err
	}
	if !lease.current(ctx) || !allowed(ctx) || app.checkClaudeConfiguredData(configured) != nil {
		return 0, quotaSourceBindingChanged
	}
	return i, nil
}

func (app *App) watchManagedClaude(ctx context.Context, configured paths.Paths, acc account.Account, now time.Time,
	consented func(context.Context, string) bool,
) reloginWatchRow {
	row := watchClaudeSnapshot(acc.Name, credentialState{})
	row.Scope = constants.ReloginScopeSharedRun
	row.ManagedRenewalStatus = constants.ReloginWatchUnavailable
	authorize := func(ctx context.Context) bool {
		return ctx.Err() == nil && consented != nil && consented(ctx, acc.Name) && ctx.Err() == nil
	}
	outcome, err := app.renewManagedClaude(ctx, configured, acc, false, authorize, func(raw []byte) {
		row = watchClaudeSnapshot(acc.Name, credentialStateAt(freshnessOf(constants.ToolClaude, raw), now))
		row.Scope = constants.ReloginScopeSharedRun
	})
	var refused *cmdError
	switch {
	case err == nil:
		row.ManagedRenewalStatus, row.ManagedRenewalRejected = outcome.Status, outcome.Rejected
	case errors.As(err, &refused) && refused.reason == constants.ReloginReasonManagedRefreshUnconfirmed:
		row.ManagedRenewalStatus = constants.ReloginWatchRefreshUnconfirmed
	case exitOf(err) == constants.ExitLockBusy || errors.Is(ctx.Err(), context.DeadlineExceeded):
		row.ManagedRenewalStatus = constants.ReloginWatchRetryLater
	default:
		row.ManagedRenewalStatus = constants.ReloginWatchUnavailable
	}
	return row
}
