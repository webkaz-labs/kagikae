package cmd

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

const (
	claudeBrowserLoginLock = "claude-browser-login"
	claudeBrowserLoginBusy = "another Claude browser verification is in progress"
)

type claudeNativeLoginStage func(context.Context, string, adapter.Env, string, func(context.Context, string) error) (claudeadapter.BrowserLoginIdentity, func(context.Context) error, error)

type managedClaudeReloginReport struct {
	SchemaVersion int                     `json:"schema_version"`
	Tool          string                  `json:"tool"`
	Account       string                  `json:"account"`
	Scope         string                  `json:"scope"`
	Status        string                  `json:"status"`
	Rejected      *claudeRenewalRejection `json:"managed_renewal_rejected,omitempty"`
}

// managedClaudeSelectionReport is the report of an applied relogin.
// LoginReplacedInPlace says that the login went into the signed-out store already
// selected, instead of a new one. UserSettingsReferenceWritten and BackupID say that it also
// pointed the real user settings at that login and which switch backup holds
// what they named before (pointAbsentClaudeUserSettings).
type managedClaudeSelectionReport struct {
	managedClaudeReloginReport
	LoginReplacedInPlace         bool   `json:"login_replaced_in_place,omitempty"`
	UserSettingsReferenceWritten bool   `json:"user_settings_reference_written,omitempty"`
	BackupID                     string `json:"backup_id,omitempty"`
}

func runNamedClaudeRelogin(ctx context.Context, app *App, opts commonOpts, name, scope string, stage claudeNativeLoginStage) int {
	scope, err := app.namedClaudeReloginScope(ctx, name, scope)
	if err != nil {
		return finish(opts, err)
	}
	if scope != constants.ReloginScopeSharedRun {
		return runReloginFor(ctx, app, opts, constants.ToolClaude, name, scope)
	}
	if err := app.requireConfig(); err != nil {
		return finish(opts, err)
	}
	// The managed login is the account's, not a bound directory's: the
	// isolation values a directory's mise fragment exported are not this
	// login's overrides, and the user settings it may point are the real
	// home's (applyGlobalScope).
	app.applyGlobalScope()
	ctx = browserHandoffContext(ctx, opts.Format)
	inPlace, err := app.reloginManagedClaude(ctx, name, stage, app.allowsManagedChromeEnrollment(opts))
	if err != nil {
		return finish(opts, err)
	}
	backupID := app.pointAbsentClaudeUserSettings(ctx, opts, name)
	if opts.Format == formatJSON {
		return encodeJSON(managedClaudeSelectionReport{
			managedClaudeReloginReport: managedClaudeReloginReport{
				SchemaVersion: constants.SchemaVersion, Tool: constants.ToolClaude, Account: name,
				Scope: constants.ReloginScopeSharedRun, Status: constants.ReloginStatusApplied,
			},
			LoginReplacedInPlace:         inPlace,
			UserSettingsReferenceWritten: backupID != "", BackupID: backupID,
		})
	}
	// kae cannot see every open conversation, so it says what each kind of relogin
	// means for one whether or not it saw any.
	if inPlace {
		reportf("Renewed the signed-out Claude shared-config login of claude/%s.", name)
		reportf("Open Claude conversations that use it continue: wait about a minute, then send your next message. If one still says its login expired, close it and start it again.")
	} else {
		reportf("Selected the new Claude shared-config login for claude/%s.", name)
		reportf("Claude conversations already open from kae run keep their previous login; the next one you start uses the new login. If an open one says its login expired, close it and start it again.")
	}
	reportf("If signed out in a pinned directory, close that conversation. In a fresh terminal in the original directory, check the active pin, account and original CLAUDE_CONFIG_DIR before running claude --resume.")
	if backupID != "" {
		reportf("Ordinary Claude terminals now use the managed login of claude/%s (backup %s).", name, backupID)
	}
	return constants.ExitOK
}

// pointAbsentClaudeUserSettings points the real Claude user settings at the
// managed login a re-login of kae's current Claude account has just selected,
// while they have no credential directory entry yet, and returns the switch's
// backup ID, "" when it wrote nothing (docs/CLI.md § Named Claude relogin). It
// runs the switch kae use claude <account> runs, so the Claude tool lock, the
// account's shared leases, the backup, the refusal of a value kae did not
// write, the real-home record and the restore on failure are that switch's; the
// conditions are checked again under that lock (absentClaudeUserSettings). An
// entry that exists, the empty value a restore writes included, another
// account and a global isolated selection, under which ordinary terminals do
// not read the real home, are left alone. A switch that fails is a warning,
// which leaves the re-login's exit code as it is.
//
// It skips what runSwitch adds to buildSwitch: the check of open conversations
// (checkClaudeAccountChoice), the teardown of a global isolation (there is none here), the resident
// reconcile (Claude holds none) and the login-mismatch notice (the account
// does not change). It also skips the owner check of the login just approved.
func (app *App) pointAbsentClaudeUserSettings(ctx context.Context, opts commonOpts, name string) string {
	if app.absentClaudeUserSettings(name) != nil {
		return ""
	}
	// A settings file the writer refuses (a link, another hard link, another
	// owner) stops kae use the same way, so its reason is the remedy. The
	// directory only fills the value the check encodes.
	if _, err := app.planClaudeUserSettingsWrite(app.Paths.ClaudeSharedRunDir(name)); err != nil {
		warnf("the new managed login of claude/%s is selected, but ordinary Claude terminals do not use it yet: %v", name, err)
		return ""
	}
	opts.DryRun = false
	ctx = withClaudeOwnerUnchecked(withSwitchPrecondition(ctx, func() error { return app.absentClaudeUserSettings(name) }))
	report, err := buildSwitch(ctx, app, opts, constants.ToolClaude, name)
	switch {
	case errors.Is(err, errSwitchPreconditionChanged):
		return ""
	case err != nil:
		warnf("the new managed login of claude/%s is selected, but ordinary Claude terminals do not use it yet: %v; to point them at it, run: %s",
			name, err, claudeManagedUseCommand(name))
		return ""
	}
	return report.BackupID
}

