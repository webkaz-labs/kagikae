package cmd

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/l10n"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/artifact"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/picker"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/secret"
)

// reloginActsOnCodex reports whether a relogin with these arguments can act on
// codex's login: one that names codex, or no tool.
func reloginActsOnCodex(positionals []string) bool {
	if len(positionals) == 0 {
		return true
	}
	tool, err := resolveToolArg(positionals[0])
	return err == nil && tool == constants.ToolCodex
}

// cmdRelogin drives a tool's own login flow into the store the current
// directory is bound to, then harvests the result back into that account's
// snapshot:
//
//	kae relogin [<tool>]
//
// It exists because the remedy it replaces is two facts a message could only
// ask the user to remember. `cd <dir> && claude /login` lands in the bound
// store **only** while the pin is active in that shell; with mise activation
// absent or the config untrusted the isolation variable is unset and the login
// refreshes the *real* home instead — the wrong account moves and the bound one
// is still stale. kae exports the variable itself here, so that hazard cannot
// happen rather than being warned about (docs/ROADMAP.md § Re-login UX). And a
// login inside a bound directory is only captured back the next time a bind or a
// sweep runs, so until then `kae use <tool> <account>` applies the older copy
// globally; this captures it back at the moment it is newest.
func cmdRelogin(ctx context.Context, args []string, newApp func(string) *App) int {
	flags, positionals := splitArgs(args, "--scope", "--browser-login", "--automatic")
	var scope, browserLogin, automatic *string
	var verifyBrowser, due, watch, deviceCode, setupBrowser, renewManaged bool
	var parsed *flag.FlagSet
	opts, ok := parseCommon("relogin", flags, true, func(fs *flag.FlagSet) {
		parsed = fs
		registerReloginFlags(fs, &scope, &browserLogin, &automatic, &verifyBrowser, &due, &watch, &deviceCode, &setupBrowser, &renewManaged)
	})
	if !ok {
		return constants.ExitUsage
	}
	if parsed.NArg() != 0 {
		return finish(opts, errf(constants.ExitUsage, "unexpected relogin arguments after --"))
	}
	ctx = browserHandoffContext(ctx, opts.Format)
	if automatic == nil && !watch && !due && !setupBrowser && reloginActsOnCodex(positionals) {
		if err := newApp(opts.ConfigPath).refuseInsideLoginCopy(constants.ToolCodex); err != nil {
			return finish(opts, err)
		}
	}
	if renewManaged {
		if watch || due || setupBrowser || deviceCode || verifyBrowser || automatic != nil || browserLogin != nil || scope != nil ||
			len(positionals) != 2 || positionals[0] != constants.ToolClaude || !config.ValidFileName(positionals[1]) ||
			opts.Yes == opts.DryRun {
			return finish(opts, errf(constants.ExitUsage, "run: kae relogin claude <account> --renew-managed --yes or --dry-run"))
		}
		ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer stop()
		return runManagedClaudeRenewal(ctx, newApp(opts.ConfigPath), opts, positionals[1])
	}
	if automatic != nil {
		claude := len(positionals) == 1 && positionals[0] == constants.ToolClaude
		validAction := slices.Contains([]string{"status", "enable", "disable", "accept", "decline"}, *automatic) ||
			claude && opts.Format == formatJSON && *automatic == claudeAutomaticFirstEnable
		if opts.DryRun || opts.Yes || watch || due || setupBrowser || deviceCode || verifyBrowser ||
			browserLogin != nil || scope != nil || len(positionals) != 0 && !claude || !validAction {
			return finish(opts, errf(constants.ExitUsage, "run: kae relogin --automatic status|enable|disable|accept|decline [claude] [--json]"))
		}
		if claude {
			return runClaudeAutomaticRelogin(ctx, newApp(opts.ConfigPath), opts, *automatic)
		}
		return runAutomaticRelogin(ctx, newApp(opts.ConfigPath), opts, *automatic)
	}
	if setupBrowser {
		if opts.Yes || deviceCode || watch || due || verifyBrowser || browserLogin != nil || scope != nil ||
			len(positionals) != 2 || !dedicatedChromeAccount(positionals[0], positionals[1]) {
			return finish(opts, errf(constants.ExitUsage, "run: kae relogin <claude|codex> <account> --setup-browser [--dry-run] [--json]"))
		}
		ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer stop()
		return runReloginBrowserSetup(ctx, newApp(opts.ConfigPath), opts, positionals[0], positionals[1])
	}
	if deviceCode {
		if opts.DryRun || opts.Yes || due || watch || verifyBrowser || browserLogin != nil ||
			(scope != nil && *scope != constants.ReloginScopeSharedRun) ||
			len(positionals) != 2 || positionals[0] != constants.ToolCodex || !config.ValidFileName(positionals[1]) {
			return finish(opts, errf(constants.ExitUsage, "run: kae relogin codex <account> --device-code [--json]"))
		}
		ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer stop()
		return runDeviceCodeCodexRelogin(ctx, newApp(opts.ConfigPath), opts, positionals[1], nil)
	}
	if watch {
		if opts.DryRun || opts.Yes || due || verifyBrowser || browserLogin != nil || scope != nil || len(positionals) != 0 {
			return finish(opts, errf(constants.ExitUsage, "run: kae relogin --watch [--json]"))
		}
		ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer stop()
		ticker := time.NewTicker(reloginWatchInterval)
		defer ticker.Stop()
		return runReloginWatch(ctx, newApp(opts.ConfigPath), opts, ticker.C)
	}
	if browserLogin != nil {
		action := *browserLogin
		for _, reviewed := range []string{constants.ReloginApply, constants.ReloginDiscard} {
			if id, scoped := strings.CutPrefix(action, reviewed+":"); scoped && validDedicatedChromeHex(id, 16) {
				action = reviewed
				ctx = context.WithValue(ctx, reviewedPreparedCodexLoginKey{}, id)
			}
		}
		ordinary := scope != nil && *scope == constants.ReloginScopeGlobal
		if opts.DryRun || due || verifyBrowser || scope != nil && *scope != constants.ReloginScopeSharedRun && !ordinary ||
			len(positionals) != 2 || positionals[0] != constants.ToolCodex || !config.ValidFileName(positionals[1]) ||
			!slices.Contains([]string{constants.ReloginPrepare, constants.ReloginApply, constants.ReloginDiscard}, action) {
			return finish(opts, errf(constants.ExitUsage, "run: kae relogin codex <account> --browser-login prepare|apply|discard"))
		}
		ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer stop()
		app := newApp(opts.ConfigPath)
		if ordinary {
			return runOrdinaryCodexBrowserLogin(ctx, app, opts, positionals[1], action)
		}
		return runPreparedCodexRelogin(ctx, app, opts, positionals[1], action)
	}
	if due {
		if !opts.DryRun || verifyBrowser || scope != nil || len(positionals) != 0 {
			return finish(opts, errf(constants.ExitUsage, "run: kae relogin --due --dry-run without a tool, account, --scope, or --verify-browser"))
		}
		return runReloginDue(ctx, newApp(opts.ConfigPath), opts)
	}
	if verifyBrowser {
		if opts.DryRun || scope != nil || len(positionals) != 2 || (positionals[0] != constants.ToolClaude && positionals[0] != constants.ToolCodex) {
			return finish(opts, errf(constants.ExitUsage, "run: kae relogin <claude|codex> <account> --verify-browser without --dry-run or --scope"))
		}
		name := positionals[1]
		if !config.ValidFileName(name) {
			return finish(opts, errf(constants.ExitUsage, "invalid account name"))
		}
		ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer stop()
		app := newApp(opts.ConfigPath)
		if positionals[0] == constants.ToolClaude {
			return runClaudeBrowserVerification(ctx, app, opts, name)
		}
		return runReloginBrowserVerification(ctx, app, opts, name)
	}
	if opts.DryRun && len(positionals) > 2 {
		return finish(opts, errf(constants.ExitUsage, "relogin preview accepts at most a tool and account"))
	}
	if opts.DryRun && len(positionals) == 2 {
		requested := ""
		if scope != nil {
			requested = *scope
			if !slices.Contains(reloginScopes, requested) {
				return finish(opts, errf(constants.ExitUsage, "relogin scope must be directory, global, isolated, or shared-config"))
			}
		}
		tool, err := resolveToolArg(positionals[0])
		if err != nil {
			return finish(opts, err)
		}
		if err := validateTool(tool); err != nil {
			return finish(opts, err)
		}
		name := positionals[1]
		if !config.ValidFileName(name) {
			return finish(opts, errf(constants.ExitUsage, "invalid account name"))
		}
		return runReloginPreview(ctx, newApp(opts.ConfigPath), opts, tool, name, requested)
	}
	if len(positionals) == 2 && positionals[0] == constants.ToolCodex {
		name := positionals[1]
		if !config.ValidFileName(name) {
			return finish(opts, errf(constants.ExitUsage, "invalid account name"))
		}
		if scope != nil && *scope != constants.ReloginScopeSharedRun {
			return finish(opts, errf(constants.ExitUsage, "named Codex relogin requires --scope shared-config when specifying a scope"))
		}
		ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer stop()
		return runManagedCodexRelogin(ctx, newApp(opts.ConfigPath), opts, name)
	}
	if len(positionals) == 2 && positionals[0] == constants.ToolClaude {
		name := positionals[1]
		if !config.ValidFileName(name) {
			return finish(opts, errf(constants.ExitUsage, "invalid account name"))
		}
		requested := ""
		if scope != nil {
			requested = *scope
			if !slices.Contains(reloginScopes, requested) {
				return finish(opts, errf(constants.ExitUsage, "relogin scope must be directory, global, isolated, or shared-config"))
			}
		}
		ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer stop()
		return runNamedClaudeRelogin(ctx, newApp(opts.ConfigPath), opts, name, requested, claude.StageNativeConfigLogin)
	}
	if scope != nil {
		if opts.DryRun {
			return finish(opts, errf(constants.ExitUsage, "relogin preview with --scope requires a tool and account"))
		}
		return finish(opts, errf(constants.ExitUsage, "--scope requires --dry-run or a named Claude or Codex relogin"))
	}
	if len(positionals) > 1 {
		return usageLine("relogin [<tool>] or kae relogin <claude|codex> <account>")
	}
	explicitTool := ""
	if len(positionals) == 1 {
		tool, err := resolveToolArg(positionals[0])
		if err != nil {
			return finish(opts, err)
		}
		if err := validateTool(tool); err != nil {
			return finish(opts, err)
		}
		explicitTool = tool
	}
	app := newApp(opts.ConfigPath)
	if explicitTool == "" || explicitTool == constants.ToolCodex {
		selected, err := app.selectCodexRunHome()
		if err != nil {
			return finish(opts, err)
		}
		if selected.name != "" {
			defer selected.dir.Close()
			ctx := withCodexRunSelection(ctx, selected)
			name := selected.name
			if opts.DryRun {
				return runReloginPreview(ctx, app, opts, constants.ToolCodex, name, constants.ReloginScopeSharedRun)
			}
			if err := app.requireConfig(); err != nil {
				return finish(opts, err)
			}
			if err := app.checkReloginPreviewAccount(ctx, constants.ToolCodex, name); err != nil {
				return finish(opts, err)
			}
			ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
			defer stop()
			return runManagedCodexRelogin(ctx, app, opts, name)
		}
	}
	if opts.DryRun {
		return runCurrentReloginPreview(ctx, app, opts, explicitTool)
	}
	return runRelogin(ctx, app, opts, explicitTool)
}

