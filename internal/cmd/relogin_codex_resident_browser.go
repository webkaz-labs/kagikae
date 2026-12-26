package cmd

import (
	"bytes"
	"context"
	"errors"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

type managedCodexBrowserPeer struct {
	socket, generation string
}

func (app *App) tryApplyRunningCodexBrowserLogin(ctx context.Context, name string, peer managedCodexBrowserPeer, observed preservationObservation, capture []byte, staged managedBrowserCredential, expected codex.OfficialQuotaPrincipal) (managedCodexReloginReport, bool, error) {
	report := sharedCodexReloginReport(name)
	report.Method = constants.ReloginMethodAppServerReauth
	ctx, cancel := context.WithTimeout(ctx, managedCodexRefreshTimeout)
	defer cancel()

	ad := codex.Codex{}
	home := app.codexSharedRunHome(name)
	route, err := app.codexQuotaRouteForHome(ctx, ad, home, name)
	if err != nil {
		if !app.hasRunningCodexReference(name) {
			return report, false, nil
		}
		return report, true, runningCodexBrowserLoginUnconfirmed()
	}
	defer route.client.Release()
	if err := app.recheckCodexRunSelection(ctx, name); err != nil {
		return report, true, err
	}
	if route.socket != peer.socket || route.generation != peer.generation ||
		route.mode != constants.RunConnectionTerminalLocal {
		return report, true, runningCodexBrowserLoginUnconfirmed()
	}
	return app.applyRunningCodexBrowserLogin(ctx, name, route, observed, capture, expected, staged, nil)
}

func (app *App) applyRunningPreparedCodexLogin(ctx context.Context, store preparedCodexStore, name string, busy error) (report managedCodexReloginReport, err error) {
	report = sharedCodexReloginReport(name)
	leases, err := app.acquireIsolationLifecycleReaders([]string{constants.ToolCodex})
	if err != nil {
		return report, err
	}
	defer releaseLocks(leases)
	ctx, cancel := context.WithTimeout(ctx, managedCodexRefreshTimeout)
	defer cancel()
	consumeAttempted := false
	defer func() {
		if err != nil && !consumeAttempted && ctx.Err() != nil && !preparedCodexUnavailable(err) {
			err = preparedCodexApplyCancelled()
		}
	}()

	ad := codex.Codex{}
	route, err := app.codexQuotaRouteForHome(ctx, ad, app.codexSharedRunHome(name), name)
	if err != nil {
		return report, busy
	}
	defer route.client.Release()
	if route.mode != constants.RunConnectionTerminalLocal {
		return report, busy
	}

	pending, err := store.read(ctx)
	if err != nil {
		return report, err
	}
	origin, spec, err := app.codexSharedStoreOrigin(ctx, name)
	if err != nil {
		return report, err
	}
	observed, err := readPreservationObservation(ctx, app.Env.Keychain(), origin, spec)
	if err != nil {
		return report, app.unpreservableCredential(spec)
	}
	capture := app.sharedCodexCapture(ctx, name)
	expected, ok := ad.CapturedQuotaPrincipal(capture)
	if !ok {
		return report, errf(constants.ExitUnsafeRefused, "could not verify the saved Codex credential").
			withReason(constants.ReloginReasonOwnershipUnverified)
	}
	if !app.preparedCodexProfileCurrent(ctx, name, pending) {
		return report, errReviewedChromeProfileChanged()
	}
	if !pending.matches(observed, capture, app.Now()) || !ad.BrowserCredentialMatches(pending.Credential, expected, app.Now()) {
		return report, preparedCodexChanged()
	}
	if !observed.live.Present {
		return report, busy
	}
	prior, ok := ad.CapturedQuotaPrincipal(observed.live.Data)
	if !ok || !expected.Same(prior) {
		return report, errf(constants.ExitUnsafeRefused, "cannot confirm the existing shared-config credential belongs to the registered Codex account").
			withReason(constants.ReloginReasonOwnershipUnverified)
	}
	if ad.CompareManagedLoginGrants(observed.live.Data, capture) != codex.ManagedLoginGrantIndependent ||
		ad.CompareManagedLoginGrants(observed.live.Data, pending.Credential) == codex.ManagedLoginGrantShared ||
		app.managedLoginGrantRelationToGlobal(ctx, ad, name, observed.live.Data) == codex.ManagedLoginGrantShared {
		return report, busy
	}
	consume := func(ctx context.Context) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		consumeAttempted = true
		return store.consume(ctx, pending)
	}
	result, attempted, err := app.applyRunningCodexBrowserLogin(ctx, name, route, observed, capture, expected,
		managedBrowserCredential{payload: pending.Credential, expiresAt: pending.ExpiresAt, authorize: func(ctx context.Context) bool {
			return (store.current == nil || store.current(ctx)) && app.preparedCodexProfileCurrent(ctx, name, pending)
		}}, consume)
	if !attempted {
		if result.UnverifiedCodexVersion != "" {
			return report, errUnverifiedCodexVersion(name, result.UnverifiedCodexVersion, pending.ExpiresAt)
		}
		return report, busy
	}
	return result, err
}

// errUnverifiedCodexVersion refuses to apply a saved approval while a Codex of
// another release than kae verified is open. The approval stays saved.
func errUnverifiedCodexVersion(name, version string, expiresAt time.Time) error {
	err := errf(constants.ExitLockBusy, "kae has not verified applying a login to a running Codex %s. The approval for codex/%s stays saved until %s. Close its Codex clients before then and run kae relogin codex %s --browser-login apply",
		version, name, expiresAt.Local().Format(time.Kitchen), name)
	err.unverifiedCodexVersion = version
	return err
}

