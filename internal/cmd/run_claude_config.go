package cmd

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/artifact"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

func (app *App) runClaudeSharedConfig(ctx context.Context, opts commonOpts, target runTarget, child []string, relink bool) int {
	home := app.Paths.ClaudeSharedRunDir(target.Account)
	if relink && opts.DryRun {
		return app.runClaudeRelink(opts, target.Account, home)
	}
	if warnings := (claudeadapter.Claude{}).CredentialOverrideWarnings(app.Env); !relink && len(warnings) > 0 {
		for _, warning := range warnings {
			warnMessage(warning)
		}
		return finish(opts, errf(constants.ExitUnsafeRefused, "remove the Claude authentication overrides before using --shared-config"))
	}
	if !relink && filepath.Base(child[0]) == "claude" {
		for _, arg := range child[1:] {
			if arg == "--" {
				break
			}
			flag, _, _ := strings.Cut(arg, "=")
			if flag == "--settings" || flag == "--setting-sources" {
				return finish(opts, errf(constants.ExitUnsupported, "Claude settings overrides are unsupported with --shared-config"))
			}
		}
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

	if relink {
		return app.runClaudeRelink(opts, target.Account, home)
	}
	entry := app.isolationEntryFor(target, home)
	result, err := app.prepareClaudeSharedSettings(home, entry.CredDir, prepareClaudeLinks)
	if err != nil {
		return finish(opts, err)
	}
	if len(result.Items) > 0 && opts.Format != formatJSON {
		notef("Claude account %s has local shared-settings overrides (%s); to back them up and relink, run: kae run --relink-shared-config claude %s",
			target.Account, l10n.List(result.Items), target.Account)
	}
	if err := validateClaudeSharedSettings(ctx, home, app.Env.Home); err != nil {
		return finish(opts, err)
	}
	be, err := app.secretBackend()
	if err != nil {
		return finish(opts, err)
	}
	if err := app.materializeDirCredential(ctx, be, constants.ToolClaude, target.Account, home, false, true); err != nil {
		if exitOf(err) == constants.ExitAuthMissing {
			return finish(opts, claudeRunLoginError(constants.RunAuthMissing))
		}
		return finish(opts, err)
	}
	if err := app.checkClaudeRunLogin(ctx, home, entry.CredDir, opts.RunNoPrompt); err != nil {
		return finish(opts, err)
	}
	if err := app.inheritClaudeRunSettings(ctx, home); err != nil {
		return finish(opts, err)
	}
	if opts.RunNoPrompt {
		if err := verifyClaudeRunTrust(ctx, home); err != nil {
			return finish(opts, err)
		}
	}
	env := []string{entry.EnvVar + "=" + home, entry.CredEnvVar + "=" + entry.CredDir, runAccountEnv([]runTarget{target})}
	return launchSharedConfigChild(ctx, opts, env, append(lifecycle, runLock), child)
}

func (app *App) checkClaudeRunLogin(ctx context.Context, home, credentialDir string, strict bool) error {
	specs, err := app.dirSpecs(ctx, constants.ToolClaude, bindDirs{Config: home, Cred: credentialDir})
	if err != nil {
		return err
	}
	spec, ok := specByName(specs, credentialArtifactName(constants.ToolClaude))
	if !ok {
		return claudeRunLoginError(constants.RunAuthUnverified)
	}
	value, err := artifact.ReadLive(ctx, spec)
	if err != nil {
		return claudeRunLoginError(constants.RunAuthUnverified)
	}
	if !value.Present {
		return claudeRunLoginError(constants.RunAuthMissing)
	}
	info := (claudeadapter.Claude{}).Freshness(value.Data)
	now := app.Now()
	if info.Revoked {
		return claudeRunLoginError(constants.RunAuthMissing)
	}
	if info.MissingAccess {
		info.ExpiresAt = time.Time{}
		if info.HasRefresh && !info.RefreshExpiresAt.IsZero() && !info.RefreshExpiresAt.After(now) {
			return claudeRunLoginError(constants.RunAuthExpired)
		}
	}
	if needsRelogin(info, now) {
		return claudeRunLoginError(constants.RunAuthExpired)
	}
	accessUsable := info.ExpiresAt.After(now)
	refreshUsable := info.HasRefresh && info.RefreshExpiresAt.After(now)
	if strict && !accessUsable && !refreshUsable {
		return claudeRunLoginError(constants.RunAuthUnverified)
	}
	return nil
}

func claudeRunLoginError(reason string) *cmdError {
	var err *cmdError
	switch reason {
	case constants.RunAuthMissing:
		err = errf(constants.ExitAuthMissing, "Claude has no usable saved login; the command was not started")
	case constants.RunAuthExpired:
		err = errf(constants.ExitAuthMissing, "the saved Claude login has expired; the command was not started")
	default:
		err = errf(constants.ExitAuthMissing, "kae cannot verify the saved Claude login; the command was not started")
	}
	err.reason = reason
	return err
}

type claudeLinkAction uint8

const (
	prepareClaudeLinks claudeLinkAction = iota
	previewClaudeRelink
	applyClaudeRelink
)

type claudeRelinkReport struct {
	SchemaVersion int      `json:"schema_version"`
	OK            bool     `json:"ok"`
	DryRun        bool     `json:"dry_run"`
	Account       string   `json:"account"`
	Items         []string `json:"items"`
	BackupDir     string   `json:"backup_dir,omitempty"`
}

func (app *App) runClaudeRelink(opts commonOpts, accountName, home string) int {
	if !dirExists(home) {
		return finish(opts, errf(constants.ExitNotFound, "no Claude shared-config directory for %s; run: kae run claude %s", accountName, accountName))
	}
	action := applyClaudeRelink
	if opts.DryRun {
		action = previewClaudeRelink
	}
	result, err := app.prepareClaudeSharedSettings(home, "", action)
	if err != nil {
		if result.BackupDir != "" {
			err = l10n.Errorf("Claude shared-config backups at %s: %w", result.BackupDir, err)
		}
		return finish(opts, err)
	}
	if opts.Format == formatJSON {
		result.SchemaVersion = constants.SchemaVersion
		result.OK, result.DryRun, result.Account = true, opts.DryRun, accountName
		return encodeJSON(result)
	}
	switch {
	case len(result.Items) == 0:
		reportf("Claude account %s has no local shared-settings overrides", accountName)
	case opts.DryRun:
		reportf("Would restore shared links for Claude account %s: %s", accountName, l10n.List(result.Items))
	default:
		reportf("Restored shared links for Claude account %s: %s", accountName, l10n.List(result.Items))
		if result.BackupDir != "" {
			reportf("Claude shared-config backups: %s", result.BackupDir)
		}
	}
	return constants.ExitOK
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

func (app *App) prepareClaudeSharedSettings(home, credentialDir string, action claudeLinkAction) (claudeRelinkReport, error) {
	if action == prepareClaudeLinks {
		if err := os.MkdirAll(app.Paths.DataDir, 0o700); err != nil {
			return claudeRelinkReport{}, l10n.Errorf("create shared-config store: %w", err)
		}
	}
	realHome, err := filepath.Abs(app.realToolHome(constants.ToolClaude))
	if err != nil {
		return claudeRelinkReport{}, err
	}
	if resolved, err := filepath.EvalSymlinks(realHome); err == nil {
		realHome = resolved
	} else if !os.IsNotExist(err) {
		return claudeRelinkReport{}, err
	}
	dataRoot, err := filepath.EvalSymlinks(app.Paths.DataDir)
	if err != nil {
		return claudeRelinkReport{}, err
	}
	if err := app.prepareClaudeSharedDirs(home, credentialDir, realHome, dataRoot, action == prepareClaudeLinks); err != nil {
		return claudeRelinkReport{}, err
	}
	return app.syncClaudeSharedLinks(home, realHome, dataRoot, action)
}

func (app *App) prepareClaudeSharedDirs(home, credentialDir, realHome, dataRoot string, create bool) error {
	root, err := os.OpenRoot(app.Paths.DataDir)
	if err != nil {
		return err
	}
	defer root.Close()
	dirs := []string{home}
	if credentialDir != "" {
		dirs = append(dirs, credentialDir)
	}
	for _, dir := range dirs {
		relative, err := filepath.Rel(app.Paths.DataDir, dir)
		if err != nil {
			return err
		}
		if create {
			if err := root.MkdirAll(relative, 0o700); err != nil {
				return l10n.Errorf("create shared-config store: %w", err)
			}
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
	if credentialDir != "" {
		for _, file := range []string{filepath.Join(home, ".claude.json"), filepath.Join(credentialDir, ".credentials.json")} {
			if info, err := os.Lstat(file); err == nil && !info.Mode().IsRegular() {
				return errf(constants.ExitUnsafeRefused, "Claude's private shared-config file is not a regular file: %s", file)
			} else if err != nil && !os.IsNotExist(err) {
				return err
			}
		}
	}
	return nil
}

func (app *App) syncClaudeSharedLinks(home, realHome, dataRoot string, action claudeLinkAction) (claudeRelinkReport, error) {
	denied := app.bondDenylistItems(constants.ToolClaude)
	intended := map[string]bool{}
	result := claudeRelinkReport{Items: []string{}}
	for _, name := range []string{"settings.json", "settings.local.json", "CLAUDE.md", "keybindings.json", "projects", "sessions", "commands", "agents", "skills", "plugins", "rules"} {
		if slices.Contains(denied, name) {
			continue
		}
		source := filepath.Join(realHome, name)
		resolved, err := filepath.EvalSymlinks(source)
		if os.IsNotExist(err) && name == "projects" && action == prepareClaudeLinks {
			if err := os.MkdirAll(source, 0o700); err != nil {
				return result, l10n.Errorf("create shared-config store: %w", err)
			}
			resolved, err = filepath.EvalSymlinks(source)
		}
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return result, err
		}
		if privateClaudeSharedTarget(resolved, dataRoot) {
			continue
		}
		destination := filepath.Join(home, name)
		exists, override, err := claudeSharedEntry(source, destination, action != prepareClaudeLinks)
		if err != nil {
			return result, err
		}
		if override || (!exists && action != prepareClaudeLinks) {
			result.Items = append(result.Items, name)
			if action == applyClaudeRelink {
				if !exists {
					if err := os.Symlink(source, destination); err != nil {
						return result, l10n.Errorf("link item %s: %w", destination, err)
					}
					continue
				}
				if result.BackupDir == "" {
					result.BackupDir, err = os.MkdirTemp(filepath.Dir(home), ".shared-run-backup-")
					if err != nil {
						return result, l10n.Errorf("create shared-config backup directory: %w", err)
					}
				}
				if err := backupAndRelinkClaudeSetting(source, destination, filepath.Join(result.BackupDir, name)); err != nil {
					return result, err
				}
			}
		} else if action == prepareClaudeLinks {
			if err := linkSharedItem(source, destination); err != nil {
				return result, err
			}
		}
		intended[name] = true
	}
	if action != prepareClaudeLinks {
		return result, nil
	}
	stale, err := unintendedLinks(home, intended)
	if err != nil {
		return result, err
	}
	return result, retractLinks(home, stale)
}

func claudeSharedEntry(source, destination string, includeAlternateLinks bool) (exists, override bool, err error) {
	info, err := os.Lstat(destination)
	if os.IsNotExist(err) {
		return false, false, nil
	}
	if err != nil {
		return false, false, l10n.Errorf("stat link item %s: %w", destination, err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return true, true, nil
	}
	if !includeAlternateLinks {
		return true, false, nil
	}
	target, err := os.Readlink(destination)
	return true, target != source, err
}

func backupAndRelinkClaudeSetting(source, destination, backup string) error {
	if err := os.Rename(destination, backup); err != nil {
		return l10n.Errorf("back up Claude shared-config override %s: %w", destination, err)
	}
	if err := os.Symlink(source, destination); err != nil {
		return l10n.Errorf("link item %s: %w", destination, err)
	}
	return nil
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