// absentClaudeUserSettings is nil while a re-login of name may point the real
// user settings at its managed login: name is kae's current Claude account,
// Claude has no global isolated selection and the settings have no credential
// directory entry. Settings kae cannot read count as having one.
func (app *App) absentClaudeUserSettings(name string) error {
	st, err := app.loadState()
	if err != nil || st.Active[constants.ToolClaude] != name || st.Synced[constants.ToolClaude] != "" {
		return errSwitchPreconditionChanged
	}
	if ref, err := app.readClaudeUserSettingsRef(); err != nil || ref.Present {
		return errSwitchPreconditionChanged
	}
	return nil
}

func (app *App) namedClaudeReloginScope(ctx context.Context, name, requested string) (string, error) {
	if requested != "" {
		return requested, nil
	}
	if err := app.requireConfig(); err != nil {
		return "", err
	}
	scopes, forced, err := app.namedClaudeReloginScopes(ctx)
	if err != nil {
		return "", err
	}
	if forced {
		return scopes[0], nil
	}
	_, selected, err := app.selectedClaudeLoginHome(name)
	if err != nil || selected == "" {
		return "", err
	}
	target, err := app.resolveReloginTargetAmong(ctx, constants.ToolClaude, name, "", scopes)
	if err != nil {
		return "", err
	}
	if target.scope != constants.ReloginScopeSharedRun || target.lock != claudeSharedRunLockName(name) {
		return "", errf(constants.ExitUnsafeRefused, "the managed Claude login or its selection changed; no login was applied").
			withReason(constants.ReloginReasonUnavailable)
	}
	return target.scope, nil
}

// namedClaudeReloginScopes are the scopes a named Claude relogin without
// --scope chooses among, for the apply and its preview alike. forced means
// the relogin takes the one scope returned without resolving a target among
// them. Wherever claudeNamedReloginSelectsManaged says so, in a bound
// directory as well, it renews the account's managed login, which every
// Claude using the account reads, and enrolls the first one (docs/CLI.md
// § Named Claude relogin): a bound directory's own store takes --scope
// directory. Elsewhere it keeps the inference among every scope, which picks
// the global login of the active account; a bound directory there never
// infers the global store (claudeInferredReloginScopes).
func (app *App) namedClaudeReloginScopes(ctx context.Context) (scopes []string, forced bool, err error) {
	dir, err := cwdAbs()
	if err != nil {
		return nil, false, errf(constants.ExitUnsafeRefused, "cannot confirm the original bound credential mapping").
			withReason(constants.ReloginReasonUnavailable)
	}
	unconfirmed := app.errBoundMappingUnconfirmed(dir).withReason(constants.ReloginReasonUnavailable)
	_, bound, err := readReloginBinding(ctx, dir)
	if err != nil {
		return nil, false, unconfirmed
	}
	if app.claudeNamedReloginSelectsManaged() {
		return []string{constants.ReloginScopeSharedRun}, true, nil
	}
	if bound {
		return claudeInferredReloginScopes, false, nil
	}
	return reloginScopes, false, nil
}

// claudeNamedReloginSelectsManaged reports whether the named Claude relogin
// selects the account's managed login, in a bound directory as well: wherever
// that relogin can run, and while the real user settings name a managed
// login, which the ordinary terminal then reads and whose global counterpart
// refuseUnreadClaudeGlobalLogin refuses. There a relogin that cannot run says
// why (managedClaudeReloginEnvironment) instead of naming the refused global
// login. Elsewhere the named form and the remedies kae prints (loginRoute)
// keep naming the global login.
func (app *App) claudeNamedReloginSelectsManaged() bool {
	return app.claudeManagedReloginAvailable() || app.ordinaryClaudeReadsManagedLogin()
}

// claudeManagedReloginAvailable reports whether the managed Claude relogin can
// run here (managedClaudeReloginBlocked).
func (app *App) claudeManagedReloginAvailable() bool {
	return app.managedClaudeReloginBlocked() == nil
}

// claudeManagedLoginPlatform reports whether kae can enroll a managed Claude
// login here: only on macOS, where the managed relogin verifies the browser
// login. Elsewhere no account has one, so kae use claude and a claude
// kae run -s copy the saved login, as every other tool does, instead of
// pointing at a managed login (docs/CLI.md § kae use Semantics).
func (app *App) claudeManagedLoginPlatform() bool {
	return app.assumeManagedLogins || app.Env.GOOS == "darwin"
}

