package cmd

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/state"
)

// claudeRenewalComparisonDirs lists the credential bases whose items the
// renewed grant of name's selected generation, selected, must be independent
// of. A binding that exports selected itself shares the renewed login and is
// not a comparison base (docs/ADAPTERS.md § Managed login source).
func (app *App) claudeRenewalComparisonDirs(ctx context.Context, configured paths.Paths, name, selected string) ([]string, error) {
	const tool = constants.ToolClaude
	// Resolve to validate the root, but keep every literal spelling for
	// Claude's Keychain hash. Bindings can retain a third spelling.
	if err := app.checkClaudeConfiguredData(configured.DataDir); err != nil {
		return nil, err
	}
	dirs := []string{configured.CredStoreDir(tool, name), app.Paths.CredStoreDir(tool, name)}
	// One strict read of state.json serves the global binding, the login
	// place and every bound directory's record.
	global, recorded, err := app.claudeRenewalGlobalDir(ctx, configured)
	if err != nil {
		return nil, err
	}
	// A rename leaves the earlier name's store item, which may still hold a
	// grant of the same login.
	if place := claudeLoginPlace(recorded, name); place != name {
		dirs = append(dirs, configured.CredStoreDir(tool, place), app.Paths.CredStoreDir(tool, place))
	}
	pins, err := app.claudeRenewalPinDirs(ctx, recorded)
	if err != nil {
		return nil, err
	}
	if global != "" {
		dirs = append(dirs, global)
	}
	dirs = append(dirs, pins...)
	return slices.DeleteFunc(dirs, func(dir string) bool { return dir == selected }), nil
}

func (app *App) claudeRenewalPinDirs(ctx context.Context, recorded *state.State) ([]string, error) {
	const tool = constants.ToolClaude
	source := quotaSourceFile{root: app.claudeNativeData, allowMissingParent: true}
	index := filepath.Join(app.Paths.IsolationDir(), "dir")
	fd, _, err := source.openParent(ctx, index)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	dir := os.NewFile(uintptr(fd), app.Paths.IsolationDir())
	defer dir.Close()
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	var dirs []string
	for _, entry := range entries {
		pin := entry.Name()
		if pin == paths.GlobalSegment {
			continue
		}
		if !entry.IsDir() {
			if entry.Type()&os.ModeSymlink != 0 {
				return nil, quotaSourceUnsafe
			}
			continue
		}
		record := quotaSourceFile{root: app.claudeNativeData}
		raw, err := record.read(ctx, app.Paths.PinRecordFile(pin), true)
		project := strings.TrimSuffix(string(raw), "\n")
		if err != nil || !filepath.IsAbs(project) || filepath.Clean(project) != project || paths.PinID(project) != pin {
			return nil, quotaSourceUnsafe
		}
		resolved, err := filepath.EvalSymlinks(project)
		if err != nil {
			return nil, err
		}
		fragment := quotaSourceFile{allowMissingParent: true, allowUnownedAbsence: true}
		raw, err = fragment.read(ctx, filepath.Join(resolved, fragmentRelPath), false)
		current, resolveErr := filepath.EvalSymlinks(project)
		if resolveErr != nil || current != resolved || !record.current(ctx) || !fragment.current(ctx) {
			return nil, quotaSourceBindingChanged
		}
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		binding, err := parseRebindPreviewBinding(string(raw))
		if err != nil {
			return nil, err
		}
		name := binding.Accounts[tool]
		cred := binding.CredDirs[tool]
		if name == "" {
			if cred != "" || strings.Contains(string(raw), "\n"+isolationEnvVar(tool)+" = ") {
				return nil, quotaSourceUnsafe
			}
			continue
		}
		home, ok := app.boundStoreDir(pin, tool, binding)
		if !ok || !config.ValidFileName(name) || !app.claudeRenewalBindingPath(binding.HomeDirs[tool], home) {
			return nil, quotaSourceUnsafe
		}
		if cred == "" { // pre-split binding
			cred = binding.HomeDirs[tool]
		} else if !app.claudeRenewalCredentialLine(recorded, pin, name, cred) {
			return nil, quotaSourceUnsafe
		}
		dirs = append(dirs, cred)
	}
	return dirs, ctx.Err()
}

