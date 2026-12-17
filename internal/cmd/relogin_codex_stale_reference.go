package cmd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

type codexStoreFence struct {
	lease                      *lock.Lock
	configuredData, data, home string
	dataRoot, homeRoot         *os.Root
	homeInfo                   fs.FileInfo
	source                     quotaSourceFile
	socketUnused               func(context.Context, string, string) bool
}

func (f *codexStoreFence) close() {
	if f.homeRoot != nil {
		f.homeRoot.Close()
	}
	f.dataRoot.Close()
}

func (f *codexStoreFence) current(ctx context.Context) bool {
	selected, err := filepath.EvalSymlinks(f.configuredData)
	if err != nil || selected != f.data || ctx.Err() != nil || !f.source.current(ctx) {
		return false
	}
	if f.homeRoot == nil {
		return true
	}
	path, err := filepath.EvalSymlinks(f.home)
	if err != nil || path != f.home {
		return false
	}
	info, err := codexSharedEntry(f.home, true, false)
	return err == nil && info.Mode().Perm()&0o077 == 0 && os.SameFile(f.homeInfo, info)
}

func (app *App) lockCodexStoreFence(ctx context.Context, name string) (*codexStoreFence, error) {
	data, err := filepath.EvalSymlinks(app.Paths.DataDir)
	if err != nil {
		return nil, err
	}
	root, err := openCodexRoot(data)
	if err != nil {
		return nil, err
	}
	fence := &codexStoreFence{configuredData: app.Paths.DataDir, data: data, home: app.codexSharedHomeAt(data, name), dataRoot: root}
	fence.socketUnused = runner.CodexSocketUnused
	if app.codexSocketUnusedForTest != nil {
		fence.socketUnused = app.codexSocketUnusedForTest
	}
	file, err := fence.source.openInRoot(ctx, root, lock.Path(data, codexSharedRunLockName(name)), true, true)
	if err != nil {
		fence.close()
		return nil, err
	}
	fence.lease, err = lock.AcquireFile(file)
	if err != nil {
		fence.close()
		if errors.Is(err, lock.ErrBusy) {
			err = errCodexLoginInUse(name)
		}
		return nil, err
	}
	if !fence.current(ctx) {
		fence.lease.Release()
		fence.close()
		return nil, errCodexStoreFenceChanged()
	}
	if err := fence.bindHome(ctx, name, openCodexDir); err != nil && !errors.Is(err, fs.ErrNotExist) {
		fence.lease.Release()
		fence.close()
		return nil, err
	}
	return fence, nil
}

func openCodexRoot(path string) (*os.Root, error) {
	expected, err := codexSharedEntry(path, true, false)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	info, err := root.Stat(".")
	if err != nil || !os.SameFile(info, expected) {
		root.Close()
		return nil, errCodexStoreFenceChanged()
	}
	return root, nil
}

func (f *codexStoreFence) bindHome(ctx context.Context, name string, mode codexDirMode) error {
	if _, selected := ctx.Value(codexRunSelectionKey{}).(codexRunSelection); mode == createCodexHome && selected {
		return errCodexReloginRunContext()
	}
	root, info, err := openCodexPrivateDir(f.dataRoot, f.data, f.home, mode)
	if err != nil {
		return err
	}
	if err := checkCodexRunSelection(ctx, name, f.home, info); err != nil {
		root.Close()
		return err
	}
	f.homeRoot, f.homeInfo = root, info
	if !f.current(ctx) {
		return errCodexStoreFenceChanged()
	}
	return nil
}

// openCodexPrivateDir opens path, a directory below data that only the user can
// reach. anchor is data.
func openCodexPrivateDir(anchor *os.Root, data, path string, mode codexDirMode) (*os.Root, fs.FileInfo, error) {
	relative, err := filepath.Rel(data, path)
	if err != nil {
		return nil, nil, err
	}
	root, info, err := openCodexRootDir(anchor, data, relative, mode)
	if err != nil {
		return nil, nil, err
	}
	if info.Mode().Perm()&0o077 != 0 {
		root.Close()
		return nil, nil, errf(constants.ExitUnsafeRefused, "unsafe Codex shared-config path: %s", path)
	}
	return root, info, nil
}

type codexDirMode int

const (
	openCodexDir codexDirMode = iota
	createCodexDir
	createDurableCodexDir
	createCodexHome
)

func openCodexRootDir(anchor *os.Root, base, relative string, mode codexDirMode) (*os.Root, fs.FileInfo, error) {
	if !filepath.IsLocal(relative) || relative == "." {
		return nil, nil, fs.ErrInvalid
	}
	root := anchor
	var info fs.FileInfo
	parts := strings.Split(relative, string(filepath.Separator))
	for i, leaf := range parts {
		base = filepath.Join(base, leaf)
		step := mode
		if mode == createCodexHome && i < len(parts)-1 {
			step = createCodexDir
		}
		next, opened, err := openCodexChildDir(root, base, leaf, step)
		if root != anchor {
			root.Close()
		}
		if err != nil {
			return nil, nil, err
		}
		root, info = next, opened
	}
	return root, info, nil
}

