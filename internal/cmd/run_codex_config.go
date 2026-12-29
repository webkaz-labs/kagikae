package cmd

import (
	"bytes"
	"context"
	json "encoding/json/v2"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/BurntSushi/toml"
	"golang.org/x/term"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/artifact"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/freshness"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/secret"
)

const (
	// codexWriterLocks is where Codex holds a lock per conversation it writes.
	codexWriterLocks               = "thread-writer-locks"
	codexSharedRunDir              = ".shared-run"
	codexSharedConfigFile          = "config.toml"
	codexSharedAuthFile            = "auth.json"
	codexSharedSeededFile          = ".kae-auth-seeded"
	codexSharedSourceFile          = ".kae-shared-source"
	codexSharedInstructionsFile    = "AGENTS.md"
	codexSharedInstructionOverride = "AGENTS.override.md"
	// codexEnvironmentsFile selects where Codex runs commands.
	codexEnvironmentsFile = "environments.toml"
)

type codexSharedItem struct {
	name string
	dir  bool
	// created: a launch creates the item empty in the shared home when it is
	// missing there, so that new threads are shared and locked in one place.
	created bool
}

var codexSharedItems = slices.Concat([]codexSharedItem{
	{codexSharedConfigFile, false, false},
	{codexSharedInstructionsFile, false, false},
	{codexSharedInstructionOverride, false, false},
}, codexConversationItems, []codexSharedItem{
	{"skills", true, false},
	{"rules", true, false},
	{"prompts", true, false},
})

func codexSharedRunLockName(account string) string { return "codex-shared-run-" + account }

// codexSharedRunHome is the home of the account's shared-config runs, which has another
// name after placeCodexRunHome moved it.
func (app *App) codexSharedRunHome(account string) string {
	dir := app.Paths.GlobalIsolatedHomeDir(constants.ToolCodex, account)
	split := filepath.Join(dir, codexSplitRunDir)
	if _, err := os.Lstat(split); err == nil {
		return split
	}
	return filepath.Join(dir, codexSharedRunDir)
}

func (app *App) codexSharedPathAt(dataRoot, configured string) string {
	relative, err := filepath.Rel(app.Paths.DataDir, configured)
	if err != nil {
		return ""
	}
	return filepath.Join(dataRoot, relative)
}

func (app *App) codexSharedHomeAt(dataRoot, name string) string {
	return app.codexSharedPathAt(dataRoot, app.codexSharedRunHome(name))
}

func (app *App) runCodexSharedConfig(ctx context.Context, opts commonOpts, target runTarget, child []string) int {
	opts.lockBusyReason = constants.RunReasonLockBusy
	if !config.ValidFileName(target.Account) {
		return finish(opts, errf(constants.ExitUsage, "invalid account name"))
	}
	child, err := app.checkCodexSharedLaunch(child)
	if err != nil {
		var launchErr *cmdError
		if (opts.RunTerminalLocal || len(opts.RunPassEnv) > 0) && errors.As(err, &launchErr) &&
			(launchErr.exit == constants.ExitUsage || launchErr.exit == constants.ExitUnsupported) {
			launchErr.reason = constants.RunReasonUnsupportedOption
		}
		return finish(opts, err)
	}
	settings := app.Config.Tools[constants.ToolCodex]
	_, overrideErr := os.Lstat(filepath.Join(app.codexSharedRunHome(target.Account), codexEnvironmentsFile))
	hasTTY := term.IsTerminal(int(os.Stdin.Fd()))
	launch, shared, err := selectCodexTUILaunch(ctx, child, hasTTY, overrideErr == nil, settings, opts)
	if err != nil {
		return finish(opts, err)
	}
	if shared && hasTTY && term.IsTerminal(int(os.Stderr.Fd())) && opts.Format != formatJSON &&
		!opts.Yes && app.Env.GOOS == "darwin" {
		launch.browserLogin = codex.VerifyBrowserLogin
	}
	lifecycle, err := app.acquireIsolationLifecycleReaders([]string{constants.ToolCodex})
	if err != nil {
		return finish(opts, err)
	}
	defer releaseLocks(lifecycle)
	if shared {
		return app.runCodexTUI(ctx, opts, target, lifecycle, launch, child)
	}

	runLock, err := lock.Acquire(app.Paths.LocksDir(), codexSharedRunLockName(target.Account))
	if errors.Is(err, lock.ErrBusy) {
		busy := errCodexLoginInUse(target.Account)
		home := app.codexSharedRunHome(target.Account)
		if socket, socketErr := readCodexTUISocket(home); socketErr == nil && codexTUIReady(ctx, socket) {
			_, mode, _ := readCodexTUIConnection(home)
			if mode == constants.RunConnectionTerminalLocal || mode == constants.RunConnectionShared {
				busy = codexConnectionModeError(mode)
			}
		}
		return app.runCodexOnCopy(ctx, opts, target, lifecycle, child, busy)
	}
	if err != nil {
		return finish(opts, err)
	}
	defer runLock.Release()
	fence, err := app.lockCodexStoreFence(ctx, target.Account)
	if codexLoginInUse(err) {
		runLock.Release()
		return app.runCodexOnCopy(ctx, opts, target, lifecycle, child, err)
	}
	if err != nil {
		return finish(opts, err)
	}
	defer fence.lease.Release()
	defer fence.close()
	home, err := app.prepareCodexSharedRun(ctx, target.Account, codexTUILaunch{}, fence)
	if err != nil {
		return finish(opts, err)
	}
	databases, err := app.codexRunSQLiteHome(ctx, home, home)
	if err != nil {
		return finish(opts, err)
	}
	child, env, err := codexChildOnDatabases(codexChildWithoutDaemon(child), codexTUIEnv(home, target), databases)
	if err != nil {
		return finish(opts, err)
	}
	action := codexRunResumeAction(ctx, opts, child[0], home, env)
	locks := append(lifecycle, runLock, fence.lease)
	if opts.switchRecord != "" {
		if !opts.headless || action != constants.ResumeActionResume || !app.originalCodexRecord(ctx, opts, target.Account, home) {
			return finish(opts, switchHistoryError())
		}
		controller, err := runner.AcquireCodexThread(app.Paths.LocksDir(), opts.RunResume)
		if err != nil {
			return finish(opts, err)
		}
		defer controller.Release()
		locks = append(locks, controller)
		free, err := app.codexConversationFree(opts.RunResume)
		if err != nil || !free || !app.codexThreadFree(ctx, target.Account, opts.RunResume) {
			return finish(opts, switchHistoryError())
		}
		if err := app.authorizeHeadless(ctx, constants.ToolCodex, target.Account, opts.RunResume, opts.switchRecord); err != nil {
			return finish(opts, err)
		}
	}
	child = app.codexChildFor(action, child)
	ctx = runner.WithRunLocks(ctx, locks...)
	if filepath.Base(child[0]) == constants.ToolCodex {
		ctx = runner.WithCodexConnection(ctx, app.codexConnectionScope(target.Account), constants.RunConnectionDirect, "", locks...)
	}
	if !fence.current(ctx) {
		return finish(opts, errCodexStoreFenceChanged())
	}
	return launchSharedConfigChild(ctx, opts, constants.ToolCodex, env, locks, child)
}

