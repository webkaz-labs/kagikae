package cmd

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/paths"
)

func (app *App) claudeRenewalReservation(ctx context.Context, marker string) (legacy bool, err error) {
	dir := app.Paths.DataDir
	source := quotaSourceFile{root: app.claudeNativeData}
	f, err := source.open(ctx, filepath.Join(dir, marker), true, nil, false)
	if f != nil {
		f.Close()
	}
	if source.exists {
		return false, errClaudeRenewalReserved
	}
	if !errors.Is(err, fs.ErrNotExist) || !source.current(ctx) || app.claudeRenewal.legacyStateRoots == nil {
		return false, quotaSourceUnsafe
	}
	prior, err := app.claudeRenewal.legacyStateRoots(ctx, dir)
	if err != nil {
		return false, err
	}
	defaultState := paths.Resolve(func(string) string { return "" }, app.Env.Home).StateDir
	roots := append([]string{app.Paths.StateDir, defaultState}, prior...)
	seen := map[string]bool{dir: true}
	for _, root := range roots {
		resolved, err := resolveCodexWatchRetryDir(ctx, root)
		if err != nil {
			return false, err
		}
		if seen[resolved] {
			continue
		}
		seen[resolved] = true
		source := quotaSourceFile{allowMissingParent: true}
		f, err := source.open(ctx, filepath.Join(resolved, marker), true, nil, false)
		if f != nil {
			f.Close()
		}
		current, resolveErr := resolveCodexWatchRetryDir(ctx, root)
		if resolveErr != nil || current != resolved {
			return false, quotaSourceBindingChanged
		}
		if source.exists {
			// The presence of any entry at the legacy address is evidence,
			// including malformed markers and dangling links.
			return true, nil
		}
		if !errors.Is(err, fs.ErrNotExist) || !source.current(ctx) {
			return false, quotaSourceUnsafe
		}
	}
	return false, ctx.Err()
}

// One marker per refresh grant covers all accounts and generations in this
// canonical data root. A failed sync leaves the marker in place.
func (app *App) reserveClaudeRenewal(ctx context.Context, marker string) error {
	dir := app.Paths.DataDir
	if err := syncCodexWatchRetryAncestors(dir, unix.Lstat); err != nil {
		return err
	}
	source := quotaSourceFile{root: app.claudeNativeData}
	parent, _, err := source.openParent(ctx, filepath.Join(dir, marker))
	if err != nil {
		return err
	}
	defer unix.Close(parent)
	if err := ctx.Err(); err != nil {
		return err
	}
	fd, err := unix.Openat(parent, marker, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return errClaudeRenewalReserved
	}
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), marker)
	if err := f.Chmod(patch.CredentialFileMode); err != nil {
		f.Close()
		return err
	}
	if err := errors.Join(patch.SyncFile(f), f.Close()); err != nil {
		return err
	}
	return unix.Fsync(parent)
}

// releaseClaudeRenewal removes a reservation this attempt made before it sent
// the grant. Callers must not release one that records an exchange. Once the
// entry is unlinked it is treated as gone: a failed directory sync can at most
// bring back a reservation for a grant that was never sent.
func (app *App) releaseClaudeRenewal(ctx context.Context, marker string) error {
	source := quotaSourceFile{root: app.claudeNativeData}
	parent, _, err := source.openParent(ctx, filepath.Join(app.Paths.DataDir, marker))
	if err != nil {
		return err
	}
	defer unix.Close(parent)
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := unix.Unlinkat(parent, marker, 0); err != nil {
		return err
	}
	_ = unix.Fsync(parent)
	return nil
}
