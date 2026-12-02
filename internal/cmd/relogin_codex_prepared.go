package cmd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	json "encoding/json/v2"
	"errors"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/secret"
)

const preparedCodexLoginLifetime = 30 * time.Minute

type preparedCodexIdentity struct {
	Target  string
	Device  int64
	Inode   uint64
	Present bool
	Live    [sha256.Size]byte
	Capture [sha256.Size]byte
}

type preparedCodexLogin struct {
	Identity   preparedCodexIdentity
	ExpiresAt  time.Time
	Credential []byte
}

func preparedCodexIdentityOf(observed preservationObservation, capture []byte) preparedCodexIdentity {
	return preparedCodexFileIdentity(observed.source, observed.live.Data, capture)
}

func preparedCodexFileIdentity(source *quotaSourceFile, live, capture []byte) preparedCodexIdentity {
	return preparedCodexIdentity{
		Target: source.path, Device: int64(source.dir.Dev), Inode: source.dir.Ino,
		Present: source.exists, Live: sha256.Sum256(live), Capture: sha256.Sum256(capture),
	}
}

func runPreparedCodexRelogin(ctx context.Context, app *App, opts commonOpts, name, action string) int {
	report, err := app.preparedCodexRelogin(ctx, name, action, codex.VerifyBrowserLogin)
	if err != nil {
		return finishWithPreservation(opts, err, report.PreservationID)
	}
	if opts.Format == formatJSON {
		return encodeJSON(report)
	}
	switch action {
	case constants.ReloginPrepare:
		reportf("Approval saved for 30 minutes. Run kae relogin codex %s --browser-login apply.", name)
	case constants.ReloginDiscard:
		reportf("Discarded the prepared Codex login for codex/%s.", name)
	case constants.ReloginApply:
		printManagedCodexRelogin(report)
	}
	return constants.ExitOK
}

func (app *App) preparedCodexRelogin(ctx context.Context, name, action string, run codexBrowserVerification) (managedCodexReloginReport, error) {
	var report managedCodexReloginReport
	if err := app.requireConfig(); err != nil {
		return report, err
	}
	store, pendingLock, err := app.lockPreparedCodexStore(name)
	if err != nil {
		return report, err
	}
	defer pendingLock.Release()

	report = sharedCodexReloginReport(name)
	switch action {
	case constants.ReloginPrepare:
		return app.prepareCodexLogin(ctx, store, name, app.codexBrowserStager(run, false), false)
	case constants.ReloginDiscard:
		if err := store.backend.Delete(ctx, store.key); err != nil {
			return report, preparedCodexStoreError()
		}
		report.Status = constants.ReloginStatusDiscarded
	case constants.ReloginApply:
		if ctx.Err() != nil {
			return report, preparedCodexApplyCancelled()
		}
		release, err := app.acquireCodexSharedCredentialLease(name)
		if err != nil {
			if exitOf(err) == constants.ExitLockBusy && app.hasRunningCodexReference(name) {
				return app.applyRunningPreparedCodexLogin(ctx, store, name, err)
			}
			return report, err
		}
		defer release()
		return app.applyPreparedCodexLogin(ctx, store, name, nil)
	}
	return report, nil
}

type preparedCodexStore struct {
	backend secret.Backend
	key     string
}

func (app *App) lockPreparedCodexStore(name string) (preparedCodexStore, *lock.Lock, error) {
	pendingLock, err := app.acquirePreparedCodexLock(name)
	if err != nil {
		return preparedCodexStore{}, nil, err
	}
	store, err := app.preparedCodexStore(name)
	if err != nil {
		pendingLock.Release()
		return preparedCodexStore{}, nil, err
	}
	return store, pendingLock, nil
}

func (app *App) preparedCodexStore(name string) (preparedCodexStore, error) {
	backend, err := app.secretBackend()
	if err != nil {
		return preparedCodexStore{}, err
	}
	key, err := app.preparedCodexSecretKey(name)
	if err != nil {
		return preparedCodexStore{}, err
	}
	return preparedCodexStore{backend, key}, nil
}

func (app *App) acquirePreparedCodexLock(name string) (*lock.Lock, error) {
	if !config.ValidFileName(name) {
		return nil, errf(constants.ExitUsage, "invalid account name")
	}
	return app.acquireNamedLock("codex-prepared-login-"+name, "another prepared Codex login operation is in progress")
}

