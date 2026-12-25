package cmd

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/webkaz-labs/kagikae/internal/artifact"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/state"
)

var reloginScopes = []string{
	constants.ReloginScopeDirectory, constants.ReloginScopeGlobal,
	constants.ReloginScopeIsolated, constants.ReloginScopeSharedRun,
}

type reloginPreview struct {
	SchemaVersion  int                       `json:"schema_version"`
	Tool           string                    `json:"tool"`
	Account        string                    `json:"account"`
	Scope          string                    `json:"scope"`
	Occupancy      string                    `json:"occupancy"`
	Evidence       string                    `json:"evidence,omitempty"`
	IsolationBusy  bool                      `json:"isolation_busy,omitempty"`
	ApplySupported bool                      `json:"apply_supported,omitempty"`
	Reason         string                    `json:"reason,omitempty"`
	Conflicts      []reloginSettingsConflict `json:"conflicts,omitempty"`
	Uncarried      []reloginUncarriedSetting `json:"uncarried_settings,omitempty"`
	ChromeProfile  *reloginChromeProfile     `json:"chrome_profile,omitempty"`
	ChromeReviewID string                    `json:"chrome_review_id,omitempty"`
}

type reloginTarget struct {
	scope   string
	credDir string // Explicitly mapped, separate Claude credential store.
	lock    string
}

func runCurrentReloginPreview(ctx context.Context, app *App, opts commonOpts, explicitTool string) int {
	if err := app.requireConfig(); err != nil {
		return finish(opts, err)
	}
	if explicitTool != "" && !supportsReloginPreview(explicitTool) {
		return finish(opts, errf(constants.ExitUnsupported, "targeted relogin preview supports Claude and Codex"))
	}
	dir, err := cwdAbs()
	if err != nil {
		return finish(opts, errResolveCwd(err))
	}
	bound, exists, err := readReloginBinding(ctx, dir)
	if err != nil {
		return finish(opts, app.errBoundMappingUnconfirmed(dir).withReason(constants.ReloginReasonUnavailable))
	}
	if exists {
		tool, err := reloginPreviewTool(bound.Accounts, explicitTool)
		if err != nil {
			return finish(opts, err)
		}
		name := bound.Accounts[tool]
		if tool == constants.ToolClaude {
			owner, err := app.claudeDirManagedAccount(dir, name, bound.CredDirs[tool])
			if err != nil {
				return finish(opts, err)
			}
			if owner != "" {
				name = owner
			}
		}
		if err := app.checkReloginPreviewAccount(ctx, tool, name); err != nil {
			return finish(opts, err)
		}
		target, err := app.reloginBoundTarget(dir, tool, name, bound)
		if err != nil || target.scope == "" {
			return finish(opts, app.errBoundMappingUnconfirmed(dir).withReason(constants.ReloginReasonUnavailable))
		}
		if target.scope == constants.ReloginScopeSharedRun {
			// The unnamed relogin there runs the named shared-config login.
			return app.previewManagedClaudeRelogin(ctx, opts, name, target, nil)
		}
		return app.reportReloginPreview(ctx, opts, tool, name, target)
	}
	recorded, err := app.loadState()
	if err != nil {
		return finish(opts, err)
	}
	tool, err := reloginPreviewTool(recorded.Active, explicitTool)
	if err != nil {
		return finish(opts, err)
	}
	name := recorded.Active[tool]
	if err := app.checkReloginPreviewAccount(ctx, tool, name); err != nil {
		return finish(opts, err)
	}
	target, err := app.reloginGlobalTarget(tool, name, constants.ReloginScopeGlobal, recorded)
	if err != nil {
		return finish(opts, err)
	}
	return app.reportReloginPreview(ctx, opts, tool, name, target)
}

func supportsReloginPreview(tool string) bool {
	return tool == constants.ToolClaude || tool == constants.ToolCodex
}

