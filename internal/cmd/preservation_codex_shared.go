package cmd

import (
	"context"
	"crypto/rand"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/artifact"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/preservation"
	"github.com/webkaz-labs/kagikae/internal/secret"
)

func (app *App) acquirePreservationOriginLease(origin preservation.Origin) (func(), error) {
	switch origin.Mode {
	case constants.ReloginScopeSharedRun:
		return app.acquireCodexSharedCredentialLease(origin.BoundAccount)
	case constants.PreservationModeClaudePlaintext:
		return app.acquireClaudePlaintextLock(origin.Locator.Target)
	}
	pinLock, err := app.acquirePinLock(origin.Directory)
	if err != nil {
		return nil, err
	}
	return func() { pinLock.Release() }, nil
}

func (app *App) acquireCodexSharedCredentialLease(name string) (func(), error) {
	locks, err := app.acquireCodexSharedCredentialLocks(name)
	if err != nil {
		return nil, err
	}
	return func() { releaseLocks(locks) }, nil
}

func (app *App) acquireCodexSharedCredentialLocks(name string) ([]*lock.Lock, error) {
	locks, fence, err := app.acquireCodexSharedCredentialLocksChecked(context.Background(), name, func(fence *codexStoreFence) error {
		return checkCodexSharedCredentialIdleAt(fence.homeRoot, fence.home)
	})
	if err == nil {
		fence.close()
	}
	return locks, err
}

func (app *App) acquireCodexSharedCredentialLocksChecked(ctx context.Context, name string, check func(*codexStoreFence) error) ([]*lock.Lock, *codexStoreFence, error) {
	if !config.ValidFileName(name) {
		return nil, nil, errf(constants.ExitUsage, "invalid account name")
	}
	lifecycle, err := app.acquireIsolationLifecycleReaders([]string{constants.ToolCodex})
	if err != nil {
		return nil, nil, err
	}
	lease, err := app.acquireNamedLock(codexSharedRunLockName(name),
		"another Codex shared-config run is using %s; retry after it exits", name)
	if err != nil {
		releaseLocks(lifecycle)
		return nil, nil, err
	}
	locks := append([]*lock.Lock{lease}, lifecycle...)
	fence, err := app.lockCodexStoreFence(ctx, name)
	if err != nil {
		releaseLocks(locks)
		return nil, nil, err
	}
	locks = append(locks, fence.lease)
	if err := check(fence); err != nil {
		fence.close()
		releaseLocks(locks)
		return nil, nil, err
	}
	return locks, fence, nil
}

func checkCodexSharedCredentialIdle(home string) error {
	return checkCodexSharedCredentialIdleAt(nil, home)
}

func checkCodexSharedCredentialIdleAt(root *os.Root, home string) error {
	// The socket directory can outlive its guard and credential lease.
	// Restore leaves recovery of that server to the launch path and the
	// scheduled renewal (ensureCodexTUIStopped). Manual relogin has a separate
	// stale reference check.
	if _, err := codexSharedLstat(root, filepath.Join(home, codexTUIReference)); !errors.Is(err, fs.ErrNotExist) {
		return errf(constants.ExitLockBusy, "the previous Codex shared app-server has not finished cleanup")
	}
	return nil
}

func (app *App) resolvePreservationOrigin(ctx context.Context, recorded preservation.Origin) (preservation.Origin, artifact.Spec, error) {
	switch recorded.Mode {
	case constants.ReloginScopeSharedRun:
		return app.codexSharedPreservationOrigin(ctx, recorded.BoundAccount)
	case constants.PreservationModeClaudePlaintext:
		return app.claudePlaintextOrigin(recorded.Locator.Target)
	}
	return app.preservationOrigin(ctx, recorded.Directory, recorded.Tool)
}

// codexSharedPreservationOrigin resolves the registered account's store while
// the caller holds the shared-run credential lease.
func (app *App) codexSharedPreservationOrigin(ctx context.Context, name string) (preservation.Origin, artifact.Spec, error) {
	origin, spec, err := app.codexSharedStoreOrigin(ctx, name)
	if err != nil {
		return preservation.Origin{}, artifact.Spec{}, err
	}
	if err := checkCodexSharedCredentialIdle(origin.ConfigDir); err != nil {
		return preservation.Origin{}, artifact.Spec{}, err
	}
	if codexQuotaResidentWriter(codex.Codex{}, origin.ConfigDir) {
		return preservation.Origin{}, artifact.Spec{}, errf(constants.ExitLockBusy, "Close the Codex daemon for this shared-config store and retry.").
			withReason(constants.ReloginReasonUnavailable)
	}
	return origin, spec, nil
}

