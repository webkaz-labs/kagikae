package cmd

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

func (app *App) runClaudeSharedConfig(ctx context.Context, opts commonOpts, target runTarget, child []string) int {
	if warnings := (claudeadapter.Claude{}).CredentialOverrideWarnings(app.Env); len(warnings) > 0 {
		for _, warning := range warnings {
			warnMessage(warning)
		}
		return finish(opts, errf(constants.ExitUnsafeRefused, "remove the Claude authentication overrides before using --shared-config"))
	}
	lifecycle, err := app.acquireIsolationLifecycleReaders([]string{constants.ToolClaude})
	if err != nil {
		return finish(opts, err)
	}
	defer releaseLocks(lifecycle)
	runLock, err := app.acquireNamedLock("claude-shared-run-"+target.Account,
		"another Claude shared-config run is using %s; retry after it exits", target.Account)
	if err != nil {
		return finish(opts, err)
	}
	defer runLock.Release()

	home := app.Paths.ClaudeSharedRunDir(target.Account)
	entry := app.isolationEntryFor(target, home)
	if err := app.prepareClaudeSharedSettings(home, entry.CredDir); err != nil {
		return finish(opts, err)
	}
	if err := validateClaudeSharedSettings(ctx, home, app.Env.Home); err != nil {
		return finish(opts, err)
	}
	be, err := app.secretBackend()
	if err != nil {
		return finish(opts, err)
	}
	if err := app.materializeDirCredential(ctx, be, constants.ToolClaude, target.Account, home, false, true); err != nil {
		return finish(opts, err)
	}
	code, err := runner.RunInteractive(ctx, []string{entry.EnvVar + "=" + home, entry.CredEnvVar + "=" + entry.CredDir}, child[0], child[1:]...)
	if err != nil {
		return finish(opts, l10n.Errorf("run %s: %w", child[0], err))
	}
	return code
}

func validateClaudeSharedSettings(ctx context.Context, home, userHome string) error {
	files := []string{
		filepath.Join(home, "settings.json"), filepath.Join(home, "settings.local.json"),
		filepath.Join(".claude", "settings.json"), filepath.Join(".claude", "settings.local.json"),
	}
	if cwd, err := cwdAbs(); err == nil {
		if root := gitRepositoryRoot(ctx, cwd); root != "" {
			localRoot := root
			if info, err := os.Stat(filepath.Join(root, ".git")); err == nil && !info.IsDir() {
				out, _, code := runner.Run(ctx, "git", "worktree", "list", "--porcelain", "-z")
				first, _, _ := strings.Cut(out, "\x00")
				primary, found := strings.CutPrefix(first, "worktree ")
				if code == 0 && found && filepath.IsAbs(primary) && dirExists(primary) {
					localRoot = primary
				}
			}
			if !samePath(localRoot, cwd) && !samePath(localRoot, userHome) && ownedClaudeSettingsRoot(localRoot) {
				files = append(files, filepath.Join(localRoot, ".claude", "settings.local.json"))
			}
		}
	}
	for _, file := range files {
		info, err := os.Stat(file)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
			return errf(constants.ExitUnsafeRefused, "cannot check Claude authentication overrides in %s", file)
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return errf(constants.ExitUnsafeRefused, "cannot check Claude authentication overrides in %s", file)
		}
		helper, _, parseErr := patch.GetPointerJSONC(data, "/apiKeyHelper")
		rawEnv, found, envErr := patch.GetPointerJSONC(data, "/env")
		var values map[string]string
		if parseErr != nil || envErr != nil || (found && json.Unmarshal(rawEnv, &values) != nil) {
			return errf(constants.ExitUnsafeRefused, "cannot check Claude authentication overrides in %s", file)
		}
		if (len(helper) > 0 && string(helper) != `""` && string(helper) != "null") ||
			len((claudeadapter.Claude{}).CredentialOverrideWarnings(adapter.Env{Getenv: func(key string) string { return values[key] }})) > 0 {
			return errf(constants.ExitUnsafeRefused, "remove the Claude authentication override in %s before using --shared-config", file)
		}
	}
	return nil
}

