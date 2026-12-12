package cmd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/state"
)

// credentialSource selects what a route's credential variable points at
// (docs/ADAPTERS.md § Managed login source).
type credentialSource uint8

const (
	// credentialSourceStore is the account's credential store (credentialEntry),
	// the source of every existing binding and launch.
	credentialSourceStore credentialSource = iota
	// credentialSourceManaged is the generation of the account's managed Claude
	// login that its selector names. Only an explicit opt-in reaches it; no
	// command offers one yet.
	credentialSourceManaged
)

// resolveCredentialEntry returns the credential entry of tool/account from
// source. The managed entry is the exact selected generation path: Claude names
// the Keychain item from a hash of that path, so no stable link can stand in for
// it. An account with no selected managed login is refused rather than given its
// store. A caller that renders the result holds the account's native lease, so
// the selection cannot change before the binding is recorded.
func (app *App) resolveCredentialEntry(ctx context.Context, tool, account string, source credentialSource) (envDir, bool, error) {
	if source == credentialSourceStore {
		entry, ok := app.credentialEntry(tool, account)
		return entry, ok, nil
	}
	if tool != constants.ToolClaude || !config.ValidFileName(account) {
		return envDir{}, false, errf(constants.ExitUnsupported, "only a Claude account can use a managed login as its credential source")
	}
	var generation guardedSourceRoot
	canonical, err := app.canonicalClaudeApp(ctx)
	if err == nil {
		generation, err = canonical.selectedClaudeNativeGeneration(canonical.Paths.ClaudeSharedRunDir(account))
	}
	// A data directory that does not exist yet holds no managed login either.
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return envDir{}, false, err
	}
	if generation.path == "" {
		return envDir{}, false, errf(constants.ExitUnsafeRefused, "no managed Claude login is selected; run kae relogin claude %s --scope shared-config to enroll one", account).
			withReason(constants.ReloginReasonManagedLoginRequired)
	}
	return envDir{credentialEnvVar(tool), generation.path}, true, nil
}

func (app *App) canonicalClaudeApp(ctx context.Context) (*App, error) {
	if app.claudeNativeData != nil {
		return app, nil
	}
	canonical, err := app.withCanonicalClaudeData(ctx)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if err != nil {
		return nil, errf(constants.ExitUnsafeRefused, "cannot verify the selected Claude login directory")
	}
	return canonical, nil
}

// withConfiguredData is the inverse of withCanonicalClaudeData for writers whose
// output names kae's data directory as configured: the global fragment spells
// homes the way every other writer of it does.
func (app *App) withConfiguredData(dir string) *App {
	scoped := *app
	scoped.Paths.DataDir = dir
	scoped.claudeNativeData = nil
	return &scoped
}

// dropStaleGlobalManagedBinding removes the global record once state.synced no
// longer names its account. mutateSyncedWithRegenerator calls it for every
// synced write.
func dropStaleGlobalManagedBinding(st *state.State) bool {
	record, ok := st.ClaudeManagedBindings[constants.ClaudeManagedBindingGlobal]
	if !ok || st.Synced[constants.ToolClaude] == record.Account {
		return false
	}
	delete(st.ClaudeManagedBindings, constants.ClaudeManagedBindingGlobal)
	if len(st.ClaudeManagedBindings) == 0 {
		st.ClaudeManagedBindings = nil
	}
	return true
}

func setClaudeManagedBinding(st *state.State, key string, record state.ClaudeManagedBinding) {
	if st.ClaudeManagedBindings == nil {
		st.ClaudeManagedBindings = map[string]state.ClaudeManagedBinding{}
	}
	st.ClaudeManagedBindings[key] = record
}

// adoptClaudeManagedPin is the opt-in of a bound directory: it points the
// directory's Claude credential line at the account's selected managed login
// and records the binding. The caller holds the directory's pin lock. The
// shared native lease excludes a selection change, which holds it exclusively.
// The fragment is written before the record, so a failed record write leaves a
// fragment the retention check still reads.
func (app *App) adoptClaudeManagedPin(ctx context.Context, absDir, account string) error {
	const tool = constants.ToolClaude
	if !filepath.IsAbs(absDir) || filepath.Clean(absDir) != absDir {
		return errf(constants.ExitUnsafeRefused, "%s is not bound to %s/%s; run kae pin there first", absDir, tool, account)
	}
	canonical, err := app.canonicalClaudeApp(ctx)
	if err != nil {
		return err
	}
	lease, err := canonical.acquireClaudeNativeLease(ctx, account, true, false)
	if err != nil {
		return err
	}
	defer lease.Release()
	entry, _, err := canonical.resolveCredentialEntry(ctx, tool, account, credentialSourceManaged)
	if err != nil {
		return err
	}
	path := filepath.Join(absDir, fragmentRelPath)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return errf(constants.ExitUnsafeRefused, "%s is not bound to %s/%s; run kae pin there first", absDir, tool, account)
	}
	if err != nil {
		return err
	}
	info := parseDirFragment(string(data))
	current := info.CredDirs[tool]
	if info.Accounts[tool] != account || current == "" {
		return errf(constants.ExitUnsafeRefused, "%s is not bound to %s/%s; run kae pin there first", absDir, tool, account)
	}
	if err := writeCredentialLine(path, string(data), current, entry.dir); err != nil {
		return err
	}
	_, err = app.mutateState(func(st *state.State) {
		setClaudeManagedBinding(st, paths.PinID(absDir), state.ClaudeManagedBinding{Account: account, LoginDir: entry.dir, Dir: absDir})
	})
	return err
}

