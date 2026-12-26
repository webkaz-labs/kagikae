package cmd

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	json "encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/secret"
)

const preparedCodexLoginLifetime = 30 * time.Minute

type reviewedPreparedCodexLoginKey struct{}

type preparedCodexIdentity struct {
	Target  string
	Device  int64
	Inode   uint64
	Present bool
	Live    [sha256.Size]byte
	Capture [sha256.Size]byte
}

type preparedCodexLogin struct {
	Identity      preparedCodexIdentity
	ExpiresAt     time.Time
	Credential    []byte
	BrowserReview string `json:",omitempty"`
	PreparedID    string `json:",omitempty"`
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
	store, pendingLock, err := app.lockPreparedCodexStore(ctx, name)
	if err != nil {
		return report, err
	}
	defer pendingLock.Release()
	defer store.close()

	report = sharedCodexReloginReport(name)
	switch action {
	case constants.ReloginPrepare:
		return app.prepareCodexLogin(ctx, store, name, app.codexBrowserStager(run, false), false)
	case constants.ReloginDiscard:
		if err := store.discard(ctx); err != nil {
			return report, err
		}
		report.Status = constants.ReloginStatusDiscarded
	case constants.ReloginApply:
		if ctx.Err() != nil {
			return report, preparedCodexApplyCancelled()
		}
		leases, fence, err := app.acquireCodexReloginLocks(ctx, name, store)
		if err != nil {
			if exitOf(err) == constants.ExitLockBusy && app.hasRunningCodexReference(name) {
				return app.applyRunningPreparedCodexLogin(ctx, store, name, err)
			}
			return report, err
		}
		defer releaseLocks(leases)
		defer fence.close()
		store.fence = fence
		return app.applyPreparedCodexLogin(ctx, store, name, nil)
	}
	return report, nil
}

type preparedCodexStore struct {
	backend  secret.Backend
	key      string
	ordinary bool
	current  func(context.Context) bool
	fileRoot *os.Root
	fence    *codexStoreFence
}

func (s preparedCodexStore) close() {
	if s.fileRoot != nil {
		_ = s.fileRoot.Close()
	}
}

func (s preparedCodexStore) check(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.fence != nil && !s.fence.current(ctx) || s.current != nil && !s.current(ctx) {
		return errReviewedChromeProfileChanged()
	}
	return nil
}

func (s preparedCodexStore) stage(ctx context.Context, name string, login codexBrowserStaging) (managedBrowserCredential, error) {
	if err := s.check(ctx); err != nil {
		return managedBrowserCredential{}, err
	}
	staged, err := login(adapter.WithBrowserLoginAuthorization(ctx, s.check), name)
	if err != nil {
		return managedBrowserCredential{}, err
	}
	authorize := staged.authorize
	staged.authorize = func(ctx context.Context) bool {
		return s.check(ctx) == nil && (authorize == nil || authorize(ctx))
	}
	return staged, nil
}

func (s preparedCodexStore) withBackend(ctx context.Context, operate func(secret.Backend) error) error {
	if err := s.check(ctx); err != nil {
		return err
	}
	backend := s.backend
	if s.fileRoot != nil {
		var err error
		backend, err = secret.FileBackendAt(backend, s.key, s.fileRoot)
		if err != nil {
			return preparedCodexStoreError()
		}
	}
	if err := operate(backend); err != nil {
		return err
	}
	return s.check(ctx)
}

func (s preparedCodexStore) set(ctx context.Context, value []byte) error {
	var attempted bool
	err := s.withBackend(ctx, func(backend secret.Backend) error {
		attempted = true
		if err := backend.Set(ctx, s.key, value); err != nil {
			return preparedCodexStoreError()
		}
		return nil
	})
	if err != nil && attempted && s.ordinary {
		return errf(constants.ExitSecretStore, "The ordinary Codex approval may be in the secret store. Use --scope global --browser-login discard to remove it.").
			withReason(constants.ReloginReasonOrdinaryPreparationUnconfirmed)
	}
	return err
}

func (s preparedCodexStore) consume(ctx context.Context, approved preparedCodexLogin) error {
	if err := s.confirm(ctx, approved); err != nil {
		return err
	}
	return s.delete(ctx)
}

func (s preparedCodexStore) confirm(ctx context.Context, approved preparedCodexLogin) error {
	current, err := s.read(ctx)
	if err != nil {
		return err
	}
	if current.PreparedID != approved.PreparedID || current.Identity != approved.Identity ||
		current.BrowserReview != approved.BrowserReview || !current.ExpiresAt.Equal(approved.ExpiresAt) ||
		!bytes.Equal(current.Credential, approved.Credential) {
		return errReviewedChromeProfileChanged()
	}
	return nil
}