func reloginPreviewTool(accounts map[string]string, explicitTool string) (string, error) {
	var candidates []string
	for _, tool := range []string{constants.ToolClaude, constants.ToolCodex} {
		if (explicitTool == "" || tool == explicitTool) && accounts[tool] != "" {
			candidates = append(candidates, tool)
		}
	}
	switch len(candidates) {
	case 0:
		return "", errf(constants.ExitNotFound, "no current Claude or Codex login target matches; to inspect a registered account, run: kae relogin <tool> <account> --dry-run").
			withReason(constants.ReloginReasonUnavailable)
	case 1:
		return candidates[0], nil
	default:
		return "", errf(constants.ExitUsage, "more than one tool qualifies (%s); run: kae relogin <tool> --dry-run", l10n.List(candidates)).
			withReason(constants.ReloginReasonToolRequired)
	}
}

func runReloginPreview(ctx context.Context, app *App, opts commonOpts, tool, name, scope string) int {
	if err := app.requireConfig(); err != nil {
		return finish(opts, err)
	}
	if err := app.checkReloginPreviewAccount(ctx, tool, name); err != nil {
		return finish(opts, err)
	}
	// The preview of a global Claude login refuses where the login would.
	if tool == constants.ToolClaude && scope == constants.ReloginScopeGlobal {
		if err := app.refuseUnreadClaudeGlobalLogin(name); err != nil {
			return finish(opts, err)
		}
	}
	var target reloginTarget
	var err error
	if tool == constants.ToolClaude && scope == "" {
		// The preview infers what the named relogin would run, and refuses
		// where it would refuse.
		scopes, forced, scopesErr := app.namedClaudeReloginScopes(ctx)
		if scopesErr != nil {
			return finish(opts, scopesErr)
		}
		if forced {
			scope = scopes[0]
			target, err = app.resolveReloginTarget(ctx, tool, name, scope)
		} else {
			target, err = app.resolveReloginTargetAmong(ctx, tool, name, "", scopes)
		}
	} else {
		target, err = app.resolveReloginTarget(ctx, tool, name, scope)
	}
	if tool == constants.ToolClaude && scope == constants.ReloginScopeSharedRun {
		return app.previewManagedClaudeRelogin(ctx, opts, name, target, err)
	}
	if err != nil {
		return finish(opts, err)
	}
	if tool == constants.ToolCodex && scope == constants.ReloginScopeGlobal && target.scope == constants.ReloginScopeGlobal {
		ordinary, err := app.reviewOrdinaryCodexRelogin(ctx, name)
		if err == nil {
			ctx = context.WithValue(ctx, ordinaryCodexReloginTargetKey{}, ordinary)
		}
	}
	if tool == constants.ToolClaude && scope == constants.ReloginScopeGlobal && target.scope == constants.ReloginScopeGlobal {
		ctx = withOrdinaryClaudeReview(ctx)
	}
	return app.reportReloginPreview(ctx, opts, tool, name, target)
}

func (app *App) previewManagedClaudeRelogin(ctx context.Context, opts commonOpts, name string, target reloginTarget, unavailable error) int {
	if target.scope == "" {
		target = reloginTarget{scope: constants.ReloginScopeSharedRun, lock: claudeSharedRunLockName(name)}
	}
	report := app.reloginPreview(ctx, constants.ToolClaude, name, target)
	// Occupancy does not decide it: the relogin runs beside open conversations, and
	// checkManagedClaudeRelogin finds the holders that do stop it.
	if report.ChromeProfile != nil &&
		(report.ChromeProfile.DirectoryStatus == constants.ReloginChromeDirectoryPresent ||
			report.ChromeProfile.Dedicated && report.ChromeProfile.DirectoryStatus == constants.ReloginChromeDirectoryMissing) {
		saved, valid := app.claudeBrowserCapture(ctx, name)
		// Older captures may require reading the secret backend to resolve identity.
		if valid && saved.ClaudeIdentityDigest != "" {
			_, uncarried, err := app.checkManagedClaudeRelogin(ctx, name, true, true)
			if app.claudeSelectedLoginKnownSignedOut(ctx, saved) {
				// The new login goes into the same store, whose settings stay.
				uncarried = claudeReloginUncarried{}
			}
			// The Desktop app takes any stderr of a JSON preview for a failed one, so
			// the report itself carries them there.
			if opts.Format == formatJSON {
				report.Uncarried = uncarried.report()
			} else {
				warnMessages(uncarried.warnings())
			}
			if err == nil {
				_, err = app.claudeNativeRunBinary(ctx, toolBinary(constants.ToolClaude))
			}
			var refused *cmdError
			if errors.As(err, &refused) && refused.reason == constants.ReloginReasonClaudeSettingsConflict {
				report.Reason = refused.reason
				report.Conflicts = refused.conflicts
			}
			report.ApplySupported = err == nil && ctx.Err() == nil &&
				(unavailable == nil || exitOf(unavailable) == constants.ExitNotFound)
		}
	}
	if unavailable != nil && !report.ApplySupported && report.Reason == "" {
		return finish(opts, unavailable)
	}
	return printReloginPreview(opts, report)
}

