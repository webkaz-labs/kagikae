package cmd

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/account"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/patch"
)

// activateClaudeNativeHome publishes the generation verified by the official
// login. The previous selection and the registered identity must still match.
func (app *App) activateClaudeNativeHome(ctx context.Context, name, previous, generation, verifiedWorkspace string) error {
	const tool = constants.ToolClaude
	refused := errf(constants.ExitUnsafeRefused, "the managed Claude login or its selection changed; no login was applied").
		withReason(constants.ReloginReasonUnavailable)
	if !config.ValidFileName(name) || !validClaudeNativeStoreName(generation) || verifiedWorkspace == "" {
		return refused
	}
	lifecycle, err := app.acquireIsolationLifecycleReaders([]string{tool})
	if err != nil {
		return err
	}
	defer releaseLocks(lifecycle)
	held, _, err := app.acquireClaudeSharedRun(ctx, name, true)
	if err != nil {
		return err
	}
	defer held.Release()

	shared := app.Paths.ClaudeSharedRunDir(name)
	current, err := app.selectedClaudeNativeHome(shared)
	if err != nil {
		return err
	}
	if current != previous || ctx.Err() != nil {
		return refused
	}
	realHome, dataRoot, err := app.claudeSharedRoots()
	if err != nil {
		return refused
	}
	rootPath, err := filepath.Rel(app.Paths.DataDir, claudeNativeStoreRoot(shared))
	if err != nil || !filepath.IsLocal(rootPath) {
		return refused
	}
	root, err := openClaudeNativeRoot(dataRoot, rootPath, false)
	if err != nil {
		return refused
	}
	defer root.Close()
	dir, err := openClaudeNativeDir(int(root.Fd()), generation)
	if err != nil {
		return refused
	}
	defer dir.Close()
	if !privateClaudeNativeDir(root) || !privateClaudeNativeDir(dir) {
		return refused
	}
	home := filepath.Join(dataRoot, rootPath, generation)
	if err := app.prepareClaudeSharedDirs(home, "", realHome, dataRoot, false); err != nil {
		return refused
	}
	if err := checkClaudeNativeFiles(home); err != nil {
		return err
	}

	captured, found, err := account.Load(app.Paths.AccountDir(tool, name))
	if err != nil || !found || captured.Tool != tool || captured.Name != name || captured.CapturedAt.IsZero() ||
		app.claudeSnapshotIdentityDigest(ctx, captured) != verifiedWorkspace {
		return refused
	}
	if claudeadapter.NativeConfigWorkspaceDigest(home) != verifiedWorkspace || ctx.Err() != nil {
		return refused
	}
	priorHome := previous
	if priorHome == "" {
		priorHome = shared
	}
	if err := app.checkClaudeReloginSharedLinks(priorHome); err != nil {
		return err
	}
	if err := app.checkClaudeReloginSettings(ctx, priorHome, home); err != nil {
		return err
	}
	if err := checkClaudeNativePolicy(app.Env.GOOS); err != nil {
		return err
	}
	if err := validateClaudeAuthSettings(ctx, home, app.Env.Home, claudeAuthNative); err != nil {
		return err
	}
	if err := validateClaudeAuthSettings(ctx, app.realToolHome(tool), app.Env.Home, claudeAuthNative); err != nil {
		return err
	}
	if claudeadapter.CheckNativeConfigStore(ctx, app.Env, home) != nil || ctx.Err() != nil {
		return refused
	}
	return publishClaudeNativeSelector(root, generation)
}

func (app *App) checkClaudeReloginSharedLinks(previous string) error {
	realHome, _, err := app.claudeSharedRoots()
	if err != nil {
		return err
	}
	for _, name := range claudeSharedSettingNames {
		_, override, stale, err := claudeSharedEntry(filepath.Join(realHome, name), filepath.Join(previous, name))
		if err != nil {
			return err
		}
		if override || stale {
			return errf(constants.ExitUnsafeRefused, "Claude shared setting %s has a local change; the previous login remains selected", name)
		}
	}
	return nil
}

// Prepare the same inherited settings as a normal managed run.
func (app *App) checkClaudeReloginSettings(ctx context.Context, previous, home string) error {
	oldPath := filepath.Join(previous, claudeRunConfigName)
	oldDoc, err := readClaudeRunConfig(oldPath)
	if err != nil {
		return err
	}
	journal, err := readClaudeRunInheritance(filepath.Join(previous, claudeRunInheritanceName))
	if err != nil {
		return err
	}
	if len(journal) == 0 && bytes.Equal(oldDoc, []byte("{}")) {
		return nil
	}
	if err := app.inheritClaudeRunSettings(ctx, home, true); err != nil {
		return err
	}
	newDoc, err := readClaudeRunConfig(filepath.Join(home, claudeRunConfigName))
	if err != nil {
		return err
	}
	newJournal, err := readClaudeRunInheritance(filepath.Join(home, claudeRunInheritanceName))
	if err != nil {
		return err
	}
	conflict := errf(constants.ExitUnsafeRefused, "Claude private settings differ from the new store; the previous login remains selected")
	var old, next struct {
		Projects map[string]struct {
			DisabledServers json.RawMessage `json:"disabledMcpServers"`
			TrustAccepted   json.RawMessage `json:"hasTrustDialogAccepted"`
		} `json:"projects"`
	}
	if json.Unmarshal(oldDoc, &old) != nil || json.Unmarshal(newDoc, &next) != nil {
		return conflict
	}
	workspaces := make([]string, 0, len(old.Projects))
	for workspace, project := range old.Projects {
		workspaces = append(workspaces, workspace)
		after := next.Projects[workspace]
		if (len(project.DisabledServers) > 0 && !bytes.Equal(project.DisabledServers, after.DisabledServers)) ||
			(len(project.TrustAccepted) > 0 && !bytes.Equal(project.TrustAccepted, after.TrustAccepted)) {
			return conflict
		}
	}
	for pointer := range journal {
		before, existsBefore, errBefore := patch.GetPointer(oldDoc, pointer)
		after, existsAfter, errAfter := patch.GetPointer(newDoc, pointer)
		if errBefore != nil || errAfter != nil || !existsBefore || !existsAfter || !bytes.Equal(before, after) {
			return conflict
		}
	}
	newSettings := claudeRunSettings(newDoc, workspaces, journal)
	for pointer, value := range claudeRunSettings(oldDoc, workspaces, journal) {
		nextValue := newSettings[pointer]
		if !bytes.Equal(value, nextValue) ||
			slices.Contains(journal[pointer], claudeRunValueDigest(value)) !=
				slices.Contains(newJournal[pointer], claudeRunValueDigest(nextValue)) {
			return conflict
		}
	}
	return nil
}

// Publish relative to the verified directory, so moving that directory cannot
// redirect the selector write to a different account or credential store.
func publishClaudeNativeSelector(root *os.File, generation string) error {
	fd := int(root.Fd())
	name := ".active-" + rand.Text()
	tmp, err := unix.Openat(fd, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return err
	}
	file := os.NewFile(uintptr(tmp), name)
	defer unix.Unlinkat(fd, name, 0)
	writeErr := file.Chmod(patch.CredentialFileMode)
	if writeErr == nil {
		_, writeErr = io.WriteString(file, generation+"\n")
	}
	if writeErr == nil {
		writeErr = patch.SyncFile(file)
	}
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return unix.Renameat(fd, name, fd, claudeNativeSelectorName)
}