// managedClaudeReloginBlocked is what stops the managed Claude relogin here:
// a platform other than macOS, or the authentication overrides and policy
// substitutions checkClaudeNativeLaunchEnvironment refuses. It reads the
// environment the relogin runs under (runNamedClaudeRelogin): the isolation
// values a bound directory's mise fragment exported are kae's own, not
// overrides of the account's managed login, and stay out of it.
func (app *App) managedClaudeReloginBlocked() error {
	if !app.claudeManagedLoginPlatform() {
		return errf(constants.ExitUnsupported, "browser login verification requires macOS")
	}
	return app.globalScopedView().checkClaudeNativeLaunchEnvironment()
}

// globalScopedView is app with applyGlobalScope applied, leaving app as it is.
func (app *App) globalScopedView() *App {
	if app.globalScope {
		return app
	}
	scoped := *app
	scoped.applyGlobalScope()
	return &scoped
}

// managedClaudeReloginEnvironment is managedClaudeReloginBlocked, saying while
// the real user settings name a managed login that no other re-login renews
// what the ordinary terminal reads.
func (app *App) managedClaudeReloginEnvironment() error {
	err := app.managedClaudeReloginBlocked()
	if err == nil || !app.ordinaryClaudeReadsManagedLogin() {
		return err
	}
	return errf(exitOf(err), "ordinary Claude terminals read the managed login, which only this re-login renews, and it cannot run here: %v", err)
}

// checkManagedClaudeRelogin checks what can stop the relogin before it begins. uncarried
// is what a foreground one will not carry over; the caller shows it. shared means the
// relogin runs beside open conversations.
func (app *App) checkManagedClaudeRelogin(ctx context.Context, name string, foreground, shared bool) (previous string, uncarried claudeReloginUncarried, err error) {
	if err := app.managedClaudeReloginEnvironment(); err != nil {
		return "", uncarried, err
	}
	lockDir := app.Paths.LocksDir()
	runtimeBusy := lock.ExistingBusy
	if shared {
		runtimeBusy = lock.ExistingWriter
	}
	if runtimeBusy(lockDir, claudeSharedRunLockName(name)) {
		return "", uncarried, errf(constants.ExitLockBusy, claudeSharedRunBusy, name)
	}
	relogin, err := app.acquireClaudeReloginLease(ctx, name, false, true)
	if err != nil {
		return "", uncarried, err
	}
	relogin.Release()
	native, err := app.acquireClaudeNativeLease(ctx, name, shared, true)
	if err != nil {
		return "", uncarried, err
	}
	native.Release()
	if foreground && lock.ExistingBusy(lockDir, claudeBrowserLoginLock) {
		return "", uncarried, errf(constants.ExitLockBusy, claudeBrowserLoginBusy)
	}
	if lock.ExistingWriter(lockDir, isolationLifecycleLockName(constants.ToolClaude)) {
		return "", uncarried, errf(constants.ExitLockBusy, "another kae process is changing %s isolated account paths; retry shortly", constants.ToolClaude)
	}
	// The login replaced is the one the account uses now, which a rename can
	// leave under an earlier name; the new one goes under the account's own.
	ownHome := app.Paths.ClaudeSharedRunDir(name)
	_, previous, err = app.selectedClaudeLoginHome(name)
	if err != nil {
		return "", uncarried, err
	}
	if _, _, err := app.claudeNativeRootLocation(ownHome); err != nil {
		return "", uncarried, err
	}
	if foreground {
		if uncarried, err = app.prepareClaudeReloginSettings(ctx, ownHome, previous, ""); err != nil {
			return "", uncarried, err
		}
	}
	if err := ctx.Err(); err != nil {
		return "", uncarried, err
	}
	return previous, uncarried, nil
}

// reloginManagedClaude is a person's relogin. inPlace reports that the login went into
// the signed-out store already selected, so what uses that store continues.
func (app *App) reloginManagedClaude(ctx context.Context, name string, stage claudeNativeLoginStage, enroll bool) (inPlace bool, err error) {
	outcome, err := app.applyManagedClaudeRelogin(ctx, name, stage, enroll, nil, true)
	return outcome.inPlace, err
}

// reloginManagedClaudeWithSchedule is the maintenance job's relogin. It needs the
// account alone, except that a signed-out login, which no conversation can use, is
// renewed beside open ones (docs/CLI.md § Automatic login maintenance).
func (app *App) reloginManagedClaudeWithSchedule(ctx context.Context, name string, stage claudeNativeLoginStage, enroll bool, scheduled *claudeBrowserSchedule) error {
	outcome, err := app.applyManagedClaudeRelogin(ctx, name, stage, enroll, scheduled, false)
	if outcome.leased || exitOf(err) != constants.ExitLockBusy {
		return err
	}
	canonical, dataErr := app.withCanonicalClaudeData(ctx)
	if dataErr != nil {
		return err
	}
	canonical.observeBusyScheduledClaudeDeadline(ctx, name, scheduled)
	if scheduled.observed.latest.After(app.Now().Add(reloginLeadTime)) {
		return claudeBrowserNotDue{}
	}
	if !scheduled.observed.rejected || !canonical.scheduledClaudeProfileCurrent(canonical.reloginChromeProfile(constants.ToolClaude, name)) {
		return err
	}
	_, err = app.applyManagedClaudeRelogin(ctx, name, stage, enroll, scheduled, true)
	return err
}

// claudeReloginOutcome is what a relogin did beside its error: leased, that it held
// the account's leases, and inPlace, that the login went into the store already selected.
type claudeReloginOutcome struct {
	leased, inPlace bool
}