func selectCodexTUILaunch(ctx context.Context, child []string, hasTTY, hasExecutorOverride bool, settings config.Tool, opts commonOpts) (codexTUILaunch, bool, error) {
	explicit := opts.RunTerminalLocal || len(opts.RunPassEnv) > 0
	required := explicit || settings.TerminalLocal == constants.CodexTerminalAlways
	if settings.TerminalLocal == constants.CodexTerminalNever && !opts.RunTerminalLocal && explicit {
		return codexTUILaunch{}, false, errf(constants.ExitUsage,
			"run --pass-env requires --terminal-local when tools.codex.terminal_local is never").
			withReason(constants.RunReasonUnsupportedOption)
	}
	if !hasTTY {
		if explicit {
			return codexTUILaunch{}, false, errf(constants.ExitUsage,
				"the terminal-local Codex connection requires a terminal on standard input").withReason(constants.RunReasonTerminalRequired)
		}
		return codexTUILaunch{}, false, nil
	}
	if settings.TerminalLocal != constants.CodexTerminalNever || opts.RunTerminalLocal {
		if launch, ok := parseCodexTUILaunch(child, true); ok {
			launch.required = required
			if hasExecutorOverride {
				if required {
					return codexTUILaunch{}, false, codexEnvironmentsError()
				}
			} else {
				env := slices.Concat(settings.TerminalLocalEnv, opts.RunPassEnv)
				slices.Sort(env)
				launch.passEnv = slices.Compact(env)
				versionErr := codexTerminalVersionError(ctx, launch.binary, launch.passEnv)
				if versionErr == nil {
					return launch, true, nil
				}
				if required {
					return codexTUILaunch{}, false, versionErr
				}
			}
		} else if explicit {
			return codexTUILaunch{}, false, errf(constants.ExitUsage,
				"run --terminal-local requires a supported interactive Codex launch").withReason(constants.RunReasonUnsupportedOption)
		}
	}
	launch, ok := parseCodexTUILaunch(child, false)
	return launch, ok, nil
}

func codexEnvironmentsError() *cmdError {
	return errf(constants.ExitUnsupported, "terminal-local Codex cannot use a private environments.toml override").
		withReason(constants.RunReasonUnsupportedOption)
}

