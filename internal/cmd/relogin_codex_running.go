package cmd

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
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
	store       preparedCodexStore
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
	captureGrant := ad.CompareManagedLoginGrants(before, capture)
	globalGrant := app.managedLoginGrantRelationToGlobal(ctx, ad, name, before)
	dial := app.codexAppServerDialer(route.generation)
	verifyForBrowser := func() error {
		status, err := codex.ReadManagedCodexStatus(ctx, dial, route.socket, nil, nil)
		if err != nil || !current() {
			return unverified
		}
		if !status.LoginRequired && (missing || !status.Principal.Same(expected)) {
			return ownership
		}
		// Only a login of its own in a terminal-local server could be replaced
		// there, so elsewhere the version is not what keeps the approval saved.
		if route.mode == constants.RunConnectionTerminalLocal && !missing &&
			captureGrant == codex.ManagedLoginGrantIndependent && globalGrant == codex.ManagedLoginGrantIndependent {
			report.UnverifiedCodexVersion = status.UnverifiedVersion
		}
		return errManagedCodexBrowserNeeded
	}
	if route.mode == constants.RunConnectionShared || opts.pending || missing {
		// verifyForBrowser fills report, so it runs before report is returned.
		err := verifyForBrowser()
		return report, err
	}
	if opts.browser {
		if captureGrant == codex.ManagedLoginGrantShared || globalGrant == codex.ManagedLoginGrantShared ||
			ad.ExpiredManagedLoginWithoutRefresh(before, app.Now()) {
			err := verifyForBrowser()
			return report, err
		}
	}
	if captureGrant != codex.ManagedLoginGrantIndependent || globalGrant != codex.ManagedLoginGrantIndependent {
		return report, ownership
	}
	if opts.eligible != nil {
		if !opts.eligible(before) {
			return report, errManagedCodexRefreshNotDue
		}
		if err := app.checkPendingCodexReloginForWatch(ctx, opts.store, &original, before, capture); err != nil {
			return report, err
		}
	}

	var denied error
	authorized := func(resident codex.OfficialQuotaPrincipal) bool {
		if denied == nil {
			denied = opts.store.check(ctx)
		}
		if denied == nil {
			denied = app.checkReviewedChromeProfile(ctx, constants.ToolCodex, name)
		}
		if denied != nil {
			return false
		}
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
		if denied != nil {
			return report, denied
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

func (app *App) managedLoginGrantRelationToGlobal(ctx context.Context, ad interface {
	CompareManagedLoginGrants(current, source []byte) codex.ManagedLoginGrantRelation
}, name string, managed ...[]byte,
) codex.ManagedLoginGrantRelation {
	dataRoot, err := filepath.EvalSymlinks(app.Paths.DataDir)
	if err != nil {
		return codex.ManagedLoginGrantUnverified
	}
	home := app.codexSharedHomeAt(dataRoot, name)
	source, recorded, err := app.codexReloginSourceHome(ctx, home, dataRoot)
	if err != nil || ctx.Err() != nil {
		return codex.ManagedLoginGrantUnverified
	}
	global := source.resolved
	homes := []string{global}
	var alias string
	effective := source
	if recorded {
		effective, err = app.codexReloginEffectiveHome(home, dataRoot)
		if err != nil {
			return codex.ManagedLoginGrantUnverified
		}
		if effective.resolved != global {
			if source.info != nil && effective.info != nil && os.SameFile(source.info, effective.info) {
				alias = effective.resolved
			} else {
				homes = append(homes, effective.resolved)
			}
		}
	}

	var settings, auth [2]quotaSourceFile
	relation := codex.ManagedLoginGrantIndependent
	for i, dir := range homes {
		settings[i].allowMissingParent = true
		spec, err := codexSharedFileSpec(ctx, dir, filepath.Join(dir, codexSharedConfigFile), &settings[i])
		if err != nil {
			return codex.ManagedLoginGrantUnverified
		}
		auth[i].allowMissingParent = true
		payload, err := auth[i].read(ctx, spec.Target, true)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return codex.ManagedLoginGrantUnverified
		}
		for _, candidate := range managed {
			switch ad.CompareManagedLoginGrants(candidate, payload) {
			case codex.ManagedLoginGrantShared:
				relation = codex.ManagedLoginGrantShared
			case codex.ManagedLoginGrantIndependent:
			default:
				return codex.ManagedLoginGrantUnverified
			}
		}
	}
	for i := range homes {
		if !settings[i].current(ctx) || !auth[i].current(ctx) {
			return codex.ManagedLoginGrantUnverified
		}
	}
	if alias != "" {
		observed := auth[0]
		observed.path = filepath.Join(alias, codexSharedAuthFile)
		if !observed.current(ctx) {
			return codex.ManagedLoginGrantUnverified
		}
	}
	if !effective.current() {
		return codex.ManagedLoginGrantUnverified
	}
	return relation
}