func runningCodexBrowserLoginUnconfirmed() error {
	return errf(constants.ExitAuthMissing, "Could not confirm browser reauthentication on the running Codex server. Check the managed login before retrying.").
		withReason(constants.ReloginReasonManagedReauthUnconfirmed)
}

func (app *App) applyRunningCodexBrowserLogin(ctx context.Context, name string, route codexQuotaRoute, observed preservationObservation, capture []byte, expected codex.OfficialQuotaPrincipal, approval managedBrowserCredential, consume func(context.Context) error) (managedCodexReloginReport, bool, error) {
	report := sharedCodexReloginReport(name)
	report.Method = constants.ReloginMethodAppServerReauth
	unconfirmed := runningCodexBrowserLoginUnconfirmed()
	ad := codex.Codex{}
	home := app.codexSharedRunHome(name)
	mappingCurrent := func() bool {
		ref, err := readCodexTUIReference(ctx, home)
		if err != nil || ref.socket != route.socket || ref.mode != route.mode ||
			codexQuotaResidentWriter(ad, observed.origin.ConfigDir) {
			return false
		}
		origin, spec, err := app.codexSharedStoreOrigin(ctx, name)
		return err == nil && origin == observed.origin && spec.Target == route.credential &&
			bytes.Equal(capture, app.sharedCodexCapture(ctx, name)) && ctx.Err() == nil
	}
	independent := func(payloads ...[]byte) bool {
		for _, payload := range payloads {
			if ad.CompareManagedLoginGrants(payload, capture) != codex.ManagedLoginGrantIndependent {
				return false
			}
		}
		return app.managedLoginGrantRelationToGlobal(ctx, ad, name, payloads...) == codex.ManagedLoginGrantIndependent
	}
	before := observed.live.Data
	replacement, ok := ad.ManagedBrowserReplacement(before, approval.payload, expected, app.Now())
	if !ok || !codexSharedAuthAllowed(replacement) || !independent(before, replacement) {
		return report, true, unconfirmed
	}
	current := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !mappingCurrent() || !independent(before, replacement) || !observed.source.current(ctx) ||
			!ad.BrowserCredentialMatches(replacement, expected, app.Now()) {
			return unconfirmed
		}
		if approval.authorize != nil && !approval.authorize(ctx) {
			return errReviewedChromeProfileChanged()
		}
		return ctx.Err()
	}
	if err := current(); err != nil {
		return report, true, err
	}

	commitCalled := false
	var commitErr error
	commit := func() error {
		if commitCalled {
			return unconfirmed
		}
		commitCalled = true
		commitErr = app.commitRunningCodexBrowserLogin(ctx, observed, replacement, current, approval.expiresAt, consume, &report)
		return commitErr
	}
	err := codex.ApplyRunningManagedCodexBrowserLogin(ctx, app.codexAppServerDialer(route.generation), route.socket, before, replacement, commit)
	if !commitCalled {
		var version codex.ManagedBrowserApplyVersionError
		if errors.As(err, &version) {
			report.UnverifiedCodexVersion = version.Version
			return report, false, nil
		}
		if errors.Is(err, codex.ErrManagedCodexBrowserApplyUnsupported) {
			return report, false, nil
		}
	}
	if commitErr != nil {
		return report, true, commitErr
	}
	if err != nil || !commitCalled {
		return report, true, unconfirmed
	}
	var updated quotaSourceFile
	after, err := updated.readInParent(ctx, route.credential, true, &observed.source.dir)
	if err != nil || !bytes.Equal(after, replacement) || !independent(after) || !mappingCurrent() || !updated.current(ctx) {
		return report, true, unconfirmed
	}
	report.Status = constants.ReloginStatusApplied
	return report, true, nil
}

func (app *App) commitRunningCodexBrowserLogin(ctx context.Context, observed preservationObservation, replacement []byte, current func() error, expiresAt time.Time, consume func(context.Context) error, report *managedCodexReloginReport) error {
	locks, err := app.acquireLocks([]string{constants.ToolCodex})
	if err != nil {
		return err
	}
	defer releaseLocks(locks)

	checkCurrent := func() error {
		if !expiresAt.IsZero() && !app.Now().Before(expiresAt) {
			return preparedCodexChanged()
		}
		return current()
	}
	if err := checkCurrent(); err != nil {
		return err
	}
	backend, err := app.secretBackend()
	if err != nil {
		return err
	}
	saved, err := app.preservationStore(backend).Save(ctx, observed.origin, observed.live.Data, "")
	if err != nil {
		return preservationError(err)
	}
	report.PreservationID = saved.Record.ID
	authorize := func() error {
		if err := checkCurrent(); err != nil {
			return err
		}
		if consume == nil {
			return nil
		}
		// Consume the approval before the native write, so a lost
		// acknowledgement or process exit cannot permit replay.
		if err := consume(ctx); err != nil {
			return err
		}
		return checkCurrent()
	}
	if err := writeManagedCodexCredential(ctx, observed.source, replacement, authorize); err != nil {
		var commandErr *cmdError
		if errors.As(err, &commandErr) {
			return commandErr
		}
		return errf(constants.ExitSecretStore, "could not confirm the Codex shared-config credential update; preserved copies remain available")
	}
	return nil
}