func (app *App) checkReloginPreviewAccount(ctx context.Context, tool, name string) error {
	if !supportsReloginPreview(tool) {
		return errf(constants.ExitUnsupported, "targeted relogin preview supports Claude and Codex")
	}
	if !config.ValidFileName(name) {
		return errf(constants.ExitUnsafeRefused, "could not verify a relogin candidate").
			withReason(constants.ReloginReasonUnavailable)
	}
	capture, err := app.readAccountMetadata(ctx, tool, name)
	if err != nil || capture.Tool != tool || capture.Name != name {
		return app.errAccountRecord(tool, name, err)
	}
	return nil
}

func (app *App) reloginPreview(ctx context.Context, tool, name string, target reloginTarget) reloginPreview {
	report := reloginPreview{
		SchemaVersion: constants.SchemaVersion, Tool: tool, Account: name,
		ChromeProfile: app.previewReloginChromeProfile(ctx, tool, name),
		Scope:         target.scope, Occupancy: constants.ReloginOccupancyUnknown,
		Evidence: app.reloginOccupancyEvidence(ctx, tool, name, target),
		IsolationBusy: target.scope == constants.ReloginScopeIsolated &&
			lock.ExistingBusy(app.Paths.LocksDir(), isolationLifecycleLockName(tool)),
	}
	if target.scope == constants.ReloginScopeSharedRun && report.ChromeProfile != nil &&
		report.ChromeProfile.Dedicated && report.ChromeProfile.DirectoryStatus == constants.ReloginChromeDirectoryMissing {
		report.ChromeProfile.PrepareOnRelogin = true
	}
	if target.scope == constants.ReloginScopeSharedRun {
		report.ChromeReviewID = app.chromeReviewID(ctx, report.ChromeProfile)
		if report.ChromeReviewID != "" && report.ChromeProfile != nil && report.ChromeProfile.Dedicated &&
			report.ChromeProfile.DirectoryStatus == constants.ReloginChromeDirectoryPresent {
			report.ChromeProfile.ApprovalPending = len(app.pendingBrowserAccounts(ctx, tool, name)) != 0
		}
	}
	if ordinary, ok := ctx.Value(ordinaryCodexReloginTargetKey{}).(ordinaryCodexReloginReview); ok &&
		tool == constants.ToolCodex && target.scope == constants.ReloginScopeGlobal && ordinary.name == name {
		report.ChromeReviewID = app.chromeReviewID(ctx, report.ChromeProfile)
		if report.ChromeReviewID != "" && report.ChromeProfile != nil && report.ChromeProfile.Dedicated &&
			report.ChromeProfile.DirectoryStatus == constants.ReloginChromeDirectoryMissing {
			report.ChromeProfile.PrepareOnRelogin = true
		}
	}
	if tool == constants.ToolClaude && target.scope == constants.ReloginScopeGlobal && ordinaryClaudeReviewed(ctx) {
		report.ChromeReviewID = app.chromeReviewID(ctx, report.ChromeProfile)
	}
	if report.Evidence != "" {
		report.Occupancy = constants.ReloginOccupancyInUse
	}
	return report
}

