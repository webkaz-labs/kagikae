package cmd

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

type codexBrowserStaging func(context.Context, string) (managedBrowserCredential, error)

type codexBrowserVerification func(context.Context, string, string, []string, func(context.Context, string) error) (codex.OfficialQuotaPrincipal, error)

type codexBrowserLoginOptions struct {
	stage, enroll bool
	scheduled     *scheduledBrowserRelogin
}

type scheduledBrowserRelogin struct {
	authorize func(context.Context) bool
	// reserve records the handoff this attempt leaves if it does not finish.
	reserve func(context.Context) error
	// release removes that handoff, after a request that was never sent.
	release func(context.Context) bool
}

type reloginVerificationReport struct {
	SchemaVersion int    `json:"schema_version"`
	Tool          string `json:"tool"`
	Account       string `json:"account"`
	Status        string `json:"status"`
}

func runReloginBrowserVerification(ctx context.Context, app *App, opts commonOpts, name string) int {
	if err := app.verifyCodexBrowserRelogin(ctx, name, codex.VerifyBrowserLogin); err != nil {
		return finish(opts, err)
	}
	if opts.Format == formatJSON {
		return encodeJSON(reloginVerificationReport{
			SchemaVersion: constants.SchemaVersion, Tool: constants.ToolCodex,
			Account: name, Status: constants.ReloginStatusVerified,
		})
	}
	reportf("Verified the browser login for codex/%s. The temporary login was discarded.", name)
	return constants.ExitOK
}

func (app *App) verifyCodexBrowserRelogin(ctx context.Context, name string, run codexBrowserVerification) error {
	_, err := app.codexBrowserRelogin(ctx, name, constants.ToolCodex, run, codexBrowserLoginOptions{})
	return err
}

func (app *App) codexBrowserStager(run codexBrowserVerification, enroll bool) codexBrowserStaging {
	return func(ctx context.Context, name string) (managedBrowserCredential, error) {
		return app.codexBrowserRelogin(ctx, name, constants.ToolCodex, run, codexBrowserLoginOptions{stage: true, enroll: enroll})
	}
}