// discard removes the saved approval. A reviewed ID from discard:<id> limits
// it to that approval, so a stale client cannot remove a newer one: a missing
// approval reports prepared_login_unavailable with exit 7. Only a verified
// different ID reports prepared_login_changed.
func (s preparedCodexStore) discard(ctx context.Context) error {
	if expected, _ := ctx.Value(reviewedPreparedCodexLoginKey{}).(string); expected != "" {
		current, err := s.read(ctx)
		if err != nil {
			return err
		}
		if !validDedicatedChromeHex(current.PreparedID, 16) {
			return preparedCodexChanged()
		}
		if current.PreparedID != expected {
			return errf(constants.ExitUnsafeRefused, "A different prepared Codex login is saved. It was left in place.").
				withReason(constants.ReloginReasonPreparedChanged)
		}
	}
	return s.delete(ctx)
}

func (s preparedCodexStore) delete(ctx context.Context) error {
	return s.withBackend(ctx, func(backend secret.Backend) error {
		if err := backend.Delete(ctx, s.key); err != nil {
			return preparedCodexStoreError()
		}
		return nil
	})
}

func (app *App) lockPreparedCodexStore(ctx context.Context, name string) (preparedCodexStore, *lock.Lock, error) {
	return app.lockPreparedCodexStoreAt(ctx, name, nil)
}

func (app *App) lockPreparedCodexStoreAt(ctx context.Context, name string, fence *codexStoreFence) (preparedCodexStore, *lock.Lock, error) {
	return app.lockPreparedCodexStoreForScope(ctx, name, false, fence)
}

func (app *App) lockPreparedCodexStoreForScope(ctx context.Context, name string, ordinary bool, fence *codexStoreFence) (preparedCodexStore, *lock.Lock, error) {
	var dataDir string
	var root *os.Root
	if fence == nil {
		var err error
		dataDir, err = filepath.EvalSymlinks(app.Paths.DataDir)
		if err != nil {
			return preparedCodexStore{}, nil, preparedCodexStoreError()
		}
		root, err = openCodexRoot(dataDir)
		if err != nil {
			return preparedCodexStore{}, nil, preparedCodexStoreError()
		}
		defer root.Close()
	} else {
		if !fence.current(ctx) {
			return preparedCodexStore{}, nil, errCodexStoreFenceChanged()
		}
		dataDir, root = fence.data, fence.dataRoot
	}
	pendingLock, source, err := acquirePreparedCodexLockAt(ctx, dataDir, name, root)
	if err != nil {
		return preparedCodexStore{}, nil, err
	}
	scoped := *app
	scoped.Paths.DataDir = dataDir
	store, err := scoped.preparedCodexStoreForScope(name, ordinary)
	if err != nil {
		pendingLock.Release()
		return preparedCodexStore{}, nil, err
	}
	var fileStoreCurrent func() bool
	if parent, ok := secret.FileBackendParent(store.backend, store.key); ok {
		store.fileRoot, fileStoreCurrent, err = bindPreparedCodexFileParent(dataDir, parent, root)
		if err != nil {
			pendingLock.Release()
			return preparedCodexStore{}, nil, err
		}
	}
	store.fence = fence
	store.current = func(ctx context.Context) bool {
		current, err := filepath.EvalSymlinks(app.Paths.DataDir)
		return err == nil && current == dataDir && source.current(ctx) && (fileStoreCurrent == nil || fileStoreCurrent())
	}
	if store.check(ctx) != nil {
		store.close()
		pendingLock.Release()
		return preparedCodexStore{}, nil, errReviewedChromeProfileChanged()
	}
	return store, pendingLock, nil
}

func bindPreparedCodexFileParent(dataDir, parent string, anchor *os.Root) (*os.Root, func() bool, error) {
	relative, err := filepath.Rel(dataDir, parent)
	if err != nil {
		return nil, nil, preparedCodexStoreError()
	}
	root, info, err := openCodexRootDir(anchor, dataDir, relative, createCodexDir)
	if err != nil {
		return nil, nil, preparedCodexStoreError()
	}
	if info.Mode() != os.ModeDir|0o700 {
		root.Close()
		return nil, nil, preparedCodexStoreError()
	}
	return root, func() bool {
		path, err := filepath.EvalSymlinks(parent)
		if err != nil || path != parent {
			return false
		}
		current, err := codexSharedEntry(parent, true, false)
		return err == nil && current.Mode() == os.ModeDir|0o700 && os.SameFile(info, current)
	}, nil
}

func (app *App) preparedCodexStore(name string) (preparedCodexStore, error) {
	return app.preparedCodexStoreForScope(name, false)
}

