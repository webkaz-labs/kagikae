package cmd

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/config"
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

func (app *App) reloginCodexRunAccount() (string, error) {
	homeVar := isolationEnvVar(constants.ToolCodex)
	home := app.Env.Getenv(homeVar)
	if home == "" {
		return "", nil
	}

	configuredRoot := app.Paths.GlobalIsolatedHomeDir(constants.ToolCodex, "")
	dataRoot, rootErr := filepath.EvalSymlinks(app.Paths.DataDir)
	relativeRoot, relErr := filepath.Rel(app.Paths.DataDir, configuredRoot)
	canonicalRoot := ""
	if rootErr == nil && relErr == nil {
		canonicalRoot = filepath.Join(dataRoot, relativeRoot)
	}
	absolute, _ := filepath.Abs(home)
	resolved, _ := filepath.EvalSymlinks(home)
	if resolved != "" {
		resolved, _ = filepath.Abs(resolved)
	}
	managed := false
	for _, candidate := range []string{home, absolute, resolved} {
		if codexRunHomeCandidate(configuredRoot, candidate) || codexRunHomeCandidate(canonicalRoot, candidate) {
			managed = true
			break
		}
	}
	if !managed {
		return "", nil
	}

	name, codexLabel := strings.CutPrefix(app.Env.Getenv(constants.EnvKaeAccount), constants.ToolCodex+"/")
	if !codexLabel || !config.ValidFileName(name) || canonicalRoot == "" || !filepath.IsAbs(home) {
		return "", errCodexReloginRunContext()
	}
	configured := app.codexSharedRunHome(name)
	if home != filepath.Join(canonicalRoot, name, filepath.Base(configured)) {
		return "", errCodexReloginRunContext()
	}
	if home != configured {
		// The launcher resolves the data root. Give downstream real-home lookup
		// the configured spelling so it recognizes the path as managed.
		getenv := app.Env.Getenv
		app.Env.Getenv = func(key string) string {
			if key == homeVar {
				return configured
			}
			return getenv(key)
		}
	}
	return name, nil
}

func codexRunHomeCandidate(root, home string) bool {
	if root == "" {
		return false
	}
	sep := string(filepath.Separator)
	relative, ok := strings.CutPrefix(strings.ToLower(home), strings.ToLower(root)+sep)
	if !ok {
		return false
	}
	_, tail, found := strings.Cut(relative, sep)
	store, _, _ := strings.Cut(tail, sep)
	return found && store == ".shared-run"
}

func errCodexReloginRunContext() error {
	return errf(constants.ExitUnsafeRefused, "cannot verify the Codex shared-config launch context").
		withReason(constants.ReloginReasonUnavailable)
}

func runManagedCodexRelogin(ctx context.Context, app *App, opts commonOpts, name string) int {
	enroll := app.allowsAutomaticChromeEnrollment(opts)
	report, err := app.reloginManagedCodexStaging(ctx, name, app.codexBrowserStager(codex.VerifyBrowserLogin, enroll))
	if !opts.Yes && ctx.Err() == nil && app.defaultCodexReloginUsesDeviceCode(name, err) {
		return runDeviceCodeCodexRelogin(ctx, app, opts, name, err)
	}
	return finishManagedCodexRelogin(opts, report, err)
}

func (app *App) defaultCodexReloginUsesDeviceCode(name string, err error) bool {
	var failure *cmdError
	if !errors.As(err, &failure) {
		return false
	}
	if app.Env.GOOS == "darwin" && failure.reason == constants.ReloginReasonBrowserProfileUnavailable {
		profile := app.reloginChromeProfile(constants.ToolCodex, name)
		return profile == nil || profile.DirectoryStatus == constants.ReloginChromeDirectoryMissing
	}
	return app.Env.GOOS == "linux" && failure.reason == constants.ReloginReasonDeviceCodeRequired
}

func finishManagedCodexRelogin(opts commonOpts, report managedCodexReloginReport, err error) int {
	if err != nil {
		if report.Method == constants.ReloginMethodAppServerReauth {
			return finishWithPreservation(opts, err, report.PreservationID)
		}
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
	if report.Method == constants.ReloginMethodAppServerReauth {
		reportf("Reauthenticated the running Codex server for codex/%s.", report.Account)
	} else {
		reportf("Refreshed the Codex shared-config login for codex/%s.", report.Account)
	}
	if report.PreservationID != "" {
		reportf("Restore the previous shared-config login with: kae preservation restore %s", report.PreservationID)
	}
}

func (app *App) reloginManagedCodex(ctx context.Context, name string, run codexBrowserVerification) (managedCodexReloginReport, error) {
	return app.reloginManagedCodexStaging(ctx, name, app.codexBrowserStager(run, false))
}

func (app *App) reloginManagedCodexStaging(ctx context.Context, name string, stage codexBrowserStaging) (managedCodexReloginReport, error) {
	var report managedCodexReloginReport
	if err := app.requireManagedCodexReloginTarget(ctx, name); err != nil {
		return report, err
	}

	browserAvailable := app.Env.GOOS == "darwin"
	pendingLock, err := app.acquirePreparedCodexLock(name)
	if err != nil {
		return report, err
	}
	defer pendingLock.Close()
	var store preparedCodexStore
	if browserAvailable {
		store, err = app.preparedCodexStore(name)
		if err != nil {
			return report, err
		}
	}

	leases, err := app.acquireCodexSharedCredentialLocks(name)
	if err != nil {
		if exitOf(err) != constants.ExitLockBusy || !app.hasRunningCodexReference(name) {
			return report, err
		}
		if !browserAvailable {
			return app.refreshRunningManagedCodex(ctx, name)
		}
		report, err := app.prepareCodexLogin(ctx, store, name, stage, true)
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
	for _, lease := range leases {
		defer lease.Close()
	}
	if codexQuotaResidentWriter(codex.Codex{}, app.codexSharedRunHome(name)) {
		return report, errf(constants.ExitLockBusy, "Close the Codex daemon for this shared-config store and retry.").
			withReason(constants.ReloginReasonUnavailable)
	}
	if browserAvailable {
		pending, pendingErr := store.read(ctx)
		if !preparedCodexUnavailable(pendingErr) {
			report, err = app.applyPreparedCodexCredential(ctx, store, name, nil, pending, pendingErr)
			if !preparedCodexUnavailable(err) {
				return report, err
			}
		}
	}

	report, err = app.refreshIdleManagedCodex(ctx, name, append(leases, pendingLock), nil, nil, nil)
	if !errors.Is(err, errManagedCodexBrowserNeeded) || ctx.Err() != nil {
		return report, err
	}
	if !browserAvailable {
		return report, errf(constants.ExitAuthMissing, "The Codex shared-config store requires sign-in. Run kae relogin codex %s from an interactive terminal.", name).
			withReason(constants.ReloginReasonDeviceCodeRequired)
	}
	return app.applyPreparedCodexLogin(ctx, store, name, stage)
}

func (app *App) requireManagedCodexReloginTarget(ctx context.Context, name string) error {
	if err := app.requireConfig(); err != nil {
		return err
	}
	target, err := app.reloginCodexSharedTarget(ctx, name)
	if err != nil {
		return errf(constants.ExitUnsafeRefused, "cannot verify the shared-config store for codex/%s", name).
			withReason(constants.ReloginReasonUnavailable)
	}
	if target.scope == "" {
		return errf(constants.ExitNotFound, "no shared-config store for codex/%s. For the current global or bound login, run kae relogin codex", name).
			withReason(constants.ReloginReasonUnavailable)
	}
	return nil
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
