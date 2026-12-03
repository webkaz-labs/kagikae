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

func (app *App) acquireCodexReloginLocks(ctx context.Context, name string) ([]*lock.Lock, error) {
	return app.acquireCodexSharedCredentialLocksChecked(name, func(home string) error {
		err := checkCodexSharedCredentialIdle(home)
		if err == nil || app.Env.GOOS != "darwin" {
			return err
		}
		origin, _, info, scopeErr := app.inspectCodexSharedStore(ctx, name)
		if scopeErr != nil || !app.retireOrphanedCodexReference(ctx, origin.ConfigDir, info) {
			return err
		}
		return checkCodexSharedCredentialIdle(home)
	})
}

// The caller holds the credential and data-root publication leases. A remaining runtime
// directory can hold a live engine or PID evidence, so leave it to the
// launcher's recovery path. Missing runtime files alone cannot rule out an
// engine that survived its guard and lost its socket directory.
func (app *App) retireOrphanedCodexReference(ctx context.Context, home string, info fs.FileInfo) bool {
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
	if !processAbsent(ctx, ref.socket) {
		return false
	}
	dir, parent, err := source.openParent(ctx, path)
	if err != nil {
		return false
	}
	defer unix.Close(dir)
	var current unix.Stat_t
	return ctx.Err() == nil && parent.Dev == source.dir.Dev && parent.Ino == source.dir.Ino &&
		unix.Fstatat(dir, codexTUIReference, &current, unix.AT_SYMLINK_NOFOLLOW) == nil &&
		sameQuotaSourceFile(current, source.file) && errors.Is(validateCodexTUIDir(ref.socket), fs.ErrNotExist) &&
		unix.Unlinkat(dir, codexTUIReference, 0) == nil
}
