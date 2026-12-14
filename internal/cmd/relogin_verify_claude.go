package cmd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

type claudeBrowserVerification func(context.Context, string, adapter.Env, func(context.Context, string) error) (claude.BrowserLoginIdentity, error)

func runClaudeBrowserVerification(ctx context.Context, app *App, opts commonOpts, name string) int {
	if err := app.requireConfig(); err != nil {
		return finish(opts, err)
	}
	lease, err := app.acquireNamedLock(claudeBrowserLoginLock, claudeBrowserLoginBusy)
	if err != nil {
		return finish(opts, err)
	}
	defer lease.Release()
	ctx = browserHandoffContext(ctx, opts.Format)
	profile := app.reloginChromeProfile(constants.ToolClaude, name)
	status, err := app.verifyClaudeBrowserRelogin(ctx, name, profile, claude.VerifyBrowserLogin, true, nil, nil, nil)
	if errors.Is(err, headlessReloginHandoff{}) {
		switch {
		case ctx.Err() != nil:
			err = claudeBrowserVerificationFailure()
		case !app.reloginProfileStillSelected(profile):
			err = reloginChromeProfileUnavailable(constants.ToolClaude, name, profile)
		default:
			status, err = app.verifyClaudeBrowserRelogin(ctx, name, profile, claude.VerifyBrowserLogin, false, nil, nil, nil)
		}
	}
	if err != nil {
		return finish(opts, err)
	}
	if opts.Format == formatJSON {
		return encodeJSON(reloginVerificationReport{
			SchemaVersion: constants.SchemaVersion, Tool: constants.ToolClaude,
			Account: name, Status: status,
		})
	}
	if status == constants.ReloginStatusVerified {
		reportf("The browser login matched the user and workspace for claude/%s. The temporary login was discarded.", name)
		return constants.ExitOK
	}
	reportf("The browser login email matched claude/%s. The temporary login was discarded.", name)
	return constants.ExitOK
}

func (app *App) verifyClaudeBrowserRelogin(ctx context.Context, name string, profile *reloginChromeProfile, run claudeBrowserVerification, headless bool, onHandoff func(), scheduled *scheduledBrowserRelogin, reviewed func(context.Context) bool) (string, error) {
	if err := app.requireConfig(); err != nil {
		return "", err
	}
	if app.Env.GOOS != "darwin" {
		return "", errf(constants.ExitUnsupported, "browser login verification requires macOS")
	}
	if profile == nil || profile.DirectoryStatus != constants.ReloginChromeDirectoryPresent {
		return "", reloginChromeProfileUnavailable(constants.ToolClaude, name, profile)
	}
	unavailable := errf(constants.ExitUnsafeRefused, "could not verify the saved Claude account email").
		withReason(constants.ReloginReasonOwnershipUnverified)
	saved, valid := app.claudeBrowserCapture(ctx, name)
	if !valid {
		return "", unavailable
	}
	binary, err := app.claudeBrowserExecutable(ctx)
	if err != nil {
		return "", errf(constants.ExitUnsupported, "could not find the Claude executable")
	}

	expected := app.claudeSnapshotIdentityDigest(ctx, saved)
	var browserErr error
	opened := false
	if reviewed != nil && !reviewed(ctx) || scheduled != nil && !scheduled.authorize(ctx) {
		return "", errReviewedChromeProfileChanged()
	}
	if onHandoff == nil && browserHandoffText(ctx) {
		onHandoff = func() { infof("Approve the Claude login in the selected Chrome profile.") }
	}
	approval := &chromeApprovalWait{ctx: ctx}
	ctx = adapter.WithBrowserLoginWaitFinished(ctx, approval.finish)
	identity, err := run(ctx, binary, app.Env, func(ctx context.Context, url string) error {
		opened = true
		if scheduled != nil {
			browserErr = app.openScheduledReloginChrome(ctx, profile, url, scheduled)
		} else {
			browserErr = app.openReloginChrome(ctx, profile, url, headless, reviewed, approval.opened(onHandoff))
		}
		return browserErr
	})
	// The official login returned; its result is handled from here.
	approval.finish()
	if errors.Is(err, claude.ErrBrowserLoginVersion) {
		return "", errf(constants.ExitUnsupported, "%v", l10n.Of(err)).
			withReason(constants.ReloginReasonBrowserVersionUnsupported)
	}
	if errors.Is(err, claude.ErrBrowserLoginCleanup) {
		return "", errf(constants.ExitUnsafeRefused, "could not remove the temporary Claude browser store").
			withReason(constants.ReloginReasonBrowserCleanupFailed)
	}
	if exitOf(err) == constants.ExitUnsafeRefused {
		return "", err
	}
	if err != nil && browserErr != nil && (errors.Is(browserErr, headlessReloginHandoff{}) || errors.Is(browserErr, errScheduledBrowserApproval) || errors.Is(browserErr, errReloginWatchPending) || exitOf(browserErr) == constants.ExitUnsafeRefused) {
		return "", browserErr
	}
	if err != nil || identity.Email == "" || ctx.Err() != nil {
		return "", claudeBrowserVerificationFailure()
	}
	if opened && !app.reloginProfileStillSelected(profile) {
		return "", reloginChromeProfileUnavailable(constants.ToolClaude, name, profile)
	}
	if !strings.EqualFold(saved.Identity, identity.Email) {
		return "", errf(constants.ExitUnsafeRefused, "the browser login email belongs to a different Claude account").
			withReason(constants.ReloginReasonOwnershipMismatch)
	}
	current, valid := app.claudeBrowserCapture(ctx, name)
	if !valid || !saved.CapturedAt.Equal(current.CapturedAt) || saved.Identity != current.Identity {
		return "", unavailable
	}
	if identity.WorkspaceDigest != "" && expected == identity.WorkspaceDigest {
		// A match with a fresh, nonempty organization also establishes that
		// the captured digest included that organization.
		if app.claudeSnapshotIdentityDigest(ctx, current) != expected || ctx.Err() != nil {
			return "", unavailable
		}
		return constants.ReloginStatusVerified, nil
	}
	return constants.ReloginStatusEmailMatched, nil
}