func (app *App) reportReloginPreview(ctx context.Context, opts commonOpts, tool, name string, target reloginTarget) int {
	report := app.reloginPreview(ctx, tool, name, target)
	if tool == constants.ToolClaude && target.scope == constants.ReloginScopeIsolated && !report.IsolationBusy && report.Occupancy != constants.ReloginOccupancyInUse {
		dir, err := cwdAbs()
		if err == nil {
			bound, _, err := readReloginBinding(ctx, dir)
			if err == nil && bound.Accounts[tool] == name {
				verified, err := app.reloginBoundTarget(dir, tool, name, bound)
				if err == nil && verified.scope == constants.ReloginScopeDirectory {
					dirs := bindDirs{Config: bound.HomeDirs[tool], Cred: verified.credDir}
					report.ApplySupported = app.claudeReloginSharesIsolatedStore(ctx, name, dirs) &&
						!app.claudeAuthOverridesSet() &&
						ordinaryClaudeAuthFiles(filepath.Join(dirs.Config, claudeRunConfigName), dirs.Cred) &&
						validateClaudeAuthSettings(ctx, dirs.Config, app.Env.Home, claudeAuthNamedRelogin, "") == nil
				}
			}
		}
	}
	if tool == constants.ToolClaude && target.scope == constants.ReloginScopeGlobal && report.ChromeReviewID != "" &&
		report.Occupancy != constants.ReloginOccupancyInUse && report.ChromeProfile.DirectoryStatus == constants.ReloginChromeDirectoryPresent {
		report.ApplySupported = app.globalClaudeApplyReady(ctx, name)
	}
	if err := app.recheckCodexRunSelection(ctx, name); err != nil {
		return finish(opts, err)
	}
	return printReloginPreview(opts, report)
}

func (app *App) claudeReloginSharesIsolatedStore(ctx context.Context, name string, bound bindDirs) bool {
	const tool = constants.ToolClaude
	st, err := app.loadState()
	if err != nil || bound.Cred == "" {
		return false
	}
	isolated, err := app.reloginGlobalTarget(tool, name, constants.ReloginScopeIsolated, st)
	if err != nil || isolated.credDir != bound.Cred {
		return false
	}
	art := credentialArtifactName(tool)
	left, leftOK, leftErr := app.dirCredentialSpec(ctx, tool, art, bound)
	right, rightOK, rightErr := app.dirCredentialSpec(ctx, tool, art,
		bindDirs{Config: app.Paths.GlobalIsolatedHomeDir(tool, name), Cred: isolated.credDir})
	return leftErr == nil && rightErr == nil && leftOK && rightOK && left.Kind == right.Kind &&
		left.Target == right.Target && left.KeychainAccount == right.KeychainAccount && left.KeychainMatchAccount == right.KeychainMatchAccount
}

func printReloginPreview(opts commonOpts, report reloginPreview) int {
	if opts.Format == formatJSON {
		return encodeJSON(report)
	}
	if report.Reason == constants.ReloginReasonClaudeSettingsConflict {
		reportMessage(claudeReloginSettingsConflict())
		printReloginConflictHints(os.Stdout, report.Account, report.Conflicts)
		return constants.ExitOK
	}
	if report.Occupancy == constants.ReloginOccupancyInUse {
		reportf("Relogin preview for %s/%s — %s store in use", report.Tool, report.Account, report.Scope)
		if report.Tool == constants.ToolClaude && report.Scope == constants.ReloginScopeSharedRun && report.ApplySupported {
			reportf("The relogin can run now: open conversations do not have to be closed")
		}
	} else {
		reportf("Relogin preview for %s/%s — use of the %s store is unknown", report.Tool, report.Account, report.Scope)
	}
	if report.IsolationBusy {
		reportf("The %s isolation lock is held for the tool", report.Tool)
	}
	if profile := report.ChromeProfile; profile != nil {
		profile.print()
	}
	return constants.ExitOK
}