func (app *App) codexBrowserRelogin(ctx context.Context, name, binary string, run codexBrowserVerification, opts codexBrowserLoginOptions) (managedBrowserCredential, error) {
	if err := app.requireConfig(); err != nil {
		return managedBrowserCredential{}, err
	}
	if app.Env.GOOS != "darwin" {
		return managedBrowserCredential{}, errf(constants.ExitUnsupported, "browser login verification requires macOS")
	}
	if opts.stage && opts.scheduled == nil {
		if err := app.checkReviewedChromeProfile(ctx, constants.ToolCodex, name); err != nil {
			return managedBrowserCredential{}, err
		}
	}
	reviewedTarget := ""
	if opts.stage {
		reviewedTarget = app.reloginReviewTarget(ctx, constants.ToolCodex, name)
		if reviewedTarget == "" {
			return managedBrowserCredential{}, errReviewedChromeProfileChanged()
		}
	}
	profile := app.reloginChromeProfile(constants.ToolCodex, name)
	if expected := app.Env.Getenv(reviewedChromeProfileEnv); opts.stage && opts.scheduled == nil && expected != "" && profile != nil && app.chromeReviewID(ctx, profile) != expected {
		return managedBrowserCredential{}, errReviewedChromeProfileChanged()
	}
	noProfile := reloginChromeProfileUnavailable(constants.ToolCodex, name, profile)
	if profile == nil && !opts.enroll || profile != nil && profile.DirectoryStatus != constants.ReloginChromeDirectoryPresent {
		return managedBrowserCredential{}, noProfile
	}

	unavailable := errf(constants.ExitUnsafeRefused, "could not verify the saved Codex credential").
		withReason(constants.ReloginReasonOwnershipUnverified)
	ad := codex.Codex{}
	saved := app.codexBrowserCapture(ctx, name)
	expected, ok := ad.CapturedQuotaPrincipal(saved)
	if !ok {
		return managedBrowserCredential{}, unavailable
	}
	binary, err := app.resolveCodexLoginExecutable(binary)
	if err != nil {
		return managedBrowserCredential{}, err
	}
	var strictProfile string
	if opts.scheduled == nil && (opts.enroll || profile != nil) {
		profile, strictProfile, err = app.prepareReviewedDedicatedChrome(ctx, constants.ToolCodex, name, profile, reviewedTarget)
		if err != nil {
			return managedBrowserCredential{}, err
		}
	} else {
		strictProfile = app.chromeProfileReview(ctx, profile)
	}
	profileCurrent := func(ctx context.Context) bool {
		return strictProfile != "" && app.reloginProfileStillSelected(profile) &&
			app.chromeProfileReview(ctx, profile) == strictProfile &&
			(reviewedTarget == "" || app.reloginReviewTarget(ctx, constants.ToolCodex, name) == reviewedTarget)
	}
	lease, err := app.acquireNamedLock("codex-browser-login", "another Codex browser verification is in progress")
	if err != nil {
		return managedBrowserCredential{}, err
	}
	defer lease.Release()
	opened := false
	approval := &chromeApprovalWait{ctx: ctx}
	handoff := approval.opened(func() {
		if browserHandoffText(ctx) {
			infof("Approve the Codex login in the selected Chrome profile.")
		}
	})
	opener := func(ctx context.Context, url string, headless bool) error {
		opened = true
		if !profileCurrent(ctx) {
			return errReviewedChromeProfileChanged()
		}
		if opts.scheduled != nil {
			scheduled := *opts.scheduled
			scheduled.authorize = func(ctx context.Context) bool { return opts.scheduled.authorize(ctx) && profileCurrent(ctx) }
			return app.openScheduledReloginChrome(ctx, profile, url, &scheduled)
		}
		return app.openReloginChrome(ctx, profile, url, headless, profileCurrent, handoff)
	}
	attempt := func(headless bool) (codex.OfficialQuotaPrincipal, []byte, error) {
		return runIsolatedCodexLogin(ctx, binary, app.Env.Getenv("PATH"), opts.stage, func(ctx context.Context, binary, workdir string, env []string) (codex.OfficialQuotaPrincipal, error) {
			check := func(ctx context.Context) error {
				if (reviewedTarget != "" || opts.scheduled != nil) && !profileCurrent(ctx) ||
					opts.scheduled != nil && !opts.scheduled.authorize(ctx) {
					return errReviewedChromeProfileChanged()
				}
				return nil
			}
			ctx = adapter.WithBrowserLoginAuthorization(ctx, check)
			if err := adapter.CheckBrowserLoginAuthorization(ctx); err != nil {
				return codex.OfficialQuotaPrincipal{}, err
			}
			ctx = adapter.WithBrowserLoginWaitFinished(ctx, approval.finish)
			var browserErr error
			principal, err := run(ctx, binary, workdir, env, func(ctx context.Context, url string) error {
				browserErr = opener(ctx, url, headless)
				return browserErr
			})
			approval.finish()
			if errors.Is(err, runner.ErrOwnedGroupStillRunning) {
				return principal, err
			}
			if err != nil && browserErr != nil && (errors.Is(browserErr, headlessReloginHandoff{}) ||
				errors.Is(browserErr, errScheduledBrowserApproval) || errors.Is(browserErr, errReloginWatchPending) || exitOf(browserErr) == constants.ExitUnsafeRefused) {
				return principal, browserErr
			}
			return principal, err
		})
	}
	principal, credential, err := attempt(true)
	if errors.Is(err, headlessReloginHandoff{}) && ctx.Err() == nil {
		// The isolated client has exited and its store was removed. Recheck the
		// account selection, then let a new official client issue its own URL.
		if !profileCurrent(ctx) {
			return managedBrowserCredential{}, errReviewedChromeProfileChanged()
		}
		if !bytes.Equal(saved, app.codexBrowserCapture(ctx, name)) {
			return managedBrowserCredential{}, unavailable
		}
		principal, credential, err = attempt(false)
	}
	if errors.Is(err, runner.ErrOwnedGroupStillRunning) {
		return managedBrowserCredential{}, errCodexBrowserCleanup()
	}
	if errors.Is(err, errScheduledBrowserApproval) || errors.Is(err, errReloginWatchPending) ||
		exitOf(err) == constants.ExitUnsafeRefused {
		return managedBrowserCredential{}, err
	}
	if err != nil || ctx.Err() != nil {
		return managedBrowserCredential{}, errf(constants.ExitUnsafeRefused, "could not complete the isolated Codex browser verification").
			withReason(constants.ReloginReasonBrowserVerificationFailed)
	}
	if opened && !profileCurrent(ctx) {
		return managedBrowserCredential{}, errReviewedChromeProfileChanged()
	}
	if !expected.Same(principal) {
		return managedBrowserCredential{}, errf(constants.ExitUnsafeRefused, "the browser login belongs to a different Codex user or workspace").
			withReason(constants.ReloginReasonOwnershipMismatch)
	}
	currentSaved := app.codexBrowserCapture(ctx, name)
	current, ok := ad.CapturedQuotaPrincipal(currentSaved)
	if !ok || !expected.Same(current) || (opts.stage && !bytes.Equal(saved, currentSaved)) || ctx.Err() != nil {
		return managedBrowserCredential{}, unavailable
	}
	if opts.stage && !ad.BrowserCredentialMatches(credential, principal, app.Now()) {
		return managedBrowserCredential{}, errf(constants.ExitUnsafeRefused, "could not complete the isolated Codex browser verification").
			withReason(constants.ReloginReasonBrowserVerificationFailed)
	}
	staged := managedBrowserCredential{payload: credential}
	if opts.stage && strictProfile != "" {
		staged.browserReview = reloginReviewDigest(reviewedTarget, strictProfile)
	}
	if opened || reviewedTarget != "" {
		staged.authorize = profileCurrent
	}
	if reviewedTarget != "" && staged.browserReview == "" {
		return managedBrowserCredential{}, errReviewedChromeProfileChanged()
	}
	return staged, nil
}

