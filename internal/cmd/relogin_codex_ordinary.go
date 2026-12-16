package cmd

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
)

type ordinaryCodexReloginTargetKey struct{}

type ordinaryCodexReloginReview struct {
	name         string
	source       quotaFileSource
	metadata     quotaSourceFile
	capture      account.Account
	metadataHash [sha256.Size]byte
}

type ordinaryCodexReloginTarget struct {
	ordinaryCodexReloginReview
	file      quotaSourceFile
	identity  preparedCodexIdentity
	live      []byte
	principal codex.OfficialQuotaPrincipal
}

func (review ordinaryCodexReloginReview) current(ctx context.Context) bool {
	return ctx.Err() == nil && review.source.current(ctx) && review.metadata.current(ctx)
}

func (target ordinaryCodexReloginTarget) current(ctx context.Context) bool {
	return target.ordinaryCodexReloginReview.current(ctx) && target.file.current(ctx)
}

func (review ordinaryCodexReloginReview) reviewID() string {
	dir := review.source.configFile.dir
	file := review.metadata.file
	return reloginReviewDigest(constants.ReloginScopeGlobal, review.name, review.source.credentialPath,
		fmt.Sprintf("%d:%d:%d:%d:%x", dir.Dev, dir.Ino, file.Dev, file.Ino, review.metadataHash))
}

func (app *App) reviewOrdinaryCodexRelogin(ctx context.Context, name string) (ordinaryCodexReloginReview, error) {
	review := ordinaryCodexReloginReview{name: name}
	if !app.quotaSharedCodexEnvAllowed("") {
		return review, ordinaryCodexReloginUnavailable()
	}
	path := filepath.Join(app.Paths.AccountDir(constants.ToolCodex, name), "account.toml")
	raw, err := review.metadata.read(ctx, path, true)
	if err != nil {
		return review, ordinaryCodexReloginUnavailable()
	}
	review.capture, err = account.DecodeMetadata(raw)
	if err != nil || review.capture.Tool != constants.ToolCodex || review.capture.Name != name {
		return review, ordinaryCodexReloginUnavailable()
	}
	st, err := app.loadState()
	if err != nil {
		return review, ordinaryCodexReloginUnavailable()
	}
	review.metadataHash = sha256.Sum256(raw)
	review.source, err = app.resolveQuotaFileSource(ctx, st, toolAccount{constants.ToolCodex, name}, quotaFileShared)
	if err != nil || !review.current(ctx) {
		return review, ordinaryCodexReloginUnavailable()
	}
	return review, nil
}

func (app *App) ordinaryCodexReloginTarget(ctx context.Context, name string) (ordinaryCodexReloginTarget, error) {
	review, err := app.reviewOrdinaryCodexRelogin(ctx, name)
	target := ordinaryCodexReloginTarget{ordinaryCodexReloginReview: review}
	if err != nil {
		return target, ordinaryCodexReloginUnavailable()
	}
	release, busy := app.lockOrdinaryCodexCapture(ctx, target.capture)
	if busy {
		return target, errOrdinaryCodexLoginBusy()
	}
	if release == nil {
		return target, ordinaryCodexReloginUnavailable()
	}
	defer release()
	if !review.current(ctx) {
		return target, ordinaryCodexReloginUnavailable()
	}
	target.live, err = target.file.readInParent(ctx, target.source.credentialPath, true, &target.source.configFile.dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) || target.file.exists && !codexSharedAuthAllowed(target.live) {
		return target, ordinaryCodexReloginUnavailable()
	}
	ad := codex.Codex{}
	saved := app.codexBrowserCapture(ctx, name)
	savedPrincipal, savedOK := ad.CapturedQuotaPrincipal(saved)
	livePrincipal, liveOK := ad.CapturedQuotaPrincipal(target.live)
	if !savedOK || target.file.exists && (!liveOK || !savedPrincipal.Same(livePrincipal)) || !target.current(ctx) {
		return target, ordinaryCodexReloginUnavailable()
	}
	target.principal = savedPrincipal
	target.identity = preparedCodexFileIdentity(&target.file, target.live, saved)
	return target, nil
}

func ordinaryCodexReloginUnavailable() *cmdError {
	return errf(constants.ExitUnsafeRefused, "Could not verify the ordinary Codex file login for this account.").
		withReason(constants.ReloginReasonOwnershipUnverified)
}

