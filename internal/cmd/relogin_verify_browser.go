package cmd

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

type codexBrowserStaging func(context.Context, string) ([]byte, error)

type codexBrowserVerification func(context.Context, string, string, []string, func(context.Context, string) error) (codex.OfficialQuotaPrincipal, error)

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
	_, err := app.codexBrowserRelogin(ctx, name, constants.ToolCodex, run, false, false)
	return err
}

func (app *App) stageCodexBrowserRelogin(ctx context.Context, name, binary string, run codexBrowserVerification) ([]byte, error) {
	return app.codexBrowserRelogin(ctx, name, binary, run, true, false)
}

func (app *App) codexBrowserStager(run codexBrowserVerification, enroll bool) codexBrowserStaging {
	return func(ctx context.Context, name string) ([]byte, error) {
		return app.codexBrowserRelogin(ctx, name, constants.ToolCodex, run, true, enroll)
	}
}

func (app *App) codexBrowserRelogin(ctx context.Context, name, binary string, run codexBrowserVerification, stage, enroll bool) ([]byte, error) {
	if err := app.requireConfig(); err != nil {
		return nil, err
	}
	if app.Env.GOOS != "darwin" {
		return nil, errf(constants.ExitUnsupported, "browser login verification requires macOS")
	}
	profile := app.reloginChromeProfile(constants.ToolCodex, name)
	noProfile := reloginChromeProfileUnavailable(constants.ToolCodex, name, profile)
	if profile == nil && !enroll || profile != nil && profile.DirectoryStatus != constants.ReloginChromeDirectoryPresent {
		return nil, noProfile
	}

	unavailable := errf(constants.ExitUnsafeRefused, "could not verify the saved Codex credential").
		withReason(constants.ReloginReasonOwnershipUnverified)
	ad := codex.Codex{}
	saved := app.codexBrowserCapture(ctx, name)
	expected, ok := ad.CapturedQuotaPrincipal(saved)
	if !ok {
		return nil, unavailable
	}
	binary, err := app.resolveCodexLoginExecutable(binary)
	if err != nil {
		return nil, err
	}
	if profile == nil {
		if !app.provisionDedicatedChromeSelection(ctx, constants.ToolCodex, name) {
			return nil, noProfile
		}
		profile = app.reloginChromeProfile(constants.ToolCodex, name)
		if profile == nil || profile.DirectoryStatus != constants.ReloginChromeDirectoryPresent {
			return nil, noProfile
		}
	}
	lease, err := app.acquireNamedLock("codex-browser-login", "another Codex browser verification is in progress")
	if err != nil {
		return nil, err
	}
	defer lease.Release()
	principal, credential, err := runIsolatedCodexLogin(ctx, binary, app.Env.Getenv("PATH"), stage, func(ctx context.Context, binary, workdir string, env []string) (codex.OfficialQuotaPrincipal, error) {
		return run(ctx, binary, workdir, env, func(ctx context.Context, url string) error {
			if err := app.openReloginChrome(ctx, profile, url); err != nil {
				return err
			}
			infof("Approve the Codex login in the selected Chrome profile.")
			return nil
		})
	})
	if err != nil || ctx.Err() != nil {
		return nil, errf(constants.ExitUnsafeRefused, "could not complete the isolated Codex browser verification").
			withReason(constants.ReloginReasonBrowserVerificationFailed)
	}
	if !expected.Same(principal) {
		return nil, errf(constants.ExitUnsafeRefused, "the browser login belongs to a different Codex user or workspace").
			withReason(constants.ReloginReasonOwnershipMismatch)
	}
	currentSaved := app.codexBrowserCapture(ctx, name)
	current, ok := ad.CapturedQuotaPrincipal(currentSaved)
	if !ok || !expected.Same(current) || (stage && !bytes.Equal(saved, currentSaved)) || ctx.Err() != nil {
		return nil, unavailable
	}
	if stage && !ad.BrowserCredentialMatches(credential, principal, app.Now()) {
		return nil, errf(constants.ExitUnsafeRefused, "could not complete the isolated Codex browser verification").
			withReason(constants.ReloginReasonBrowserVerificationFailed)
	}
	return credential, nil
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

type codexIsolatedVerification func(context.Context, string, string, []string) (codex.OfficialQuotaPrincipal, error)

func runIsolatedCodexLogin(ctx context.Context, binary, path string, stage bool, run codexIsolatedVerification) (principal codex.OfficialQuotaPrincipal, credential []byte, err error) {
	root, err := os.MkdirTemp("", "kae-codex-login-")
	if err != nil {
		return principal, nil, err
	}
	defer func() {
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

func (app *App) openReloginChrome(ctx context.Context, profile *reloginChromeProfile, url string) error {
	if profile.Dedicated {
		return openDedicatedChromeProfile(ctx, app.Paths, profile.tool, profile.account, profile.dedicatedID, url)
	}
	return openChromeProfile(ctx, app.Env.Home, profile.Directory, url)
}

func openDedicatedChromeProfile(ctx context.Context, roots paths.Paths, tool, account, id, url string) error {
	current := dedicatedChromeProfile(ctx, roots, tool, account)
	if current == nil || current.DirectoryStatus != constants.ReloginChromeDirectoryPresent || current.dedicatedID != id {
		return os.ErrNotExist
	}
	return launchChromeProfile(ctx, dedicatedChromeRoot(roots, id), "Default", url, true, true)
}

func openChromeProfile(ctx context.Context, home, directory, url string) error {
	if chromeDirectoryStatus(home, directory) != constants.ReloginChromeDirectoryPresent {
		return os.ErrNotExist
	}
	return launchChromeProfile(ctx, filepath.Join(home, reloginChromeDataRoot), directory, url, false, true)
}

func launchChromeProfile(ctx context.Context, root, directory, url string, dedicated, background bool) error {
	openFlag := "-n"
	if background {
		openFlag = "-gn"
	}
	args := []string{
		openFlag, "-a", "/Applications/Google Chrome.app",
		"--args", "--user-data-dir=" + root, "--profile-directory=" + directory,
	}
	if dedicated {
		args = append(args, "--no-first-run", "--no-default-browser-check")
	}
	if background {
		args = append(args, "--open-in-background")
	}
	openCtx, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	_, code := runner.QueryBounded(openCtx, "/usr/bin/open", append(args, url)...)
	if code != 0 {
		return os.ErrInvalid
	}
	return nil
}