// applyManagedClaudeRelogin runs one relogin. shared takes the account's leases beside
// open conversations; a scheduled relogin may then only renew a signed-out login and
// otherwise returns lock_busy.
func (app *App) applyManagedClaudeRelogin(ctx context.Context, name string, stage claudeNativeLoginStage, enroll bool, scheduled *claudeBrowserSchedule, shared bool) (outcome claudeReloginOutcome, err error) {
	if err := app.requireConfig(); err != nil {
		return outcome, err
	}
	if err := app.checkReloginPreviewAccount(ctx, constants.ToolClaude, name); err != nil {
		return outcome, err
	}
	configuredData := app.Paths.DataDir
	if scheduled != nil {
		configuredData = scheduled.configuredData
	}
	legacy := app.credStoreDir(constants.ToolClaude, name)
	app, err = app.withCanonicalClaudeData(ctx)
	if err != nil {
		return outcome, err
	}
	replaced, uncarried, err := app.checkManagedClaudeRelogin(ctx, name, scheduled == nil, shared)
	if err != nil {
		return outcome, err
	}
	// Before the Chrome profile, which needs the identity too and whose setup would
	// not supply it. A scheduled renewal has nobody to show the capture to and keeps
	// its own identity checks.
	if scheduled == nil {
		if err := app.checkClaudeIdentityRecorded(ctx, name); err != nil {
			return outcome, err
		}
	}
	lifecycle, err := app.acquireIsolationLifecycleReaders([]string{constants.ToolClaude})
	if err != nil {
		return outcome, err
	}
	defer releaseLocks(lifecycle)
	// A shared relogin runs beside open conversations: it writes a new generation, and
	// theirs keeps its login, or the signed-out item that none can use. The relogin lease
	// keeps another relogin and the writers of references to the selection away.
	acquireRuntime := app.acquireNamedLock
	if shared {
		acquireRuntime = app.acquireNamedSharedLock
	}
	runtimeLease, err := acquireRuntime(claudeSharedRunLockName(name), claudeSharedRunBusy, name)
	if err != nil {
		return outcome, err
	}
	defer runtimeLease.Release()
	reloginLease, err := app.acquireClaudeReloginLease(ctx, name, false, false)
	if err != nil {
		return outcome, err
	}
	defer reloginLease.Release()
	native, err := app.acquireClaudeNativeLease(ctx, name, shared, false)
	if err != nil {
		return outcome, err
	}
	defer native.Release()
	outcome.leased = true
	ownHome := app.Paths.ClaudeSharedRunDir(name)
	loginHome, current, err := app.selectedClaudeLoginHome(name)
	if err != nil {
		return outcome, err
	}
	if current != replaced {
		return outcome, errf(constants.ExitUnsafeRefused, "the managed Claude login or its selection changed; no login was applied").
			withReason(constants.ReloginReasonUnavailable)
	}
	// The selector the new generation is published into is the account's own;
	// after a rename it differs from the one the login replaced.
	base := claudeActivationBase{OwnSelected: replaced, Replaced: replaced}
	if loginHome != ownHome {
		if base.OwnSelected, err = app.selectedClaudeNativeHome(ownHome); err != nil {
			return outcome, err
		}
	}
	// signedOut is the selected login when nothing can use it, which the approved one
	// may then replace in place. It is also what lets a scheduled relogin run beside open
	// conversations.
	var signedOut *signedOutClaudeLogin
	var profile *reloginChromeProfile
	var observed scheduledClaudeDeadline
	if scheduled == nil {
		if signedOut = app.readSignedOutClaudeLogin(ctx, name); signedOut == nil {
			warnMessages(uncarried.warnings())
		}
	} else {
		profile = app.reloginChromeProfile(constants.ToolClaude, name)
		if shared {
			signedOut, err = app.scheduledSignedOutClaudeLogin(ctx, name, scheduled, app.claudeItemHold(ctx, name, profile))
			if err != nil {
				return outcome, err
			}
			if signedOut == nil {
				return outcome, errf(constants.ExitLockBusy, claudeSharedRunBusy, name)
			}
		}
		browserEligible := app.scheduledClaudeProfileCurrent(profile)
		observed, err = app.observeScheduledClaudeDeadline(ctx, name, replaced, scheduled)
		if err != nil {
			return outcome, err
		}
		if !browserEligible {
			return outcome, claudeBrowserNotDue{}
		}
		unchanged, owner := observed.current, app.claudeDeadlineOwner(ctx, scheduled.capture, replaced)
		observed.current = func(ctx context.Context) bool {
			if signedOut != nil {
				return signedOut.current(ctx, app, scheduled, owner)
			}
			return unchanged(ctx)
		}
	}
	browserLease, err := app.acquireNamedLock(claudeBrowserLoginLock, claudeBrowserLoginBusy)
	if err != nil {
		return outcome, err
	}
	defer browserLease.Release()

	var dir *os.Root
	var generation, workspace, candidateHome string
	var candidate *os.File
	var candidateInfo os.FileInfo
	candidateCurrent := func() bool {
		info, err := dir.Lstat(generation)
		return err == nil && candidateInfo != nil && os.SameFile(info, candidateInfo)
	}
	candidatePathCurrent := func() bool {
		info, err := os.Lstat(candidateHome)
		return err == nil && candidateInfo != nil && candidate != nil &&
			privateClaudeNativeDir(candidate) && info.Mode() == os.ModeDir|0o700 && os.SameFile(info, candidateInfo)
	}
	checkCandidatePath := func() error {
		if !candidatePathCurrent() || app.checkClaudeConfiguredData(configuredData) != nil {
			return errReviewedChromeProfileChanged()
		}
		return nil
	}
	var cleanup func(context.Context) error
	var approvedRevision *keychain.LoginItemRevision
	// repaired: a person signed the selected login in again while a scheduled relogin
	// waited, which discards the approval.
	var preserveCandidate, applied, repaired bool
	discardCandidate := func() error {
		if dir == nil {
			return nil
		}
		defer dir.Close()
		if candidate != nil {
			defer candidate.Close()
		}
		if applied || preserveCandidate {
			return nil
		}
		if !candidateCurrent() {
			return os.ErrInvalid
		}
		if cleanup != nil {
			if scheduled != nil && approvedRevision == nil && !repaired {
				return os.ErrInvalid
			}
			cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
			defer cancel()
			check := func(context.Context) error {
				if !candidatePathCurrent() {
					return os.ErrInvalid
				}
				if approvedRevision != nil {
					current, err := scheduled.revision(cleanupCtx, app.Env, candidateHome)
					if err != nil || current != *approvedRevision || !candidatePathCurrent() {
						return os.ErrInvalid
					}
				}
				return nil
			}
			if err := check(cleanupCtx); err != nil {
				return err
			}
			cleanupErr := cleanup(adapter.WithBrowserLoginAuthorization(cleanupCtx, check))
			if cleanupErr != nil {
				return cleanupErr
			}
		}
		if !candidateCurrent() {
			return os.ErrInvalid
		}
		if err := dir.RemoveAll(generation); err != nil {
			return err
		}
		_ = app.unmarkMovingClaudeLogin(name, candidateHome)
		return nil
	}
	cleanupFailure := func() error {
		return errf(constants.ExitUnsafeRefused, "could not remove the temporary Claude browser store").
			withReason(constants.ReloginReasonBrowserCleanupFailed)
	}
	defer func() {
		if scheduled != nil && signedOut != nil && !applied && err != nil && !errors.Is(err, errScheduledBrowserApproval) {
			repaired = repaired || signedOut.repaired(ctx, app)
		}
		if discardCandidate() != nil {
			err = cleanupFailure()
		} else if repaired {
			scheduled.observed = scheduledClaudeDeadline{}
			err = claudeBrowserNotDue{}
		}
	}()

	var reviewCurrent func(context.Context) bool
	var browserSchedule *scheduledBrowserRelogin
	var reviewedBase, reviewedSelector string
	verify := func(ctx context.Context, binary string, env adapter.Env, open func(context.Context, string) error) (claudeadapter.BrowserLoginIdentity, error) {
		saved, loadErr := app.readAccountMetadata(ctx, constants.ToolClaude, name)
		if loadErr != nil || app.claudeSnapshotIdentityDigest(ctx, saved) == "" {
			return claudeadapter.BrowserLoginIdentity{}, errf(constants.ExitUnsafeRefused, "could not verify the saved Claude account and workspace")
		}
		created, err := app.createClaudeLoginGeneration(ownHome, legacy, reviewedSelector)
		if err != nil {
			return claudeadapter.BrowserLoginIdentity{}, err
		}
		dir, candidate = created.parent, created.dir
		generation, candidateHome = created.generation, created.home
		candidateInfo, err = candidate.Stat()
		if err != nil || !candidateCurrent() {
			preserveCandidate = true
			return claudeadapter.BrowserLoginIdentity{}, cleanupFailure()
		}
		if reviewedSelector == claudeReloginSelectorAbsent {
			reviewedSelector = created.selector
		}
		check := func(ctx context.Context) error {
			if reviewCurrent != nil && !reviewCurrent(ctx) || browserSchedule != nil && !browserSchedule.authorize(ctx) {
				return errReviewedChromeProfileChanged()
			}
			return checkCandidatePath()
		}
		if err := check(ctx); err != nil {
			return claudeadapter.BrowserLoginIdentity{}, err
		}
		identity, discard, stageErr := stage(adapter.WithBrowserLoginAuthorization(ctx, check), binary, env, candidateHome, open)
		cleanup, workspace = discard, identity.WorkspaceDigest
		preserveCandidate = errors.Is(stageErr, claudeadapter.ErrBrowserLoginCleanup) || (stageErr == nil && discard == nil)
		return identity, stageErr
	}
	var reviewedTarget string
	if scheduled == nil {
		if app.Env.Getenv(reviewedChromeProfileEnv) != "" {
			reviewedBase, reviewedSelector = app.reloginReviewTargetParts(ctx, constants.ToolClaude, name)
			reviewedTarget = reloginReviewTargetID(reviewedBase, reviewedSelector)
			if reviewedTarget == "" {
				return outcome, errReviewedChromeProfileChanged()
			}
		}
		if err := app.checkReviewedChromeProfile(ctx, constants.ToolClaude, name); err != nil {
			return outcome, err
		}
	}
	if scheduled == nil {
		profile = app.reloginChromeProfile(constants.ToolClaude, name)
		if expected := app.Env.Getenv(reviewedChromeProfileEnv); expected != "" && profile != nil && app.chromeReviewID(ctx, profile) != expected {
			return outcome, errReviewedChromeProfileChanged()
		}
	}
	var reviewedProfile string
	if scheduled == nil && (enroll || profile != nil) {
		profile, reviewedProfile, err = app.prepareReviewedDedicatedChrome(ctx, constants.ToolClaude, name, profile, reviewedTarget)
		if err != nil {
			return outcome, err
		}
	}
	if reviewedTarget != "" {
		reviewCurrent = func(ctx context.Context) bool {
			return reviewedProfile != "" && app.reloginProfileStillSelected(profile) &&
				app.chromeProfileReview(ctx, profile) == reviewedProfile &&
				app.reloginReviewTarget(ctx, constants.ToolClaude, name) == reloginReviewTargetID(reviewedBase, reviewedSelector)
		}
	}
	var authorize func(context.Context) bool
	var previousDeadline time.Time
	if scheduled != nil {
		browserSchedule, uncarried, err = app.prepareScheduledClaudeBrowser(ctx, name, replaced, profile, observed)
		if err != nil {
			return outcome, err
		}
		// The attempt holds the retry wait now. One that ends in a wait, as without a
		// network or when Chrome does not start, renewed nothing.
		defer func() {
			if claudeScheduledBrowserStatus(err) == constants.ReloginWatchRetryLater {
				scheduled.failure = constants.ReloginAutomaticRenewalFailed
			}
		}()
		if observed.rejected && signedOut == nil {
			// Past the retry wait and the pending approval, and once for a revision.
			signedOut, _ = app.scheduledSignedOutClaudeLogin(ctx, name, scheduled, nil)
		}
		if signedOut == nil {
			warnMessages(uncarried.warnings())
		}
		authorize = browserSchedule.authorize
		previousDeadline = observed.latest
	}
	app.removeMovedClaudeLogins(ctx, name)
	status, err := app.verifyClaudeBrowserRelogin(ctx, name, profile, verify, true, nil, browserSchedule, reviewCurrent)
	if errors.Is(err, headlessReloginHandoff{}) && ctx.Err() == nil && !preserveCandidate {
		// Reap and remove the first isolated store before the official client
		// creates a new login URL. The shared destination stays locked.
		discardErr := discardCandidate()
		dir, generation, workspace, cleanup = nil, "", "", nil
		candidate, candidateInfo = nil, nil
		if discardErr != nil {
			return outcome, cleanupFailure()
		}
		if !app.reloginProfileStillSelected(profile) {
			return outcome, reloginChromeProfileUnavailable(constants.ToolClaude, name, profile)
		}
		status, err = app.verifyClaudeBrowserRelogin(ctx, name, profile, verify, false, nil, nil, reviewCurrent)
	}
	if errors.Is(err, headlessReloginHandoff{}) {
		return outcome, claudeBrowserVerificationFailure()
	}
	if err != nil {
		return outcome, err
	}
	if status != constants.ReloginStatusVerified || cleanup == nil {
		return outcome, errf(constants.ExitUnsafeRefused, "could not verify the saved Claude account and workspace").
			withReason(constants.ReloginReasonOwnershipUnverified)
	}
	var successorDeadline claudeadapter.LoginDeadline
	var successorCheckedAt time.Time
	var successorCapture account.Account
	if scheduled != nil {
		successorCapture, _ = app.claudeBrowserCapture(ctx, name)
		binary, err := app.claudeBrowserExecutable(ctx)
		if err != nil || !authorize(ctx) {
			return outcome, claudeBrowserVerificationFailure()
		}
		guarded := adapter.WithBrowserLoginAuthorization(ctx, func(context.Context) error {
			return checkCandidatePath()
		})
		if err := checkCandidatePath(); err != nil {
			return outcome, err
		}
		revision, err := scheduled.observeRevision(guarded, app, candidateHome)
		if err != nil {
			preserveCandidate = true
			return outcome, cleanupFailure()
		}
		approvedRevision = &revision
		if err := checkCandidatePath(); err != nil {
			return outcome, err
		}
		observed, err := scheduled.deadline(guarded, binary, app.Env, candidateHome)
		deadline := observed.Latest
		successorDeadline, successorCheckedAt = observed, app.Now()
		if errors.Is(err, runner.ErrOwnedGroupStillRunning) {
			preserveCandidate = true
			return outcome, cleanupFailure()
		}
		if exitOf(err) == constants.ExitUnsafeRefused {
			return outcome, err
		}
		if err != nil || !deadline.After(previousDeadline) || !deadline.After(app.Now()) || !authorize(ctx) {
			return outcome, claudeBrowserVerificationFailure()
		}
		stillAuthorized := authorize
		authorize = func(ctx context.Context) bool {
			if !deadline.After(app.Now()) || !stillAuthorized(ctx) {
				return false
			}
			guarded := adapter.WithBrowserLoginAuthorization(ctx, func(context.Context) error { return checkCandidatePath() })
			if checkCandidatePath() != nil {
				return false
			}
			current, err := scheduled.revision(guarded, app.Env, candidateHome)
			return err == nil && current == revision && deadline.After(app.Now())
		}
	}
	if reviewCurrent != nil {
		authorize = reviewCurrent
		if !authorize(ctx) {
			return outcome, errReviewedChromeProfileChanged()
		}
	}
	if signedOut != nil {
		outcome.inPlace, repaired, err = signedOut.renewFrom(ctx, app, candidateHome, authorize, scheduled != nil, discardCandidate)
		if err != nil {
			return outcome, err
		}
		applied = outcome.inPlace
	}
	// The store that now holds the login, and the check that it is still this one.
	liveHome, checkLivePath := candidateHome, checkCandidatePath
	bindings := app.withConfiguredData(configuredData)
	if outcome.inPlace {
		liveHome = signedOut.generation.path
		checkLivePath = func() error {
			if !signedOut.selected(app) {
				return os.ErrInvalid
			}
			return app.checkClaudeConfiguredData(configuredData)
		}
		signedOut.republish(ctx, app)
		// The references already name this store, unless an earlier relogin left one behind.
		bindings.rerenderClaudeManagedLogin(name, liveHome)
	} else {
		if signedOut != nil {
			warnMessages(uncarried.warnings())
		}
		if err := app.activateClaudeNativeHome(ctx, configuredData, name, base, generation, workspace, candidateInfo, authorize); err != nil {
			return outcome, err
		}
		applied = true
		// Still under the exclusive relogin lease: bindings on the
		// managed login follow the new selection (docs/ADAPTERS.md § Managed login source).
		selectedHome, selectedErr := app.selectedClaudeNativeHome(ownHome)
		if selectedErr != nil {
			selectedHome = ""
		}
		bindings.warnClaudeManagedRerender(name, selectedHome)
	}
	if scheduled == nil {
		// Not reviewCurrent: its review target names the selected generation,
		// which this selection has just changed. The path, owner and item
		// revision checks below hold the record to this login.
		app.recordReloginClaudeDeadline(ctx, name, liveHome, checkLivePath)
	}
	if scheduled != nil && approvedRevision != nil && successorCapture.Name == name {
		liveRevision, checkedAt := *approvedRevision, successorCheckedAt
		if outcome.inPlace {
			// The deadline is the login's own; the item now holds that login.
			liveRevision, checkedAt = signedOut.revision, app.Now()
		}
		verifySelected := func(ctx context.Context) bool {
			if !scheduled.allowed(ctx) || app.checkClaudeConfiguredData(configuredData) != nil ||
				checkLivePath() != nil || !app.reloginProfileStillSelected(profile) || !app.allowsBackgroundRelogin(profile.dedicatedID) {
				return false
			}
			current, err := scheduled.revision(ctx, app.Env, liveHome)
			return err == nil && current == liveRevision
		}
		owner := app.claudeDeadlineOwner(ctx, successorCapture, liveHome)
		app.saveClaudeLoginDeadline(ctx, successorCapture, liveHome, liveRevision, successorDeadline, checkedAt, owner, constants.ClaudeRevisionObserverRelogin, verifySelected)
	}
	return outcome, nil
}