// claudeRenewalGlobalDir is the credential line of the global binding, and
// the state.json it read strictly with the global fragment.
func (app *App) claudeRenewalGlobalDir(ctx context.Context, configured paths.Paths) (string, *state.State, error) {
	const tool = constants.ToolClaude
	root, err := resolveCodexWatchRetryDir(ctx, configured.StateDir)
	if err != nil {
		return "", nil, err
	}
	recorded := state.New()
	source := quotaSourceFile{allowMissingParent: true}
	raw, err := source.read(ctx, filepath.Join(root, filepath.Base(configured.StateFile())), false)
	if !source.current(ctx) || (err != nil && !errors.Is(err, fs.ErrNotExist)) {
		return "", nil, quotaSourceUnsafe
	}
	if err == nil && (json.Unmarshal(raw, recorded) != nil || recorded.SchemaVersion != constants.SchemaVersion) {
		return "", nil, quotaSourceUnsafe
	}
	path := configured.MiseGlobalFragmentFile()
	target, err := resolveClaudeMiseFragment(ctx, path)
	if err != nil {
		return "", nil, err
	}
	fragment := quotaSourceFile{allowMissingParent: true}
	raw, err = fragment.read(ctx, target, false)
	current, resolveErr := resolveClaudeMiseFragment(ctx, path)
	currentState, stateErr := resolveCodexWatchRetryDir(ctx, configured.StateDir)
	if resolveErr != nil || current != target || stateErr != nil || currentState != root ||
		!source.current(ctx) || !fragment.current(ctx) || (err != nil && !errors.Is(err, fs.ErrNotExist)) {
		return "", nil, quotaSourceUnsafe
	}
	isolated, _, _, err := splitGlobalMise(string(raw))
	if err != nil {
		return "", nil, err
	}
	env, err := globalMiseEnv(isolated)
	if err != nil {
		return "", nil, err
	}
	name, synced := recorded.Synced[tool]
	home, hasHome := env[isolationEnvVar(tool)]
	cred, hasCred := env[credentialEnvVar(tool)]
	if !synced && !hasHome && !hasCred {
		return "", recorded, nil
	}
	if !config.ValidFileName(name) || !app.claudeRenewalBindingPath(home, app.Paths.GlobalIsolatedHomeDir(tool, name)) {
		return "", nil, quotaSourceUnsafe
	}
	if !hasCred {
		return home, recorded, nil
	}
	if !app.claudeRenewalCredentialLine(recorded, constants.ClaudeManagedBindingGlobal, name, cred) {
		return "", nil, quotaSourceUnsafe
	}
	return cred, recorded, nil
}

// claudeRenewalCredentialLine reports whether cred, the credential line of
// the binding recorded under key whose fragment names name, names name's
// credential store or a generation of a managed login that binding uses, under
// any spelling of the verified data root. The attribution is the one every
// other reader uses (claudeBoundManagedAccountAt), so a line a re-render moved
// while the fragment still names an earlier name stays name's.
func (app *App) claudeRenewalCredentialLine(recorded *state.State, key, name, cred string) bool {
	const tool = constants.ToolClaude
	if app.claudeRenewalBindingPath(cred, app.Paths.CredStoreDir(tool, name)) {
		return true
	}
	place := claudeManagedLinePlaceIn(app.Paths, cred, func(root string) bool {
		return app.checkClaudeConfiguredData(root) == nil
	})
	return claudeBoundManagedAccountAt(recorded, key, name, cred, place) != ""
}

func resolveClaudeMiseFragment(ctx context.Context, path string) (string, error) {
	parent, err := resolveCodexWatchRetryDir(ctx, filepath.Dir(path))
	if err != nil {
		return "", err
	}
	target, _, _, err := resolveMiseConfigTarget(filepath.Join(parent, filepath.Base(path)))
	return target, err
}

func (app *App) claudeRenewalBindingPath(recorded, canonical string) bool {
	if !literalBindingPath(recorded) || filepath.Clean(recorded) != recorded {
		return false
	}
	relative, err := filepath.Rel(app.Paths.DataDir, canonical)
	if err != nil || !filepath.IsLocal(relative) {
		return false
	}
	root, ok := strings.CutSuffix(recorded, string(filepath.Separator)+relative)
	return ok && app.checkClaudeConfiguredData(root) == nil
}