func (app *App) reloginOccupancyEvidence(ctx context.Context, tool, name string, target reloginTarget) string {
	lockDir := app.Paths.LocksDir()
	if target.lock != "" && lock.ExistingBusy(lockDir, target.lock) {
		return constants.ReloginEvidenceLock
	}
	if tool == constants.ToolClaude && target.scope == constants.ReloginScopeSharedRun {
		native, err := app.acquireClaudeNativeLease(ctx, name, false, true)
		native.Release()
		if err != nil && exitOf(err) == constants.ExitLockBusy {
			return constants.ReloginEvidenceLock
		}
	}
	if target.credDir != "" {
		if lock.ExistingBusy(lockDir, claudeSharedRunLockName(name)) {
			return constants.ReloginEvidenceLock
		}
		if target.scope != constants.ReloginScopeDirectory {
			bound, err := app.reloginDirectoryTarget(ctx, tool, name)
			if err == nil && bound.credDir == target.credDir && lock.ExistingBusy(lockDir, bound.lock) {
				return constants.ReloginEvidenceLock
			}
		}
	}
	if tool == constants.ToolCodex && target.scope == constants.ReloginScopeSharedRun {
		connections, _ := runner.ObserveCodexConnections(app.codexConnectionScope(name), 0)
		if len(connections) > 0 {
			return constants.ReloginEvidenceConnection
		}
	}
	return ""
}

func (app *App) resolveReloginTarget(ctx context.Context, tool, name, requested string) (reloginTarget, error) {
	scopes := reloginScopes
	if requested != "" {
		scopes = []string{requested}
	}
	return app.resolveReloginTargetAmong(ctx, tool, name, requested, scopes)
}

// claudeInferredReloginScopes are the scopes a named Claude relogin without
// --scope chooses among in a bound directory where it does not select the
// managed login (namedClaudeReloginScopes). The global store is never
// inferred: the managed login is the one every Claude using the account reads
// (docs/CLI.md § Named Claude relogin), so --scope global stays explicit.
var claudeInferredReloginScopes = slices.DeleteFunc(slices.Clone(reloginScopes), func(scope string) bool {
	return scope == constants.ReloginScopeGlobal
})

func (app *App) resolveReloginTargetAmong(ctx context.Context, tool, name, requested string, scopes []string) (reloginTarget, error) {
	var candidates []reloginTarget
	var recorded *state.State
	for _, scope := range scopes {
		var err error
		if recorded == nil && (scope == constants.ReloginScopeGlobal || scope == constants.ReloginScopeIsolated) {
			recorded, err = app.loadState()
		}
		var target reloginTarget
		if err == nil {
			target, err = app.reloginStoreScope(ctx, tool, name, scope, recorded)
		}
		if err != nil {
			if unavailable := codexSharedUnavailable(err); unavailable != nil {
				return reloginTarget{}, unavailable
			}
			return reloginTarget{}, errf(constants.ExitUnsafeRefused,
				"cannot verify the %s store for %s/%s; use --scope to inspect another store", scope, tool, name).
				withReason(constants.ReloginReasonUnavailable)
		}
		if target.scope == "" || requested != "" && target.scope != requested {
			// A requested scope names its own store: a bound directory on the
			// managed login is the shared-config target, not a directory store.
			continue
		}
		if slices.ContainsFunc(candidates, func(candidate reloginTarget) bool {
			if target.credDir != "" {
				return candidate.credDir == target.credDir
			}
			// A directory on the managed login resolves to the shared-config target.
			return target.scope == constants.ReloginScopeSharedRun && candidate == target
		}) {
			continue
		}
		candidates = append(candidates, target)
	}
	switch len(candidates) {
	case 0:
		if requested != "" {
			return reloginTarget{}, errf(constants.ExitNotFound, "the %s store is unavailable for %s/%s", requested, tool, name).
				withReason(constants.ReloginReasonUnavailable)
		}
		return reloginTarget{}, errf(constants.ExitNotFound,
			"no eligible store was found for %s/%s; for a bound store, run the preview in its directory", tool, name).
			withReason(constants.ReloginReasonUnavailable)
	case 1:
		return candidates[0], nil
	default:
		matches := make([]string, 0, len(candidates))
		for _, candidate := range candidates {
			matches = append(matches, candidate.scope)
		}
		return reloginTarget{}, errf(constants.ExitUsage, "more than one store matches %s/%s (%s); choose one with --scope",
			tool, name, l10n.List(matches)).withReason(constants.ReloginReasonAmbiguous)
	}
}

