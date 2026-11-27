package cmd

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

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
	if err := app.requireConfig(); err != nil {
		return err
	}
	if app.Env.GOOS != "darwin" {
		return errf(constants.ExitUnsupported, "browser login verification requires macOS")
	}
	profile := app.reloginChromeProfile(constants.ToolCodex, name)
	if profile == nil || profile.DirectoryStatus != constants.ReloginChromeDirectoryPresent {
		return errf(constants.ExitUnsafeRefused, "configure an existing Chrome profile for codex/%s", name).
			withReason(constants.ReloginReasonBrowserProfileUnavailable)
	}

	unavailable := errf(constants.ExitUnsafeRefused, "could not verify the saved Codex credential").
		withReason(constants.ReloginReasonOwnershipUnverified)
	ad := codex.Codex{}
	expected, ok := ad.CapturedQuotaPrincipal(app.codexBrowserCapture(ctx, name))
	if !ok {
		return unavailable
	}
	binary, err := app.Env.LookPath(ad.Binary())
	if err != nil || !filepath.IsAbs(binary) {
		return errf(constants.ExitUnsupported, "could not find the Codex executable")
	}
	lease, err := app.acquireNamedLock("codex-browser-login", "another Codex browser verification is in progress")
	if err != nil {
		return err
	}
	defer lease.Release()
	principal, err := runIsolatedCodexBrowserVerification(ctx, binary, app.Env.Getenv("PATH"), run, func(ctx context.Context, url string) error {
		if chromeDirectoryStatus(app.Env.Home, profile.Directory) != constants.ReloginChromeDirectoryPresent {
			return os.ErrNotExist
		}
		openCtx, stop := context.WithTimeout(ctx, 10*time.Second)
		defer stop()
		_, code := runner.QueryBounded(openCtx, "/usr/bin/open", "-gn", "-a", "/Applications/Google Chrome.app",
			"--args", "--user-data-dir="+filepath.Join(app.Env.Home, reloginChromeDataRoot),
			"--profile-directory="+profile.Directory, url)
		if code != 0 {
			return os.ErrInvalid
		}
		infof("Approve the Codex login in the selected Chrome profile.")
		return nil
	})
	if err != nil || ctx.Err() != nil {
		return errf(constants.ExitUnsafeRefused, "could not complete the isolated Codex browser verification").
			withReason(constants.ReloginReasonBrowserVerificationFailed)
	}
	if !expected.Same(principal) {
		return errf(constants.ExitUnsafeRefused, "the browser login belongs to a different Codex user or workspace").
			withReason(constants.ReloginReasonOwnershipMismatch)
	}
	current, ok := ad.CapturedQuotaPrincipal(app.codexBrowserCapture(ctx, name))
	if !ok || !expected.Same(current) || ctx.Err() != nil {
		return unavailable
	}
	return nil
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

func runIsolatedCodexBrowserVerification(ctx context.Context, binary, path string, run codexBrowserVerification, open func(context.Context, string) error) (principal codex.OfficialQuotaPrincipal, err error) {
	root, err := os.MkdirTemp("", "kae-codex-browser-")
	if err != nil {
		return principal, err
	}
	defer func() {
		if removeErr := os.RemoveAll(root); removeErr != nil {
			err = removeErr
		}
	}()
	store := filepath.Join(root, "codex")
	if err := os.Mkdir(store, 0o700); err != nil {
		return principal, err
	}
	if err := os.WriteFile(filepath.Join(store, "config.toml"), []byte("cli_auth_credentials_store = \"file\"\n"), 0o600); err != nil {
		return principal, err
	}
	env := []string{
		"HOME=" + root, "CODEX_HOME=" + store, "PATH=" + path, "TMPDIR=" + root,
		"XDG_CONFIG_HOME=" + filepath.Join(root, "config"), "XDG_DATA_HOME=" + filepath.Join(root, "data"),
		"XDG_STATE_HOME=" + filepath.Join(root, "state"), "XDG_CACHE_HOME=" + filepath.Join(root, "cache"),
		"XDG_RUNTIME_DIR=" + filepath.Join(root, "runtime"),
	}
	for _, folder := range []string{"config", "data", "state", "cache", "runtime"} {
		if err := os.Mkdir(filepath.Join(root, folder), 0o700); err != nil {
			return principal, err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Minute)
	defer cancel()
	return run(ctx, binary, root, env, open)
}