func (app *App) preparedCodexStoreForScope(name string, ordinary bool) (preparedCodexStore, error) {
	backend, err := app.secretBackend()
	if err != nil {
		return preparedCodexStore{}, err
	}
	key, err := app.preparedCodexSecretKeyForScope(name, ordinary)
	if err != nil {
		return preparedCodexStore{}, err
	}
	return preparedCodexStore{backend: backend, key: key, ordinary: ordinary}, nil
}

func (app *App) acquirePreparedCodexLock(ctx context.Context, name string) (*lock.Lock, error) {
	dataDir, err := filepath.EvalSymlinks(app.Paths.DataDir)
	if err != nil {
		return nil, preparedCodexStoreError()
	}
	held, _, err := acquirePreparedCodexLockAt(ctx, dataDir, name, nil)
	return held, err
}

func acquirePreparedCodexLockAt(ctx context.Context, dataDir, name string, root *os.Root) (*lock.Lock, *quotaSourceFile, error) {
	if !config.ValidFileName(name) {
		return nil, nil, errf(constants.ExitUsage, "invalid account name")
	}
	// The data directory identifies the approval even if clients use
	// different XDG_RUNTIME_DIR values.
	var source quotaSourceFile
	path := lock.Path(dataDir, "codex-prepared-login-"+name)
	var file *os.File
	var err error
	if root == nil {
		file, err = source.open(ctx, path, true, nil, true)
	} else {
		file, err = source.openInRoot(ctx, root, path, true, true)
	}
	if err != nil {
		return nil, nil, preparedCodexStoreError()
	}
	held, err := lock.AcquireFile(file)
	if errors.Is(err, lock.ErrBusy) {
		return nil, nil, errf(constants.ExitLockBusy, "another prepared Codex login operation is in progress")
	}
	if err != nil {
		return nil, nil, preparedCodexStoreError()
	}
	if !source.current(ctx) {
		held.Release()
		return nil, nil, preparedCodexStoreError()
	}
	return held, &source, nil
}

