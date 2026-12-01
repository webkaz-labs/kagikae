package cmd

import (
	"bytes"
	"context"
	"errors"

	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

type managedCodexBrowserPeer struct {
	socket, generation string
}

func (app *App) tryApplyRunningCodexBrowserLogin(ctx context.Context, name string, peer managedCodexBrowserPeer, observed preservationObservation, capture, staged []byte, expected codex.OfficialQuotaPrincipal) (managedCodexReloginReport, bool, error) {
	report := sharedCodexReloginReport(name)
	report.Method = constants.ReloginMethodAppServerReauth
	unconfirmed := errf(constants.ExitAuthMissing, "Could not confirm browser reauthentication on the running Codex server. Check the managed login before retrying.").
		withReason(constants.ReloginReasonManagedReauthUnconfirmed)
	ctx, cancel := context.WithTimeout(ctx, managedCodexRefreshTimeout)
	defer cancel()

	ad := codex.Codex{}
	home := app.codexSharedRunHome(name)
	route, err := app.codexQuotaRouteForHome(ctx, ad, home, name)
	if err != nil {
		if !app.hasRunningCodexReference(name) {
			return report, false, nil
		}
		return report, true, unconfirmed
	}
	defer route.client.Release()
	if route.socket != peer.socket || route.generation != peer.generation ||
		route.mode != constants.RunConnectionTerminalLocal {
		return report, true, unconfirmed
	}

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
	independent := func(payload []byte) bool {
		return ad.CompareManagedLoginGrants(payload, capture) == codex.ManagedLoginGrantIndependent &&
			app.managedLoginGrantRelationToGlobal(ctx, ad, payload) == codex.ManagedLoginGrantIndependent
	}
	before := observed.live.Data
	replacement, ok := ad.ManagedBrowserReplacement(before, staged, expected, app.Now())
	if !ok || !codexSharedAuthAllowed(replacement) || !independent(before) || !independent(replacement) {
		return report, true, unconfirmed
	}
	current := func() bool {
		return mappingCurrent() && independent(before) && independent(replacement) && observed.source.current(ctx) &&
			ad.BrowserCredentialMatches(replacement, expected, app.Now())
	}
	if !current() {
		return report, true, unconfirmed
	}

	commitCalled := false
	var commitErr error
	commit := func() error {
		if commitCalled {
			return unconfirmed
		}
		commitCalled = true
		commitErr = app.commitRunningCodexBrowserLogin(ctx, observed, replacement, current, &report)
		return commitErr
	}
	err = codex.ApplyRunningManagedCodexBrowserLogin(ctx, app.codexQuotaDialer(route.generation), route.socket, before, replacement, commit)
	if !commitCalled && errors.Is(err, codex.ErrManagedCodexBrowserApplyUnsupported) {
		return report, false, nil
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

func (app *App) commitRunningCodexBrowserLogin(ctx context.Context, observed preservationObservation, replacement []byte, current func() bool, report *managedCodexReloginReport) error {
	locks, err := app.acquireLocks([]string{constants.ToolCodex})
	if err != nil {
		return err
	}
	defer releaseLocks(locks)

	checkCurrent := func() error {
		if !current() {
			return errf(constants.ExitUnsafeRefused, "the Codex shared-config store or saved login changed during approval; no credential was applied").
				withReason(constants.ReloginReasonUnavailable)
		}
		return nil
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
	if err := writeManagedCodexCredential(ctx, observed.source, replacement, checkCurrent); err != nil {
		var commandErr *cmdError
		if errors.As(err, &commandErr) {
			return commandErr
		}
		return errf(constants.ExitSecretStore, "could not confirm the Codex shared-config credential update; preserved copies remain available")
	}
	return nil
}
