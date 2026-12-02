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

const managedCodexRefreshTimeout = 20 * time.Second

type managedCodexRefreshNotDue struct{}

func (managedCodexRefreshNotDue) Error() string { return "managed Codex login refresh is not due" }

var errManagedCodexRefreshNotDue managedCodexRefreshNotDue

type managedCodexBrowserNeeded struct{}

func (managedCodexBrowserNeeded) Error() string { return "managed Codex browser approval is needed" }

var errManagedCodexBrowserNeeded managedCodexBrowserNeeded

type runningManagedCodexOptions struct {
	eligible    func([]byte) bool
	consented   func() bool
	begin       func(context.Context) bool
	browser     bool
	pending     bool
	browserPeer *managedCodexBrowserPeer
}

func (app *App) refreshRunningManagedCodex(ctx context.Context, name string) (managedCodexReloginReport, error) {
	return app.refreshRunningManagedCodexRoute(ctx, name, runningManagedCodexOptions{})
}

func (app *App) refreshRunningManagedCodexRoute(ctx context.Context, name string, opts runningManagedCodexOptions) (managedCodexReloginReport, error) {
	var report managedCodexReloginReport
	locks, err := app.acquireLocks([]string{constants.ToolCodex})
	if err != nil {
		return report, err
	}
	defer releaseLocks(locks)

	ctx, cancel := context.WithTimeout(ctx, managedCodexRefreshTimeout)
	defer cancel()
	ad := codex.Codex{}
	home := app.codexSharedRunHome(name)
	route, err := app.codexQuotaRouteForHome(ctx, ad, home, name)
	if err == nil {
		defer route.client.Release()
	}
	if err := app.recheckCodexRunSelection(ctx, name); err != nil {
		return report, err
	}
	unverified := errf(constants.ExitLockBusy, "Could not verify the running Codex server. Close its clients and retry.").
		withReason(constants.ReloginReasonUnavailable)
	if err != nil || route.mode != constants.RunConnectionTerminalLocal && !opts.browser {
		return report, unverified
	}

	mappingCurrent := func() bool {
		ref, err := readCodexTUIReference(ctx, home)
		if err != nil || ref.socket != route.socket || ref.mode != route.mode {
			return false
		}
		spec, err := app.codexSharedCredentialSpec(ctx, name)
		return err == nil && spec.Target == route.credential && ctx.Err() == nil
	}

	if !mappingCurrent() {
		return report, unverified
	}
	capture := app.sharedCodexCapture(ctx, name)
	expected, ok := ad.CapturedQuotaPrincipal(capture)
	var original quotaSourceFile
	before, readErr := original.read(ctx, route.credential, true)
	principal, coherent := ad.CapturedQuotaPrincipal(before)
	missing := opts.browser && errors.Is(readErr, fs.ErrNotExist)
	ownership := errf(constants.ExitUnsafeRefused, "Could not verify an independent login for the running Codex server. Close its clients and retry.").
		withReason(constants.ReloginReasonOwnershipUnverified)
	if !ok || !mappingCurrent() || !original.current(ctx) ||
		!missing && (readErr != nil || !coherent || !expected.Same(principal)) {
		return report, ownership
	}

	current := func() bool {
		return mappingCurrent() && original.current(ctx) &&
			bytes.Equal(capture, app.sharedCodexCapture(ctx, name)) && original.current(ctx)
	}
	dial := app.codexQuotaDialer(route.generation)
	verifyForBrowser := func() error {
		resident, loginRequired, err := codex.ReadManagedCodexLogin(ctx, dial, route.socket)
		if err != nil || !current() {
			return unverified
		}
		if !loginRequired && (missing || !resident.Same(expected)) {
			return ownership
		}
		return errManagedCodexBrowserNeeded
	}
	if route.mode == constants.RunConnectionShared || opts.pending || missing {
		return report, verifyForBrowser()
	}
	captureGrant := ad.CompareManagedLoginGrants(before, capture)
	globalGrant := app.managedLoginGrantRelationToGlobal(ctx, ad, name, before)
	if opts.browser {
		if captureGrant == codex.ManagedLoginGrantShared || globalGrant == codex.ManagedLoginGrantShared ||
			ad.ExpiredManagedLoginWithoutRefresh(before, app.Now()) {
			return report, verifyForBrowser()
		}
	}
	if captureGrant != codex.ManagedLoginGrantIndependent || globalGrant != codex.ManagedLoginGrantIndependent {
		return report, ownership
	}
	if opts.eligible != nil {
		if !opts.eligible(before) {
			return report, errManagedCodexRefreshNotDue
		}
		if err := app.checkPendingCodexReloginForWatch(ctx, name, &original, before, capture); err != nil {
			return report, err
		}
	}

	authorized := func(resident codex.OfficialQuotaPrincipal) bool {
		return resident.Same(expected) && current() &&
			app.managedLoginGrantRelationToGlobal(ctx, ad, name, before) == codex.ManagedLoginGrantIndependent && original.current(ctx) &&
			(opts.consented == nil || opts.consented())
	}
	unconfirmed := errf(constants.ExitAuthMissing, "Could not confirm an authentication refresh on the running Codex server. If sign-in is required, close its clients and retry.").
		withReason(constants.ReloginReasonManagedRefreshUnconfirmed)
	if err := codex.RefreshManagedCodexLogin(ctx, dial, route.socket, before, authorized, opts.begin); err != nil {
		if opts.browser && errors.Is(err, codex.ErrManagedCodexBrowserRequired) && authorized(expected) {
			if opts.browserPeer != nil && errors.Is(err, codex.ErrManagedCodexBrowserRequiredAfterRefresh) {
				*opts.browserPeer = managedCodexBrowserPeer{socket: route.socket, generation: route.generation}
			}
			return report, errManagedCodexBrowserNeeded
		}
		return report, unconfirmed
	}
	var updated quotaSourceFile
	after, err := updated.readInParent(ctx, route.credential, true, &original.dir)
	if err != nil || ad.CompareManagedLoginGrants(after, capture) != codex.ManagedLoginGrantIndependent ||
		app.managedLoginGrantRelationToGlobal(ctx, ad, name, after) != codex.ManagedLoginGrantIndependent ||
		!mappingCurrent() || !bytes.Equal(capture, app.sharedCodexCapture(ctx, name)) || !updated.current(ctx) {
		return report, unconfirmed
	}
	if !ad.ManagedLoginRefreshed(before, after, expected, app.Now()) {
		if opts.browser && bytes.Equal(before, after) && ad.HasExpiredQuotaCapture(after, app.Now()) {
			if opts.browserPeer != nil {
				*opts.browserPeer = managedCodexBrowserPeer{socket: route.socket, generation: route.generation}
			}
			return report, errManagedCodexBrowserNeeded
		}
		return report, unconfirmed
	}
	report = sharedCodexReloginReport(name)
	report.Method = constants.ReloginMethodAppServerRefresh
	return report, nil
}

func (app *App) managedLoginGrantRelationToGlobal(ctx context.Context, ad codex.Codex, name string, managed []byte) codex.ManagedLoginGrantRelation {
	dataRoot, err := filepath.EvalSymlinks(app.Paths.DataDir)
	if err != nil {
		return codex.ManagedLoginGrantUnverified
	}
	home := app.codexSharedHomeAt(dataRoot, name)
	global, _, err := app.codexReloginSourceHome(ctx, home, dataRoot)
	if err != nil || ctx.Err() != nil {
		return codex.ManagedLoginGrantUnverified
	}
	if _, err := codexSharedFileSpec(ctx, global, filepath.Join(global, codexSharedConfigFile), nil); err != nil {
		return codex.ManagedLoginGrantUnverified
	}
	source := quotaSourceFile{allowMissingParent: true}
	payload, err := source.read(ctx, filepath.Join(global, codexSharedAuthFile), true)
	if !source.current(ctx) {
		return codex.ManagedLoginGrantUnverified
	}
	if errors.Is(err, fs.ErrNotExist) {
		return codex.ManagedLoginGrantIndependent
	}
	if err != nil {
		return codex.ManagedLoginGrantUnverified
	}
	return ad.CompareManagedLoginGrants(managed, payload)
}
