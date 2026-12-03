package cmd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

type codexStoreFence struct {
	lease   *lock.Lock
	home    string
	current func(context.Context) bool
}

func (app *App) lockCodexStoreFence(ctx context.Context, name string) (codexStoreFence, error) {
	if app.Env.GOOS != "darwin" {
		return codexStoreFence{}, nil
	}
	data, err := filepath.EvalSymlinks(app.Paths.DataDir)
	if err != nil {
		return codexStoreFence{}, err
	}
	var source quotaSourceFile
	file, err := source.open(ctx, lock.Path(data, codexSharedRunLockName(name)), true, nil, true)
	if err != nil {
		return codexStoreFence{}, err
	}
	held, err := lock.AcquireFile(file)
	if errors.Is(err, lock.ErrBusy) {
		return codexStoreFence{}, errf(constants.ExitLockBusy, "another Codex shared-config run is using %s; retry after it exits", name)
	}
	if err != nil {
		return codexStoreFence{}, err
	}
	current := func(ctx context.Context) bool {
		selected, err := filepath.EvalSymlinks(app.Paths.DataDir)
		return err == nil && selected == data && source.current(ctx) && ctx.Err() == nil
	}
	if !current(ctx) {
		held.Release()
		return codexStoreFence{}, errReviewedChromeProfileChanged()
	}
	return codexStoreFence{lease: held, home: app.codexSharedHomeAt(data, name), current: current}, nil
}

func (app *App) acquireCodexReloginLocks(ctx context.Context, name string, store preparedCodexStore) ([]*lock.Lock, error) {
	var fence codexStoreFence
	leases, err := app.acquireCodexSharedCredentialLocksChecked(name, func(home string) error {
		err := checkCodexSharedCredentialIdle(home)
		if app.Env.GOOS != "darwin" {
			return err
		}
		var fenceErr error
		fence, fenceErr = app.lockCodexStoreFence(ctx, name)
		if fenceErr != nil {
			return fenceErr
		}
		current := func(ctx context.Context) bool { return fence.current(ctx) && store.check(ctx) == nil }
		if err == nil {
			resolved, resolveErr := filepath.EvalSymlinks(home)
			if resolveErr != nil || resolved != fence.home || !current(ctx) {
				return errReviewedChromeProfileChanged()
			}
			return nil
		}
		origin, _, info, scopeErr := app.inspectCodexSharedStore(ctx, name)
		if scopeErr != nil || origin.ConfigDir != fence.home || !current(ctx) ||
			!app.retireOrphanedCodexReference(ctx, origin.ConfigDir, info, current) {
			return err
		}
		return checkCodexSharedCredentialIdle(home)
	})
	if err != nil {
		fence.lease.Release()
	} else if fence.lease != nil {
		leases = append(leases, fence.lease)
	}
	return leases, err
}

// The caller holds the credential and data-root publication leases. A remaining runtime
// directory can hold a live engine or PID evidence, so leave it to the
// launcher's recovery path. Missing runtime files alone cannot rule out an
// engine that survived its guard and lost its socket directory.
func (app *App) retireOrphanedCodexReference(ctx context.Context, home string, info fs.FileInfo, scopeCurrent func(context.Context) bool) bool {
	identity, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return false
	}
	path := filepath.Join(home, codexTUIReference)
	var source quotaSourceFile
	raw, err := readCodexPrivateRecordTracked(ctx, &source, path, int64(codexTUIReferenceLimit))
	if err != nil || int64(source.dir.Dev) != int64(identity.Dev) || source.dir.Ino != identity.Ino {
		return false
	}
	ref := parseCodexTUIReference(raw)
	key, err := hex.DecodeString(ref.key)
	if err != nil || len(key) != sha256.Size || ref.mode != constants.RunConnectionTerminalLocal ||
		raw != ref.socket+"\n"+ref.key+"\n"+ref.mode ||
		filepath.Clean(ref.socket) != ref.socket || !errors.Is(validateCodexTUIDir(ref.socket), fs.ErrNotExist) {
		return false
	}
	processAbsent := runner.CodexSocketUnused
	if app.codexSocketUnusedForTest != nil {
		processAbsent = app.codexSocketUnusedForTest
	}
	if !processAbsent(ctx, ref.socket, home) {
		return false
	}
	dir, parent, err := source.openParent(ctx, path)
	if err != nil {
		return false
	}
	defer unix.Close(dir)
	var current unix.Stat_t
	return scopeCurrent(ctx) && parent.Dev == source.dir.Dev && parent.Ino == source.dir.Ino &&
		unix.Fstatat(dir, codexTUIReference, &current, unix.AT_SYMLINK_NOFOLLOW) == nil &&
		sameQuotaSourceFile(current, source.file) && errors.Is(validateCodexTUIDir(ref.socket), fs.ErrNotExist) &&
		unix.Unlinkat(dir, codexTUIReference, 0) == nil
}
