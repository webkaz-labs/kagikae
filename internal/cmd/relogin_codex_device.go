package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/textui"
)

func runDeviceCodeCodexRelogin(ctx context.Context, app *App, opts commonOpts, name string, unavailable error) int {
	if err := app.refuseInsideCodexApp(constants.ToolCodex); err != nil {
		return finish(opts, err)
	}
	if app.Env.GOOS != "darwin" && app.Env.GOOS != "linux" {
		return finish(opts, errf(constants.ExitUnsupported, "Codex device-code login requires macOS or Linux"))
	}
	terminal, ok := textui.Open(os.Stdin, app.Env.Getenv("TERM"))
	if !ok {
		if unavailable != nil {
			return finish(opts, unavailable)
		}
		return finish(opts, errf(constants.ExitUsage, "Codex device-code login requires an interactive terminal").
			withReason(constants.ReloginReasonDeviceCodeTerminalRequired))
	}
	defer terminal.Close()

	report, err := app.reloginManagedCodexDeviceCode(ctx, name, func(ctx context.Context, binary, workdir string, env []string) (codex.OfficialQuotaPrincipal, error) {
		return codex.VerifyDeviceCodeLogin(ctx, binary, workdir, env, func(ctx context.Context, address, code string) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			_, err := fmt.Fprintln(terminal.TTY,
				l10n.Sprintf("Open %s in a browser and sign in with the ChatGPT account registered as codex/%s.", address, name)+"\n"+
					l10n.Sprintf("Enter the one-time code %s. Press Ctrl-C to cancel.", code))
			return err
		})
	})
	return finishManagedCodexRelogin(opts, report, err)
}

func (app *App) reloginManagedCodexDeviceCode(ctx context.Context, name string, run codexIsolatedVerification) (managedCodexReloginReport, error) {
	var report managedCodexReloginReport
	if err := app.requireManagedCodexReloginTarget(ctx, name); err != nil {
		return report, err
	}

	pendingLock, err := app.acquirePreparedCodexLock(ctx, name)
	if err != nil {
		return report, err
	}
	defer pendingLock.Release()
	release, err := app.acquireCodexSharedCredentialLease(name)
	if err != nil {
		if changed := app.recheckCodexRunSelection(ctx, name); changed != nil {
			return report, changed
		}
		return report, err
	}
	defer release()

	binary, err := app.resolveCodexLoginExecutable(constants.ToolCodex)
	if err != nil {
		return report, err
	}
	report, err = app.applyManagedCodexLogin(ctx, name, nil, func(_ preservationObservation, capture []byte) (managedBrowserCredential, error) {
		principal, payload, err := runIsolatedCodexLogin(ctx, binary, app.Env.Getenv("PATH"), true, run)
		if errors.Is(err, runner.ErrOwnedGroupStillRunning) {
			return managedBrowserCredential{}, errCodexBrowserCleanup()
		}
		ad := codex.Codex{}
		if err != nil || ctx.Err() != nil || !ad.BrowserCredentialMatches(payload, principal, app.Now()) {
			return managedBrowserCredential{}, errf(constants.ExitUnsafeRefused, "could not complete the isolated Codex device-code verification").
				withReason(constants.ReloginReasonDeviceCodeVerificationFailed)
		}
		expected, _ := ad.CapturedQuotaPrincipal(capture)
		if !expected.Same(principal) {
			return managedBrowserCredential{}, errf(constants.ExitUnsafeRefused, "the device-code login belongs to a different Codex user or workspace").
				withReason(constants.ReloginReasonOwnershipMismatch)
		}
		return managedBrowserCredential{payload: payload}, nil
	})
	if err == nil {
		report.Method = constants.ReloginMethodDeviceCode
	}
	return report, err
}
