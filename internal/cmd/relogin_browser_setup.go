package cmd

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/paths"
)

const (
	dedicatedChromeMarker             = "chrome-profile"
	dedicatedChromeProfileIDSize      = 16
	dedicatedChromePreparationWarning = "Could not prepare a dedicated Chrome profile for %s/%s."
)

func dedicatedChromeAccount(tool, name string) bool {
	return (tool == constants.ToolClaude || tool == constants.ToolCodex) && config.ValidFileName(name)
}

func dedicatedChromeOwner(ctx context.Context, roots paths.Paths, tool, name string) (string, error) {
	dir := roots.AccountDir(tool, name)
	source := quotaSourceFile{allowMissingParent: true}
	data, err := source.readInParent(ctx, filepath.Join(dir, "account.toml"), true, nil)
	if err != nil {
		return "", err
	}
	capture, err := account.DecodeMetadata(data)
	if err != nil || capture.Tool != tool || capture.Name != name || capture.Identity == "" {
		return "", os.ErrInvalid
	}
	owner := fmt.Sprintf("%q/%q/%q/%q", tool, name, capture.Identity, capture.ClaudeIdentityDigest)
	return fmt.Sprintf("%x", sha256.Sum256([]byte(owner))), nil
}

func readDedicatedChromeMarker(ctx context.Context, path string) (string, string, error) {
	source := quotaSourceFile{allowMissingParent: true}
	data, err := source.readInParent(ctx, path, true, nil)
	if err != nil {
		return "", "", err
	}
	owner, id, ok := strings.Cut(strings.TrimSuffix(string(data), "\n"), "\n")
	if !ok || !validDedicatedChromeHex(owner, sha256.Size) || !validDedicatedChromeHex(id, dedicatedChromeProfileIDSize) {
		return "", "", os.ErrInvalid
	}
	return owner, id, nil
}

func validDedicatedChromeHex(value string, size int) bool {
	if len(value) != size*2 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil && value == strings.ToLower(value)
}

func dedicatedChromeRoot(roots paths.Paths, id string) string {
	return filepath.Join(roots.DataDir, "chrome", id)
}

func privateDedicatedChromeDirectory(fd int) bool {
	var info unix.Stat_t
	return unix.Fstat(fd, &info) == nil && int(info.Uid) == os.Geteuid() && info.Mode&0o7777 == 0o700
}

func openDedicatedChromeParent(ctx context.Context, roots paths.Paths, create bool) (int, error) {
	source := quotaSourceFile{}
	base, _, err := source.openParent(ctx, filepath.Join(roots.DataDir, "chrome"))
	if err != nil {
		return -1, err
	}
	defer unix.Close(base)
	if create {
		if err := unix.Mkdirat(base, "chrome", 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return -1, err
		}
	}
	const flags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	fd, err := unix.Openat(base, "chrome", flags, 0)
	if err != nil {
		return -1, err
	}
	if !privateDedicatedChromeDirectory(fd) {
		unix.Close(fd)
		return -1, fs.ErrPermission
	}
	return fd, nil
}

func dedicatedChromeDirectoryPresent(ctx context.Context, roots paths.Paths, id string) bool {
	fd, err := openDedicatedChromeParent(ctx, roots, false)
	if err != nil {
		return false
	}
	defer unix.Close(fd)
	const flags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	profile, err := unix.Openat(fd, id, flags, 0)
	if err != nil {
		return false
	}
	defer unix.Close(profile)
	if !privateDedicatedChromeDirectory(profile) {
		return false
	}
	var entry unix.Stat_t
	err = unix.Fstatat(profile, "Default", &entry, unix.AT_SYMLINK_NOFOLLOW)
	return errors.Is(err, fs.ErrNotExist) || err == nil &&
		entry.Mode&unix.S_IFMT == unix.S_IFDIR && int(entry.Uid) == os.Geteuid()
}

func createDedicatedChromeDirectory(ctx context.Context, roots paths.Paths) (string, error) {
	fd, err := openDedicatedChromeParent(ctx, roots, true)
	if err != nil {
		return "", err
	}
	defer unix.Close(fd)
	var data [dedicatedChromeProfileIDSize]byte
	rand.Read(data[:])
	id := hex.EncodeToString(data[:])
	return id, unix.Mkdirat(fd, id, 0o700)
}

func dedicatedChromeProfile(ctx context.Context, roots paths.Paths, tool, name string) *reloginChromeProfile {
	if !dedicatedChromeAccount(tool, name) {
		return nil
	}
	path := filepath.Join(roots.AccountDir(tool, name), dedicatedChromeMarker)
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	owner, id, err := readDedicatedChromeMarker(ctx, path)
	profile := &reloginChromeProfile{
		Directory: "Default", DirectoryStatus: constants.ReloginChromeUnverified,
		Dedicated: true, tool: tool, account: name, dedicatedID: id,
	}
	if err != nil {
		return profile
	}
	if currentOwner, err := dedicatedChromeOwner(ctx, roots, tool, name); err == nil && owner == currentOwner &&
		dedicatedChromeDirectoryPresent(ctx, roots, id) {
		profile.DirectoryStatus = constants.ReloginChromeDirectoryPresent
	}
	return profile
}