func (app *App) reloginStoreScope(ctx context.Context, tool, name, scope string, recorded *state.State) (reloginTarget, error) {
	switch scope {
	case constants.ReloginScopeDirectory:
		return app.reloginDirectoryTarget(ctx, tool, name)
	case constants.ReloginScopeGlobal, constants.ReloginScopeIsolated:
		return app.reloginGlobalTarget(tool, name, scope, recorded)
	case constants.ReloginScopeSharedRun:
		if tool == constants.ToolClaude {
			return app.reloginClaudeSharedTarget(name)
		}
		return app.reloginCodexSharedTarget(ctx, name)
	default:
		return reloginTarget{}, fs.ErrInvalid
	}
}

func (app *App) reloginDirectoryTarget(ctx context.Context, tool, name string) (reloginTarget, error) {
	dir, err := cwdAbs()
	if err != nil {
		return reloginTarget{}, err
	}
	bound, _, err := readReloginBinding(ctx, dir)
	if err != nil {
		return reloginTarget{}, err
	}
	return app.reloginBoundTarget(dir, tool, name, bound)
}

func (app *App) reloginBoundTarget(dir, tool, name string, bound fragmentInfo) (reloginTarget, error) {
	cred := bound.CredDirs[tool]
	// A directory whose credential line names a generation of the account's
	// managed login has no store of its own: its login is the managed one,
	// also when a rename left the old name in the fragment.
	managed := false
	if tool == constants.ToolClaude {
		owner, err := app.claudeDirManagedAccount(dir, bound.Accounts[tool], cred)
		if err != nil {
			return reloginTarget{}, err
		}
		managed = owner == name
	}
	if bound.Accounts[tool] != name && !managed {
		return reloginTarget{}, nil
	}
	home, ok := app.boundStoreDir(paths.PinID(dir), tool, bound)
	if !ok || bound.HomeDirs[tool] != home || !app.reloginManagedDir(home) {
		return reloginTarget{}, fs.ErrInvalid
	}
	if managed {
		return reloginTarget{scope: constants.ReloginScopeSharedRun, lock: claudeSharedRunLockName(name)}, nil
	}
	if cred != "" && (cred != app.credStoreDir(tool, name) || !app.reloginManagedDir(cred)) {
		return reloginTarget{}, fs.ErrInvalid
	}
	return reloginTarget{scope: constants.ReloginScopeDirectory, credDir: cred, lock: pinLockName(dir)}, nil
}

func readReloginBinding(ctx context.Context, dir string) (fragmentInfo, bool, error) {
	// Resolve platform aliases such as /var on macOS only for the current
	// directory. The bounded reader below rejects links in the project fragment path.
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return fragmentInfo{}, false, err
	}
	cwd, err := os.Stat(".")
	if err != nil {
		return fragmentInfo{}, false, err
	}
	info, err := os.Stat(root)
	if err != nil || !os.SameFile(cwd, info) {
		return fragmentInfo{}, false, fs.ErrInvalid
	}
	file := quotaSourceFile{allowMissingParent: true, allowUnownedAbsence: true}
	content, err := file.read(ctx, filepath.Join(root, fragmentRelPath), false)
	if errors.Is(err, fs.ErrNotExist) {
		return fragmentInfo{}, false, nil
	}
	if err != nil {
		return fragmentInfo{}, false, err
	}
	binding, err := parseRebindPreviewBinding(string(content))
	return binding, true, err
}

func (app *App) reloginGlobalTarget(tool, name, scope string, st *state.State) (reloginTarget, error) {
	if scope == constants.ReloginScopeGlobal {
		if st.Active[tool] != name {
			return reloginTarget{}, nil
		}
		return reloginTarget{scope: scope, lock: tool}, nil
	}
	if st.Synced[tool] != name {
		return reloginTarget{}, nil
	}
	consistent, err := app.globalFragmentConsistent(st)
	if err != nil {
		return reloginTarget{}, err
	}
	cred := app.credStoreDir(tool, name)
	if !consistent || !app.reloginManagedDir(app.Paths.GlobalIsolatedHomeDir(tool, name)) ||
		(cred != "" && !app.reloginManagedDir(cred)) {
		return reloginTarget{}, fs.ErrInvalid
	}
	return reloginTarget{scope: scope, credDir: cred}, nil
}