func ownedClaudeSettingsRoot(root string) bool {
	for _, path := range []string{root, filepath.Join(root, ".git"), filepath.Join(root, ".claude")} {
		info, err := os.Lstat(path)
		if err != nil {
			return false
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || int(stat.Uid) != os.Geteuid() {
			return false
		}
	}
	return true
}

func (app *App) prepareClaudeSharedSettings(home, credentialDir string) error {
	if err := os.MkdirAll(app.Paths.DataDir, 0o700); err != nil {
		return l10n.Errorf("create shared-config store: %w", err)
	}
	root, err := os.OpenRoot(app.Paths.DataDir)
	if err != nil {
		return err
	}
	defer root.Close()
	realHome, err := filepath.Abs(app.realToolHome(constants.ToolClaude))
	if err != nil {
		return err
	}
	if resolved, err := filepath.EvalSymlinks(realHome); err == nil {
		realHome = resolved
	} else if !os.IsNotExist(err) {
		return err
	}
	dataRoot, err := filepath.EvalSymlinks(app.Paths.DataDir)
	if err != nil {
		return err
	}
	for _, dir := range []string{home, credentialDir} {
		relative, err := filepath.Rel(app.Paths.DataDir, dir)
		if err != nil {
			return err
		}
		if err := root.MkdirAll(relative, 0o700); err != nil {
			return l10n.Errorf("create shared-config store: %w", err)
		}
		resolved, err := filepath.EvalSymlinks(dir)
		if err != nil {
			return err
		}
		if resolved != filepath.Join(dataRoot, relative) ||
			pathWithin(resolved, realHome) || pathWithin(realHome, resolved) {
			return errf(constants.ExitUnsafeRefused, "Claude's shared-config store overlaps the shared home or uses redirected paths")
		}
	}
	for _, file := range []string{filepath.Join(home, ".claude.json"), filepath.Join(credentialDir, ".credentials.json")} {
		if info, err := os.Lstat(file); err == nil && !info.Mode().IsRegular() {
			return errf(constants.ExitUnsafeRefused, "Claude's private shared-config file is not a regular file: %s", file)
		} else if err != nil && !os.IsNotExist(err) {
			return err
		}
	}

	denied := app.bondDenylistItems(constants.ToolClaude)
	intended := map[string]bool{}
	for _, name := range []string{"settings.json", "settings.local.json", "CLAUDE.md", "keybindings.json", "projects", "sessions", "commands", "agents", "skills", "plugins", "rules"} {
		if slices.Contains(denied, name) {
			continue
		}
		source := filepath.Join(realHome, name)
		resolved, err := filepath.EvalSymlinks(source)
		if os.IsNotExist(err) && name == "projects" {
			if err := os.MkdirAll(source, 0o700); err != nil {
				return l10n.Errorf("create shared-config store: %w", err)
			}
			resolved, err = filepath.EvalSymlinks(source)
		}
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if privateClaudeSharedTarget(resolved, dataRoot) {
			continue
		}
		if err := linkSharedItem(source, filepath.Join(home, name)); err != nil {
			return err
		}
		intended[name] = true
	}
	stale, err := unintendedLinks(home, intended)
	if err != nil {
		return err
	}
	return retractLinks(home, stale)
}

func privateClaudeSharedTarget(resolved, dataRoot string) bool {
	switch filepath.Base(resolved) {
	case ".credentials.json", ".claude.json", "usage-exact.json":
		return true
	}
	return pathWithin(resolved, dataRoot)
}

func claudeSharedRunAccount(p paths.Paths, home string) string {
	name := filepath.Base(filepath.Dir(home))
	if config.ValidName(name) && filepath.Clean(home) == p.ClaudeSharedRunDir(name) {
		return name
	}
	return ""
}
