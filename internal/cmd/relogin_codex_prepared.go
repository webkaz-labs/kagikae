package cmd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	json "encoding/json/v2"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/secret"
)

const preparedCodexLoginLifetime = 30 * time.Minute

type preparedCodexIdentity struct {
	Target  string
	Device  int64
	Inode   uint64
	Present bool
	Live    [sha256.Size]byte
	Capture [sha256.Size]byte
}

type preparedCodexLogin struct {
	Identity   preparedCodexIdentity
	ExpiresAt  time.Time
	Credential []byte
}

func preparedCodexIdentityOf(observed preservationObservation, capture []byte) preparedCodexIdentity {
	return preparedCodexIdentity{
		Target: observed.spec.Target, Device: int64(observed.source.dir.Dev), Inode: observed.source.dir.Ino,
		Present: observed.live.Present, Live: sha256.Sum256(observed.live.Data), Capture: sha256.Sum256(capture),
	}
}

func runPreparedCodexRelogin(ctx context.Context, app *App, opts commonOpts, name, action string) int {
	report, err := app.preparedCodexRelogin(ctx, name, action, codex.VerifyBrowserLogin)
	if err != nil {
		return finish(opts, err)
	}
	if opts.Format == formatJSON {
		return encodeJSON(report)
	}
	switch action {
	case constants.ReloginPrepare:
		reportf("Browser approval saved for 30 minutes. Close the Codex clients and run: kae relogin codex %s --browser-login apply", name)
	case constants.ReloginDiscard:
		reportf("Discarded the prepared Codex login for codex/%s.", name)
	case constants.ReloginApply:
		printManagedCodexRelogin(report)
	}
	return constants.ExitOK
}

func (app *App) preparedCodexRelogin(ctx context.Context, name, action string, run codexBrowserVerification) (managedCodexReloginReport, error) {
	var report managedCodexReloginReport
	if err := app.requireConfig(); err != nil {
		return report, err
	}
	backend, err := app.secretBackend()
	if err != nil {
		return report, err
	}
	key, err := app.preparedCodexSecretKey(name)
	if err != nil {
		return report, err
	}
	pendingLock, err := app.acquireNamedLock("codex-prepared-login-"+name, "another prepared Codex login operation is in progress")
	if err != nil {
		return report, err
	}
	defer pendingLock.Release()

	report = managedCodexReloginReport{
		SchemaVersion: constants.SchemaVersion, Tool: constants.ToolCodex, Account: name,
		Scope: constants.ReloginScopeSharedRun,
	}
	switch action {
	case constants.ReloginPrepare:
		if err := app.prepareCodexLogin(ctx, backend, key, name, run); err != nil {
			return report, err
		}
		report.Status = constants.ReloginStatusPrepared
	case constants.ReloginDiscard:
		if err := backend.Delete(ctx, key); err != nil {
			return report, preparedCodexStoreError()
		}
		report.Status = constants.ReloginStatusDiscarded
	case constants.ReloginApply:
		release, err := app.acquireCodexSharedCredentialLease(name)
		if err != nil {
			return report, err
		}
		defer release()
		report, err = app.applyManagedCodexLogin(ctx, name, func(observed preservationObservation, capture []byte) (managedBrowserCredential, error) {
			var candidate managedBrowserCredential
			raw, found, err := backend.Get(ctx, key)
			if err != nil {
				return candidate, preparedCodexStoreError()
			}
			if !found {
				return candidate, errf(constants.ExitNotFound, "no prepared Codex login. Run relogin with --browser-login prepare first").
					withReason(constants.ReloginReasonPreparedUnavailable)
			}
			var pending preparedCodexLogin
			if json.Unmarshal(raw, &pending) != nil || !app.Now().Before(pending.ExpiresAt) ||
				pending.Identity != preparedCodexIdentityOf(observed, capture) {
				return candidate, preparedCodexChanged()
			}
			return managedBrowserCredential{pending.Credential, pending.ExpiresAt}, nil
		})
		if err != nil {
			return report, err
		}
		report.Status = constants.ReloginStatusApplied
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if err := backend.Delete(cleanup, key); err != nil {
			warnf("the Codex login was applied, but its prepared copy could not be removed")
		}
	}
	return report, nil
}

func (app *App) preparedCodexSecretKey(name string) (string, error) {
	dataRoot, err := preservationFileTarget(app.Paths.DataDir)
	if err != nil {
		return "", preparedCodexStoreError()
	}
	root := sha256.Sum256([]byte(dataRoot))
	return secret.NSPreparedLogin + "/" + hex.EncodeToString(root[:]) + "/" + name, nil
}

func (app *App) deletePreparedCodexLogin(ctx context.Context, backend secret.Backend, name string) error {
	key, err := app.preparedCodexSecretKey(name)
	if err != nil {
		return err
	}
	if err := backend.Delete(ctx, key); err != nil {
		return preparedCodexStoreError()
	}
	return nil
}

func (app *App) prepareCodexLogin(ctx context.Context, backend secret.Backend, key, name string, run codexBrowserVerification) error {
	leases, err := app.acquireIsolationLifecycleReaders([]string{constants.ToolCodex})
	if err != nil {
		return err
	}
	defer releaseLocks(leases)
	origin, spec, err := app.codexSharedStoreOrigin(ctx, name)
	if err != nil {
		return err
	}
	observed, err := readPreservationObservation(ctx, origin, spec)
	if err != nil {
		return app.unpreservableCredential(spec)
	}
	ad := codex.Codex{}
	capture := app.sharedCodexCapture(ctx, name)
	expected, ok := ad.CapturedQuotaPrincipal(capture)
	prior, _ := ad.CapturedQuotaPrincipal(observed.live.Data)
	if !ok || observed.live.Present && !prior.Same(expected) {
		return errf(constants.ExitUnsafeRefused, "could not verify the saved Codex credential").
			withReason(constants.ReloginReasonOwnershipUnverified)
	}
	credential, err := app.stageCodexBrowserRelogin(ctx, name, constants.ToolCodex, run)
	if err != nil {
		return err
	}
	current, _, err := app.codexSharedStoreOrigin(ctx, name)
	currentCapture := app.sharedCodexCapture(ctx, name)
	identity := preparedCodexIdentityOf(observed, capture)
	if err != nil || current != origin || !observed.source.current(ctx) ||
		sha256.Sum256(currentCapture) != identity.Capture ||
		!ad.BrowserCredentialMatches(credential, expected, app.Now()) || ctx.Err() != nil {
		return preparedCodexChanged()
	}
	raw, err := json.Marshal(preparedCodexLogin{identity, app.Now().Add(preparedCodexLoginLifetime), credential})
	if err != nil || backend.Set(ctx, key, raw) != nil {
		return preparedCodexStoreError()
	}
	return nil
}

func preparedCodexChanged() *cmdError {
	return errf(constants.ExitUnsafeRefused, "the prepared Codex login expired or the target changed. Run relogin with --browser-login prepare again").
		withReason(constants.ReloginReasonPreparedUnavailable)
}

func preparedCodexStoreError() *cmdError {
	return errf(constants.ExitSecretStore, "could not access the prepared Codex login in the secret store")
}
