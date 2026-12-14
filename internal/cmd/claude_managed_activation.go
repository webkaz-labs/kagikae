package cmd

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/sys/unix"

	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/patch"
)

// claudeActivationBase is what an activation replaces. OwnSelected is the
// generation name's own selector names, which must still match when the new
// generation is published into it. Replaced is the login the account used
// until now, which a rename can leave under an earlier name; the new
// generation inherits its settings. Without a rename the two are equal.
type claudeActivationBase struct {
	OwnSelected, Replaced string
}

// activateClaudeNativeHome publishes the generation verified by the official
// login under enrollment's lifecycle reader and both exclusive account
// leases. The selection base.OwnSelected and the registered identity must
// still match.
func (app *App) activateClaudeNativeHome(ctx context.Context, configuredData, name string, base claudeActivationBase, generation, verifiedWorkspace string, staged os.FileInfo, authorize func(context.Context) bool) error {
	const tool = constants.ToolClaude
	refused := errf(constants.ExitUnsafeRefused, "the managed Claude login or its selection changed; no login was applied").
		withReason(constants.ReloginReasonUnavailable)
	if !config.ValidFileName(name) || !validClaudeNativeStoreName(generation) || verifiedWorkspace == "" {
		return refused
	}
	shared := app.Paths.ClaudeSharedRunDir(name)
	current, err := app.selectedClaudeNativeHome(shared)
	if err != nil {
		return err
	}
	if current != base.OwnSelected || ctx.Err() != nil {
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
	root, err := app.openClaudeNativeRoot(dataRoot, rootPath, false)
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
	if staged != nil {
		found, err := dir.Stat()
		if err != nil || !os.SameFile(staged, found) {
			return refused
		}
	}
	home := filepath.Join(dataRoot, rootPath, generation)
	if err := app.prepareClaudeSharedDirs(home, "", realHome, dataRoot, false); err != nil {
		return refused
	}
	if err := checkClaudeNativeFiles(home); err != nil {
		return err
	}

	captured, err := app.readAccountMetadata(ctx, tool, name)
	if err != nil || captured.Tool != tool || captured.Name != name || captured.CapturedAt.IsZero() ||
		app.claudeSnapshotIdentityDigest(ctx, captured) != verifiedWorkspace {
		return refused
	}
	if claudeadapter.NativeConfigWorkspaceDigest(home) != verifiedWorkspace || ctx.Err() != nil {
		return refused
	}
	if err := app.checkClaudeNativeLaunchEnvironment(); err != nil {
		return err
	}
	if _, err := app.claudeNativeRunBinary(ctx, toolBinary(tool)); err != nil {
		return err
	}
	if err := validateClaudeAuthSettings(ctx, home, app.Env.Home, claudeAuthNative, app.claudeKaeReferenceFile()); err != nil {
		return err
	}
	if err := app.prepareClaudeReloginSettings(ctx, shared, base.Replaced, home); err != nil {
		return err
	}
	if claudeadapter.CheckNativeConfigStore(ctx, app.Env, home) != nil || ctx.Err() != nil {
		return refused
	}
	if authorize != nil {
		configLease, err := app.acquireConfigLock()
		if err != nil {
			return err
		}
		defer configLease.Release()
	}
	return publishClaudePrivateFile(ctx, root, claudeNativeSelectorName, generation+"\n", func() error {
		if app.checkClaudeConfiguredData(configuredData) != nil {
			return refused
		}
		if authorize != nil && !authorize(ctx) {
			if app.Env.Getenv(reviewedChromeProfileEnv) != "" {
				return errReviewedChromeProfileChanged()
			}
			return refused
		}
		current, err := app.selectedClaudeNativeHome(shared)
		if err != nil || current != base.OwnSelected {
			return refused
		}
		reopened, err := app.openClaudeNativeRoot(dataRoot, rootPath, false)
		if err != nil {
			return refused
		}
		defer reopened.Close()
		reopenedDir, err := openClaudeNativeDir(int(reopened.Fd()), generation)
		if err != nil {
			return refused
		}
		defer reopenedDir.Close()
		if !samePrivateClaudeNativeDir(root, reopened) || !samePrivateClaudeNativeDir(dir, reopenedDir) ||
			app.checkClaudeConfiguredData(configuredData) != nil {
			return refused
		}
		return nil
	})
}

func samePrivateClaudeNativeDir(held, current *os.File) bool {
	var a, b unix.Stat_t
	return statPrivateClaudeNativeDir(held, &a) && statPrivateClaudeNativeDir(current, &b) &&
		a.Dev == b.Dev && a.Ino == b.Ino
}

func claudeReloginSettingsConflict(conflicts ...reloginSettingsConflict) *cmdError {
	err := errf(constants.ExitUnsafeRefused, "Claude private settings differ from the new store; the previous login remains selected").
		withReason(constants.ReloginReasonClaudeSettingsConflict)
	err.conflicts = conflicts
	return err
}

func (app *App) checkClaudeReloginSharedLinks(previous string) error {
	realHome, _, err := app.claudeSharedRoots()
	if err != nil {
		return err
	}
	denied := app.bondDenylistItems(constants.ToolClaude)
	for _, name := range claudeSharedSettingNames {
		source := filepath.Join(realHome, name)
		if !slices.Contains(denied, name) {
			// A genuinely absent optional source is fine. An existing link
			// with an unresolvable target could silently lose shared settings.
			if _, err := os.Lstat(source); err == nil {
				if _, err := filepath.EvalSymlinks(source); err != nil {
					return claudeReloginSettingsConflict(reloginSettingsConflict{Kind: constants.ReloginConflictSharedSource, Item: name})
				}
			} else if !os.IsNotExist(err) {
				return claudeReloginSettingsConflict(reloginSettingsConflict{Kind: constants.ReloginConflictSharedSource, Item: name})
			}
		}
		entry := filepath.Join(previous, name)
		_, override, stale, err := claudeSharedEntry(source, entry)
		if err != nil {
			return claudeReloginSettingsConflict(reloginSettingsConflict{
				Kind: constants.ReloginConflictUnreadableConfig, Item: name, Path: entry,
			})
		}
		if override || stale {
			refused := errf(constants.ExitUnsafeRefused, "Claude shared setting %s has a local change; the previous login remains selected", name).
				withReason(constants.ReloginReasonClaudeSettingsConflict)
			refused.conflicts = []reloginSettingsConflict{{Kind: constants.ReloginConflictSharedLink, Item: name}}
			return refused
		}
	}
	return nil
}

// prepareClaudeReloginSettings refuses a settings conflict with the commands to
// clear it naming the account.
func (app *App) prepareClaudeReloginSettings(ctx context.Context, shared, previous, home string) error {
	err := app.checkClaudeReloginSettings(ctx, shared, previous, home)
	if refused := (*cmdError)(nil); errors.As(err, &refused) {
		refused.account = claudeSharedRunAccount(app.Paths, shared)
	}
	return err
}

// With no candidate yet, compare against the settings a fresh store would inherit.
func (app *App) checkClaudeReloginSettings(ctx context.Context, shared, previous, home string) error {
	if previous == "" {
		previous = shared
	}
	if err := app.checkClaudeReloginSharedLinks(previous); err != nil {
		return err
	}
	if err := validateClaudeAuthSettings(ctx, app.realToolHome(constants.ToolClaude), app.Env.Home, claudeAuthNative, app.claudeKaeReferenceFile()); err != nil {
		return err
	}
	oldDoc, oldJournal, err := readClaudeReloginSettings(previous, true)
	if err != nil {
		return err
	}
	outgoingConfig := filepath.Join(previous, claudeRunConfigName)
	unreadable := func(path string) *cmdError {
		return claudeReloginSettingsConflict(reloginSettingsConflict{
			Kind: constants.ReloginConflictUnreadableConfig, Item: claudeRunConfigName, Path: path,
		})
	}
	carried, err := claudeRunCarryTrust(oldDoc, oldJournal)
	if err != nil {
		return unreadable(outgoingConfig)
	}
	targetHome := home
	if targetHome == "" {
		targetHome = previous
	}
	source, err := app.claudeRunSource(ctx, filepath.Join(targetHome, claudeRunConfigName))
	if err != nil {
		return err
	}
	desired := claudeRunSettings(source, claudeRunWorkspaces(ctx), oldJournal)
	local, journal, err := readClaudeReloginSettings(home, false)
	if err != nil {
		return err
	}
	// The new store is discarded on failure, so a fault found while changing it
	// names no path.
	seeded, err := carried.applyTo(local)
	if err != nil {
		return unreadable("")
	}
	updated, pending, final, err := mergeClaudeRunSettings(seeded, desired, journal)
	if err != nil {
		return unreadable("")
	}
	lost, err := claudeReloginLostSettings(oldDoc, updated, oldJournal, final, desired)
	if err != nil {
		return unreadable(outgoingConfig)
	}
	if len(lost) != 0 {
		return claudeReloginSettingsConflict(claudeReloginLossConflicts(lost, outgoingConfig)...)
	}
	if home == "" {
		return nil
	}
	return saveClaudeRunSettings(home, local, updated, journal, pending, final)
}

// readClaudeReloginSettings reads a store's configuration and inheritance
// record. Only the outgoing store's files are named in a refusal: a candidate
// store is discarded on failure.
func readClaudeReloginSettings(home string, outgoing bool) ([]byte, claudeRunInheritance, error) {
	if home == "" {
		return []byte("{}"), nil, nil
	}
	unreadable := func(item string) *cmdError {
		conflict := reloginSettingsConflict{Kind: constants.ReloginConflictUnreadableConfig, Item: item}
		if outgoing {
			conflict.Path = filepath.Join(home, item)
		}
		return claudeReloginSettingsConflict(conflict)
	}
	local, err := readClaudeRunConfig(filepath.Join(home, claudeRunConfigName))
	if err != nil {
		return nil, nil, unreadable(claudeRunConfigName)
	}
	journal, err := readClaudeRunInheritance(filepath.Join(home, claudeRunInheritanceName))
	if err != nil {
		return nil, nil, unreadable(claudeRunInheritanceName)
	}
	return local, journal, nil
}

// claudeReloginLostSettings returns the outgoing settings the new store would
// not hold. An error means a document could not be read.
func claudeReloginLostSettings(oldDoc, nextDoc []byte, oldJournal, nextJournal claudeRunInheritance, desired map[string]json.RawMessage) ([]claudeReloginLoss, error) {
	before, err := patch.ParseJSONPointerDocument(oldDoc)
	if err != nil {
		return nil, err
	}
	after, err := patch.ParseJSONPointerDocument(nextDoc)
	if err != nil {
		return nil, err
	}
	var old struct {
		MCPServers map[string]json.RawMessage `json:"mcpServers"`
	}
	if err := json.Unmarshal(oldDoc, &old); err != nil {
		return nil, err
	}
	workspaces, err := claudeRunDocWorkspaces(oldDoc)
	if err != nil {
		return nil, err
	}
	pointers := map[string]struct{}{
		"/hasCompletedOnboarding": {},
		"/lastOnboardingVersion":  {},
		"/theme":                  {},
	}
	for name := range old.MCPServers {
		if name != "" {
			pointers["/mcpServers/"+claudeRunPointerEscape.Replace(name)] = struct{}{}
		}
	}
	for _, workspace := range workspaces {
		prefix := "/projects/" + claudeRunPointerEscape.Replace(workspace)
		pointers[prefix+"/disabledMcpServers"] = struct{}{}
		pointers[claudeRunTrustPointer(workspace)] = struct{}{}
	}
	for pointer := range oldJournal {
		pointers[pointer] = struct{}{}
	}
	var lost []claudeReloginLoss
	for _, pointer := range slices.Sorted(maps.Keys(pointers)) {
		value, exists, err := before.Get(pointer)
		next, retained, nextErr := after.Get(pointer)
		inherited := exists && slices.Contains(oldJournal[pointer], claudeRunValueDigest(value))
		if err != nil {
			return nil, err
		}
		if nextErr != nil {
			return nil, nextErr
		}
		if !exists && len(oldJournal[pointer]) != 0 {
			lost = append(lost, claudeReloginLoss{Pointer: pointer, Inherited: true, Removed: true})
			continue
		}
		// A previously inherited acceptance can be withdrawn by the shared source.
		if inherited && string(value) == "true" && strings.HasPrefix(pointer, "/projects/") && !retained && desired[pointer] == nil {
			continue
		}
		if exists && (!bytes.Equal(value, next) || inherited != slices.Contains(nextJournal[pointer], claudeRunValueDigest(next))) {
			lost = append(lost, claudeReloginLoss{Pointer: pointer, Inherited: inherited})
		}
	}
	return lost, nil
}

// Publish relative to the verified directory, after rechecking its binding.
func publishClaudePrivateFile(ctx context.Context, root *os.File, name, contents string, verify func() error) error {
	fd := int(root.Fd())
	tempName := "." + name + "-" + rand.Text()
	tmp, err := unix.Openat(fd, tempName, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return err
	}
	file := os.NewFile(uintptr(tmp), tempName)
	defer unix.Unlinkat(fd, tempName, 0)
	writeErr := file.Chmod(patch.CredentialFileMode)
	if writeErr == nil {
		_, writeErr = io.WriteString(file, contents)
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
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := verify(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return unix.Renameat(fd, tempName, fd, name)
}