// runRelogin is cmdRelogin with the App injected, the split cmdPin/runPin use so
// tests drive it against a temp HOME.
func runRelogin(ctx context.Context, app *App, opts commonOpts, explicitTool string) int {
	return runReloginFor(ctx, app, opts, explicitTool, "", "")
}

func runReloginFor(ctx context.Context, app *App, opts commonOpts, explicitTool, expectedAccount, requestedScope string) int {
	if err := app.requireConfig(); err != nil {
		return finish(opts, err)
	}
	// A tool refused as a whole has no login to repeat, and the not-active hints
	// below would point at `kae add`, which refuses it too.
	if err := app.refusedTools([]string{explicitTool})[explicitTool]; err != nil {
		return finish(opts, err)
	}
	// Unlike unpin, every step here needs the absolute path: the pin id names the
	// store, and the lock is taken on it. A cwd kae cannot resolve is fatal rather
	// than a warning, because guessing would log in somewhere else.
	absDir, err := cwdAbs()
	if err != nil {
		return finish(opts, errResolveCwd(err))
	}
	var fragment fragmentInfo
	var exists bool
	if expectedAccount == "" {
		fragment, exists, err = readDirFragment()
	} else {
		if app.claudeAuthOverridesSet() {
			return finish(opts, errf(constants.ExitUnsafeRefused, "Claude authentication overrides are set; start this browser login without them"))
		}
		capture, found, loadErr := account.Load(app.Paths.AccountDir(explicitTool, expectedAccount))
		if loadErr != nil {
			return finish(opts, errf(constants.ExitUnsafeRefused, "cannot verify the registered account"))
		}
		if !found || capture.Tool != explicitTool || capture.Name != expectedAccount {
			return finish(opts, errf(constants.ExitNotFound, "account %s/%s is not registered", explicitTool, expectedAccount))
		}
		fragment, exists, err = readReloginBinding(ctx, absDir)
		if err != nil {
			return finish(opts, errf(constants.ExitUnsafeRefused, "cannot confirm the original bound credential mapping"))
		}
		if (exists && requestedScope == constants.ReloginScopeGlobal) ||
			(!exists && (requestedScope == constants.ReloginScopeDirectory || requestedScope == constants.ReloginScopeIsolated)) ||
			(exists && fragment.Accounts[explicitTool] != expectedAccount) {
			scope := requestedScope
			if scope == "" {
				scope = constants.ReloginScopeDirectory
			}
			return finish(opts, errf(constants.ExitNotFound, "the %s store is unavailable for %s/%s", scope, explicitTool, expectedAccount))
		}
		// A directory on the managed login has no directory store: its login is
		// the shared-config one. Refused before any lock, as the preview does.
		if exists && explicitTool == constants.ToolClaude && requestedScope == constants.ReloginScopeDirectory &&
			claudeManagedLinePlace(app.Paths, fragment.CredDirs[explicitTool]) != "" {
			return finish(opts, errf(constants.ExitNotFound, "the %s store is unavailable for %s/%s", requestedScope, explicitTool, expectedAccount).
				withReason(constants.ReloginReasonUnavailable))
		}
	}
	if err != nil {
		return finish(opts, err)
	}
	if !exists {
		return runGlobalRelogin(ctx, app, opts, absDir, explicitTool, expectedAccount)
	}
	tool, err := reloginTool(app, paths.PinID(absDir), fragment, explicitTool, app.reloginPicker(ctx, opts, fragment.Accounts))
	if err != nil {
		return finish(opts, err)
	}
	// bound is true by construction (reloginTool resolved this tool through the same
	// call), and the value is what the fragment exports for it.
	storeDir, _ := app.boundStoreDir(paths.PinID(absDir), tool, fragment)
	accountName := fragment.Accounts[tool]
	if tool == constants.ToolClaude && expectedAccount == "" && claudeManagedLinePlace(app.Paths, fragment.CredDirs[tool]) != "" {
		// A directory on the managed login renews that login under the account's
		// native lease, as the named shared-config relogin does. A generation of
		// another account is never this directory's to write.
		owner, err := app.claudeDirManagedAccount(absDir, accountName, fragment.CredDirs[tool])
		if err != nil {
			return finish(opts, err)
		}
		if owner == "" {
			return finish(opts, errf(constants.ExitUnsafeRefused, "cannot confirm the original bound credential mapping"))
		}
		// As on the named path: an interrupt cancels the login, so the
		// candidate generation is discarded rather than published.
		ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer stop()
		return runNamedClaudeRelogin(ctx, app, opts, owner, constants.ReloginScopeSharedRun, claude.StageNativeConfigLogin)
	}
	// The credential half of the binding, read from the fragment rather than derived
	// from the account: a directory bound before the credential split keeps its
	// credential in the store, and exporting a per-account variable it was never
	// bound with would send the login to a store the directory does not read.
	dirs := bindDirs{Config: storeDir, Cred: fragment.CredDirs[tool]}
	command := loginCommand(tool)
	// The store path is **recomputed** from a hash of this directory's current path,
	// while what the tool will actually read there is the literal value in the
	// fragment's `[env]` block — which kae does not parse. The two agree for a
	// directory that has not moved, and a directory that has (renamed, or reached
	// through a symlinked parent, since os.Getwd answers logically) keeps its fragment
	// pointing at the old pin-id's store while this computes a new one. Logging in
	// there would create a store nothing reads and report success, which is the exact
	// failure this command exists to prevent. `kae pin` always materializes the store,
	// so its absence is the reliable signal that the two have diverged — the same
	// dirExists gate boundDirStores applies before naming a store in a report.
	if !dirExists(storeDir) {
		return finish(opts, errf(constants.ExitNotFound,
			"this directory's %s store is missing (%s), so kae cannot tell where its login would land; "+
				"to re-bind it at its current path, run: kae pin %s %s",
			tool, app.displayPath(storeDir), tool, accountName))
	}
	if err := app.requireClaudeKeychainAccess(ctx, tool); err != nil {
		return finish(opts, err)
	}

	be, err := app.secretBackend()
	if err != nil {
		return finish(opts, err)
	}
	// The pin lock, and not the tool lock: what must not happen underneath an
	// interactive login is a re-bind of *this* directory overwriting the store the
	// login is writing to. The account snapshot the harvest writes afterwards is
	// covered no more tightly than every other harvest site, which docs/ROADMAP.md
	// records as accepted (it self-heals on the next bind of the directory that
	// still holds the live copy). Held across the flow, as `kae add` holds the tool
	// lock across the same kind of wait.
	pinLock, err := app.acquirePinLock(absDir)
	if err != nil {
		return finish(opts, err)
	}
	defer pinLock.Release()
	if expectedAccount != "" {
		lifecycle, err := app.acquireIsolationLifecycleReaders([]string{tool})
		if err != nil {
			return finish(opts, err)
		}
		defer releaseLocks(lifecycle)
		capture, found, err := account.Load(app.Paths.AccountDir(tool, expectedAccount))
		if err != nil || !found || capture.Tool != tool || capture.Name != expectedAccount {
			return finish(opts, errf(constants.ExitUnsafeRefused, "cannot verify the registered account"))
		}
		current, _, err := readReloginBinding(ctx, absDir)
		target, targetErr := app.reloginBoundTarget(absDir, tool, expectedAccount, current)
		if err != nil || targetErr != nil || target.scope != constants.ReloginScopeDirectory ||
			current.Mode != fragment.Mode || current.HomeDirs[tool] != dirs.Config || target.credDir != dirs.Cred {
			return finish(opts, errf(constants.ExitUnsafeRefused, "cannot confirm the original bound credential mapping"))
		}
		if dirs.Cred == "" && app.Env.IsSet(credentialEnvVar(tool)) {
			return finish(opts, errf(constants.ExitUnsafeRefused,
				"cannot confirm the legacy Claude credential store with %s set", credentialEnvVar(tool)))
		}
		if requestedScope == constants.ReloginScopeIsolated && !app.claudeReloginSharesIsolatedStore(ctx, accountName, dirs) {
			return finish(opts, errf(constants.ExitNotFound, "the %s store is unavailable for %s/%s", requestedScope, tool, expectedAccount).
				withReason(constants.ReloginReasonUnavailable))
		}
	}

	// Preserve raw bytes independently of snapshot attribution before the upstream
	// can replace them. Reconfirm the mapping under the pin lock: the initial
	// fragment read occurred before another bind could have finished.
	var preserved *preservationObservation
	if tool == constants.ToolClaude || tool == constants.ToolCodex {
		origin, preservedSpec, err := app.preservationOrigin(ctx, absDir, tool)
		if err != nil {
			return finish(opts, err)
		}
		if origin.BoundAccount != accountName || origin.Mode != fragment.Mode || origin.ConfigDir != dirs.Config || origin.CredDir != dirs.Cred {
			return finish(opts, errf(constants.ExitUnsafeRefused, "the binding changed before login; retry after confirming the bound account"))
		}
		claudeLease, err := app.acquireBoundClaudeCredentialLease(ctx, origin)
		if err != nil {
			return finish(opts, err)
		}
		defer claudeLease.Release()
		if expectedAccount != "" {
			if !ordinaryClaudeAuthFiles(filepath.Join(dirs.Config, claudeRunConfigName), dirs.credDirOrConfig()) {
				return finish(opts, errNamedClaudeAuthPaths())
			}
			if err := validateClaudeAuthSettings(ctx, dirs.Config, app.Env.Home, claudeAuthNamedRelogin, ""); err != nil {
				return finish(opts, err)
			}
		}
		observed, err := readPreservationObservation(ctx, app.Env.Keychain(), origin, preservedSpec)
		if err != nil {
			return finish(opts, app.unpreservableCredential(preservedSpec))
		}
		preserved = &observed
		if observed.live.Present {
			saved, err := app.preservationStore(be).Save(ctx, origin, observed.live.Data, "")
			if err != nil {
				return finish(opts, preservationError(err))
			}
			infof("preserved the existing credential as %s; its account ownership is unknown; run: kae preservation list", saved.Record.ID)
		}
	}

	// Resolve again for snapshot harvesting and the before/after comparison.
	// Claude/Codex already passed independent preservation and are rechecked before
	// login; other tools retain this helper's best-effort observation behavior.
	// Keep this resolution quiet because the post-flow pass reports capture limits.
	preSpecs, sp, haveSpec := app.reloginCredentialSpec(ctx, tool, dirs, quiet)
	before, comparable := storeCredential(ctx, app.Env.Keychain(), sp, haveSpec)
	// The last point at which the copy already in that store can be kept, because the
	// write that replaces it is the *tool's* and kae never sees it.
	app.preserveBeforeRelogin(ctx, be, preSpecs, tool, accountName, dirs)

	// Every variable the binding sets, not just the home one. The login writes the
	// credential where the *credential* variable points, so exporting one half sends
	// the new token to a store kae does not read back — reported as a login that
	// changed nothing, with the directory still stale.
	loginEnv := []string{isolationEnvVar(tool) + "=" + storeDir}
	shown := []string{isolationEnvVar(tool) + "=" + app.displayPath(storeDir)}
	if credVar := credentialEnvVar(tool); credVar != "" && dirs.Cred != "" {
		loginEnv = append(loginEnv, credVar+"="+dirs.Cred)
		shown = append(shown, credVar+"="+app.displayPath(dirs.Cred))
	}
	if preserved != nil {
		if err := app.recheckPreservationObservation(ctx, *preserved); err != nil {
			if errors.Is(err, errPreservationMappingChanged) {
				return finish(opts, errf(constants.ExitUnsafeRefused, "the binding changed before login; the login flow was not started"))
			}
			return finish(opts, errf(constants.ExitUnsafeRefused, "the credential changed after preservation; the login flow was not started"))
		}
	}

	if expectedAccount != "" {
		command = namedClaudeLoginCommand(before)
		if slices.Contains(command, "--claudeai") {
			infof("complete the Claude login for %s in the browser; kae will check the selected directory store afterwards", accountName)
		} else {
			infof("complete the Claude login for %s, then exit Claude to check the selected directory store", accountName)
		}
	} else {
		infof("complete the %s login flow; kae is running it against this directory's own store (%s), "+
			"so it refreshes %s/%s and not the real home",
			tool, strings.Join(shown, " "), tool, accountName)
	}
	if expectedAccount != "" && app.allowsAutomaticChromeEnrollment(opts) && app.reloginChromeProfile(tool, accountName) == nil {
		app.provisionDedicatedChromeSelection(ctx, tool, accountName)
	}
	loginEnv = append(loginEnv, app.claudeLoginBrowserEnv(tool, accountName)...)
	code, err := runner.RunInteractive(ctx, runner.Request{Name: command[0], Args: command[1:], Dir: callerDir(), Env: runner.Environ(loginEnv...)})
	if err != nil {
		return finish(opts, errLaunchLogin(tool, err))
	}
	if code != 0 {
		// Same reading as `kae add`: a non-zero exit does not prove nothing was
		// written, so go on and let what is in the store decide.
		infof("%s exited with %d; kae is checking what is in the store now", command[0], code)
	}
	// Resolved **again**, because the login is precisely the event that can move the
	// answer: codex under `cli_auth_credentials_store = "auto"` probes the keychain to
	// decide which store it is on, so a directory whose store had no item resolved to
	// the file spec before the flow and to the item after it. Comparing the post-login
	// state through the pre-login spec then reads the store the tool abandoned — empty
	// before, empty after — and calls a successful login "unchanged". `kae add` re-plans
	// after its login flow for the same reason (refreshPlan).
	//
	// Covered by TestReloginResolvesTheStoreAgainAfterTheFlow, which is worth naming
	// here because this was first written down as untestable and that was wrong:
	// `KeychainDirBindable` — the reason the argument went "reaching codex's probe needs
	// a capability kae does not declare" — gates `dirCredentialSpec`, not this path.
	// Relogin reaches the spec through `dirSpecs` → `Codex.Artifacts` → `usesKeyring`
	// and reads it with `artifact.ReadLive`, neither of which asks. And the probe is a
	// `security` subprocess through `internal/runner`, so it needs no real keychain.
	// For claude both resolutions are identical (its kind follows an env var, not the
	// store), so this is one extra `dirSpecs` per relogin there.
	//
	// Never wrap this function's context in `keychain.WithReadCache` the way `kae pin`
	// and `kae use` do: a cached pre-login probe served to the post-login read reopens
	// this defect with every test still green.
	specs, sp, haveSpec := app.reloginCredentialSpec(ctx, tool, dirs, speak)
	after, comparedAfter := storeCredential(ctx, app.Env.Keychain(), sp, haveSpec)
	switch {
	// A flow the user aborted, or one that failed, leaves the store exactly as it
	// was — and reporting a login that did not happen is the claim this command must
	// never make, because the whole point of running it is that the directory was
	// already stale. `kae add` refuses the same case with the same exit code.
	case comparable && comparedAfter && bytes.Equal(before, after):
		return finish(opts, errf(constants.ExitAuthUnchanged,
			"the %s login flow left this directory's credential unchanged, so there is nothing to capture back",
			tool))
	// Both reads must succeed to establish a change in the selected store.
	// Capture independently requires a saved copy of the observed bytes.
	case !comparable || !comparedAfter:
		warnf("kae could not read this directory's %s credential, so it cannot tell whether the "+
			"login flow changed anything", tool)
	}
	// A changed credential captured for this account requires three observations.
	// They do not establish that the login flow caused the change: a sibling may
	// refresh the shared store while the flow runs. The observations fail
	// independently, which is why one gate cannot stand for the others. The wording and
	// the rule that picks between the two lines are a user-visible contract, and
	// docs/CLI.md § kae relogin Semantics is normative for them; what is here is why
	// each gate exists, which is the half a contract does not carry:
	//
	//   - **changed**: kae read the store on both sides and the bytes differ. Without
	//     it a flow kae could not compare at all still printed a login (the warning
	//     above says the opposite two lines earlier).
	//   - **nothing usable there**: what the store holds now is not something kae read
	//     as a login. Two states, and they are the same state to the classifier that
	//     already owns this question (readLiveCredential's liveNothing is documented as
	//     "absent, **or** present with nothing left to authenticate or refresh with"),
	//     so splitting them here is how the first version of this gate caught the
	//     blanked credential and missed the removed one. A payload kae simply cannot
	//     parse is *not* in this set: it may be a login in a shape kae has not been
	//     taught, and the harvest refuses that on its own evidence.
	//   - **captured**: the harvest saved the observed login to this account. A login as
	//     somebody else leaves a store that is legitimately theirs, and printing
	//     "Logged claude in for claude/main" over the warning that says otherwise hands
	//     the reader the wrong one of two contradicting lines.
	changed := comparable && comparedAfter && !bytes.Equal(before, after)
	// Each arm says what kae **read**, names causes without picking one, and issues no
	// instruction. `Revoked` means "no usable token in this payload", derived from
	// fields that are empty *or absent* — so an upstream rename of the token keys
	// reads identically to a tombstone (AGENTS.md; docs/VALIDATION.md). The demotion
	// is the right weak consequence for that; "the login failed, run it again" is not,
	// and it would loop forever against a working login on the day kae's parser is the
	// stale thing.
	switch {
	case comparedAfter && len(after) == 0:
		warnf("kae found no %s credential where it resolves this directory's store, so it is not "+
			"reporting a login — the flow may have left nothing there, or it may have moved the credential "+
			"to a store kae does not resolve for this directory", tool)
		changed = false
	case comparedAfter && freshnessOf(tool, after).Revoked:
		warnf("kae read no usable %s token in the payload now in this directory's store, so it is "+
			"not reporting a login — blank tokens are what a failed refresh leaves behind, and a payload "+
			"whose token keys changed upstream reads the same way", tool)
		changed = false
	}
	// A flow kae could not compare may still have left a copy worth harvesting.
	captured := app.captureBackAfterRelogin(ctx, be, specs, tool, accountName, dirs, after)
	if changed && captured {
		reportf("Captured the changed %s credential for %s/%s from this directory's store", tool, tool, accountName)
	} else if expectedAccount != "" {
		return finish(opts, errf(constants.ExitUnsafeRefused, "could not confirm capture of the Claude login from the selected directory store"))
	} else {
		reportf("Ran the %s login flow in this directory", tool)
	}
	return constants.ExitOK
}