func (app *App) codexBrowserCapture(ctx context.Context, name string) []byte {
	capture, found, err := account.Load(app.Paths.AccountDir(constants.ToolCodex, name))
	if err != nil || !found || capture.Tool != constants.ToolCodex || capture.Name != name || capture.CapturedAt.IsZero() {
		return nil
	}
	entry := capture.Artifacts["auth"]
	if !entry.Present || entry.SecretRef != account.SecretRef(constants.ToolCodex, name, "auth") {
		return nil
	}
	backend, err := app.secretBackend()
	if err != nil {
		return nil
	}
	payload, found, err := backend.Get(ctx, entry.SecretRef)
	if err != nil || !found || len(payload) > quotaSourceFileLimit {
		return nil
	}
	return payload
}

func (app *App) resolveCodexLoginExecutable(binary string) (string, error) {
	resolved, err := app.Env.LookPath(binary)
	if err != nil || (binary == constants.ToolCodex && !filepath.IsAbs(resolved)) {
		return "", errf(constants.ExitUnsupported, "could not find the Codex executable")
	}
	absolute, err := filepath.Abs(resolved)
	if err != nil {
		return "", errf(constants.ExitUnsupported, "could not find the Codex executable")
	}
	return absolute, nil
}

func errCodexBrowserCleanup() *cmdError {
	return errf(constants.ExitUnsafeRefused, "Could not confirm that the temporary Codex login stopped. Its isolated store was retained.").
		withReason(constants.ReloginReasonBrowserCleanupFailed)
}

type codexIsolatedVerification func(context.Context, string, string, []string) (codex.OfficialQuotaPrincipal, error)

