package cmd

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
)

const (
	claudeBrowserLoginLock = "claude-browser-login"
	claudeBrowserLoginBusy = "another Claude browser verification is in progress"
)

type claudeNativeLoginStage func(context.Context, string, adapter.Env, string, func(context.Context, string) error) (claudeadapter.BrowserLoginIdentity, func(context.Context) error, error)

type managedClaudeReloginReport struct {
	SchemaVersion int    `json:"schema_version"`
	Tool          string `json:"tool"`
	Account       string `json:"account"`
	Scope         string `json:"scope"`
	Status        string `json:"status"`
}

func runNamedClaudeRelogin(ctx context.Context, app *App, opts commonOpts, name, scope string, stage claudeNativeLoginStage) int {
	scope, err := app.namedClaudeReloginScope(ctx, name, scope)
	if err != nil {
		return finish(opts, err)
	}
	if scope != constants.ReloginScopeSharedRun {
		return runReloginFor(ctx, app, opts, constants.ToolClaude, name, scope)
	}
	if err := app.reloginManagedClaude(ctx, name, stage); err != nil {
		return finish(opts, err)
	}
	if opts.Format == formatJSON {
		return encodeJSON(managedClaudeReloginReport{
			SchemaVersion: constants.SchemaVersion, Tool: constants.ToolClaude, Account: name,
			Scope: constants.ReloginScopeSharedRun, Status: constants.ReloginStatusApplied,
		})
	}
	reportf("Selected the new Claude shared-config login for claude/%s.", name)
	return constants.ExitOK
}

func (app *App) namedClaudeReloginScope(ctx context.Context, name, requested string) (string, error) {
	if requested != "" {
		return requested, nil
	}
	if err := app.requireConfig(); err != nil {
		return "", err
	}
	selected, err := app.selectedClaudeNativeHome(app.Paths.ClaudeSharedRunDir(name))
	if err != nil || selected == "" {
		return "", err
	}
	target, err := app.resolveReloginTarget(ctx, constants.ToolClaude, name, "")
	if err != nil {
		return "", err
	}
	if target.scope != constants.ReloginScopeSharedRun || target.lock != claudeSharedRunLockName(name) {
		return "", errf(constants.ExitUnsafeRefused, "the managed Claude login or its selection changed; no login was applied").
			withReason(constants.ReloginReasonUnavailable)
	}
	return target.scope, nil
}

func (app *App) checkManagedClaudeRelogin(ctx context.Context, name string) (previous string, err error) {
	if app.Env.GOOS != "darwin" {
		return "", errf(constants.ExitUnsupported, "browser login verification requires macOS")
	}
	if err := app.checkClaudeNativeLaunchEnvironment(); err != nil {
		return "", err
	}
	lockDir := app.Paths.LocksDir()
	if lock.ExistingBusy(lockDir, claudeSharedRunLockName(name)) {
		return "", errf(constants.ExitLockBusy, claudeSharedRunBusy, name)
	}
	native, err := app.acquireClaudeNativeLease(ctx, name, false, true)
	if err != nil {
		return "", err
	}
	native.Release()
	if lock.ExistingBusy(lockDir, claudeBrowserLoginLock) {
		return "", errf(constants.ExitLockBusy, claudeBrowserLoginBusy)
	}
	if lock.ExistingWriter(lockDir, isolationLifecycleLockName(constants.ToolClaude)) {
		return "", errf(constants.ExitLockBusy, "another kae process is changing %s isolated account paths; retry shortly", constants.ToolClaude)
	}
	shared := app.Paths.ClaudeSharedRunDir(name)
	previous, err = app.selectedClaudeNativeHome(shared)
	if err != nil {
		return "", err
	}
	if _, _, err := app.claudeNativeRootLocation(shared); err != nil {
		return "", err
	}
	if err := app.prepareClaudeReloginSettings(ctx, shared, previous, ""); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return previous, nil
}