func runOrdinaryCodexBrowserLogin(ctx context.Context, app *App, opts commonOpts, name, action string) int {
	if err := app.refuseInsideCodexApp(constants.ToolCodex); err != nil {
		return finish(opts, err)
	}
	report, err := app.ordinaryCodexBrowserLogin(ctx, name, action, app.codexBrowserStager(codex.VerifyBrowserLogin, true))
	if err != nil {
		return finish(opts, err)
	}
	if opts.Format == formatJSON {
		return encodeJSON(report)
	}
	if action == constants.ReloginDiscard {
		reportf("Discarded the prepared ordinary Codex login for codex/%s.", name)
	} else if report.retained {
		reportf("Kept the saved ordinary Codex approval for codex/%s until %s. Application is pending.",
			name, report.ExpiresAt.Local().Format(time.Kitchen))
	} else {
		reportf("Saved ordinary Codex approval for codex/%s until %s. Application is pending.",
			name, report.ExpiresAt.Local().Format(time.Kitchen))
	}
	return constants.ExitOK
}

func (app *App) ordinaryCodexBrowserLogin(ctx context.Context, name, action string, stage codexBrowserStaging) (managedCodexReloginReport, error) {
	report := sharedCodexReloginReport(name)
	report.Scope = constants.ReloginScopeGlobal
	if err := app.requireConfig(); err != nil {
		return report, err
	}
	leases, err := app.acquireIsolationLifecycleReaders([]string{constants.ToolCodex})
	if err != nil {
		return report, err
	}
	defer releaseLocks(leases)

	store, pendingLock, err := app.lockPreparedCodexStoreForScope(ctx, name, true, nil)
	if err != nil {
		return report, err
	}
	defer pendingLock.Release()
	defer store.close()
	if action == constants.ReloginDiscard {
		if err := store.discard(ctx); err != nil {
			if exitOf(err) == constants.ExitNotFound {
				err = errf(constants.ExitNotFound, "No prepared ordinary Codex login.").
					withReason(constants.ReloginReasonPreparedUnavailable)
			}
			return report, err
		}
		report.Status = constants.ReloginStatusDiscarded
		return report, nil
	}

	target, err := app.ordinaryCodexReloginTarget(ctx, name)
	if err != nil {
		return report, err
	}
	storeCurrent := store.current
	store.current = func(ctx context.Context) bool {
		return target.current(ctx) && (storeCurrent == nil || storeCurrent(ctx))
	}
	ctx = context.WithValue(ctx, ordinaryCodexReloginTargetKey{}, target.ordinaryCodexReloginReview)
	if action == constants.ReloginApply {
		pending, err := store.read(ctx)
		if err != nil {
			if exitOf(err) == constants.ExitNotFound {
				err = errf(constants.ExitNotFound, "No prepared ordinary Codex login. Use --scope global --browser-login prepare first.").
					withReason(constants.ReloginReasonPreparedUnavailable)
			} else if preparedCodexUnavailable(err) {
				err = ordinaryCodexPreparationChanged()
			}
			return report, err
		}
		reviewedID, _ := ctx.Value(reviewedPreparedCodexLoginKey{}).(string)
		if reviewedID != "" && pending.PreparedID != reviewedID || !app.ordinaryCodexApprovalMatches(ctx, target, pending) {
			return report, ordinaryCodexPreparationChanged()
		}
		return report, errf(constants.ExitUnsafeRefused, "The ordinary Codex approval is saved and awaiting safe application.").
			withReason(constants.ReloginReasonOrdinaryApplyPending)
	}
	if err := app.checkReviewedChromeProfile(ctx, constants.ToolCodex, name); err != nil {
		return report, err
	}
	report.Status = constants.ReloginStatusPrepared
	if retained, ok, err := app.retainedOrdinaryCodexApproval(ctx, store, target); err != nil || ok {
		report.PreparedID, report.ExpiresAt, report.retained = retained.PreparedID, retained.ExpiresAt, ok
		return report, err
	}
	staged, err := store.stage(ctx, name, stage)
	if err != nil {
		return report, err
	}

	release, _ := app.lockOrdinaryCodexCapture(ctx, target.capture)
	if release == nil {
		return report, ordinaryCodexPreparationChanged()
	}
	defer release()
	if !app.ordinaryCodexGrantIndependent(ctx, target, staged.payload) ||
		!(codex.Codex{}).BrowserCredentialMatches(staged.payload, target.principal, app.Now()) {
		return report, ordinaryCodexPreparationChanged()
	}
	if staged.authorize != nil && !staged.authorize(ctx) ||
		!app.matchesChromeReview(ctx, constants.ToolCodex, name, staged.browserReview) {
		return report, errReviewedChromeProfileChanged()
	}
	return app.savePreparedCodexLogin(ctx, store, report, target.identity, staged)
}