func claudeBrowserVerificationFailure() *cmdError {
	return errf(constants.ExitUnsafeRefused, "could not complete the isolated Claude browser verification").
		withReason(constants.ReloginReasonBrowserVerificationFailed)
}

func (app *App) claudeBrowserCapture(ctx context.Context, name string) (account.Account, bool) {
	capture, err := app.readAccountMetadata(ctx, constants.ToolClaude, name)
	local, domain, hasAt := strings.Cut(capture.Identity, "@")
	validEmail := hasAt && local != "" && domain != "" && !strings.ContainsAny(capture.Identity, "\r\n \t")
	return capture, err == nil && capture.Tool == constants.ToolClaude && capture.Name == name &&
		!capture.CapturedAt.IsZero() && validEmail
}

func (app *App) claudeBrowserPath() (string, error) {
	binary, err := app.Env.LookPath((claude.Claude{}).Binary())
	if err != nil || !filepath.IsAbs(binary) {
		return "", os.ErrNotExist
	}
	return binary, nil
}

func (app *App) claudeBrowserExecutable(ctx context.Context) (string, error) {
	binary, err := app.claudeBrowserPath()
	if err != nil {
		return "", err
	}
	return app.resolveClaudeMiseBinary(ctx, binary)
}

// resolveClaudeMiseBinary is resolveMiseBinary for claude.
func (app *App) resolveClaudeMiseBinary(ctx context.Context, binary string) (string, error) {
	return app.resolveMiseBinary(ctx, binary, (claude.Claude{}).Binary())
}

// resolveMiseBinary returns the executable that tool, found at binary, runs:
// binary itself, or for a mise shim the tool mise resolves in the caller's
// environment. A shim mise cannot resolve is an error; without mise on PATH the
// shim is returned as it is.
func (app *App) resolveMiseBinary(ctx context.Context, binary, tool string) (string, error) {
	if filepath.Base(filepath.Dir(binary)) != "shims" {
		return binary, nil
	}
	mise, err := app.Env.LookPath("mise")
	if err != nil || !filepath.IsAbs(mise) {
		return binary, nil
	}
	return resolveMiseShim(ctx, binary, mise, tool)
}

func resolveClaudeMiseShim(ctx context.Context, binary, mise string) (string, error) {
	return resolveMiseShim(ctx, binary, mise, (claude.Claude{}).Binary())
}

// resolveMiseShim returns the executable mise resolves for tool, whose shim is
// binary, in the caller's environment.
func resolveMiseShim(ctx context.Context, binary, mise, tool string) (string, error) {
	shim, err := os.Stat(binary)
	if err != nil {
		return "", err
	}
	miseInfo, err := os.Stat(mise)
	if err != nil || !os.SameFile(shim, miseInfo) {
		return binary, nil
	}
	// Resolve in the caller's environment before creating the disposable
	// HOME, where a mise shim cannot find the installed tool.
	lookupCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	output, code := runner.QueryBounded(lookupCtx, callerDir(), mise, "which", tool)
	resolved := strings.TrimSpace(output)
	if code != 0 || !filepath.IsAbs(resolved) || strings.ContainsAny(resolved, "\r\n") {
		return "", os.ErrNotExist
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 || os.SameFile(shim, info) {
		return "", os.ErrNotExist
	}
	return resolved, nil
}