func (app *App) codexSharedStoreOrigin(ctx context.Context, name string) (preservation.Origin, artifact.Spec, error) {
	origin, spec, _, err := app.inspectCodexSharedStore(ctx, name)
	return origin, spec, err
}

func (app *App) inspectCodexSharedStore(ctx context.Context, name string) (preservation.Origin, artifact.Spec, fs.FileInfo, error) {
	fail := func() (preservation.Origin, artifact.Spec, fs.FileInfo, error) {
		return preservation.Origin{}, artifact.Spec{}, nil, errf(constants.ExitUnsafeRefused,
			"cannot verify the %s store for %s/%s; use --scope to inspect another store", constants.ReloginScopeSharedRun, constants.ToolCodex, name).
			withReason(constants.ReloginReasonUnavailable)
	}
	if !config.ValidFileName(name) || ctx.Err() != nil {
		return fail()
	}
	capture, found, err := account.Load(app.Paths.AccountDir(constants.ToolCodex, name))
	if err != nil || !found || capture.Tool != constants.ToolCodex || capture.Name != name {
		return fail()
	}
	spec, err := app.codexSharedCredentialSpec(ctx, name)
	if unavailable := codexSharedUnavailable(err); unavailable != nil {
		return preservation.Origin{}, artifact.Spec{}, nil, unavailable
	}
	if err != nil || spec.Target == "" || spec.Kind != constants.KindFile {
		return fail()
	}
	home := filepath.Dir(spec.Target)
	info, err := codexSharedEntry(home, true, false)
	if err != nil || info.Mode().Perm() != 0o700 {
		return fail()
	}
	if err := checkCodexRunSelection(ctx, name, home, info); err != nil {
		return preservation.Origin{}, artifact.Spec{}, nil, err
	}
	return preservation.Origin{
		Directory: home, Tool: constants.ToolCodex, BoundAccount: name,
		Mode: constants.ReloginScopeSharedRun, ConfigDir: home,
		Locator: preservation.Locator{Name: spec.Name, Kind: spec.Kind, Target: spec.Target},
	}, spec, info, nil
}

// sharedCodexCapture is readSharedCodexCapture for a caller that only compares:
// a login kae cannot read is like none.
func (app *App) sharedCodexCapture(ctx context.Context, name string) []byte {
	payload, _ := app.readSharedCodexCapture(ctx, name)
	return payload
}

// readSharedCodexCapture is the saved login of codex/name, or nil when it is not
// one that Codex keeps in auth.json. A secret store kae cannot read is an error of
// its own: it says nothing about the login.
func (app *App) readSharedCodexCapture(ctx context.Context, name string) ([]byte, error) {
	backend, err := app.secretBackend()
	if err != nil {
		return nil, err
	}
	ctx = context.WithValue(ctx, rebindCaptureCheckKey{}, true)
	_, payload, kind, err := app.snapshotCredential(ctx, backend, constants.ToolCodex, name, credentialArtifactName(constants.ToolCodex))
	var classified *cmdError
	switch {
	case err == nil, ctx.Err() != nil, errors.As(err, &classified):
	default:
		err = errf(constants.ExitSecretStore, "kae could not read the saved login for codex/%s from the secret store: %w", name, err)
	}
	if err != nil || (kind != "" && kind != constants.KindFile) || !codexSharedAuthAllowed(payload) {
		return nil, err
	}
	return payload, nil
}

func (app *App) sharedCodexRestoreMatches(ctx context.Context, name string, payload []byte) bool {
	ad := codex.Codex{}
	saved, savedOK := ad.CapturedQuotaPrincipal(app.sharedCodexCapture(ctx, name))
	prior, priorOK := ad.CapturedQuotaPrincipal(payload)
	return savedOK && priorOK && codexSharedAuthAllowed(payload) && saved.Same(prior)
}