// reloginCredentialSpec resolves the artifact set and its credential spec for
// harvesting and comparison. Missing or unresolved specs produce haveSpec=false;
// report controls whether the observation failure is printed. Claude/Codex's
// mandatory pre-login preservation is enforced separately by runRelogin.
const (
	quiet = false
	speak = true
)

func (app *App) reloginCredentialSpec(ctx context.Context, tool string, dirs bindDirs, report bool) ([]artifact.Spec, artifact.Spec, bool) {
	artName := credentialArtifactName(tool)
	if artName == "" {
		return nil, artifact.Spec{}, false
	}
	specs, err := app.dirSpecs(ctx, tool, dirs)
	if err != nil {
		if report {
			warnf("kae could not resolve where %s keeps this directory's credential (%v), "+
				"so it cannot capture the login back into the account snapshot", tool, err)
		}
		return nil, artifact.Spec{}, false
	}
	sp, ok := specByName(specs, artName)
	return specs, sp, ok
}

// storeCredential reads the raw credential in a bound store, for the one question a
// before/after pair answers: did the flow change anything at all. ok is false where
// kae could not read it, which is not the same as there being nothing there.
//
// Deliberately artifact.ReadLive and not readLiveCredential: that one classifies for
// an *ordering* and returns nil for everything it declines to order, which would
// make two different payloads kae cannot judge compare equal.
func storeCredential(ctx context.Context, kc keychain.Keychain, sp artifact.Spec, haveSpec bool) ([]byte, bool) {
	if !haveSpec {
		return nil, false
	}
	live, err := artifact.ReadLive(ctx, kc, sp)
	if err != nil {
		return nil, false
	}
	if !live.Present {
		return nil, true // nothing there is a state, and a login changes it
	}
	return live.Data, true
}