func openCodexChildDir(parent *os.Root, path, leaf string, mode codexDirMode) (*os.Root, fs.FileInfo, error) {
	expected, err := parent.Lstat(leaf)
	if mode == createCodexHome && err == nil {
		return nil, nil, errCodexStoreFenceChanged()
	}
	if errors.Is(err, fs.ErrNotExist) && mode != openCodexDir {
		dir, openErr := parent.Open(".")
		if openErr != nil {
			return nil, nil, openErr
		}
		defer dir.Close()
		created, createErr := createReviewedPrivateDir(int(dir.Fd()), leaf)
		switch {
		case createErr == nil:
			defer created.Close()
			expected, err = created.Stat()
			if err != nil {
				return nil, nil, err
			}
		case errors.Is(createErr, fs.ErrExist) && mode == createCodexHome:
			return nil, nil, errCodexStoreFenceChanged()
		case errors.Is(createErr, fs.ErrExist):
			expected, err = parent.Lstat(leaf)
			if err != nil {
				return nil, nil, err
			}
		default:
			return nil, nil, createErr
		}
	}
	if err != nil {
		return nil, nil, err
	}
	if err := checkCodexSharedEntry(path, expected, true, false); err != nil {
		return nil, nil, err
	}
	if mode == createDurableCodexDir {
		if err := patch.SyncRoot(parent); err != nil {
			return nil, nil, err
		}
	}
	root, err := parent.OpenRoot(leaf)
	if err != nil {
		return nil, nil, err
	}
	info, err := root.Stat(".")
	if err != nil || !os.SameFile(info, expected) {
		root.Close()
		return nil, nil, errCodexStoreFenceChanged()
	}
	return root, info, nil
}

func (app *App) acquireCodexReloginLocks(ctx context.Context, name string, store preparedCodexStore) ([]*lock.Lock, *codexStoreFence, error) {
	return app.acquireCodexSharedCredentialLocksChecked(ctx, name, func(fence *codexStoreFence) error {
		if fence.homeRoot == nil {
			return errf(constants.ExitNotFound, "the %s store is unavailable for %s/%s", constants.ReloginScopeSharedRun, constants.ToolCodex, name).
				withReason(constants.ReloginReasonUnavailable)
		}
		current := func(ctx context.Context) bool { return fence.current(ctx) && store.check(ctx) == nil }
		if !current(ctx) {
			return errReviewedChromeProfileChanged()
		}
		err := checkCodexSharedCredentialIdleAt(fence.homeRoot, fence.home)
		if err == nil || app.Env.GOOS != "darwin" {
			return err
		}
		origin, _, info, scopeErr := app.inspectCodexSharedStore(ctx, name)
		if scopeErr != nil || origin.ConfigDir != fence.home || !os.SameFile(info, fence.homeInfo) || !current(ctx) {
			return err
		}
		var source quotaSourceFile
		raw, readErr := fence.readReference(ctx, &source)
		if readErr != nil || parseCodexTUIReference(raw).mode != constants.RunConnectionTerminalLocal ||
			!fence.retireOrphanedReference(ctx, raw, &source, current) {
			return err
		}
		if !current(ctx) {
			return errReviewedChromeProfileChanged()
		}
		return checkCodexSharedCredentialIdleAt(fence.homeRoot, fence.home)
	})
}

// A remaining runtime directory can hold a live engine or PID evidence.
// Missing runtime files alone cannot rule out a surviving engine.
func (f *codexStoreFence) retireOrphanedReference(ctx context.Context, raw string, source *quotaSourceFile, scopeCurrent func(context.Context) bool) bool {
	ref := parseCodexTUIReference(raw)
	key, err := hex.DecodeString(ref.key)
	if err != nil || len(key) != sha256.Size ||
		(ref.mode != constants.RunConnectionTerminalLocal && ref.mode != constants.RunConnectionShared) ||
		raw != ref.socket+"\n"+ref.key+"\n"+ref.mode ||
		filepath.Clean(ref.socket) != ref.socket || !errors.Is(validateCodexTUIDir(ref.socket), fs.ErrNotExist) {
		return false
	}
	return scopeCurrent(ctx) && source.current(ctx) && f.socketUnused(ctx, ref.socket, f.home) &&
		f.removeReferenceAfterRuntimeGone(ctx, ref.socket, source, scopeCurrent)
}

func (f *codexStoreFence) readReference(ctx context.Context, source *quotaSourceFile) (string, error) {
	path := filepath.Join(f.home, codexTUIReference)
	file, err := source.openInRoot(ctx, f.homeRoot, path, true, false)
	if err != nil {
		return "", err
	}
	return readOpenedCodexPrivateRecord(ctx, source, file, int64(codexTUIReferenceLimit))
}

func (f *codexStoreFence) removeReferenceAfterRuntimeGone(ctx context.Context, socket string, source *quotaSourceFile, scopeCurrent func(context.Context) bool) bool {
	dir, err := f.homeRoot.Open(".")
	if err != nil {
		return false
	}
	defer dir.Close()
	var current unix.Stat_t
	return scopeCurrent(ctx) &&
		unix.Fstatat(int(dir.Fd()), codexTUIReference, &current, unix.AT_SYMLINK_NOFOLLOW) == nil &&
		sameQuotaSourceFile(current, source.file) && errors.Is(validateCodexTUIDir(socket), fs.ErrNotExist) &&
		ctx.Err() == nil && f.homeRoot.Remove(codexTUIReference) == nil
}