// adoptClaudeManagedGlobal is the opt-in of the global isolated home. The
// record goes through the synced seam, so the fragment derived from it changes
// in the same state critical section.
func (app *App) adoptClaudeManagedGlobal(ctx context.Context, account string) error {
	const tool = constants.ToolClaude
	canonical, err := app.canonicalClaudeApp(ctx)
	if err != nil {
		return err
	}
	lease, err := canonical.acquireClaudeNativeLease(ctx, account, true, false)
	if err != nil {
		return err
	}
	defer lease.Release()
	entry, _, err := canonical.resolveCredentialEntry(ctx, tool, account, credentialSourceManaged)
	if err != nil {
		return err
	}
	var refused error
	_, err = app.mutateSyncedAndFragment(nil, func(st *state.State) bool {
		if st.Synced[tool] != account {
			refused = errf(constants.ExitUnsafeRefused, "the global isolated Claude home is not selected for %s/%s; run kae use -i %s %s first", tool, account, tool, account)
			return false
		}
		want := state.ClaudeManagedBinding{Account: account, LoginDir: entry.dir}
		if st.ClaudeManagedBindings[constants.ClaudeManagedBindingGlobal] == want {
			return false
		}
		setClaudeManagedBinding(st, constants.ClaudeManagedBindingGlobal, want)
		return true
	})
	if refused != nil {
		return refused
	}
	return err
}

// rerenderClaudeManagedBindings moves every binding of account that opted into
// the managed login to selected, the generation a selection change has just
// published. The caller holds the account's exclusive native lease, so no
// adoption or shared-config launch reads the selection meanwhile, and calls
// this on an App with the configured data directory. Lock order: native lease,
// then each pin lock (tried, never waited for), then the state lock.
//
// It returns the bindings left on an earlier generation, by bound directory or
// constants.ClaudeManagedBindingGlobal. A busy pin lock, an unreadable fragment
// or a failed write leaves that binding's fragment and record as they were, so
// the earlier generation stays referenced. An empty selected leaves every
// binding as it was.
func (app *App) rerenderClaudeManagedBindings(account, selected string) ([]string, error) {
	st, err := app.loadState()
	if err != nil {
		return nil, err
	}
	var stale []string
	for _, key := range slices.Sorted(maps.Keys(st.ClaudeManagedBindings)) {
		record := st.ClaudeManagedBindings[key]
		if record.Account != account {
			continue
		}
		label := cmp.Or(record.Dir, key)
		if key == constants.ClaudeManagedBindingGlobal {
			label = key
		}
		if selected == "" {
			stale = append(stale, label)
			continue
		}
		var err error
		if key == constants.ClaudeManagedBindingGlobal {
			err = app.rerenderClaudeManagedGlobal(account, selected)
		} else {
			err = app.rerenderClaudeManagedPin(key, record, selected)
		}
		if err != nil {
			stale = append(stale, label)
		}
	}
	return stale, nil
}

func (app *App) rerenderClaudeManagedGlobal(account, selected string) error {
	_, err := app.mutateSyncedAndFragment(nil, func(st *state.State) bool {
		record, ok := st.ClaudeManagedBindings[constants.ClaudeManagedBindingGlobal]
		if !ok || record.Account != account || record.LoginDir == selected {
			return false
		}
		record.LoginDir = selected
		setClaudeManagedBinding(st, constants.ClaudeManagedBindingGlobal, record)
		return true
	})
	return err
}

// rerenderClaudeManagedPin rewrites one bound directory under its pin lock. A
// fragment that is gone, or that no longer names a generation of this
// account's login, has left the managed source, and its record is forgotten.
func (app *App) rerenderClaudeManagedPin(key string, record state.ClaudeManagedBinding, selected string) error {
	const tool = constants.ToolClaude
	if !filepath.IsAbs(record.Dir) || filepath.Clean(record.Dir) != record.Dir || paths.PinID(record.Dir) != key {
		return errf(constants.ExitUnsafeRefused, "%s is not bound to %s/%s; run kae pin there first", record.Dir, tool, record.Account)
	}
	pin, err := app.acquirePinLock(record.Dir)
	if err != nil {
		return err
	}
	defer pin.Release()
	path := filepath.Join(record.Dir, fragmentRelPath)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return app.forgetClaudeManagedBinding(key, record)
	}
	if err != nil {
		return err
	}
	info := parseDirFragment(string(data))
	current := info.CredDirs[tool]
	if info.Accounts[tool] != record.Account || !sameClaudeLoginRoot(current, selected) {
		return app.forgetClaudeManagedBinding(key, record)
	}
	if err := writeCredentialLine(path, string(data), current, selected); err != nil {
		return err
	}
	_, err = app.mutateState(func(st *state.State) {
		if st.ClaudeManagedBindings[key] == record {
			record.LoginDir = selected
			setClaudeManagedBinding(st, key, record)
		}
	})
	return err
}