func (app *App) reloginManagedDir(dir string) bool {
	dataRoot, err := filepath.EvalSymlinks(app.Paths.DataDir)
	if err != nil {
		return false
	}
	return reloginManagedDirAt(dataRoot, app.Paths.DataDir, dir)
}

func reloginManagedDirAt(root, dataDir, dir string) bool {
	relative, err := filepath.Rel(dataDir, dir)
	if err != nil {
		return false
	}
	resolved, err := filepath.EvalSymlinks(dir)
	return err == nil && resolved == filepath.Join(root, relative) && pathWithin(resolved, root) && dirExists(resolved)
}

func (app *App) reloginClaudeSharedTarget(name string) (reloginTarget, error) {
	home := app.Paths.ClaudeSharedRunDir(name)
	_, selected, err := app.selectedClaudeLoginHome(name)
	if err != nil {
		return reloginTarget{}, err
	}
	if selected != "" {
		return reloginTarget{scope: constants.ReloginScopeSharedRun, lock: claudeSharedRunLockName(name)}, nil
	}
	if _, err := os.Lstat(home); errors.Is(err, fs.ErrNotExist) {
		return reloginTarget{}, nil
	} else if err != nil {
		return reloginTarget{}, err
	}
	cred := app.credStoreDir(constants.ToolClaude, name)
	if _, err := os.Lstat(cred); errors.Is(err, fs.ErrNotExist) {
		entries, err := os.ReadDir(home)
		if err == nil && len(entries) == 1 && entries[0].IsDir() &&
			entries[0].Name() == filepath.Base(claudeNativeStoreRoot(home)) {
			return reloginTarget{}, nil
		}
	}
	if !dirExists(home) || !dirExists(cred) {
		return reloginTarget{}, fs.ErrInvalid
	}
	realHome, dataRoot, err := app.claudeSharedRoots()
	if err != nil {
		return reloginTarget{}, err
	}
	if err := app.prepareClaudeSharedDirs(home, cred, realHome, dataRoot, false); err != nil {
		return reloginTarget{}, err
	}
	return reloginTarget{scope: constants.ReloginScopeSharedRun, credDir: cred}, nil
}

func (app *App) reloginCodexSharedTarget(ctx context.Context, name string) (reloginTarget, error) {
	spec, err := app.codexSharedCredentialSpec(ctx, name)
	if err != nil || spec.Target == "" {
		return reloginTarget{}, err
	}
	return reloginTarget{scope: constants.ReloginScopeSharedRun, lock: codexSharedRunLockName(name)}, nil
}

