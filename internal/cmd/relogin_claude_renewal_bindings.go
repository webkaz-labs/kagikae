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
	// A rename leaves the earlier name's store item, which may still hold a
	// grant of the same login.
	recorded, err := app.loadClaudeLoginState()
	if err != nil {
		return nil, err
	}
	if place := claudeLoginPlace(recorded, name); place != name {
		dirs = append(dirs, configured.CredStoreDir(tool, place), app.Paths.CredStoreDir(tool, place))
	}
	pins, err := app.claudeRenewalPinDirs(ctx)
	if err != nil {
		return nil, err
	}
	global, err := app.claudeRenewalGlobalDir(ctx, configured)
	if err != nil {
		return nil, err
	}
	if global != "" {
		dirs = append(dirs, global)
	}
	dirs = append(dirs, pins...)
	return slices.DeleteFunc(dirs, func(dir string) bool { return dir == selected }), nil
}

func (app *App) claudeRenewalPinDirs(ctx context.Context) ([]string, error) {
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
		} else if !app.claudeRenewalCredentialLine(cred, name) {
			return nil, quotaSourceUnsafe
		}
		dirs = append(dirs, cred)
	}
	return dirs, ctx.Err()
}

func (app *App) claudeRenewalGlobalDir(ctx context.Context, configured paths.Paths) (string, error) {
	const tool = constants.ToolClaude
	root, err := resolveCodexWatchRetryDir(ctx, configured.StateDir)
	if err != nil {
		return "", err
	}
	recorded := state.New()
	source := quotaSourceFile{allowMissingParent: true}
	raw, err := source.read(ctx, filepath.Join(root, filepath.Base(configured.StateFile())), false)
	if !source.current(ctx) || (err != nil && !errors.Is(err, fs.ErrNotExist)) {
		return "", quotaSourceUnsafe
	}
	if err == nil && (json.Unmarshal(raw, recorded) != nil || recorded.SchemaVersion != constants.SchemaVersion) {
		return "", quotaSourceUnsafe
	}
	path := configured.MiseGlobalFragmentFile()
	target, err := resolveClaudeMiseFragment(ctx, path)
	if err != nil {
		return "", err
	}
	fragment := quotaSourceFile{allowMissingParent: true}
	raw, err = fragment.read(ctx, target, false)
	current, resolveErr := resolveClaudeMiseFragment(ctx, path)
	currentState, stateErr := resolveCodexWatchRetryDir(ctx, configured.StateDir)
	if resolveErr != nil || current != target || stateErr != nil || currentState != root ||
		!source.current(ctx) || !fragment.current(ctx) || (err != nil && !errors.Is(err, fs.ErrNotExist)) {
		return "", quotaSourceUnsafe
	}
	isolated, _, _, err := splitGlobalMise(string(raw))
	if err != nil {
		return "", err
	}
	env, err := globalMiseEnv(isolated)
	if err != nil {
		return "", err
	}
	name, synced := recorded.Synced[tool]
	home, hasHome := env[isolationEnvVar(tool)]
	cred, hasCred := env[credentialEnvVar(tool)]
	if !synced && !hasHome && !hasCred {
		return "", nil
	}
	if !config.ValidFileName(name) || !app.claudeRenewalBindingPath(home, app.Paths.GlobalIsolatedHomeDir(tool, name)) {
		return "", quotaSourceUnsafe
	}
	if !hasCred {
		return home, nil
	}
	if !app.claudeRenewalCredentialLine(cred, name) {
		return "", quotaSourceUnsafe
	}
	return cred, nil
}

// claudeRenewalCredentialLine reports whether cred, a binding's credential
// line, names name's credential store or a generation of name's managed login,
// under any spelling of the verified data root.
func (app *App) claudeRenewalCredentialLine(cred, name string) bool {
	const tool = constants.ToolClaude
	if app.claudeRenewalBindingPath(cred, app.Paths.CredStoreDir(tool, name)) {
		return true
	}
	place := claudeManagedLinePlaceIn(app.Paths, cred, func(root string) bool {
		return app.checkClaudeConfiguredData(root) == nil
	})
	if place == "" || place == name {
		return place != ""
	}
	// A login a rename left under an earlier name is still name's.
	recorded, err := app.loadClaudeLoginState()
	return err == nil && claudeLoginOwner(recorded, place) == name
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