func (app *App) reloginManagedClaude(ctx context.Context, name string, stage claudeNativeLoginStage) (err error) {
	if err := app.requireConfig(); err != nil {
		return err
	}
	if err := app.checkReloginPreviewAccount(ctx, constants.ToolClaude, name); err != nil {
		return err
	}
	configuredData := app.Paths.DataDir
	legacy := app.credStoreDir(constants.ToolClaude, name)
	app, err = app.withCanonicalClaudeData(ctx)
	if err != nil {
		return err
	}
	previous, err := app.checkManagedClaudeRelogin(ctx, name)
	if err != nil {
		return err
	}
	lifecycle, err := app.acquireIsolationLifecycleReaders([]string{constants.ToolClaude})
	if err != nil {
		return err
	}
	defer releaseLocks(lifecycle)
	runtimeLease, _, err := app.acquireClaudeSharedRun(ctx, name, true)
	if err != nil {
		return err
	}
	defer runtimeLease.Release()
	native, err := app.acquireClaudeNativeLease(ctx, name, false, false)
	if err != nil {
		return err
	}
	defer native.Release()
	shared := app.Paths.ClaudeSharedRunDir(name)
	current, err := app.selectedClaudeNativeHome(shared)
	if err != nil {
		return err
	}
	if current != previous {
		return errf(constants.ExitUnsafeRefused, "the managed Claude login or its selection changed; no login was applied").
			withReason(constants.ReloginReasonUnavailable)
	}
	var dir *os.Root
	var generation, workspace string
	var cleanup func(context.Context) error
	var preserveCandidate, applied bool
	defer func() {
		if dir == nil {
			return
		}
		defer dir.Close()
		if applied || preserveCandidate {
			return
		}
		cleanupErr := error(nil)
		if cleanup != nil {
			cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
			cleanupErr = cleanup(cleanupCtx)
			cancel()
		}
		if cleanupErr != nil || dir.RemoveAll(generation) != nil {
			err = errf(constants.ExitUnsafeRefused, "could not remove the temporary Claude browser store").
				withReason(constants.ReloginReasonBrowserCleanupFailed)
		}
	}()

	status, err := app.verifyClaudeBrowserRelogin(ctx, name, func(ctx context.Context, binary string, env adapter.Env, open func(context.Context, string) error) (claudeadapter.BrowserLoginIdentity, error) {
		saved, loadErr := app.readAccountMetadata(ctx, constants.ToolClaude, name)
		if loadErr != nil || app.claudeSnapshotIdentityDigest(ctx, saved) == "" {
			return claudeadapter.BrowserLoginIdentity{}, errf(constants.ExitUnsafeRefused, "could not verify the saved Claude account and workspace")
		}
		var home string
		dir, generation, home, err = app.createClaudeLoginGeneration(shared, legacy)
		if err != nil {
			return claudeadapter.BrowserLoginIdentity{}, err
		}
		identity, discard, stageErr := stage(ctx, binary, env, home, open)
		cleanup, workspace = discard, identity.WorkspaceDigest
		preserveCandidate = errors.Is(stageErr, claudeadapter.ErrBrowserLoginCleanup) || (stageErr == nil && discard == nil)
		return identity, stageErr
	})
	if err != nil {
		return err
	}
	if status != constants.ReloginStatusVerified || cleanup == nil {
		return errf(constants.ExitUnsafeRefused, "could not verify the saved Claude account and workspace").
			withReason(constants.ReloginReasonOwnershipUnverified)
	}
	if err := app.activateClaudeNativeHome(ctx, configuredData, name, previous, generation, workspace); err != nil {
		return err
	}
	applied = true
	return nil
}

func (app *App) claudeNativeRootLocation(shared string) (string, string, error) {
	refused := errf(constants.ExitUnsafeRefused, "cannot verify the selected Claude login directory")
	realHome, dataRoot, err := app.claudeSharedRoots()
	if err != nil {
		return "", "", refused
	}
	relative, err := filepath.Rel(app.Paths.DataDir, claudeNativeStoreRoot(shared))
	if err != nil || !filepath.IsLocal(relative) {
		return "", "", refused
	}
	canonical := filepath.Join(dataRoot, relative)
	if pathWithin(canonical, realHome) || pathWithin(realHome, canonical) {
		return "", "", refused
	}
	return dataRoot, relative, nil
}

func (app *App) createClaudeLoginGeneration(shared, legacy string) (*os.Root, string, string, error) {
	refused := errf(constants.ExitUnsafeRefused, "cannot verify the selected Claude login directory")
	dataRoot, relative, err := app.claudeNativeRootLocation(shared)
	if err != nil {
		return nil, "", "", err
	}
	canonical := filepath.Join(dataRoot, relative)
	check, err := app.openClaudeNativeRoot(dataRoot, relative, true)
	if err != nil {
		return nil, "", "", refused
	}
	defer check.Close()
	if !privateClaudeNativeDir(check) {
		return nil, "", "", refused
	}
	parent, err := os.OpenRoot(canonical)
	if err != nil {
		return nil, "", "", refused
	}
	pinned, pinErr := check.Stat()
	current, statErr := parent.Stat(".")
	if pinErr != nil || statErr != nil || !os.SameFile(pinned, current) {
		parent.Close()
		return nil, "", "", refused
	}
	var nonce [16]byte
	rand.Read(nonce[:])
	generation := claudeNativeStorePrefix + hex.EncodeToString(nonce[:])
	home := filepath.Join(canonical, generation)
	namespace := claudeadapter.NativeConfigKeychainNamespace(home)
	retained, err := check.Readdirnames(-1)
	if err != nil || namespace == claudeadapter.NativeConfigKeychainNamespace(legacy) {
		parent.Close()
		return nil, "", "", refused
	}
	for _, old := range retained {
		if validClaudeNativeStoreName(old) && namespace == claudeadapter.NativeConfigKeychainNamespace(filepath.Join(canonical, old)) {
			parent.Close()
			return nil, "", "", refused
		}
	}
	if err := parent.Mkdir(generation, 0o700); err != nil {
		parent.Close()
		return nil, "", "", refused
	}
	return parent, generation, home, nil
}