func (app *App) forgetClaudeManagedBinding(key string, record state.ClaudeManagedBinding) error {
	_, err := app.mutateState(func(st *state.State) {
		if st.ClaudeManagedBindings[key] == record {
			delete(st.ClaudeManagedBindings, key)
			if len(st.ClaudeManagedBindings) == 0 {
				st.ClaudeManagedBindings = nil
			}
		}
	})
	return err
}

// sameClaudeLoginRoot reports whether dir is a generation beside selected, that
// is, a generation of the same account's managed login.
func sameClaudeLoginRoot(dir, selected string) bool {
	return dir != "" && filepath.Dir(dir) == filepath.Dir(selected) && validClaudeNativeStoreName(filepath.Base(dir))
}

// writeCredentialLine replaces the one Claude credential line of a
// per-directory fragment, which must name from, and writes the result. A
// fragment with any other credential line is left alone.
func writeCredentialLine(path, content, from, to string) error {
	if from == to {
		return nil
	}
	credVar := credentialEnvVar(constants.ToolClaude)
	lines := strings.Split(content, "\n")
	found := false
	for i, line := range lines {
		if !strings.HasPrefix(line, credVar+" = ") {
			continue
		}
		if found || line != fmt.Sprintf("%s = %q", credVar, from) {
			return errf(constants.ExitUnsafeRefused, "cannot update the Claude credential line in %s", path)
		}
		lines[i] = fmt.Sprintf("%s = %q", credVar, to)
		found = true
	}
	if !found {
		return errf(constants.ExitUnsafeRefused, "cannot update the Claude credential line in %s", path)
	}
	return patch.WriteFileAtomic(path, []byte(strings.Join(lines, "\n")), 0o644)
}

// warnClaudeManagedRerender re-renders account's opted-in bindings after a
// selection change and names each binding it could not update. A warning
// leaves the exit code unchanged.
func (app *App) warnClaudeManagedRerender(account, selected string) {
	stale, err := app.rerenderClaudeManagedBindings(account, selected)
	if err != nil {
		warnf("kae could not update the bindings that use the managed Claude login of claude/%s: %v", account, err)
		return
	}
	for _, binding := range stale {
		if binding == constants.ClaudeManagedBindingGlobal {
			warnf("the global isolated Claude home still names the previous managed login of claude/%s; kae could not update it", account)
			continue
		}
		warnf("%s still names the previous managed Claude login of claude/%s; kae could not update it", binding, account)
	}
}

// lockUnreferencedClaudeGeneration returns the account's exclusive native
// lease, held, when nothing refers to loginDir, and nil otherwise. A launch,
// an adoption or a selection change holds that lease, so a remover that keeps
// it through removal cannot race one of them.
func (app *App) lockUnreferencedClaudeGeneration(ctx context.Context, account, loginDir string) *lock.Lock {
	canonical, err := app.canonicalClaudeApp(ctx)
	if err != nil {
		return nil
	}
	lease, err := canonical.acquireClaudeNativeLease(ctx, account, false, false)
	if err != nil {
		return nil
	}
	if app.claudeGenerationReferenced(ctx, canonical, account, loginDir) {
		lease.Release()
		return nil
	}
	return lease
}

// claudeGenerationReferenced reports whether a generation of account's
// managed login must be kept: it is selected, a binding record names it, or a
// bound directory's fragment or the global fragment exports it. Anything kae
// cannot read counts as a reference.
func (app *App) claudeGenerationReferenced(ctx context.Context, canonical *App, account, loginDir string) bool {
	const tool = constants.ToolClaude
	selected, err := canonical.selectedClaudeNativeHome(canonical.Paths.ClaudeSharedRunDir(account))
	if err != nil || selected == loginDir {
		return true
	}
	st, err := app.loadState()
	if err != nil {
		return true
	}
	for _, record := range st.ClaudeManagedBindings {
		if record.LoginDir == loginDir {
			return true
		}
	}
	// A record can be lost (an older kae rewrites state.json without it), so the
	// fragments are read as well.
	index := app.boundDirectoryIndex()
	if index.err != nil || !index.complete {
		return true
	}
	for _, pin := range index.directories {
		if !pin.directoryExists() {
			continue
		}
		fragment, exists, err := pin.readFragment()
		if err != nil {
			return true
		}
		if exists && fragment.CredDirs[tool] == loginDir {
			return true
		}
	}
	global, err := readGlobalMiseFile(app.Paths.MiseGlobalFragmentFile())
	if err != nil {
		return true
	}
	isolated, _, _, err := splitGlobalMise(global.content)
	if err != nil {
		return true
	}
	var doc struct {
		Env map[string]string `toml:"env"`
	}
	if _, err := toml.Decode(isolated, &doc); err != nil {
		return true
	}
	return doc.Env[credentialEnvVar(tool)] == loginDir
}
