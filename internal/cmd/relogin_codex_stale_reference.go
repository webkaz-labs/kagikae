package cmd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"time"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
)

func (app *App) acquireCodexReloginLocks(ctx context.Context, name string) ([]*lock.Lock, error) {
	return app.acquireCodexSharedCredentialLocksChecked(name, func(home string) error {
		err := checkCodexSharedCredentialIdle(home)
		if err == nil {
			return nil
		}
		origin, _, scopeErr := app.codexSharedStoreOrigin(ctx, name)
		if scopeErr != nil || !retireOrphanedCodexReference(ctx, origin.ConfigDir) {
			return err
		}
		return checkCodexSharedCredentialIdle(home)
	})
}

// The caller holds the exclusive credential lease. A remaining runtime
// directory can hold a live engine or PID evidence, so leave it to the
// launcher's recovery path. Missing runtime files alone cannot rule out an
// engine that survived its guard and lost its socket directory.
func retireOrphanedCodexReference(ctx context.Context, home string) bool {
	path := filepath.Join(home, codexTUIReference)
	var source quotaSourceFile
	raw, err := source.read(ctx, path, true)
	if err != nil || len(raw) > codexTUIReferenceLimit {
		return false
	}
	ref := parseCodexTUIReference(string(raw))
	key, err := hex.DecodeString(ref.key)
	if err != nil || len(key) != sha256.Size ||
		(ref.mode != constants.RunConnectionTerminalLocal && ref.mode != constants.RunConnectionShared) ||
		string(raw) != ref.socket+"\n"+ref.key+"\n"+ref.mode ||
		filepath.Clean(ref.socket) != ref.socket || !errors.Is(validateCodexTUIDir(ref.socket), fs.ErrNotExist) ||
		!codexReferenceProcessAbsent(ctx, ref.socket) {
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

var codexReferenceProcessAbsent = func(ctx context.Context, socket string) bool {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	// pgrep reports only process IDs. Its documented no-match exit is distinct
	// from failure to run or enumerate the user's processes.
	cmd := exec.CommandContext(ctx, "/usr/bin/pgrep", "-u", strconv.Itoa(os.Geteuid()), "-f", "--", regexp.QuoteMeta(socket))
	var exited *exec.ExitError
	return errors.As(cmd.Run(), &exited) && exited.ExitCode() == 1 && ctx.Err() == nil
}