func writeManagedCodexCredential(ctx context.Context, observed *quotaSourceFile, payload []byte, recheck func() error) error {
	return writeManagedCodexCredentialAt(ctx, nil, observed, payload, recheck)
}

func writeManagedCodexCredentialAt(ctx context.Context, root *os.Root, observed *quotaSourceFile, payload []byte, recheck func() error) error {
	var dir int
	var parent unix.Stat_t
	if root != nil {
		held, err := root.Open(".")
		if err != nil {
			return err
		}
		defer held.Close()
		dir = int(held.Fd())
		if err := unix.Fstat(dir, &parent); err != nil {
			return err
		}
	} else {
		var err error
		dir, parent, err = observed.openParent(ctx, observed.path)
		if err != nil {
			return err
		}
		defer unix.Close(dir)
	}
	if parent.Dev != observed.dir.Dev || parent.Ino != observed.dir.Ino {
		return errPreservationMappingChanged
	}
	tmp := ".kae-auth-" + rand.Text()
	fd, err := unix.Openat(dir, tmp, unix.O_WRONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_CREAT|unix.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer unix.Unlinkat(dir, tmp, 0)
	file := os.NewFile(uintptr(fd), tmp)
	writeErr := file.Chmod(patch.CredentialFileMode)
	if writeErr == nil {
		_, writeErr = file.Write(payload)
	}
	if writeErr == nil {
		writeErr = patch.SyncFile(file)
	}
	if closeErr := file.Close(); writeErr == nil {
		writeErr = closeErr
	}
	if writeErr != nil {
		return writeErr
	}
	// Codex takes its home lock before its resolved-target commit lock. The
	// observed auth.json is pinned in this directory and cannot be a symlink.
	lockNames := [...]string{"auth.lock", codexSharedAuthFile + ".lock"}
	var lockInfos [len(lockNames)]fs.FileInfo
	for i, name := range lockNames {
		authLock, err := openManagedCodexCommitLock(dir, name)
		if err != nil {
			return err
		}
		info, err := authLock.Stat()
		if err != nil || checkCodexSharedEntry(name, info, false, false) != nil {
			authLock.Close()
			return errPreservationMappingChanged
		}
		held, err := lock.AcquireFile(authLock)
		if errors.Is(err, lock.ErrBusy) {
			return errf(constants.ExitLockBusy, "Codex is committing a login update. Retry after the update completes.")
		}
		if err != nil {
			return err
		}
		defer held.Close()
		lockInfos[i] = info
	}
	if err := recheck(); err != nil {
		return err
	}
	for i, name := range lockNames {
		lockPath := filepath.Join(filepath.Dir(observed.path), name)
		currentLock, err := codexSharedLstat(root, lockPath)
		if err != nil || !os.SameFile(lockInfos[i], currentLock) || checkCodexSharedEntry(name, currentLock, false, false) != nil {
			return errPreservationMappingChanged
		}
	}
	leaf := filepath.Base(observed.path)
	if !observed.exists {
		return unix.Linkat(dir, tmp, dir, leaf, 0)
	}
	var current unix.Stat_t
	if unix.Fstatat(dir, leaf, &current, unix.AT_SYMLINK_NOFOLLOW) != nil || !sameQuotaSourceFile(current, observed.file) {
		return errPreservationCredentialChanged
	}
	return unix.Renameat(dir, tmp, dir, leaf)
}

func openManagedCodexCommitLock(dir int, name string) (*os.File, error) {
	const lockFlags = unix.O_RDWR | unix.O_NOFOLLOW | unix.O_CLOEXEC | unix.O_NONBLOCK
	lockFD, err := unix.Openat(dir, name, lockFlags|unix.O_CREAT|unix.O_EXCL, 0o600)
	created := err == nil
	if errors.Is(err, unix.EEXIST) {
		lockFD, err = unix.Openat(dir, name, lockFlags, 0)
	}
	if err != nil {
		return nil, errPreservationMappingChanged
	}
	authLock := os.NewFile(uintptr(lockFD), name)
	if created {
		if err := authLock.Chmod(patch.CredentialFileMode); err != nil {
			authLock.Close()
			return nil, err
		}
	}
	return authLock, nil
}

func (app *App) preserveAndWriteManagedCodexLogin(ctx context.Context, observed preservationObservation, fence *codexStoreFence, write func(func(func() error) error) (bool, error)) (string, error) {
	backend, err := app.secretBackend()
	if err != nil {
		return "", err
	}
	store := app.preservationStore(backend)
	var payloadDirectory *preservation.HeldDirectory
	var payloadDirectories []*preservation.HeldDirectory
	if fence != nil {
		if !fence.current(ctx) {
			return "", errCodexStoreFenceChanged()
		}
		if backend.Name() == secret.BackendFile {
			payloadDirectory = &preservation.HeldDirectory{}
			payloadDirectories = []*preservation.HeldDirectory{
				{Path: fence.configuredData, Root: fence.dataRoot}, payloadDirectory,
			}
			defer func() {
				if payloadDirectory.Root != nil {
					payloadDirectory.Root.Close()
				}
			}()
		}
		store.Backend = &codexPreservationBackend{
			Backend: backend, data: app.Paths.DataDir, configuredData: fence.configuredData,
			root: fence.dataRoot, payload: payloadDirectory,
		}
		dir := store.Dir
		if pathWithin(dir, app.Paths.DataDir) {
			dir = app.codexSharedPathAt(fence.data, dir)
		} else {
			dir = runHomeClassificationPath(dir)
		}
		if pathWithin(dir, fence.data) {
			relative, err := filepath.Rel(fence.data, dir)
			if err != nil {
				return "", preservationError(err)
			}
			store.Root, _, err = openCodexRootDir(fence.dataRoot, fence.data, relative, createDurableCodexDir)
			if err != nil {
				return "", preservationError(err)
			}
			defer store.Root.Close()
		}
	}
	result, err := store.SaveAndApply(ctx, observed.origin, observed.live.Data, backend, payloadDirectories, write)
	if result.MaintenanceError != nil {
		warnf("Codex login was updated, but older preserved copies could not be pruned.")
	}
	if errors.Is(err, preservation.ErrIncomplete) {
		err = errors.Join(preservationError(err), preservation.ErrIncomplete)
	} else if err != nil && !errors.Is(err, preservation.ErrDisplaced) {
		err = preservationError(err)
	}
	return result.Record.ID, err
}

type codexPreservationBackend struct {
	secret.Backend
	data           string
	configuredData string
	root           *os.Root
	payload        *preservation.HeldDirectory
	key            string
}

func (b *codexPreservationBackend) bind(key string, mode codexDirMode) (secret.Backend, func(), error) {
	parent, file := secret.FileBackendParent(b.Backend, key)
	if !file {
		return b.Backend, func() {}, nil
	}
	if b.payload != nil && key == b.key {
		backend, err := secret.FileBackendAt(b.Backend, key, b.payload.Root)
		return backend, func() {}, err
	}
	relative, err := filepath.Rel(b.data, parent)
	if err != nil {
		return nil, nil, err
	}
	root, _, err := openCodexRootDir(b.root, b.data, relative, mode)
	if err != nil {
		return nil, nil, err
	}
	backend, err := secret.FileBackendAt(b.Backend, key, root)
	if err != nil {
		root.Close()
		return nil, nil, err
	}
	if b.payload != nil && mode == createDurableCodexDir {
		b.key = key
		*b.payload = preservation.HeldDirectory{Path: filepath.Join(b.configuredData, relative), Root: root}
		return backend, func() {}, nil
	}
	return backend, func() { root.Close() }, nil
}

func (b *codexPreservationBackend) Get(ctx context.Context, key string) ([]byte, bool, error) {
	backend, closeRoot, err := b.bind(key, openCodexDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	defer closeRoot()
	return backend.Get(ctx, key)
}

func (b *codexPreservationBackend) Set(ctx context.Context, key string, value []byte) error {
	backend, closeRoot, err := b.bind(key, createDurableCodexDir)
	if err != nil {
		return err
	}
	defer closeRoot()
	return backend.Set(ctx, key, value)
}

func (b *codexPreservationBackend) Delete(ctx context.Context, key string) error {
	backend, closeRoot, err := b.bind(key, openCodexDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer closeRoot()
	return backend.Delete(ctx, key)
}