func runIsolatedCodexLogin(ctx context.Context, binary, path string, stage bool, run codexIsolatedVerification) (principal codex.OfficialQuotaPrincipal, credential []byte, err error) {
	root, err := os.MkdirTemp("", "kae-codex-login-")
	if err != nil {
		return principal, nil, err
	}
	defer func() {
		if errors.Is(err, runner.ErrOwnedGroupStillRunning) {
			return
		}
		if removeErr := os.RemoveAll(root); removeErr != nil {
			credential, err = nil, removeErr
		}
	}()
	// On macOS the temp path may begin with /var, which is a platform alias.
	canonical, err := filepath.EvalSymlinks(root)
	if err != nil {
		return principal, nil, err
	}
	root = canonical
	store := filepath.Join(root, "codex")
	if err := os.Mkdir(store, 0o700); err != nil {
		return principal, nil, err
	}
	var created unix.Stat_t
	if err := unix.Lstat(store, &created); err != nil {
		return principal, nil, err
	}
	if err := os.WriteFile(filepath.Join(store, "config.toml"), []byte("cli_auth_credentials_store = \"file\"\n"), 0o600); err != nil {
		return principal, nil, err
	}
	env := []string{
		"HOME=" + root, "CODEX_HOME=" + store, "PATH=" + path, "TMPDIR=" + root,
		"XDG_CONFIG_HOME=" + filepath.Join(root, "config"), "XDG_DATA_HOME=" + filepath.Join(root, "data"),
		"XDG_STATE_HOME=" + filepath.Join(root, "state"), "XDG_CACHE_HOME=" + filepath.Join(root, "cache"),
		"XDG_RUNTIME_DIR=" + filepath.Join(root, "runtime"),
	}
	for _, folder := range []string{"config", "data", "state", "cache", "runtime"} {
		if err := os.Mkdir(filepath.Join(root, folder), 0o700); err != nil {
			return principal, nil, err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Minute)
	defer cancel()
	principal, err = run(ctx, binary, root, env)
	if err != nil || !stage {
		return principal, nil, err
	}
	var source quotaSourceFile
	credential, err = source.readInParent(ctx, filepath.Join(store, "auth.json"), true, &created)
	return principal, credential, err
}

func (app *App) openScheduledReloginChrome(ctx context.Context, profile *reloginChromeProfile, url string, schedule *scheduledBrowserRelogin) error {
	allowed := func(ctx context.Context) bool {
		return ctx.Err() == nil && schedule.authorize(ctx) && profile != nil && profile.Dedicated &&
			app.reloginProfileStillSelected(profile) && app.allowsBackgroundRelogin(profile.dedicatedID)
	}
	if err := adapter.CheckBrowserLoginAuthorization(ctx); err != nil {
		return err
	}
	if !allowed(ctx) {
		return errReloginWatchPending
	}
	root, err := verifiedDedicatedChromeRoot(ctx, app.Paths, profile.tool, profile.account, profile.dedicatedID)
	if err != nil {
		return err
	}
	var reserved bool
	reserve := func() error {
		if !allowed(ctx) {
			return errReloginWatchPending
		}
		if err := adapter.CheckBrowserLoginAuthorization(ctx); err != nil {
			return err
		}
		if err := schedule.reserve(ctx); err != nil {
			return err
		}
		reserved = true
		if !allowed(ctx) {
			return errReloginWatchPending
		}
		return adapter.CheckBrowserLoginAuthorization(ctx)
	}
	// A provider-hosted redirect needs a visible browser. Record that
	// handoff without starting a background browser.
	if callback, _ := headlessReloginCallback(url); callback == nil {
		if err := reserve(); err != nil {
			return err
		}
		return errScheduledBrowserApproval
	}
	delivered, err := runReloginBrowser(ctx, app.Env, root, url, profile.tool == constants.ToolCodex, allowed, reserve)
	if reserved && errors.Is(err, errReloginRequestUnsent) && schedule.release(ctx) {
		return errReloginWatchPending
	}
	if exitOf(err) == constants.ExitUnsafeRefused {
		return err
	}
	if err != nil || !delivered || !allowed(ctx) {
		if reserved {
			return errScheduledBrowserApproval
		}
		return errReloginWatchPending
	}
	return nil
}

func (app *App) openReloginChrome(ctx context.Context, profile *reloginChromeProfile, url string, headless bool, guard func(context.Context) bool, onHandoff func()) error {
	current := func(ctx context.Context) bool {
		return app.reloginProfileStillSelected(profile) && (guard == nil || guard(ctx))
	}
	check := func() error {
		if !current(ctx) {
			return errReviewedChromeProfileChanged()
		}
		return adapter.CheckBrowserLoginAuthorization(ctx)
	}
	if err := check(); err != nil {
		return err
	}
	var openErr error
	if profile.Dedicated {
		if headless && app.Env.Getenv("KAE_RELOGIN_HEADLESS") == "1" {
			root, err := verifiedDedicatedChromeRoot(ctx, app.Paths, profile.tool, profile.account, profile.dedicatedID)
			if err != nil {
				return err
			}
			delivered, err := runReloginBrowser(ctx, app.Env, root, url, profile.tool == constants.ToolCodex, current, check)
			if delivered || err != nil {
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		if err := check(); err != nil {
			return err
		}
		root, err := verifiedDedicatedChromeRoot(ctx, app.Paths, profile.tool, profile.account, profile.dedicatedID)
		if err != nil {
			return err
		}
		openErr = launchManualDedicatedChrome(ctx, root, url, profile, func(ctx context.Context) bool {
			return current(ctx) && adapter.CheckBrowserLoginAuthorization(ctx) == nil
		})
	} else {
		openErr = openChromeProfile(ctx, app.Env.Home, profile.Directory, url)
	}
	if openErr == nil && onHandoff != nil {
		onHandoff()
	}
	return openErr
}

func (app *App) allowsBackgroundRelogin(id string) bool {
	switch app.Env.Getenv("KAE_RELOGIN_HEADLESS") {
	case "1":
		return true
	case "0":
		return false
	}
	return app.dedicatedChromeProfileInitialized(id)
}

// dedicatedChromeProfileInitialized reports whether Chrome has initialized
// the dedicated profile id, which a scheduled attempt needs.
func (app *App) dedicatedChromeProfileInitialized(id string) bool {
	prefs, err := os.Lstat(filepath.Join(dedicatedChromeRoot(app.Paths, id), "Default", "Preferences"))
	return err == nil && prefs.Mode().IsRegular()
}

// dedicatedChromeProfileReady reports whether account has a dedicated Chrome
// profile that Chrome has initialized: what --setup-browser prepares.
func (app *App) dedicatedChromeProfileReady(ctx context.Context, tool, account string) bool {
	profile := dedicatedChromeProfile(ctx, app.Paths, tool, account)
	return profile != nil && profile.Dedicated && profile.DirectoryStatus == constants.ReloginChromeDirectoryPresent &&
		app.dedicatedChromeProfileInitialized(profile.dedicatedID)
}

func openDedicatedChromeProfile(ctx context.Context, roots paths.Paths, tool, account, id, url, configPath string) error {
	profile := dedicatedChromeProfile(ctx, roots, tool, account)
	if profile == nil || profile.dedicatedID != id || profile.DirectoryStatus != constants.ReloginChromeDirectoryPresent {
		return os.ErrNotExist
	}
	root := dedicatedChromeRoot(roots, id)
	if !filepath.IsAbs(configPath) {
		return launchChromeProfile(ctx, root, "Default", url, true)
	}
	app := App{Paths: roots, ConfigPath: configPath, Env: adapter.Env{GOOS: "darwin"}}
	return launchManualDedicatedChrome(ctx, root, url, profile, func(ctx context.Context) bool {
		return app.reloginProfileStillSelected(profile) && adapter.CheckBrowserLoginAuthorization(ctx) == nil
	})
}

func (app *App) reloginProfileStillSelected(profile *reloginChromeProfile) bool {
	if profile == nil {
		return false
	}
	cfg, _, err := config.Load(app.ConfigPath)
	if err != nil {
		return false
	}
	current := *app
	current.Config = cfg
	selected := current.reloginChromeProfile(profile.tool, profile.account)
	return selected != nil && *selected == *profile
}

func verifiedDedicatedChromeRoot(ctx context.Context, roots paths.Paths, tool, account, id string) (string, error) {
	current := dedicatedChromeProfile(ctx, roots, tool, account)
	if current == nil || current.DirectoryStatus != constants.ReloginChromeDirectoryPresent || current.dedicatedID != id {
		return "", os.ErrNotExist
	}
	return dedicatedChromeRoot(roots, id), nil
}

func openChromeProfile(ctx context.Context, home, directory, url string) error {
	if chromeDirectoryStatus(home, directory) != constants.ReloginChromeDirectoryPresent {
		return os.ErrNotExist
	}
	return launchChromeProfile(ctx, filepath.Join(home, reloginChromeDataRoot), directory, url, false)
}

func launchChromeProfile(ctx context.Context, root, directory, url string, dedicated bool) error {
	return launchChromeProfileWithTabs(ctx, root, directory, dedicated, nil, url)
}

func launchChromeProfileWithTabs(ctx context.Context, root, directory string, dedicated bool, flags []string, tabs ...string) error {
	args := []string{
		"-n", "-a", chromeAppBundle,
		"--args", "--user-data-dir=" + root, "--profile-directory=" + directory,
	}
	if dedicated {
		args = append(args, "--no-first-run", "--no-default-browser-check")
	}
	openCtx, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	_, code := runner.QueryBounded(openCtx, runner.SystemDir, "/usr/bin/open", append(append(args, flags...), tabs...)...)
	if code != 0 {
		return os.ErrInvalid
	}
	return nil
}