func (s preparedCodexStore) read(ctx context.Context) (preparedCodexLogin, error) {
	var pending preparedCodexLogin
	raw, found, err := s.backend.Get(ctx, s.key)
	if err != nil {
		return pending, preparedCodexStoreError().withReason(constants.ReloginReasonPreparedRetryable)
	}
	if !found {
		return pending, errf(constants.ExitNotFound, "no prepared Codex login. Run relogin with --browser-login prepare first").
			withReason(constants.ReloginReasonPreparedUnavailable)
	}
	if json.Unmarshal(raw, &pending) != nil {
		return pending, preparedCodexChanged()
	}
	return pending, nil
}

func (p preparedCodexLogin) matches(observed preservationObservation, capture []byte, now time.Time) bool {
	return now.Before(p.ExpiresAt) && p.Identity == preparedCodexIdentityOf(observed, capture)
}

func preparedCodexUnavailable(err error) bool {
	var commandErr *cmdError
	return errors.As(err, &commandErr) && commandErr.reason == constants.ReloginReasonPreparedUnavailable
}

func (app *App) applyPreparedCodexLogin(ctx context.Context, store preparedCodexStore, name string, browser codexBrowserStaging) (managedCodexReloginReport, error) {
	pending, pendingErr := store.read(ctx)
	return app.applyPreparedCodexCredential(ctx, store, name, browser, pending, pendingErr)
}

func (app *App) applyPendingManagedCodexLoginUnderLease(ctx context.Context, name string) (managedCodexReloginReport, bool, error) {
	var report managedCodexReloginReport
	store, pendingLock, err := app.lockPreparedCodexStore(name)
	if err != nil {
		return report, false, err
	}
	defer pendingLock.Release()
	pending, err := store.read(ctx)
	if err != nil {
		if preparedCodexUnavailable(err) {
			return report, false, nil
		}
		return report, false, err
	}
	report, err = app.applyPreparedCodexCredential(ctx, store, name, nil, pending, nil)
	if preparedCodexUnavailable(err) {
		return report, false, nil
	}
	return report, err == nil, err
}

func (app *App) applyPreparedCodexCredential(ctx context.Context, store preparedCodexStore, name string, browser codexBrowserStaging, pending preparedCodexLogin, pendingErr error) (managedCodexReloginReport, error) {
	usingPrepared := false
	report, err := app.applyManagedCodexLogin(ctx, name, func(observed preservationObservation, capture []byte) (managedBrowserCredential, error) {
		err := pendingErr
		if err == nil && !pending.matches(observed, capture, app.Now()) {
			err = preparedCodexChanged()
		}
		if err == nil {
			ad := codex.Codex{}
			expected, _ := ad.CapturedQuotaPrincipal(capture)
			if !ad.BrowserCredentialMatches(pending.Credential, expected, app.Now()) {
				err = preparedCodexChanged()
			}
		}
		if err == nil {
			usingPrepared = true
			return managedBrowserCredential{pending.Credential, pending.ExpiresAt}, nil
		}
		if browser != nil && preparedCodexUnavailable(err) && ctx.Err() == nil {
			payload, err := browser(ctx, name)
			return managedBrowserCredential{payload: payload}, err
		}
		return managedBrowserCredential{}, err
	})
	if err != nil && !usingPrepared && browser == nil && ctx.Err() != nil &&
		!preparedCodexUnavailable(pendingErr) && !preparedCodexUnavailable(err) {
		return report, preparedCodexApplyCancelled()
	}
	if err == nil && usingPrepared {
		report.Status = constants.ReloginStatusApplied
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if err := store.backend.Delete(cleanup, store.key); err != nil {
			warnf("the Codex login was applied, but its prepared copy could not be removed")
		}
	}
	return report, err
}

func (app *App) preparedCodexSecretKey(name string) (string, error) {
	dataRoot, err := preservationFileTarget(app.Paths.DataDir)
	if err != nil {
		return "", preparedCodexStoreError()
	}
	root := sha256.Sum256([]byte(dataRoot))
	return secret.NSPreparedLogin + "/" + hex.EncodeToString(root[:]) + "/" + name, nil
}