// reloginClaudeDeadline reads the official sign-in deadline of the managed
// login in home. A variable so tests replace the official client.
var reloginClaudeDeadline = func(ctx context.Context, app *App, binary, home string) (claudeadapter.LoginDeadline, error) {
	login, err := app.ordinaryClaudeLoginUser(ordinaryLoginUID, user.LookupId)
	if err != nil {
		return claudeadapter.LoginDeadline{}, err
	}
	return claudeadapter.NativeConfigLoginDeadline(ctx, binary, app.Env, home, ordinaryLoginKeychainPath(login))
}

// recordReloginClaudeDeadline records the deadline of the login a foreground
// re-login has just selected in home, still under the re-login's leases, so
// listings show it at once instead of an observation bound to the login it
// replaced (docs/CLI.md § Claude shared-config relogin). It
// reads the generation's settled Keychain item revision, then official auth
// status, and publishes only while the selection, the path and that revision
// are unchanged. A failure records nothing and leaves the selection, the
// result and the exit code as they are; the next observation records it.
func (app *App) recordReloginClaudeDeadline(ctx context.Context, name, home string, checkPath func() error) {
	capture, valid := app.claudeBrowserCapture(ctx, name)
	if !valid || ctx.Err() != nil {
		return
	}
	binary, err := app.claudeBrowserExecutable(ctx)
	if err != nil {
		return
	}
	current := func(ctx context.Context) bool {
		return ctx.Err() == nil && checkPath() == nil
	}
	guarded := adapter.WithBrowserLoginAuthorization(ctx, func(ctx context.Context) error {
		if !current(ctx) {
			return os.ErrInvalid
		}
		return nil
	})
	readRevision := func(ctx context.Context, _ adapter.Env, home string) (keychain.LoginItemRevision, error) {
		return selectedClaudeBrowserRevision(ctx, app, home)
	}
	revision, err := observeSettledClaudeRevision(guarded, app, home, readRevision)
	if err != nil {
		return
	}
	deadline, err := reloginClaudeDeadline(guarded, app, binary, home)
	observedAt := app.Now()
	if err != nil {
		return
	}
	owner := app.claudeDeadlineOwner(ctx, capture, home)
	app.saveClaudeLoginDeadline(ctx, capture, home, revision, deadline, observedAt, owner, constants.ClaudeRevisionObserverRelogin,
		func(ctx context.Context) bool {
			if !current(ctx) {
				return false
			}
			now, err := readRevision(adapter.WithBrowserLoginAuthorization(ctx, func(context.Context) error { return checkPath() }), app.Env, home)
			return err == nil && now == revision && current(ctx)
		})
}