func runReloginBrowserSetup(ctx context.Context, app *App, opts commonOpts, tool, name string) int {
	if err := app.requireConfig(); err != nil {
		return finish(opts, err)
	}
	if app.Env.GOOS != "darwin" {
		return finish(opts, errf(constants.ExitUnsupported, "dedicated Chrome profiles require macOS"))
	}
	if app.configuredChromeAlias(tool, name) != "" {
		return finish(opts, errf(constants.ExitUnsafeRefused, "%s/%s already has a configured Chrome profile. Remove its mapping with kae edit to use a dedicated profile.", tool, name).
			withReason(constants.ReloginReasonBrowserProfileUnavailable))
	}
	unavailable := errf(constants.ExitUnsafeRefused, "could not verify the dedicated Chrome setup for %s/%s", tool, name).
		withReason(constants.ReloginReasonBrowserProfileUnavailable)
	owner, err := dedicatedChromeOwner(ctx, app.Paths, tool, name)
	if errors.Is(err, fs.ErrNotExist) {
		return finish(opts, errf(constants.ExitNotFound, "account %s/%s is not registered", tool, name))
	}
	if err != nil {
		return finish(opts, unavailable)
	}
	status := constants.ReloginStatusBrowserSetupPlanned
	if !opts.DryRun {
		if err := app.openDedicatedChromeSetup(ctx, tool, name, owner, unavailable); err != nil {
			return finish(opts, err)
		}
		status = constants.ReloginStatusBrowserSetupOpened
	}
	if opts.Format == formatJSON {
		return encodeJSON(reloginVerificationReport{
			SchemaVersion: constants.SchemaVersion, Tool: tool, Account: name, Status: status,
		})
	}
	if opts.DryRun {
		reportf("Would open a dedicated Chrome profile for %s/%s.", tool, name)
	} else {
		reportf("Sign in as %s/%s in Chrome. Then run kae relogin %s %s.", tool, name, tool, name)
	}
	return constants.ExitOK
}

// saveDedicatedChromeSelection requires the tool lock and binds a fresh
// profile to the account that was captured while holding that lock.
func (app *App) saveDedicatedChromeSelection(ctx context.Context, tool, name, id string) error {
	if !dedicatedChromeAccount(tool, name) || !validDedicatedChromeHex(id, dedicatedChromeProfileIDSize) ||
		!dedicatedChromeDirectoryPresent(ctx, app.Paths, id) {
		return os.ErrInvalid
	}
	owner, err := dedicatedChromeOwner(ctx, app.Paths, tool, name)
	if err != nil {
		return err
	}
	marker := filepath.Join(app.Paths.AccountDir(tool, name), dedicatedChromeMarker)
	return patch.WriteFileAtomic(marker, []byte(owner+"\n"+id+"\n"), 0o600)
}

// ensureDedicatedChromeSelection provisions a profile without starting Chrome.
// The caller already holds the tool lock.
func (app *App) ensureDedicatedChromeSelection(ctx context.Context, tool, name string) error {
	if app.Env.GOOS != "darwin" || !dedicatedChromeAccount(tool, name) || app.reloginChromeProfile(tool, name) != nil {
		return nil
	}
	if _, err := dedicatedChromeOwner(ctx, app.Paths, tool, name); err != nil {
		return err
	}
	_, err := app.prepareDedicatedChromeSelection(ctx, tool, name)
	return err
}

func (app *App) prepareDedicatedChromeSelection(ctx context.Context, tool, name string) (string, error) {
	id, err := createDedicatedChromeDirectory(ctx, app.Paths)
	if err != nil {
		return "", err
	}
	if err := app.saveDedicatedChromeSelection(ctx, tool, name, id); err != nil {
		// Chrome has not used the new directory. Remove it only if still empty.
		if fd, openErr := openDedicatedChromeParent(context.WithoutCancel(ctx), app.Paths, false); openErr == nil {
			defer unix.Close(fd)
			_ = unix.Unlinkat(fd, id, unix.AT_REMOVEDIR)
		}
		return "", err
	}
	return id, nil
}

func (app *App) allowsAutomaticChromeEnrollment(opts commonOpts) bool {
	if app.Env.GOOS != "darwin" || opts.Yes || opts.DryRun || opts.Format == formatJSON {
		return false
	}
	tty, interactive := app.terminal()
	if interactive {
		tty.Close()
	}
	return interactive
}

func (app *App) provisionDedicatedChromeSelection(ctx context.Context, tool, name string) bool {
	locks, err := app.acquireLocks([]string{tool})
	if err != nil {
		return false
	}
	defer releaseLocks(locks)
	return app.ensureDedicatedChromeSelection(ctx, tool, name) == nil
}

func (app *App) openDedicatedChromeSetup(ctx context.Context, tool, name, owner string, unavailable error) error {
	locks, err := app.acquireLocks([]string{tool})
	if err != nil {
		return err
	}
	defer releaseLocks(locks)
	current, err := dedicatedChromeOwner(ctx, app.Paths, tool, name)
	if err != nil || current != owner {
		return unavailable
	}
	marker := filepath.Join(app.Paths.AccountDir(tool, name), dedicatedChromeMarker)
	savedOwner, id, err := readDedicatedChromeMarker(ctx, marker)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return unavailable
	}
	reuse := savedOwner == owner && dedicatedChromeDirectoryPresent(ctx, app.Paths, id)
	if !reuse {
		id, err = app.prepareDedicatedChromeSelection(ctx, tool, name)
		if err != nil {
			return unavailable
		}
	}
	site := "https://claude.ai/"
	if tool == constants.ToolCodex {
		site = "https://chatgpt.com/"
	}
	if err := launchChromeProfile(ctx, dedicatedChromeRoot(app.Paths, id), "Default", site, true, false); err != nil {
		return errf(constants.ExitUnsupported, "could not open the dedicated Chrome profile").
			withReason(constants.ReloginReasonBrowserProfileUnavailable)
	}
	return nil
}
