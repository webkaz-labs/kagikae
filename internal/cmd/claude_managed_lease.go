package cmd

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"

	"golang.org/x/sys/unix"

	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
)

func (app *App) withCanonicalClaudeData(ctx context.Context) (*App, error) {
	dir, err := filepath.EvalSymlinks(app.Paths.DataDir)
	if err != nil {
		return nil, err
	}
	var source quotaSourceFile
	fd, info, err := source.openParent(ctx, lock.Path(dir, "claude-native"))
	if err != nil {
		return nil, err
	}
	unix.Close(fd)
	scoped := *app
	scoped.Paths.DataDir = dir
	scoped.claudeNativeData = &guardedSourceRoot{path: dir, dir: info}
	return &scoped, nil
}

func (app *App) claudeNativeDataDir() (string, error) {
	if app.claudeNativeData == nil {
		return filepath.EvalSymlinks(app.Paths.DataDir)
	}
	dir := app.Paths.DataDir
	var stat unix.Stat_t
	if unix.Lstat(dir, &stat) != nil || stat.Mode&unix.S_IFMT != unix.S_IFDIR || !app.claudeNativeData.matches(stat) {
		return "", quotaSourceBindingChanged
	}
	return dir, nil
}

// The legacy provider namespace uses the configured path spelling.
func (app *App) checkClaudeConfiguredData(configured string) error {
	dir, resolveErr := filepath.EvalSymlinks(configured)
	current, rootErr := app.claudeNativeDataDir()
	if resolveErr != nil || rootErr != nil || dir != current {
		return errf(constants.ExitUnsafeRefused, "cannot verify the selected Claude login directory")
	}
	return nil
}

// Keep the lease outside the generations and their selector. Every runtime
// root sharing this data directory must lock the same account file.
func (app *App) acquireClaudeNativeLease(ctx context.Context, name string, shared, preview bool) (*lock.Lock, error) {
	return app.acquireClaudeDataLease(ctx, claudeadapter.NativeLeasePrefix, name, shared, preview)
}

// acquireClaudeDataLease takes the lease of one kind for an account in the
// canonical Claude data directory. kind is a fixed prefix, so leases of
// different kinds never share a file name.
func (app *App) acquireClaudeDataLease(ctx context.Context, kind, name string, shared, preview bool) (*lock.Lock, error) {
	if !config.ValidFileName(name) {
		return nil, quotaSourceUnsafe
	}
	dataDir, err := app.claudeNativeDataDir()
	if err != nil {
		return nil, err
	}
	source := quotaSourceFile{root: app.claudeNativeData}
	file, err := source.open(ctx, lock.Path(dataDir, kind+name), true, nil, !preview)
	if preview && errors.Is(err, fs.ErrNotExist) && source.current(ctx) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	acquire := lock.AcquireFile
	if shared {
		acquire = lock.AcquireSharedFile
	}
	held, err := acquire(file)
	if errors.Is(err, lock.ErrBusy) {
		return nil, errf(constants.ExitLockBusy, claudeSharedRunBusy, name)
	}
	if err != nil {
		return nil, err
	}
	if !source.current(ctx) {
		held.Release()
		return nil, quotaSourceBindingChanged
	}
	return held, nil
}

func acquireClaudeRuntimeReader(ctx context.Context, path string, source *quotaSourceFile) *lock.Lock {
	file, err := source.open(ctx, path, true, nil, true)
	if err != nil {
		return nil
	}
	held, err := lock.AcquireSharedFile(file)
	if err != nil {
		return nil
	}
	if !source.current(ctx) {
		held.Release()
		return nil
	}
	return held
}