func ordinaryClaudeAuthFiles(identityFile, credentialDir string) bool {
	for _, path := range []string{identityFile, filepath.Join(credentialDir, ".credentials.json")} {
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() {
			return false
		}
		if stat, ok := info.Sys().(*syscall.Stat_t); !ok || stat.Nlink != 1 {
			return false
		}
	}
	return true
}

func errNamedClaudeAuthPaths() error {
	return errf(constants.ExitUnsafeRefused, "cannot confirm Claude's credential and identity paths for the selected store")
}

// reloginTool picks the tool to log in: the one named, or the directory's single
// candidate. A candidate is a tool the fragment binds *and* kae can drive a login
// for; a bound tool with no login command in the table is not one, because kae
// would have nothing to run.
//
// With multiple candidates, choose can select one on an interactive terminal.
func reloginTool(app *App, pinID string, fragment fragmentInfo, explicitTool string, choose reloginPicker) (string, error) {
	candidates := []string{}
	for _, tool := range constants.Tools {
		if _, bound := app.boundStoreDir(pinID, tool, fragment); !bound {
			continue
		}
		if loginCommand(tool) == nil {
			// **Unobservable today**, like the refusal below it and for the same reason:
			// every tool `kae pin` can bind is tier 1, and both tier-1 tools have a login
			// command. Dropping this filter survives the suite. It is the gate that keeps
			// a bound tool kae cannot drive out of the candidate set, so the multi-candidate
			// refusal counts only tools it could actually log in.
			continue
		}
		candidates = append(candidates, tool)
	}
	if explicitTool != "" {
		for _, tool := range candidates {
			if tool == explicitTool {
				return tool, nil
			}
		}
		if _, bound := app.boundStoreDir(pinID, explicitTool, fragment); bound {
			// **Unobservable today**, written down so nobody removes it as dead or writes a
			// test that cannot fail: every tool `kae pin` can bind is tier 1, and both tier-1
			// tools have a login command. It stops being unobservable the moment a tool
			// without one becomes bindable — and without it that tool would get "this
			// directory does not bind X" about a directory that does.
			return "", errf(constants.ExitUnsupported,
				"kae has no login command for %s, so it cannot log this directory in (see docs/ADAPTERS.md)", explicitTool)
		}
		return "", errf(constants.ExitNotFound,
			"this directory does not bind %s; it binds %s; to log in the active global %s account again, run kae relogin %s outside a bound directory",
			explicitTool, boundToolList(fragment), explicitTool, explicitTool)
	}
	switch len(candidates) {
	case 0:
		return "", errf(constants.ExitNotFound,
			"this directory binds no tool kae can drive a login for (it binds %s)", boundToolList(fragment))
	case 1:
		return candidates[0], nil
	default:
		if choose != nil {
			if tool, handled, err := choose(candidates); handled {
				return tool, err
			}
		}
		return "", errf(constants.ExitUsage, "this directory binds %s; name the one to log in; run: kae relogin <tool>",
			l10n.List(candidates)).withReason(constants.ReloginReasonToolRequired)
	}
}