var codexVersionRe = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$`)

func codexTerminalVersionError(ctx context.Context, binary string, passEnv []string) error {
	probe, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, _, code := runner.RunWithEnv(probe, runner.Request{Name: binary, Args: []string{"--version"}, Dir: callerDir(), Env: runner.Environ(passEnv...)})
	v, ok := strings.CutPrefix(strings.TrimSpace(out), "codex-cli ")
	raw, version, parsed := parseUpstreamVersion(v)
	if code != 0 || !ok || !parsed || !codexVersionRe.MatchString(v) {
		return errf(constants.ExitUnsupported,
			"could not verify the Codex version for the terminal-local connection").withReason(constants.RunReasonCodexVersionUnknown)
	}
	if version.major == 0 && (version.minor < 172 ||
		version.minor == 172 && version.patch == 0 && strings.HasPrefix(v[len(raw):], "-")) {
		return errf(constants.ExitUnsupported,
			"the terminal-local connection requires Codex 0.172.0 or later").withReason(constants.RunReasonCodexVersionTooOld)
	}
	return nil
}

func codexConnectionModeError(mode string) *cmdError {
	return errf(constants.ExitLockBusy, "the Codex account already uses connection mode %s; close those terminals before changing modes", mode).
		withReason(constants.RunReasonConnectionModeMismatch).forCodexInUse()
}

// errCodexLoginInUse is the refusal of a command that needs an account's
// shared-config login to itself.
func errCodexLoginInUse(account string) *cmdError {
	return errf(constants.ExitLockBusy, "another Codex shared-config run is using %s; retry after it exits", account).forCodexInUse()
}

// codexLoginInUse reports whether err is such a refusal, so that a launch can go
// on with a copy of the login.
func codexLoginInUse(err error) bool {
	var failure *cmdError
	return errors.As(err, &failure) && failure.codexInUse
}

func codexChildWithoutDaemon(child []string) []string {
	if filepath.Base(child[0]) != "codex" {
		return child
	}
	args, _ := splitAtDashDash(child[1:])
	if slices.Contains(args, "--no-daemon") {
		return child
	}
	return slices.Insert(slices.Clone(child), 1, "--no-daemon")
}

func (app *App) checkCodexSharedLaunch(child []string) ([]string, error) {
	if len(child) == 0 {
		return nil, errf(constants.ExitUsage, "missing child command")
	}
	env := app.Env
	if app.shellEnv != nil {
		env = *app.shellEnv
	}
	for _, name := range []string{"OPENAI_API_KEY", "CODEX_API_KEY", "CODEX_ACCESS_TOKEN", "OPENAI_BASE_URL"} {
		if env.IsSet(name) {
			return nil, errf(constants.ExitUnsafeRefused, "remove the Codex authentication override in %s before using --shared-config", name)
		}
	}
	if filepath.Base(child[0]) != "codex" {
		return child, nil
	}
	var copied bool
	for i := 1; i < len(child); i++ {
		arg := child[i]
		if arg == "--" {
			break
		}
		name, value, inline := strings.Cut(arg, "=")
		prefix := name + "="
		if strings.HasPrefix(arg, "-c") && arg != "-c" && name != "-c" {
			name, prefix, value, inline = "-c", "-c", arg[2:], true
		}
		if name == "-c" || name == "--config" {
			if !inline {
				i++
				if i == len(child) || strings.HasPrefix(child[i], "-") {
					return nil, errf(constants.ExitUsage, "Codex --config requires a key=value override")
				}
				value, prefix = child[i], ""
			}
			replacement, err := codexSharedConfigOverride(value)
			if err != nil {
				return nil, err
			}
			if replacement != value {
				if !copied {
					child = slices.Clone(child)
					copied = true
				}
				child[i] = prefix + replacement
			}
			continue
		}
		if slices.Contains([]string{"--enable", "--disable", "--profile", "--cd", "--remote", "--remote-auth-token-env", "--oss", "--local-provider"}, name) ||
			(strings.HasPrefix(name, "-") && !strings.HasPrefix(name, "--") && strings.ContainsAny(name, "cpC")) {
			return nil, errf(constants.ExitUnsupported, "Codex configuration overrides are unsupported with --shared-config")
		}
	}
	return child, nil
}

func codexSharedConfigOverride(override string) (string, error) {
	key, value, found := strings.Cut(override, "=")
	if !found || strings.TrimSpace(key) == "" || strings.TrimSpace(value) == "" {
		return "", errf(constants.ExitUsage, "Codex --config requires a key=value override")
	}
	switch strings.TrimSpace(key) {
	case "check_for_update_on_startup", "notice.hide_rate_limit_model_nudge", "model_reasoning_effort",
		"approval_policy", "approvals_reviewer", "sandbox_mode", "sandbox_workspace_write.writable_roots":
		return override, nil
	case "hide_rate_limit_model_nudge":
		return "notice.hide_rate_limit_model_nudge=" + value, nil
	default:
		return "", errf(constants.ExitUnsupported, "Codex configuration overrides are unsupported with --shared-config")
	}
}

func errCodexStoreFenceChanged() error {
	return errf(constants.ExitUnsafeRefused, "Codex's shared-config store overlaps the shared home or uses redirected paths")
}

func codexLaunchFenceError(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return errCodexStoreFenceChanged()
}

func (app *App) prepareCodexSharedRun(ctx context.Context, accountName string, launch codexTUILaunch, fence *codexStoreFence) (string, error) {
	if err := ensureCodexTUIStopped(ctx, fence); err != nil {
		return "", err
	}
	shared, err := app.codexSharedSourceHome()
	if err != nil {
		return "", err
	}
	if !codexSharedSourceSeparate(shared, fence.home, fence.data) || !fence.current(ctx) {
		return "", codexLaunchFenceError(ctx)
	}
	sharedRoot, err := openCodexRoot(shared)
	if err != nil {
		return "", err
	}
	defer sharedRoot.Close()
	if fence.homeRoot == nil {
		if err := fence.bindHome(ctx, accountName, createCodexHome); err != nil {
			return "", err
		}
	}
	bound := *app
	bound.Paths.DataDir = fence.data
	app = &bound
	if err := checkCodexProjectSettings(ctx); err != nil {
		return "", err
	}
	// Before a home that is to keep its conversations apart moves away from its database.
	// One that never had shared conversations has nothing to note then.
	apart := app.codexConversationsApart()
	var unmarked []string
	if !apart || hasCodexConversationLink(fence.homeRoot) || filepath.Base(fence.home) == codexSplitRunDir {
		if unmarked, err = app.noteCodexRunDatabases(ctx, accountName, fence.homeRoot, fence.home); err != nil {
			return "", err
		}
	}
	if apart {
		// What the Codex there writes from now on is not shared.
		if err := markCodexDatabaseHomes(unmarked); err != nil {
			return "", err
		}
		unmarked = nil
	}
	app, joining, notes, err := app.placeCodexRunHome(ctx, accountName, fence, shared)
	if err != nil {
		return "", err
	}
	defer joining.Release()
	if joining != nil {
		unmarked = append(unmarked, fence.home) // placeCodexRunHome noted its database
	}
	links, _, shareNotes, err := app.shareCodexConversations(ctx, fence.homeRoot, fence.home, sharedRoot, shared, codexSharedItems, []string{constants.ToolCodex})
	if err != nil {
		return "", err
	}
	warnMessages(append(notes, shareNotes...))
	if codexConversationsLinked(fence.home, shared) {
		if err := markCodexDatabaseHomes(unmarked); err != nil {
			return "", err
		}
	}
	if err := refuseOtherCodexLinks(fence.homeRoot, fence.home, func(name string) bool { return links[name] }); err != nil {
		return "", err
	}
	if joining != nil {
		if err := app.joinCodexRunHome(ctx, accountName, fence, shared); err != nil {
			return "", err
		}
	}
	home := fence.home
	if err := recordCodexSharedSource(ctx, fence.homeRoot, home, shared); err != nil {
		return "", err
	}
	if launch.browserLogin != nil {
		applyCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		report, applied, err := app.applyPendingManagedCodexLoginUnderLease(applyCtx, accountName, fence)
		cancel()
		if applied {
			printManagedCodexRelogin(report)
			launch.noteLoginComplete()
		} else if err != nil && exitOf(err) != constants.ExitLockBusy {
			warnf("Could not apply a saved Codex browser approval at startup. Run kae relogin codex %s to review it.", accountName)
		}
	}
	if !fence.current(ctx) {
		return "", codexLaunchFenceError(ctx)
	}
	if err := app.checkCodexSharedAuth(ctx, accountName, home, fence.homeRoot); err != nil {
		if err := app.recoverCodexSharedLaunchLogin(ctx, accountName, err, launch, fence); err != nil {
			return "", err
		}
	}
	return home, nil
}

func (app *App) recoverCodexSharedLaunchLogin(ctx context.Context, accountName string, startupErr error, launch codexTUILaunch, fence *codexStoreFence) error {
	var failure *cmdError
	if launch.browserLogin == nil || !errors.As(startupErr, &failure) || failure.exit != constants.ExitAuthMissing ||
		(failure.reason != constants.RunReasonCodexSharedRefreshConflict && failure.reason != constants.RunReasonCodexSharedLoginRequired) {
		return startupErr
	}
	if !fence.current(ctx) {
		return codexLaunchFenceError(ctx)
	}
	profile := app.reloginChromeProfile(constants.ToolCodex, accountName)
	if profile == nil || profile.DirectoryStatus != constants.ReloginChromeDirectoryPresent {
		return startupErr
	}
	infof("The Codex login for %s needs renewal. Approve in Chrome to continue launching Codex.", accountName)
	report, err := app.reloginManagedCodexUnderLease(ctx, accountName, launch.binary, launch.browserLogin, fence)
	if err != nil {
		return err
	}
	printManagedCodexRelogin(report)
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := checkCodexProjectSettings(ctx); err != nil {
		return err
	}
	launch.noteLoginComplete()
	return nil
}

func (launch codexTUILaunch) noteLoginComplete() {
	if launch.startupNote != nil {
		launch.startupNote(msgf("Login complete. Starting Codex."))
	}
}

func (app *App) codexSharedSourceHome() (string, error) {
	shared, err := filepath.EvalSymlinks(app.realToolHome(constants.ToolCodex))
	if err != nil {
		return "", l10n.Errorf("resolve the shared Codex home: %w", err)
	}
	return filepath.Abs(shared)
}

const codexSharedSourceLimit = 4096

func recordCodexSharedSource(ctx context.Context, root *os.Root, home, shared string) error {
	var source quotaSourceFile
	file, err := source.openInRoot(ctx, root, filepath.Join(home, codexSharedSourceFile), true, false)
	var recorded string
	if err == nil {
		recorded, err = readOpenedCodexPrivateRecord(ctx, &source, file, codexSharedSourceLimit)
	}
	if err == nil && recorded == shared {
		return nil
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if len(shared) > codexSharedSourceLimit {
		return fs.ErrInvalid
	}
	return patch.WriteFileAtomicRoot(root, codexSharedSourceFile, []byte(shared), patch.CredentialFileMode)
}

func codexSharedSourceSeparate(source, home, dataRoot string) bool {
	return !codexSharedPathWithin(source, dataRoot) && !codexSharedPathWithin(home, source) &&
		!codexSharedPathWithin(source, home)
}

func codexSharedPathWithin(dir, root string) bool {
	if pathWithin(dir, root) {
		return true
	}
	for ancestor := dir; ancestor != filepath.Dir(ancestor); ancestor = filepath.Dir(ancestor) {
		if strings.EqualFold(ancestor, root) && sharedCodexSameFile(ancestor, root) {
			return true
		}
	}
	return false
}

func codexSharedEntry(path string, dir, private bool) (fs.FileInfo, error) {
	return codexSharedEntryAt(nil, path, dir, private)
}

func codexSharedEntryAt(root *os.Root, path string, dir, private bool) (fs.FileInfo, error) {
	info, err := codexSharedLstat(root, path)
	if err != nil {
		return nil, err
	}
	if err := checkCodexSharedEntry(path, info, dir, private); err != nil {
		return nil, err
	}
	return info, nil
}

func codexSharedLstat(root *os.Root, path string) (fs.FileInfo, error) {
	if root != nil {
		return root.Lstat(filepath.Base(path))
	}
	return os.Lstat(path)
}

func checkCodexSharedEntry(path string, info fs.FileInfo, dir, private bool) error {
	stat, ok := info.Sys().(*syscall.Stat_t)
	mode := info.Mode()
	if mode&os.ModeSymlink != 0 {
		return codexSharedSymlinkRefused(path)
	}
	if !ok || int(stat.Uid) != os.Geteuid() || mode.Perm()&0o022 != 0 ||
		(dir && !info.IsDir()) || (!dir && (!mode.IsRegular() || stat.Nlink != 1)) ||
		(private && mode.Perm() != patch.CredentialFileMode) {
		return errf(constants.ExitUnsafeRefused, "unsafe Codex shared-config path: %s", path)
	}
	return nil
}

func checkCodexProjectSettings(ctx context.Context) error {
	cwd, err := filepath.Abs(".")
	if err != nil {
		return err
	}
	cwd, err = filepath.EvalSymlinks(cwd)
	if err != nil {
		return err
	}
	if err := checkCodexSharedSettings(ctx, filepath.Join(cwd, codexSharedConfigFile)); err != nil {
		return err
	}
	for dir := cwd; ; dir = filepath.Dir(dir) {
		if err := checkCodexSharedSettings(ctx, filepath.Join(dir, ".codex", codexSharedConfigFile)); err != nil {
			return err
		}
		if filepath.Dir(dir) == dir {
			return nil
		}
	}
}

func checkCodexSharedSettings(ctx context.Context, path string) error {
	_, err := codexSharedFileSpec(ctx, filepath.Dir(path), path, nil)
	return err
}

func checkCodexSharedSettingsAt(ctx context.Context, root *os.Root, path string) error {
	_, err := codexSharedFileSpecAt(ctx, filepath.Dir(path), path, nil, root)
	return err
}

func codexSharedFileSpec(ctx context.Context, home, settings string, file *quotaSourceFile) (artifact.Spec, error) {
	return codexSharedFileSpecAt(ctx, home, settings, file, nil)
}

func codexSharedFileSpecAt(ctx context.Context, home, settings string, file *quotaSourceFile, root *os.Root) (artifact.Spec, error) {
	env := adapter.Env{Getenv: func(name string) string {
		if name == isolationEnvVar(constants.ToolCodex) {
			return home
		}
		return ""
	}}
	spec, err := (codex.Codex{}).LocalFileCredentialSpec(env, func(string) ([]byte, error) {
		info, err := codexSharedLstat(root, settings)
		if err == nil && info.Mode()&os.ModeSymlink != 0 {
			return nil, codexSharedSymlinkRefused(settings)
		}
		if err != nil && (file == nil || !errors.Is(err, fs.ErrNotExist)) {
			return nil, err
		}
		reader := file
		if reader == nil {
			reader = &quotaSourceFile{}
		}
		var content []byte
		if root != nil {
			f, openErr := reader.openInRoot(ctx, root, settings, false, false)
			content, err = reader.readOpened(ctx, f, openErr)
		} else {
			content, err = reader.read(ctx, settings, false)
		}
		if file != nil && errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		if err != nil {
			return nil, errf(constants.ExitUnsafeRefused, "cannot check Codex authentication overrides in %s", settings)
		}
		if !codexSharedSettingsAllowed(content) {
			return nil, adapter.ErrUnsupported
		}
		return content, nil
	})
	if errors.Is(err, adapter.ErrUnsupported) {
		return artifact.Spec{}, errf(constants.ExitUnsupported, "unsupported Codex authentication configuration in %s", settings)
	}
	return spec, err
}

func codexSharedSettingsAllowed(content []byte) bool {
	var values map[string]any
	meta, err := toml.Decode(string(content), &values)
	if err != nil {
		return false
	}
	for _, key := range meta.Keys() {
		profile := len(key) >= 3 && strings.EqualFold(key[0], "profiles")
		if profile {
			key = key[2:]
		}
		switch strings.ToLower(strings.Join(key, ".")) {
		case "cli_auth_credentials_store", "features.secret_auth_storage":
			if profile {
				return false
			}
		case "forced_login_method", "forced_chatgpt_workspace_id", "chatgpt_base_url", "openai_base_url", "model_provider", "model_providers", "profile":
			return false
		}
	}
	return true
}

func refuseOtherCodexLinks(root *os.Root, home string, known func(name string) bool) error {
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Type()&os.ModeSymlink != 0 && !known(entry.Name()) {
			return codexSharedSymlinkRefused(filepath.Join(home, entry.Name()))
		}
	}
	return nil
}

// linkCodexItems links each item of the shared Codex home into home and returns
// the names that are links now. A home that mergeCodexConversations left with
// conversations of its own, or whose own writer locks are in use, gets no new link to
// one of codexConversationItems.
func (app *App) linkCodexItems(ctx context.Context, root *os.Root, home string, sharedRoot *os.Root, shared string, items []codexSharedItem) (map[string]bool, error) {
	deniedItems := app.codexDeniedItems()
	own, err := ownCodexConversationDirs(root)
	if err != nil {
		return nil, err
	}
	intended := map[string]bool{}
	stay := len(own) > 0
	for _, item := range items {
		denied := slices.Contains(deniedItems, item.name)
		target, dest, err := app.resolveCodexItem(ctx, root, home, sharedRoot, shared, item, denied)
		if err != nil {
			return nil, err
		}
		if stay && !denied && slices.Contains(codexConversationItems, item) {
			intended[item.name] = dest == sharedDestLink
			continue
		}
		if item.name == codexWriterLocks && target == sharedTargetAccount && !denied {
			released, err := releaseCodexWriterLocks(root)
			if err != nil {
				return nil, err
			}
			if released {
				if app.afterCodexWriterLocksReleaseForTest != nil {
					app.afterCodexWriterLocksReleaseForTest()
				}
				// A Codex may have made the directory again by now.
				if target, dest, err = app.resolveCodexItem(ctx, root, home, sharedRoot, shared, item, false); err != nil {
					return nil, err
				}
			}
			if stay = target == sharedTargetAccount; stay {
				warnCodexWriterLocksKept(root, home)
			}
		}
		switch target {
		case sharedTargetAccount:
		case sharedTargetNone:
			if dest == sharedDestLink {
				if err := root.Remove(item.name); err != nil {
					return nil, err
				}
			}
		case sharedTargetShared:
			linked, err := linkCodexSharedItem(root, shared, item.name, dest)
			// A Codex made the directory between the check and the link.
			if item.name == codexWriterLocks && errors.Is(err, fs.ErrExist) {
				warnCodexWriterLocksKept(root, home)
				stay, linked, err = true, false, nil
			}
			if err != nil {
				return nil, err
			}
			intended[item.name] = linked
		}
	}
	return intended, nil
}

// linkCodexSharedItem makes name in root a link to the shared one, unless a Codex on
// a login copy has put something there since dest was read. It says whether name is
// a link now.
func linkCodexSharedItem(root *os.Root, shared, name string, dest sharedDest) (bool, error) {
	if dest == sharedDestLink {
		return true, nil
	}
	if dest == sharedDestPlaceholder {
		if err := removeCodexPlaceholder(root, name); errors.Is(err, fs.ErrExist) {
			return false, nil
		} else if err != nil {
			return false, err
		}
	}
	return true, root.Symlink(filepath.Join(shared, name), name)
}

// resolveCodexItem decides what a Codex launched on home reads for item, and checks
// that entry. It changes nothing in home and also says what is there now.
func (app *App) resolveCodexItem(ctx context.Context, root *os.Root, home string, sharedRoot *os.Root, shared string, item codexSharedItem, denied bool) (sharedTarget, sharedDest, error) {
	fail := func(err error) (sharedTarget, sharedDest, error) { return sharedTargetNone, sharedDestMissing, err }
	source := filepath.Join(shared, item.name)
	destination := filepath.Join(home, item.name)

	info, err := root.Lstat(item.name)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fail(err)
	}
	// Any error but a missing entry has returned above.
	dest, _ := sharedDestState(info, err)
	dest = codexDestState(dest, root.FS(), item.name)
	if dest == sharedDestLink {
		link, err := root.Readlink(item.name)
		if err != nil {
			return fail(err)
		}
		if link != source {
			return fail(codexSharedSymlinkRefused(destination))
		}
	}
	// A local copy or a denied item decides before the source is checked.
	switch target := sharedItemReadTarget(denied, sharedSourceAvailable, dest); target {
	case sharedTargetAccount:
		if err := checkCodexSharedEntry(destination, info, item.dir, false); err != nil {
			return fail(err)
		}
		if item.name == codexSharedConfigFile {
			if err := checkCodexSharedSettingsAt(ctx, root, destination); err != nil {
				return fail(err)
			}
		}
		return target, dest, nil
	case sharedTargetNone:
		return target, dest, nil
	}

	switch item.name {
	case codexSharedInstructionsFile, codexSharedInstructionOverride:
		err = app.checkCodexSharedInstructionSource(source)
	default:
		_, err = codexSharedEntryAt(sharedRoot, source, item.dir, false)
	}
	if errors.Is(err, fs.ErrNotExist) && item.created {
		if err := createCodexItemDir(sharedRoot, item.name); err != nil {
			return fail(err)
		}
		_, err = codexSharedEntryAt(sharedRoot, source, item.dir, false)
	}
	// A local copy has been kept above, so a missing source leaves no link.
	if errors.Is(err, fs.ErrNotExist) {
		return sharedTargetNone, dest, nil
	}
	if err != nil {
		return fail(err)
	}
	if item.name == codexSharedConfigFile {
		if err := checkCodexSharedSettingsAt(ctx, sharedRoot, source); err != nil {
			return fail(err)
		}
	}
	return sharedTargetShared, dest, nil
}

func checkCodexSharedAuthLock(home string) error {
	return checkCodexSharedAuthLockAt(nil, home)
}

func checkCodexSharedAuthLockAt(root *os.Root, home string) error {
	_, err := codexSharedEntryAt(root, filepath.Join(home, "auth.lock"), false, false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// savedCodexFileLogin is the saved login of the account, if a shared-config launch can use it.
func (app *App) savedCodexFileLogin(ctx context.Context, accountName string) ([]byte, error) {
	be, err := app.secretBackend()
	if err != nil {
		return nil, err
	}
	ctx = context.WithValue(ctx, rebindCaptureCheckKey{}, true)
	_, saved, kind, err := app.snapshotCredential(ctx, secret.Cached(be), constants.ToolCodex, accountName, credentialArtifactName(constants.ToolCodex))
	if err != nil {
		return nil, err
	}
	if (kind != "" && kind != constants.KindFile) || !codexSharedAuthAllowed(saved) {
		return nil, errf(constants.ExitUnsupported, "Codex --shared-config requires a captured ChatGPT file login")
	}
	// The saved login is what kae moves into the shared home; the private home's own
	// login is the user's, which kae does not move.
	if (codex.Codex{}).HoldsOtherLogins(saved) {
		return nil, errSavedOtherLogins(constants.ToolCodex, accountName)
	}
	return saved, nil
}

// checkCodexSharedAccount is what a shared-config launch of Codex for the account checks
// that needs no lock and changes nothing. The launch checks it again.
func (app *App) checkCodexSharedAccount(ctx context.Context, accountName string) error {
	if _, err := app.checkCodexSharedLaunch([]string{constants.ToolCodex}); err != nil {
		return err
	}
	if err := checkCodexProjectSettings(ctx); err != nil {
		return err
	}
	settings, err := app.codexRunConfig(accountName)
	if err != nil {
		return err
	}
	if settings != "" {
		if err := checkCodexSharedSettings(ctx, settings); err != nil {
			return err
		}
	}
	_, err = app.savedCodexFileLogin(ctx, accountName)
	return err
}

// codexRunConfig is the config.toml that a shared-config launch of the account would use
// (resolveCodexItem), or "" when it would have none: a file of the account's own stands in
// for the shared one. The shared one does not have to be there.
func (app *App) codexRunConfig(accountName string) (string, error) {
	if home, err := filepath.EvalSymlinks(app.codexSharedRunHome(accountName)); err == nil {
		own := filepath.Join(home, codexSharedConfigFile)
		if info, err := os.Lstat(own); err == nil && info.Mode().IsRegular() {
			return own, nil
		}
	}
	if slices.Contains(app.codexDeniedItems(), codexSharedConfigFile) {
		return "", nil
	}
	shared, err := app.codexSharedSourceHome()
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	return filepath.Join(shared, codexSharedConfigFile), err
}

func (app *App) checkCodexSharedAuth(ctx context.Context, accountName, home string, root *os.Root) error {
	auth := filepath.Join(home, codexSharedAuthFile)
	marker := filepath.Join(home, codexSharedSeededFile)
	if err := checkCodexSharedAuthLockAt(root, home); err != nil {
		return err
	}
	_, seedErr := codexSharedEntryAt(root, marker, false, true)
	if seedErr != nil && !errors.Is(seedErr, fs.ErrNotExist) {
		return seedErr
	}
	_, authErr := codexSharedEntryAt(root, auth, false, true)
	var private []byte
	var privateFile quotaSourceFile
	switch {
	case authErr == nil:
		var err error
		if root != nil {
			file, openErr := privateFile.openInRoot(ctx, root, auth, true, false)
			private, err = privateFile.readOpened(ctx, file, openErr)
		} else {
			private, err = privateFile.read(ctx, auth, true)
		}
		if err != nil || !codexSharedAuthAllowed(private) {
			return errf(constants.ExitUnsafeRefused, "unsupported Codex authentication file in %s", home)
		}
	case !errors.Is(authErr, fs.ErrNotExist):
		return authErr
	case seedErr == nil || root == nil:
		return errf(constants.ExitAuthMissing, "Codex's private auth.json is missing in %s; log in there before retrying --shared-config", home).
			withReason(constants.RunReasonCodexSharedLoginRequired)
	}

	saved, err := app.savedCodexFileLogin(ctx, accountName)
	if err != nil {
		return err
	}

	ad := codex.Codex{}
	credential := saved
	if private != nil {
		if !bytes.Equal(private, saved) && ad.CompareOwner(saved, private) != adapter.OwnerSame {
			return credentialUnconfirmed(constants.ToolCodex, accountName)
		}
		credential = private
	}
	loginFreshness := ad.Freshness(credential)
	if !loginFreshness.ExpiresAt.IsZero() && !app.Now().Before(loginFreshness.ExpiresAt) && !loginFreshness.HasRefresh {
		if root != nil && seedErr != nil {
			if err := patch.WriteFileAtomicNewRoot(root, codexSharedSeededFile, nil, patch.CredentialFileMode); err != nil {
				return err
			}
		}
		return errf(constants.ExitAuthMissing, "Codex shared-config authentication for %s has expired and has no refresh token", accountName).
			withReason(constants.RunReasonCodexSharedLoginRequired)
	}
	refreshConflict := loginFreshness.HasRefresh && orderable(loginFreshness) && !app.Now().Before(loginFreshness.ExpiresAt) &&
		app.newerCodexSharedSourceLogin(ctx, ad, credential, saved, loginFreshness)
	if refreshConflict && private == nil {
		_, err := codexSharedLstat(root, auth)
		refreshConflict = errors.Is(err, fs.ErrNotExist)
	}
	if refreshConflict && (private == nil || privateFile.current(ctx)) {
		if root != nil && seedErr != nil {
			if err := patch.WriteFileAtomicNewRoot(root, codexSharedSeededFile, nil, patch.CredentialFileMode); err != nil {
				return err
			}
		}
		return errf(constants.ExitAuthMissing,
			"Codex shared-config login for %s has expired and the global store has a newer login. The refresh token may have rotated. Close its clients and run kae relogin codex %s", accountName, accountName).
			withReason(constants.RunReasonCodexSharedRefreshConflict)
	}
	if root == nil {
		return nil
	}
	if private == nil {
		if err := bootstrapCodexSharedAuth(root, auth, saved); err != nil {
			return err
		}
	}
	if seedErr != nil {
		return patch.WriteFileAtomicNewRoot(root, codexSharedSeededFile, nil, patch.CredentialFileMode)
	}
	return nil
}

func (app *App) newerCodexSharedSourceLogin(ctx context.Context, ad codex.Codex, credential, saved []byte, prior freshness.Info) bool {
	owner, coherent := ad.CapturedQuotaPrincipal(credential)
	capturedOwner, captured := ad.CapturedQuotaPrincipal(saved)
	sameCapture, _ := ad.MatchRefreshTokens(credential, saved)
	if !coherent || !captured || !owner.Same(capturedOwner) || !sameCapture {
		return false
	}
	live, current := app.readCodexSharedSourceLogin(ctx)
	if live == nil {
		return false
	}
	liveOwner, verified := ad.CapturedQuotaPrincipal(live)
	sameLive, comparable := ad.MatchRefreshTokens(credential, live)
	if !verified || !owner.Same(liveOwner) || !supersedes(ad.Freshness(live), prior) || !comparable || sameLive {
		return false
	}
	return current()
}

// readCodexSharedRunLogin reads the login of the account's shared-config runs, or nil
// when kae cannot read one.
func (app *App) readCodexSharedRunLogin(ctx context.Context, name string) []byte {
	data, err := filepath.EvalSymlinks(app.Paths.DataDir)
	if err != nil {
		return nil
	}
	return readCodexHomeLogin(ctx, app.codexSharedHomeAt(data, name))
}

// readCodexHomeLogin is the file login in home, or nil when kae cannot read one.
func readCodexHomeLogin(ctx context.Context, home string) []byte {
	var file quotaSourceFile
	login, err := file.read(ctx, filepath.Join(home, codexSharedAuthFile), true)
	if err != nil {
		return nil
	}
	return login
}

// readCodexSharedSourceLogin reads the ChatGPT file login in the user's own
// Codex home, or nil when it has none kae can use. current reports whether that
// home, its settings and the login are still the ones read.
func (app *App) readCodexSharedSourceLogin(ctx context.Context) (login []byte, current func() bool) {
	home, err := app.codexSharedSourceHome()
	if err != nil {
		return nil, nil
	}
	var settings quotaSourceFile
	spec, err := codexSharedFileSpec(ctx, home, filepath.Join(home, codexSharedConfigFile), &settings)
	if err != nil {
		return nil, nil
	}
	var file quotaSourceFile
	live, err := file.readInParent(ctx, spec.Target, true, &settings.dir)
	if err != nil || !codexSharedAuthAllowed(live) {
		return nil, nil
	}
	return live, func() bool {
		currentHome, err := app.codexSharedSourceHome()
		return err == nil && currentHome == home && settings.current(ctx) && file.current(ctx)
	}
}

func bootstrapCodexSharedAuth(root *os.Root, path string, payload []byte) error {
	if err := patch.WriteFileAtomicNewRoot(root, codexSharedAuthFile, payload, patch.CredentialFileMode); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return errf(constants.ExitUnsafeRefused, "Codex authentication appeared while preparing %s; retry --shared-config", path)
		}
		return err
	}
	return nil
}

func codexSharedAuthAllowed(payload []byte) bool {
	var doc struct {
		Mode   string `json:"auth_mode"`
		APIKey string `json:"OPENAI_API_KEY"`
		Tokens struct {
			AccessToken string `json:"access_token"`
			AccountID   string `json:"account_id"`
		} `json:"tokens"`
	}
	return len(payload) <= quotaSourceFileLimit && json.Unmarshal(payload, &doc) == nil &&
		(doc.Mode == "" || doc.Mode == "chatgpt") && doc.APIKey == "" &&
		doc.Tokens.AccessToken != "" && doc.Tokens.AccountID != "" &&
		(codex.Codex{}).CredentialConflict(payload) != adapter.ConflictDetected
}