func (s preparedCodexStore) read(ctx context.Context) (preparedCodexLogin, error) {
	var pending preparedCodexLogin
	var raw []byte
	var found bool
	err := s.withBackend(ctx, func(backend secret.Backend) error {
		var err error
		raw, found, err = backend.Get(ctx, s.key)
		if err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		var refused *cmdError
		if errors.As(err, &refused) {
			return pending, refused
		}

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

func (app *App) preparedCodexProfileCurrent(ctx context.Context, name string, pending preparedCodexLogin) bool {
	if expected, _ := ctx.Value(reviewedPreparedCodexLoginKey{}).(string); expected != "" &&
		(!validDedicatedChromeHex(expected, 16) || pending.PreparedID != expected) {
		return false
	}
	if pending.BrowserReview == "" {
		return app.Env.Getenv(reviewedChromeProfileEnv) == ""
	}
	return app.matchesChromeReview(ctx, constants.ToolCodex, name, pending.BrowserReview)
}

func preparedCodexUnavailable(err error) bool {
	var commandErr *cmdError
	return errors.As(err, &commandErr) && commandErr.reason == constants.ReloginReasonPreparedUnavailable
}

func (app *App) applyPreparedCodexLogin(ctx context.Context, store preparedCodexStore, name string, browser codexBrowserStaging) (managedCodexReloginReport, error) {
	pending, pendingErr := store.read(ctx)
	return app.applyPreparedCodexCredential(ctx, store, name, browser, pending, pendingErr)
}

func (app *App) applyPendingManagedCodexLoginUnderLease(ctx context.Context, name string, fence *codexStoreFence) (managedCodexReloginReport, bool, error) {
	var report managedCodexReloginReport
	store, pendingLock, err := app.lockPreparedCodexStoreAt(ctx, name, fence)
	if err != nil {
		return report, false, err
	}
	defer pendingLock.Release()
	defer store.close()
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
	report, err := app.applyManagedCodexLogin(ctx, name, store.fence, func(observed preservationObservation, capture []byte) (managedBrowserCredential, error) {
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
		if err == nil && !app.preparedCodexProfileCurrent(ctx, name, pending) {
			return managedBrowserCredential{}, errReviewedChromeProfileChanged()
		}
		if err == nil {
			usingPrepared = true
			return managedBrowserCredential{payload: pending.Credential, expiresAt: pending.ExpiresAt, authorize: func(ctx context.Context) bool {
				return store.confirm(ctx, pending) == nil && app.preparedCodexProfileCurrent(ctx, name, pending)
			}}, nil
		}
		if browser != nil && preparedCodexUnavailable(err) && ctx.Err() == nil {
			return browser(ctx, name)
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
		if err := store.consume(cleanup, pending); err != nil {
			warnf("the Codex login was applied, but its prepared copy could not be removed")
		}
	}
	return report, err
}

func (app *App) preparedCodexSecretKey(name string) (string, error) {
	return app.preparedCodexSecretKeyForScope(name, false)
}

func (app *App) preparedCodexSecretKeyForScope(name string, ordinary bool) (string, error) {
	dataRoot, err := preservationFileTarget(app.Paths.DataDir)
	if err != nil {
		return "", preparedCodexStoreError()
	}
	root := sha256.Sum256([]byte(dataRoot))
	prefix := secret.NSPreparedLogin + "/" + hex.EncodeToString(root[:]) + "/"
	if ordinary {
		prefix += constants.ReloginScopeGlobal + "/"
	}
	return prefix + name, nil
}

func (app *App) deletePreparedCodexLogin(ctx context.Context, backend secret.Backend, name string) error {
	for _, ordinary := range []bool{false, true} {
		key, err := app.preparedCodexSecretKeyForScope(name, ordinary)
		if err != nil {
			return err
		}
		if err := backend.Delete(ctx, key); err != nil {
			return preparedCodexStoreError()
		}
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
	if err := app.checkReviewedChromeProfile(ctx, constants.ToolCodex, name); err != nil {
		return report, err
	}
	origin, spec, err := app.codexSharedStoreOrigin(ctx, name)
	if err != nil {
		return report, err
	}
	observed, err := readPreservationObservation(ctx, app.Env.Keychain(), origin, spec)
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
		ready := err == nil && validDedicatedChromeHex(pending.PreparedID, 16) &&
			pending.matches(observed, capture, app.Now()) && app.preparedCodexProfileCurrent(ctx, name, pending) &&
			ad.BrowserCredentialMatches(pending.Credential, expected, app.Now())
		refreshed, err := app.refreshRunningManagedCodexRoute(ctx, name, runningManagedCodexOptions{browser: true, pending: ready, browserPeer: &browserPeer, store: store})
		if err == nil {
			return refreshed, nil
		}
		if !errors.Is(err, errManagedCodexBrowserNeeded) {
			return refreshed, err
		}
		if !current() {
			return report, preparedCodexChanged()
		}
		report.UnverifiedCodexVersion = refreshed.UnverifiedCodexVersion
		if ready && app.Now().Before(pending.ExpiresAt) && ad.BrowserCredentialMatches(pending.Credential, expected, app.Now()) {
			if err := store.confirm(ctx, pending); err != nil {
				return report, err
			}
			if !app.preparedCodexProfileCurrent(ctx, name, pending) {
				return report, errReviewedChromeProfileChanged()
			}
			if !current() || !app.Now().Before(pending.ExpiresAt) || !ad.BrowserCredentialMatches(pending.Credential, expected, app.Now()) {
				return report, preparedCodexChanged()
			}
			report.PreparedID, report.ExpiresAt = pending.PreparedID, pending.ExpiresAt
			return report, nil
		}
	}
	staged, err := store.stage(ctx, name, stage)
	if err != nil {
		return report, err
	}
	if staged.authorize != nil && !staged.authorize(ctx) {
		return report, errReviewedChromeProfileChanged()
	}
	if !current() || !ad.BrowserCredentialMatches(staged.payload, expected, app.Now()) {
		return report, preparedCodexChanged()
	}
	if browserPeer.generation != "" {
		applied, attempted, err := app.tryApplyRunningCodexBrowserLogin(ctx, name, browserPeer, observed, capture, staged, expected)
		if attempted {
			return applied, err
		}
		report.UnverifiedCodexVersion = applied.UnverifiedCodexVersion
		if staged.authorize != nil && !staged.authorize(ctx) {
			return report, errReviewedChromeProfileChanged()
		}
		if !current() {
			return report, preparedCodexChanged()
		}
	}
	if staged.browserReview == "" || !app.matchesChromeReview(ctx, constants.ToolCodex, name, staged.browserReview) {
		return report, errReviewedChromeProfileChanged()
	}
	return app.savePreparedCodexLogin(ctx, store, report, identity, staged)
}

func (app *App) savePreparedCodexLogin(ctx context.Context, store preparedCodexStore, report managedCodexReloginReport, identity preparedCodexIdentity, staged managedBrowserCredential) (managedCodexReloginReport, error) {
	var id [16]byte
	rand.Read(id[:])
	pending := preparedCodexLogin{
		Identity: identity, ExpiresAt: app.Now().Add(preparedCodexLoginLifetime),
		Credential: staged.payload, BrowserReview: staged.browserReview, PreparedID: hex.EncodeToString(id[:]),
	}
	raw, err := json.Marshal(pending)
	if err != nil {
		return report, preparedCodexStoreError()
	}
	if err := store.set(ctx, raw); err != nil {
		return report, err
	}
	report.PreparedID, report.ExpiresAt = pending.PreparedID, pending.ExpiresAt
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