// boundToolList names what a fragment binds, for a refusal that has to say what
// the directory *does* hold. The order comes from boundTools, which is also what
// `kae ls --pins` renders through — canonical order first, then any tool kae has
// retired since the fragment was written, rather than dropping it. A dropped name
// is the one that would have explained why the directory needs re-pinning. Like
// l10n.List, the result is a `%s` argument: the names, or the message "no tools".
func boundToolList(fragment fragmentInfo) message {
	bound := boundTools(fragment.Accounts)
	if len(bound) == 0 {
		return msgf("no tools")
	}
	return l10n.List(bound)
}

// preserveBeforeRelogin offers the pre-login copy to the existing attribution
// and freshness guards before the upstream can replace it. A successful harvest
// keeps the account snapshot current; an independent preservation record does
// not establish that account ownership and cannot substitute for this check.
//
// runRelogin already saved the scoped Claude/Codex artifact independently. This
// helper's warning concerns snapshot adoption only; it neither creates nor prunes
// preservation records and does not relax the harvest's attribution guards.
func (app *App) preserveBeforeRelogin(ctx context.Context, be secret.Backend,
	specs []artifact.Spec, tool, accountName string, dirs bindDirs,
) {
	artName := credentialArtifactName(tool)
	if !rotatesSingleUse(tool) || artName == "" {
		// Nothing older is invalidated by this login, so there is nothing to lose and
		// nothing to say (docs/ROADMAP.md § Rotation is measured for claude only).
		return
	}
	// The two routes on which kae cannot even look. Silence here would be the defect
	// this whole pass exists for, one level up: "kae could not check" and "there was
	// nothing worth keeping" are the same output and opposite facts, and the one thing
	// the user can still act on — not completing the flow — is only available *before*
	// it starts. So both say so, and neither offers a remedy, because kae has none.
	// The post-flow half reports its own read, which is a different read at a different
	// time; deferring to it would describe the loss after it happened.
	if specs == nil {
		// The pre-flow resolution is deliberately quiet (the post-flow one decides whether
		// the capture back can happen), so without this line it fails silently.
		warnf("kae could not resolve where %s keeps this directory's credential, so it cannot "+
			"tell what the login flow is about to replace", tool)
		return
	}
	acc, snapshot, _, err := app.snapshotCredential(ctx, be, tool, accountName, artName)
	if err != nil {
		warnf("kae could not read snapshot %s/%s (%v), so it cannot tell what the login flow "+
			"is about to replace in %s", tool, accountName, err, dirs.credDirOrConfig())
		return
	}
	_, preserved, refused := app.harvestDirCredential(ctx, be, specs, tool, accountName, acc, dirs, snapshot,
		attributionSource{Dir: dirs.Config})
	if preserved {
		return
	}
	if refused.Why.Empty() {
		// The one route that refuses with no reason of its own: the harvest read a newer
		// copy, attributed it, and its write into the snapshot failed — which it has
		// already reported, naming the concrete error. A line here would be the second
		// warning for one event, and the weaker of the two, which is the rule this file
		// keeps elsewhere: one store that was not harvested produces exactly one message.
		return
	}
	// The clause is the shared one, so this cannot describe the store by a different name
	// than the bind path does — and it carries the ordering only where kae established it,
	// which matters here because one of the reasons it interpolates is kae saying it
	// **cannot** read or date that copy, and a frame calling it *newer* would contradict
	// the reason four words later (the fold docs/CLI.md § `kae rollback --json` is
	// normative against).
	clause := dirCredentialRefusalClause(tool, dirs, accountName, refused)
	warnf("%s; completing the login flow replaces it, and kae has it in no snapshot", clause)
}

