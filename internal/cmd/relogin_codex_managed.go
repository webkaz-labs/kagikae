package cmd

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

type managedCodexReloginReport struct {
	SchemaVersion  int    `json:"schema_version"`
	Tool           string `json:"tool"`
	Account        string `json:"account"`
	Scope          string `json:"scope"`
	PreservationID string `json:"preservation_id,omitempty"`
	Method         string `json:"method,omitempty"`
	Status         string `json:"status,omitempty"`
}

func runManagedCodexRelogin(ctx context.Context, app *App, opts commonOpts, name string) int {
	report, err := app.reloginManagedCodex(ctx, name, codex.VerifyBrowserLogin)
	if err != nil {
		return finish(opts, err)
	}
	if opts.Format == formatJSON {
		return encodeJSON(report)
	}
	printManagedCodexRelogin(report)
	return constants.ExitOK
}

func sharedCodexReloginReport(name string) managedCodexReloginReport {
	return managedCodexReloginReport{
		SchemaVersion: constants.SchemaVersion, Tool: constants.ToolCodex,
		Account: name, Scope: constants.ReloginScopeSharedRun,
	}
}

func printManagedCodexRelogin(report managedCodexReloginReport) {
	if report.Status == constants.ReloginStatusPrepared {
		reportf("Browser approval saved for codex/%s. Close its Codex clients and run kae relogin codex %s to apply it.", report.Account, report.Account)
		return
	}
	reportf("Refreshed the Codex shared-config login for codex/%s.", report.Account)
	if report.PreservationID != "" {
		reportf("Restore the previous shared-config login with: kae preservation restore %s", report.PreservationID)
	}
}

func (app *App) reloginManagedCodex(ctx context.Context, name string, run codexBrowserVerification) (managedCodexReloginReport, error) {
	var report managedCodexReloginReport
	if err := app.requireConfig(); err != nil {
		return report, err
	}
	target, err := app.reloginCodexSharedTarget(ctx, name)
	if err != nil {
		return report, errf(constants.ExitUnsafeRefused, "cannot verify the shared-config store for codex/%s", name).
			withReason(constants.ReloginReasonUnavailable)
	}
	if target.scope == "" {
		return report, errf(constants.ExitNotFound, "no shared-config store for codex/%s. For the current global or bound login, run kae relogin codex", name).
			withReason(constants.ReloginReasonUnavailable)
	}

	browserAvailable := app.Env.GOOS == "darwin"
	var store preparedCodexStore
	if browserAvailable {
		prepared, pendingLock, err := app.lockPreparedCodexStore(name)
		if err != nil {
			return report, err
		}
		defer pendingLock.Release()
		store = prepared
	}

	release, err := app.acquireCodexSharedCredentialLease(name)
	if err != nil {
		if exitOf(err) != constants.ExitLockBusy || !app.hasRunningCodexReference(name) {
			return report, err
		}
		if !browserAvailable {
			return app.refreshRunningManagedCodex(ctx, name)
		}
		report, err := app.prepareCodexLogin(ctx, store, name, run, true)
		if err != nil || report.Status != constants.ReloginStatusPrepared {
			return report, err
		}
		release, err := app.acquireCodexSharedCredentialLease(name)
		if exitOf(err) == constants.ExitLockBusy {
			return report, nil
		}
		if err != nil {
			return report, err
		}
		defer release()
		return app.applyPreparedCodexLogin(ctx, store, name, nil)
	}
	defer release()
	if !browserAvailable {
		return report, errf(constants.ExitUnsupported, "browser login verification requires macOS")
	}
	return app.applyPreparedCodexLogin(ctx, store, name, run)
}

func (app *App) hasRunningCodexReference(name string) bool {
	_, err := os.Lstat(filepath.Join(app.codexSharedRunHome(name), codexTUIReference))
	return err == nil
}

func (app *App) reloginManagedCodexUnderLease(ctx context.Context, name, binary string, run codexBrowserVerification) (managedCodexReloginReport, error) {
	return app.applyManagedCodexLogin(ctx, name, func(preservationObservation, []byte) (managedBrowserCredential, error) {
		payload, err := app.stageCodexBrowserRelogin(ctx, name, binary, run)
		return managedBrowserCredential{payload: payload}, err
	})
}

type managedBrowserCredential struct {
	payload   []byte
	expiresAt time.Time
}

func (app *App) applyManagedCodexLogin(ctx context.Context, name string, stage func(preservationObservation, []byte) (managedBrowserCredential, error)) (managedCodexReloginReport, error) {
	var report managedCodexReloginReport
	origin, spec, err := app.codexSharedPreservationOrigin(ctx, name)
	if err != nil {
		return report, err
	}
	observed, err := readPreservationObservation(ctx, origin, spec)
	if err != nil {
		return report, app.unpreservableCredential(spec)
	}
	registered := app.sharedCodexCapture(ctx, name)
	ad := codex.Codex{}
	expected, ok := ad.CapturedQuotaPrincipal(registered)
	if !ok {
		return report, errf(constants.ExitUnsafeRefused, "could not verify the saved Codex credential").
			withReason(constants.ReloginReasonOwnershipUnverified)
	}
	if observed.live.Present {
		previous, ok := ad.CapturedQuotaPrincipal(observed.live.Data)
		if !ok || !expected.Same(previous) {
			return report, errf(constants.ExitUnsafeRefused, "cannot confirm the existing shared-config credential belongs to the registered Codex account").
				withReason(constants.ReloginReasonOwnershipUnverified)
		}
	}

	staged, err := stage(observed, registered)
	if err != nil {
		return report, err
	}
	locks, err := app.acquireLocks([]string{constants.ToolCodex})
	if err != nil {
		return report, err
	}
	defer releaseLocks(locks)
	changed := errf(constants.ExitUnsafeRefused, "the Codex shared-config store or saved login changed during approval; no credential was applied").
		withReason(constants.ReloginReasonUnavailable)
	if ctx.Err() != nil || !ad.BrowserCredentialMatches(staged.payload, expected, app.Now()) ||
		!bytes.Equal(registered, app.sharedCodexCapture(ctx, name)) ||
		app.recheckPreservationObservation(ctx, observed) != nil {
		return report, changed
	}
	if observed.live.Present {
		backend, err := app.secretBackend()
		if err != nil {
			return report, err
		}
		saved, err := app.preservationStore(backend).Save(ctx, observed.origin, observed.live.Data, "")
		if err != nil {
			return report, preservationError(err)
		}
		report.PreservationID = saved.Record.ID
	}
	if ctx.Err() != nil || app.recheckPreservationObservation(ctx, observed) != nil {
		return report, changed
	}
	if err := writeManagedCodexCredential(ctx, observed.source, staged.payload, func() error {
		if err := app.recheckPreservationObservation(ctx, observed); err != nil {
			return err
		}
		if !staged.expiresAt.IsZero() && !app.Now().Before(staged.expiresAt) {
			return preparedCodexChanged()
		}
		return nil
	}); err != nil {
		var commandErr *cmdError
		if errors.As(err, &commandErr) {
			return report, commandErr
		}
		if errors.Is(err, errPreservationCredentialChanged) || errors.Is(err, errPreservationMappingChanged) {
			return report, changed
		}
		return report, errf(constants.ExitSecretStore, "could not confirm the Codex shared-config credential update; preserved copies remain available")
	}
	result := sharedCodexReloginReport(name)
	result.PreservationID = report.PreservationID
	return result, nil
}
