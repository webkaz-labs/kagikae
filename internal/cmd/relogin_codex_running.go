package cmd

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

func (app *App) refreshRunningManagedCodex(ctx context.Context, name string) (managedCodexReloginReport, error) {
	var report managedCodexReloginReport
	locks, err := app.acquireLocks([]string{constants.ToolCodex})
	if err != nil {
		return report, err
	}
	defer releaseLocks(locks)

	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	ad := codex.Codex{}
	home := app.codexSharedRunHome(name)
	route, err := app.codexQuotaRouteForHome(ctx, ad, home, name)
	if err == nil {
		defer route.client.Release()
	}
	if err != nil || route.mode != constants.RunConnectionTerminalLocal {
		return report, errf(constants.ExitLockBusy, "Could not verify the running Codex server. Close its clients and retry.").
			withReason(constants.ReloginReasonUnavailable)
	}

	mappingCurrent := func() bool {
		ref, err := readCodexTUIReference(ctx, home)
		if err != nil || ref.socket != route.socket || ref.mode != route.mode {
			return false
		}
		spec, err := app.codexSharedCredentialSpec(ctx, name)
		return err == nil && spec.Target == route.credential && ctx.Err() == nil
	}

	capture := app.sharedCodexCapture(ctx, name)
	expected, ok := ad.CapturedQuotaPrincipal(capture)
	var original quotaSourceFile
	before, readErr := original.read(ctx, route.credential, true)
	principal, coherent := ad.CapturedQuotaPrincipal(before)
	if readErr != nil || !ok || !coherent || !expected.Same(principal) ||
		!ad.SeparateManagedLoginGrant(before, capture) || !mappingCurrent() ||
		!app.managedLoginSeparateFromGlobal(ctx, ad, before) || !original.current(ctx) {
		return report, errf(constants.ExitUnsafeRefused, "Could not verify an independent login for the running Codex server. Close its clients and retry.").
			withReason(constants.ReloginReasonOwnershipUnverified)
	}

	authorized := func(resident codex.OfficialQuotaPrincipal) bool {
		return resident.Same(expected) && mappingCurrent() && original.current(ctx) &&
			app.managedLoginSeparateFromGlobal(ctx, ad, before) &&
			bytes.Equal(capture, app.sharedCodexCapture(ctx, name)) && original.current(ctx)
	}
	unconfirmed := errf(constants.ExitAuthMissing, "Could not confirm an authentication refresh on the running Codex server. If sign-in is required, close its clients and retry.").
		withReason(constants.ReloginReasonManagedRefreshUnconfirmed)
	if err := codex.RefreshManagedCodexLogin(ctx, app.codexQuotaDialer(route.generation), route.socket, before, authorized); err != nil {
		return report, unconfirmed
	}
	var updated quotaSourceFile
	after, err := updated.readInParent(ctx, route.credential, true, &original.dir)
	if err != nil || !ad.ManagedLoginRefreshed(before, after, expected, app.Now()) ||
		!ad.SeparateManagedLoginGrant(after, capture) || !app.managedLoginSeparateFromGlobal(ctx, ad, after) ||
		!mappingCurrent() || !bytes.Equal(capture, app.sharedCodexCapture(ctx, name)) || !updated.current(ctx) {
		return report, unconfirmed
	}

	return managedCodexReloginReport{
		SchemaVersion: constants.SchemaVersion, Tool: constants.ToolCodex, Account: name,
		Scope: constants.ReloginScopeSharedRun, Method: constants.ReloginMethodAppServerRefresh,
	}, nil
}

func (app *App) managedLoginSeparateFromGlobal(ctx context.Context, ad codex.Codex, managed []byte) bool {
	global, err := preservationFileTarget(app.realToolHome(constants.ToolCodex))
	if err != nil || ctx.Err() != nil {
		return false
	}
	if _, err := codexSharedFileSpec(ctx, global, filepath.Join(global, codexSharedConfigFile), nil); err != nil {
		return false
	}
	source := quotaSourceFile{allowMissingParent: true}
	payload, err := source.read(ctx, filepath.Join(global, codexSharedAuthFile), true)
	if errors.Is(err, fs.ErrNotExist) {
		return source.current(ctx)
	}
	return err == nil && ad.SeparateManagedLoginGrant(managed, payload) && source.current(ctx)
}