func (app *App) observeBusyScheduledClaudeDeadline(ctx context.Context, name string, schedule *claudeBrowserSchedule) {
	if ctx.Err() != nil || !schedule.allowed(ctx) {
		return
	}
	runtimePaths := app.Paths
	runtimeDir, err := filepath.EvalSymlinks(runtimePaths.RuntimeDir)
	if err != nil {
		return
	}
	runtimePaths.RuntimeDir = runtimeDir
	lockDir := runtimePaths.LocksDir()
	var lifecycleSource, runtimeSource quotaSourceFile
	lifecycle := acquireClaudeRuntimeReader(ctx, lock.Path(lockDir, isolationLifecycleLockName(constants.ToolClaude)), &lifecycleSource)
	if lifecycle == nil {
		return
	}
	defer lifecycle.Release()
	runtime := acquireClaudeRuntimeReader(ctx, lock.Path(lockDir, claudeSharedRunLockName(name)), &runtimeSource)
	if runtime == nil {
		return
	}
	defer runtime.Release()
	native, err := app.acquireClaudeNativeLease(ctx, name, true, true)
	if err != nil || native == nil {
		return
	}
	defer native.Release()
	shared, home, err := app.selectedClaudeLoginHome(name)
	if err != nil || home == "" {
		return
	}
	if _, _, err := app.claudeNativeRootLocation(shared); err != nil {
		return
	}
	allowed := schedule.allowed
	defer func() { schedule.allowed = allowed }()
	schedule.allowed = func(ctx context.Context) bool {
		currentDir, err := filepath.EvalSymlinks(app.Paths.RuntimeDir)
		return err == nil && currentDir == runtimeDir && lifecycleSource.current(ctx) && runtimeSource.current(ctx) && allowed(ctx)
	}
	_, _ = app.observeScheduledClaudeDeadline(ctx, name, home, schedule)
}