// captureBackAfterRelogin harvests the copy the login just wrote into the
// account's snapshot, so the account's own record is the one that can still
// refresh. Every guard is harvestDirCredential's, unchanged: it declines a copy
// that does not supersede the snapshot, and one it cannot attribute to this
// account.
//
// It reports capture only when the harvest saved the observed post-login bytes.
func (app *App) captureBackAfterRelogin(ctx context.Context, be secret.Backend,
	specs []artifact.Spec, tool, accountName string, dirs bindDirs, observed []byte,
) bool {
	// Claude-only today, through the one predicate that owns the question. A tool
	// whose rotation is not measured has nothing to harvest *from* — its older
	// copies stay usable — so saying anything here would describe a problem it does
	// not have (docs/ROADMAP.md § Rotation is measured for claude only).
	artName := credentialArtifactName(tool)
	if !rotatesSingleUse(tool) || artName == "" || specs == nil {
		return false
	}
	acc, snapshot, _, err := app.snapshotCredential(ctx, be, tool, accountName, artName)
	if err != nil {
		warnf("kae could not read snapshot %s/%s to capture the login result (%v)",
			tool, accountName, err)
		return false
	}
	selected, preserved, refused := app.harvestDirCredential(ctx, be, specs, tool, accountName, acc, dirs, snapshot,
		attributionSource{Dir: dirs.Config})
	// While the user settings name a managed login, kae use points ordinary Claude
	// at the managed login and applies no snapshot copy, so the warnings below leave
	// that hint out.
	referenced := tool == constants.ToolClaude && app.ordinaryClaudeReadsManagedLogin()
	switch {
	case refused.Why.Empty():
		return preserved && !bytes.Equal(selected, snapshot) && bytes.Equal(selected, observed)
	case refused.Conflicting:
		// Positive evidence that the login is somebody else's: the store now names an
		// account other than the one this directory binds. Filing it under this name is
		// the one thing that would be undetectable afterwards, so kae did not — and the
		// remedy is to fix the binding, never to log in again (that would mint a fresh
		// chain and invalidate the copy just left in place).
		warnf("the %s login now in this directory belongs to an account other than %s/%s (%s), "+
			"so kae did not capture it into that snapshot; to re-bind, run: kae pin %s <account>",
			tool, tool, accountName, refused.Why, tool)
	default:
		// The frame may claim no more than the reason it interpolates. It used to say kae
		// "cannot attribute" the login and that the snapshot holds "the **older** copy" —
		// an ordering claim, next to reasons that include "kae cannot read or date the copy
		// already there", which is kae saying it cannot order them. Corrected 2026-08-07.
		//
		// Two routes reach it, and the second is the one worth knowing: a live copy kae
		// cannot read or date (harvestDirCredential returns that refusal *before* its
		// "snapshot at least as new" arm, so it is not swallowed), and any missing-evidence
		// refusal from dirIdentityConfirms — a bound store with no identity cache is the
		// ordinary one. An earlier version of this comment claimed no fixture could reach
		// the arm; that was wrong, and it was wrong for a reason worth repeating: the probe
		// wrote its payload where relogin does not resolve the store, so the read came back
		// absent and landed on the silent-success arm above. A read that finds nothing and
		// a read that finds something unjudgeable are different findings.
		//
		// The one reason with somewhere to go, and the reason a user in this state is most
		// likely to meet: another directory reading this account's credential says the copy
		// is somebody else's. kae cannot settle that from here — a login it ran itself is
		// not evidence about the store, which attributionSource records the measurement for
		// — so what it can do is name the directory instead of leaving the user to find it.
		//
		// Says what has to become true, not which command to run: the directory may be a
		// bound one (where `kae relogin` is the fix, as pinIdentityDriftMessage already
		// says) or a globally isolated home (where it is not), and kae has no reason here
		// to guess which the user meant that directory to run.
		if len(refused.Disagreeing) > 0 {
			shown := make([]string, 0, len(refused.Disagreeing))
			for _, dir := range refused.Disagreeing {
				shown = append(shown, app.displayPath(dir))
			}
			// Worded so the number of them does not change the grammar: this list is one
			// directory in the case that produced it and there is no fixture with two, so a
			// sentence whose verb agreed with "a directory" would read wrong the first time
			// a second one ever appeared.
			if referenced {
				warnf("kae cannot confirm the %s login now in this directory is %s/%s's (%s), "+
					"so it did not capture it back and that snapshot still holds its own copy; "+
					"kae read another account's name in %s — this login can be "+
					"captured once %s/%s is the account named there",
					tool, tool, accountName, refused.Why, l10n.List(shown), tool, accountName)
				return false
			}
			warnf("kae cannot confirm the %s login now in this directory is %s/%s's (%s), "+
				"so it did not capture it back and that snapshot still holds its own copy; "+
				"kae read another account's name in %s — this login can be "+
				"captured once %s/%s is the account named there; "+
				"to apply the snapshot's own copy, run: kae use %s %s",
				tool, tool, accountName, refused.Why, l10n.List(shown), tool, accountName, tool, accountName)
			return false
		}
		if referenced {
			warnf("kae cannot confirm the %s login now in this directory is %s/%s's (%s), "+
				"so it did not capture it back and that snapshot still holds its own copy",
				tool, tool, accountName, refused.Why)
			return false
		}
		warnf("kae cannot confirm the %s login now in this directory is %s/%s's (%s), "+
			"so it did not capture it back and that snapshot still holds its own copy; "+
			"to apply the snapshot's own copy, run: kae use %s %s",
			tool, tool, accountName, refused.Why, tool, accountName)
	}
	return false
}