// ordinaryCodexApprovalMatches is the apply validation of a saved ordinary
// approval: the same reviewed target, an unexpired deadline, the reviewed
// Chrome profile and a usable credential for the same user and workspace.
func (app *App) ordinaryCodexApprovalMatches(ctx context.Context, target ordinaryCodexReloginTarget, pending preparedCodexLogin) bool {
	return pending.Identity == target.identity && app.Now().Before(pending.ExpiresAt) &&
		app.matchesChromeReview(ctx, constants.ToolCodex, target.name, pending.BrowserReview) &&
		(codex.Codex{}).BrowserCredentialMatches(pending.Credential, target.principal, app.Now())
}

// lockOrdinaryCodexCapture takes the capture and state locks that keep the
// reviewed target and its saved capture still. It returns a nil release when
// either lock is unavailable, with busy set when another process holds one.
func (app *App) lockOrdinaryCodexCapture(ctx context.Context, capture account.Account) (release func(), busy bool) {
	held, busy := app.lockQuotaCapture(ctx, capture)
	if held == nil {
		return nil, busy
	}
	stateLock, err := lock.AcquireShared(app.Paths.LocksDir(), lockNameState)
	if err != nil {
		held.Release()
		return nil, errors.Is(err, lock.ErrBusy)
	}
	return func() { stateLock.Release(); held.Release() }, false
}

func errOrdinaryCodexLoginBusy() *cmdError {
	return errf(constants.ExitLockBusy, "The ordinary Codex login is being updated. Try again shortly.")
}

// ordinaryCodexGrantIndependent reports a credential whose grant is neither the
// saved capture's nor the live login's, for the unchanged reviewed target. The
// caller holds lockOrdinaryCodexCapture.
func (app *App) ordinaryCodexGrantIndependent(ctx context.Context, target ordinaryCodexReloginTarget, credential []byte) bool {
	ad := codex.Codex{}
	saved := app.codexBrowserCapture(ctx, target.name)
	return target.current(ctx) && sha256.Sum256(saved) == target.identity.Capture &&
		ad.CompareManagedLoginGrants(credential, saved) == codex.ManagedLoginGrantIndependent &&
		(!target.file.exists || ad.CompareManagedLoginGrants(credential, target.live) == codex.ManagedLoginGrantIndependent)
}

// retainedOrdinaryCodexApproval returns the saved approval when a repeated
// prepare can keep it: its ID, deadline and credential stay as saved. The
// caller's exclusive store lock keeps the approval unchanged after the read. An
// approval that cannot be read or no longer matches leaves the decision to the
// intentional prepare, which replaces it after a new browser approval. A busy
// capture or state lock is reported rather than read as a change, so a brief
// writer does not open Chrome.
func (app *App) retainedOrdinaryCodexApproval(ctx context.Context, store preparedCodexStore, target ordinaryCodexReloginTarget) (preparedCodexLogin, bool, error) {
	pending, readErr := store.read(ctx)
	if ctx.Err() != nil {
		return preparedCodexLogin{}, false, ctx.Err()
	}
	release, busy := app.lockOrdinaryCodexCapture(ctx, target.capture)
	if busy {
		return preparedCodexLogin{}, false, errOrdinaryCodexLoginBusy()
	}
	if release == nil {
		return preparedCodexLogin{}, false, ctx.Err()
	}
	defer release()
	if readErr != nil || !validDedicatedChromeHex(pending.PreparedID, 16) {
		return preparedCodexLogin{}, false, ctx.Err()
	}
	// The grant check reads the saved capture from the secret store, which can
	// take long enough for the deadline or the Chrome review to change, so the
	// full apply validation runs after it. The cheap checks before it skip that
	// read for an approval that cannot be kept.
	keep := pending.Identity == target.identity && app.Now().Before(pending.ExpiresAt) &&
		app.ordinaryCodexGrantIndependent(ctx, target, pending.Credential) &&
		app.ordinaryCodexApprovalMatches(ctx, target, pending)
	// The Chrome profile the caller reviewed explicitly binds the approval as it
	// binds the official stager. A configuration that left the reviewed profile
	// during the reads refuses here, before Chrome opens, whether or not it moved
	// to the approval's profile; an approval for another profile is not kept.
	if err := app.checkReviewedChromeProfile(ctx, constants.ToolCodex, target.name); err != nil {
		return preparedCodexLogin{}, false, err
	}
	if expected := app.Env.Getenv(reviewedChromeProfileEnv); !keep || expected != "" && pending.BrowserReview != expected {
		return preparedCodexLogin{}, false, ctx.Err()
	}
	if err := store.check(ctx); err != nil {
		return preparedCodexLogin{}, false, err
	}
	return pending, true, nil
}

func ordinaryCodexPreparationChanged() *cmdError {
	return errf(constants.ExitUnsafeRefused, "The prepared ordinary Codex login expired or the target changed. Use --scope global --browser-login prepare again.").
		withReason(constants.ReloginReasonPreparedUnavailable)
}