func (app *App) deletePreparedCodexLogin(ctx context.Context, backend secret.Backend, name string) error {
	key, err := app.preparedCodexSecretKey(name)
	if err != nil {
		return err
	}
	if err := backend.Delete(ctx, key); err != nil {
		return preparedCodexStoreError()
	}
	return nil
}

func (app *App) prepareCodexLogin(ctx context.Context, store preparedCodexStore, name string, stage codexBrowserStaging, running bool) (managedCodexReloginReport, error) {
	report := sharedCodexReloginReport(name)
	leases, err := app.acquireIsolationLifecycleReaders([]string{constants.ToolCodex})
	if err != nil {
		return report, err
	}
	defer releaseLocks(leases)
	origin, spec, err := app.codexSharedStoreOrigin(ctx, name)
	if err != nil {
		return report, err
	}
	observed, err := readPreservationObservation(ctx, origin, spec)
	if err != nil {
		return report, app.unpreservableCredential(spec)
	}
	ad := codex.Codex{}
	capture := app.sharedCodexCapture(ctx, name)
	expected, ok := ad.CapturedQuotaPrincipal(capture)
	prior, _ := ad.CapturedQuotaPrincipal(observed.live.Data)
	if !ok || observed.live.Present && !prior.Same(expected) {
		return report, errf(constants.ExitUnsafeRefused, "could not verify the saved Codex credential").
			withReason(constants.ReloginReasonOwnershipUnverified)
	}
	identity := preparedCodexIdentityOf(observed, capture)
	current := func() bool {
		mapping, _, err := app.codexSharedStoreOrigin(ctx, name)
		return err == nil && mapping == origin && observed.source.current(ctx) &&
			sha256.Sum256(app.sharedCodexCapture(ctx, name)) == identity.Capture && ctx.Err() == nil
	}
	report.Status = constants.ReloginStatusPrepared
	var browserPeer managedCodexBrowserPeer
	if running {
		pending, err := store.read(ctx)
		if err != nil && !preparedCodexUnavailable(err) {
			return report, err
		}
		ready := err == nil && pending.matches(observed, capture, app.Now()) &&
			ad.BrowserCredentialMatches(pending.Credential, expected, app.Now())
		refreshed, err := app.refreshRunningManagedCodexRoute(ctx, name, runningManagedCodexOptions{browser: true, pending: ready, browserPeer: &browserPeer})
		if err == nil {
			return refreshed, nil
		}
		if !errors.Is(err, errManagedCodexBrowserNeeded) {
			return refreshed, err
		}
		if !current() {
			return report, preparedCodexChanged()
		}
		if ready && app.Now().Before(pending.ExpiresAt) && ad.BrowserCredentialMatches(pending.Credential, expected, app.Now()) {
			return report, nil
		}
	}
	credential, err := stage(ctx, name)
	if err != nil {
		return report, err
	}
	if !current() || !ad.BrowserCredentialMatches(credential, expected, app.Now()) {
		return report, preparedCodexChanged()
	}
	if browserPeer.generation != "" {
		applied, attempted, err := app.tryApplyRunningCodexBrowserLogin(ctx, name, browserPeer, observed, capture, credential, expected)
		if attempted {
			return applied, err
		}
		if !current() {
			return report, preparedCodexChanged()
		}
	}
	raw, err := json.Marshal(preparedCodexLogin{identity, app.Now().Add(preparedCodexLoginLifetime), credential})
	if err != nil || store.backend.Set(ctx, store.key, raw) != nil {
		return report, preparedCodexStoreError()
	}
	return report, nil
}

func preparedCodexChanged() *cmdError {
	return errf(constants.ExitUnsafeRefused, "the prepared Codex login expired or the target changed. Run relogin with --browser-login prepare again").
		withReason(constants.ReloginReasonPreparedUnavailable)
}

func preparedCodexStoreError() *cmdError {
	return errf(constants.ExitSecretStore, "could not access the prepared Codex login in the secret store")
}

func preparedCodexApplyCancelled() *cmdError {
	return errf(constants.ExitCancelled, "relogin cancelled").withReason(constants.ReloginReasonPreparedRetryable)
}