func (app *App) codexSharedCredentialSpec(ctx context.Context, name string) (artifact.Spec, error) {
	configured := app.codexSharedRunHome(name)
	dataRoot, err := filepath.EvalSymlinks(app.Paths.DataDir)
	home := ""
	if err == nil {
		home = app.codexSharedHomeAt(dataRoot, name)
	}
	info, entryErr := codexSharedEntry(configured, true, false)
	if err := checkCodexRunSelection(ctx, name, home, info); err != nil {
		return artifact.Spec{}, err
	}
	if errors.Is(entryErr, fs.ErrNotExist) {
		return artifact.Spec{}, nil
	}
	if entryErr != nil {
		return artifact.Spec{}, entryErr
	}
	resolved, err := filepath.EvalSymlinks(configured)
	if err != nil || resolved != home || !pathWithin(home, dataRoot) {
		return artifact.Spec{}, fs.ErrInvalid
	}
	sourceHome, recorded, err := app.codexReloginSourceHome(ctx, home, dataRoot)
	if err != nil {
		return artifact.Spec{}, err
	}
	realHome := sourceHome.resolved
	if err := checkCodexSharedAuthLock(home); err != nil {
		return artifact.Spec{}, err
	}
	if _, err := codexSharedEntry(filepath.Join(home, codexSharedSeededFile), false, true); err != nil {
		return artifact.Spec{}, err
	}
	if _, err := codexSharedEntry(filepath.Join(home, codexSharedAuthFile), false, true); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return artifact.Spec{}, err
	}
	settings := filepath.Join(home, codexSharedConfigFile)
	if info, err := os.Lstat(settings); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			source := filepath.Join(realHome, codexSharedConfigFile)
			if linked, err := os.Readlink(settings); err != nil || linked != source {
				if err == nil && !recorded {
					return artifact.Spec{}, errCodexReloginSourceUnavailable()
				}
				return artifact.Spec{}, fs.ErrInvalid
			}
			settings = source
		}
		if _, err := codexSharedEntry(settings, false, false); err != nil {
			return artifact.Spec{}, err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return artifact.Spec{}, err
	}
	globalAuth := filepath.Join(realHome, codexSharedAuthFile)
	if info, err := os.Lstat(globalAuth); err == nil && info.Mode()&os.ModeSymlink != 0 {
		resolved, err := filepath.EvalSymlinks(globalAuth)
		managedAuth := filepath.Join(home, codexSharedAuthFile)
		if err != nil || resolved == managedAuth || sharedCodexSameFile(resolved, managedAuth) {
			return artifact.Spec{}, fs.ErrInvalid
		}
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return artifact.Spec{}, err
	}
	spec, err := codexSharedFileSpec(ctx, home, settings, nil)
	if err != nil {
		return artifact.Spec{}, err
	}
	if err := app.recheckCodexRunSelection(ctx, name); err != nil {
		return artifact.Spec{}, err
	}
	return spec, nil
}

type codexReloginHomeBinding struct {
	original, resolved string
	info               fs.FileInfo
}

func (binding codexReloginHomeBinding) current() bool {
	resolved, err := preservationFileTarget(binding.original)
	if err != nil || resolved != binding.resolved {
		return false
	}
	info, err := os.Stat(binding.original)
	if binding.info == nil {
		return errors.Is(err, fs.ErrNotExist)
	}
	return err == nil && os.SameFile(binding.info, info)
}

func (app *App) codexReloginSourceHome(ctx context.Context, home, dataRoot string) (codexReloginHomeBinding, bool, error) {
	source, err := readCodexPrivateRecord(ctx, filepath.Join(home, codexSharedSourceFile), codexSharedSourceLimit)
	if errors.Is(err, fs.ErrNotExist) {
		effective, err := app.codexReloginEffectiveHome(home, dataRoot)
		return effective, false, err
	}
	if err != nil {
		return codexReloginHomeBinding{}, false, err
	}
	resolved, err := resolveCodexReloginSourceHome(source, home, dataRoot, true)
	return resolved, true, err
}

func (app *App) codexReloginEffectiveHome(home, dataRoot string) (codexReloginHomeBinding, error) {
	source := app.realToolHome(constants.ToolCodex)
	if codexRunHomeCandidate(app.codexSharedPathAt(dataRoot, app.Paths.GlobalIsolatedHomeDir(constants.ToolCodex, "")), source) {
		source = filepath.Join(app.Env.Home, ".codex")
	}
	return resolveCodexReloginSourceHome(source, home, dataRoot, false)
}

func resolveCodexReloginSourceHome(source, home, dataRoot string, recorded bool) (codexReloginHomeBinding, error) {
	absolute, err := filepath.Abs(source)
	if err != nil || source == "" {
		return codexReloginHomeBinding{}, fs.ErrInvalid
	}
	resolved, err := preservationFileTarget(absolute)
	if err != nil || (recorded && resolved != source) || !codexSharedSourceSeparate(resolved, home, dataRoot) {
		return codexReloginHomeBinding{}, fs.ErrInvalid
	}
	info, err := codexSharedEntry(resolved, true, false)
	if err != nil && (recorded || !errors.Is(err, fs.ErrNotExist)) {
		return codexReloginHomeBinding{}, err
	}
	return codexReloginHomeBinding{original: absolute, resolved: resolved, info: info}, nil
}

func sharedCodexSameFile(a, b string) bool {
	first, firstErr := os.Stat(a)
	second, secondErr := os.Stat(b)
	return firstErr == nil && secondErr == nil && os.SameFile(first, second)
}