func (app *App) claudeNativeRootLocation(shared string) (string, string, error) {
	refused := errf(constants.ExitUnsafeRefused, "cannot verify the selected Claude login directory")
	realHome, dataRoot, err := app.claudeSharedRoots()
	if err != nil {
		return "", "", refused
	}
	relative, err := filepath.Rel(app.Paths.DataDir, claudeNativeStoreRoot(shared))
	if err != nil || !filepath.IsLocal(relative) {
		return "", "", refused
	}
	canonical := filepath.Join(dataRoot, relative)
	if pathWithin(canonical, realHome) || pathWithin(realHome, canonical) {
		return "", "", refused
	}
	return dataRoot, relative, nil
}

// openPinnedRoot opens path as a root and requires it to be the directory dir holds.
func openPinnedRoot(dir *os.File, path string) (*os.Root, error) {
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	pinned, pinErr := dir.Stat()
	current, statErr := root.Stat(".")
	if pinErr != nil || statErr != nil || !os.SameFile(pinned, current) {
		root.Close()
		return nil, os.ErrInvalid
	}
	return root, nil
}

type claudeLoginCandidate struct {
	parent                     *os.Root
	dir                        *os.File
	generation, home, selector string
}

func (app *App) createClaudeLoginGeneration(shared, legacy, reviewedSelector string) (claudeLoginCandidate, error) {
	refused := errf(constants.ExitUnsafeRefused, "cannot verify the selected Claude login directory")
	dataRoot, relative, err := app.claudeNativeRootLocation(shared)
	if err != nil {
		return claudeLoginCandidate{}, err
	}
	canonical := filepath.Join(dataRoot, relative)
	var check *os.File
	if reviewedSelector == claudeReloginSelectorAbsent {
		parent, parentErr := app.openClaudeNativeRoot(dataRoot, filepath.Dir(relative), true)
		if parentErr != nil {
			return claudeLoginCandidate{}, refused
		}
		defer parent.Close()
		check, err = createReviewedPrivateDir(int(parent.Fd()), filepath.Base(relative))
		if errors.Is(err, os.ErrExist) {
			return claudeLoginCandidate{}, errReviewedChromeProfileChanged()
		}
	} else {
		check, err = app.openClaudeNativeRoot(dataRoot, relative, reviewedSelector == "")
	}
	if err != nil {
		return claudeLoginCandidate{}, refused
	}
	defer check.Close()
	selector, err := claudeReloginSelectorID(check, canonical)
	if err != nil {
		return claudeLoginCandidate{}, refused
	}
	if reviewedSelector != "" && reviewedSelector != claudeReloginSelectorAbsent && selector != reviewedSelector {
		return claudeLoginCandidate{}, errReviewedChromeProfileChanged()
	}
	parent, err := openPinnedRoot(check, canonical)
	if err != nil {
		return claudeLoginCandidate{}, refused
	}
	var nonce [16]byte
	rand.Read(nonce[:])
	generation := claudeNativeStorePrefix + hex.EncodeToString(nonce[:])
	home := filepath.Join(canonical, generation)
	namespace := claudeadapter.NativeConfigKeychainNamespace(home)
	retained, err := check.Readdirnames(-1)
	if err != nil || namespace == claudeadapter.NativeConfigKeychainNamespace(legacy) {
		parent.Close()
		return claudeLoginCandidate{}, refused
	}
	for _, old := range retained {
		if validClaudeNativeStoreName(old) && namespace == claudeadapter.NativeConfigKeychainNamespace(filepath.Join(canonical, old)) {
			parent.Close()
			return claudeLoginCandidate{}, refused
		}
	}
	dir, err := createReviewedPrivateDir(int(check.Fd()), generation)
	if err != nil {
		parent.Close()
		return claudeLoginCandidate{}, refused
	}
	return claudeLoginCandidate{parent: parent, dir: dir, generation: generation, home: home, selector: selector}, nil
}