// unpreservableCredential refuses a relogin whose existing credential kae cannot
// read, before the login flow could replace it. It names where that credential is
// — the file, or the keychain service and, for a service shared between items, the
// item's account attribute — so the person can inspect or copy it, and says kae
// left it alone. It does not carry the read error: that describes a document
// holding a secret, and the location is what the person acts on.
func (app *App) unpreservableCredential(sp artifact.Spec) error {
	if sp.Kind == constants.KindKeychain && sp.KeychainMatchAccount {
		return errf(constants.ExitUnsafeRefused,
			"cannot preserve the existing credential in keychain item %q (account %q) because kae cannot read it; "+
				"kae left it unchanged and did not start the login flow", sp.Target, sp.KeychainAccount)
	}
	if sp.Kind == constants.KindKeychain {
		return errf(constants.ExitUnsafeRefused,
			"cannot preserve the existing credential in keychain item %q because kae cannot read it; "+
				"kae left it unchanged and did not start the login flow", sp.Target)
	}
	return errf(constants.ExitUnsafeRefused,
		"cannot preserve the existing credential at %s because kae cannot read it; "+
			"kae left it unchanged and did not start the login flow", app.displayPath(sp.Target))
}

type reloginPicker func([]string) (tool string, handled bool, err error)

func (app *App) reloginPicker(ctx context.Context, opts commonOpts, accounts map[string]string) reloginPicker {
	if opts.Format == formatJSON || opts.Yes {
		return nil
	}
	return func(candidates []string) (string, bool, error) {
		tty, interactive := app.terminal()
		if !interactive {
			return "", false, nil
		}
		defer tty.Close()
		items := make([]picker.Item, 0, len(candidates)+1)
		items = append(items, picker.Item{Kind: picker.Heading, Label: l10n.Sprintf("Choose an account to log in again"), Parent: -1})
		for _, tool := range candidates {
			account := accounts[tool]
			if !config.ValidFileName(account) {
				return "", true, errf(constants.ExitUnsafeRefused, "could not verify a relogin candidate")
			}
			label := tool + "/" + account
			items = append(items, picker.Item{Label: label, Value: tool, Filter: label, Parent: 0})
		}
		tool, cancelled, err := app.choose(ctx, tty, items, picker.Options{NoColor: noColorRequested(opts.NoColor)})
		if err != nil {
			return "", true, errf(constants.ExitError, "%v", l10n.Of(err))
		}
		if cancelled {
			return "", true, errf(constants.ExitCancelled, "relogin cancelled")
		}
		if !slices.Contains(candidates, tool) {
			return "", true, errf(constants.ExitUnsafeRefused, "could not verify the selected relogin account")
		}
		return tool, true, nil
	}
}
