package cmd

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

// managedCodexIdleRefreshTimeout leaves the App Server time to start before a
// renewal that takes as long as codex allows. Kae leaves a server that is still
// running then to finish on its own.
const managedCodexIdleRefreshTimeout = codex.RenewalAnswerTimeout + 30*time.Second

func (app *App) refreshIdleManagedCodex(ctx context.Context, name string, leases []*lock.Lock, store preparedCodexStore, eligible func([]byte) bool, consented func() bool, begin func(context.Context) bool) (managedCodexReloginReport, error) {
	var report managedCodexReloginReport
	toolLocks, err := app.acquireLocks([]string{constants.ToolCodex})
	if err != nil {
		return report, err
	}
	for _, held := range toolLocks {
		defer held.Close()
	}
	ctx, cancel := context.WithTimeout(ctx, managedCodexIdleRefreshTimeout)
	defer cancel()

	origin, spec, err := app.codexSharedPreservationOrigin(ctx, name)
	if err != nil {
		return report, err
	}
	ad := codex.Codex{}
	unavailable := errf(constants.ExitLockBusy, "Could not verify exclusive access to the idle Codex shared-config store. Close its clients and retry.").
		withReason(constants.ReloginReasonUnavailable)
	var original quotaSourceFile
	var before []byte
	var readErr error
	if store.fence == nil {
		before, readErr = original.read(ctx, spec.Target, true)
	} else {
		if origin.ConfigDir != store.fence.home || store.check(ctx) != nil {
			return report, unavailable
		}
		f, openErr := original.openInRoot(ctx, store.fence.homeRoot, spec.Target, true, false)
		before, readErr = original.readOpened(ctx, f, openErr)
	}
	missing := errors.Is(readErr, fs.ErrNotExist)
	principal, coherent := ad.CapturedQuotaPrincipal(before)
	ownership := errf(constants.ExitUnsafeRefused, "Could not verify an independent login for the idle Codex shared-config store.").
		withReason(constants.ReloginReasonOwnershipUnverified)
	if !original.current(ctx) || (!missing && (readErr != nil || !coherent || !codexSharedAuthAllowed(before))) {
		return report, ownership
	}
	if eligible != nil && (missing || !eligible(before)) {
		return report, errManagedCodexRefreshNotDue
	}

	capture := app.sharedCodexCapture(ctx, name)
	expected, ok := ad.CapturedQuotaPrincipal(capture)
	if !ok || (!missing && !expected.Same(principal)) {
		return report, ownership
	}
	if eligible != nil {
		if err := app.checkPendingCodexReloginForWatch(ctx, store, &original, before, capture); err != nil {
			return report, err
		}
	}
	mappingCurrent := func() bool {
		currentOrigin, currentSpec, err := app.codexSharedPreservationOrigin(ctx, name)
		return err == nil && currentOrigin == origin && currentSpec.Target == spec.Target &&
			ctx.Err() == nil && (store.fence == nil || store.check(ctx) == nil)
	}
	current := func() bool {
		return mappingCurrent() && original.current(ctx) &&
			bytes.Equal(capture, app.sharedCodexCapture(ctx, name)) && original.current(ctx)
	}
	if !current() {
		return report, ownership
	}
	if missing {
		return report, errManagedCodexBrowserNeeded
	}
	switch app.managedCodexRenewalOf(ctx, name, before, capture) {
	case managedCodexRenewalDirect:
	case managedCodexRenewalApproval:
		return report, errManagedCodexBrowserNeeded
	default:
		return report, ownership
	}
	if !codexManagedAuthLockIdle(origin.ConfigDir) {
		return report, unavailable
	}
	binary, err := app.Env.LookPath(ad.Binary())
	if err != nil || !filepath.IsAbs(binary) {
		return report, errf(constants.ExitUnsupported, "could not find the Codex executable")
	}
	binary, err = filepath.EvalSymlinks(binary)
	if err != nil || !codexManagedExecutable(binary) {
		return report, errf(constants.ExitUnsupported, "could not find the Codex executable")
	}
	work, err := runner.NewKeptWork("/tmp", "kae-codex-refresh-")
	if err != nil {
		return report, unavailable
	}
	stillRunning := false
	defer func() {
		if !stillRunning {
			_ = os.RemoveAll(work)
		}
	}()
	if err := os.Mkdir(filepath.Join(work, "runtime"), 0o700); err != nil {
		return report, unavailable
	}
	env := app.Env
	env.Home = work
	childEnv, validEnv := ad.OfficialQuotaEnv(env, origin.ConfigDir)
	childEnv = append(childEnv, "TMPDIR="+work, "XDG_CONFIG_HOME="+filepath.Join(work, "config"),
		"XDG_DATA_HOME="+filepath.Join(work, "data"), "XDG_STATE_HOME="+filepath.Join(work, "state"),
		"XDG_CACHE_HOME="+filepath.Join(work, "cache"), "XDG_RUNTIME_DIR="+filepath.Join(work, "runtime"))

	var denied error
	authorized := func(resident codex.OfficialQuotaPrincipal) bool {
		if denied == nil {
			denied = store.check(ctx)
		}
		if denied == nil {
			denied = app.checkReviewedChromeProfile(ctx, constants.ToolCodex, name)
		}
		if denied != nil {
			return false
		}
		return resident.Same(expected) && current() &&
			app.managedLoginGrantRelationToGlobal(ctx, ad, name, before) == codex.ManagedLoginGrantIndependent &&
			codexManagedAuthLockIdle(origin.ConfigDir) && original.current(ctx) && (consented == nil || consented())
	}
	if !validEnv || !authorized(expected) {
		if denied != nil {
			return report, denied
		}
		return report, unavailable
	}
	unconfirmed := errf(constants.ExitAuthMissing, "Could not confirm an authentication refresh for the Codex shared-config store.").
		withReason(constants.ReloginReasonManagedRefreshUnconfirmed)
	readback := func() bool {
		var updated quotaSourceFile
		after, err := updated.readInParent(ctx, spec.Target, true, &original.dir)
		return err == nil && ad.ManagedLoginRefreshed(before, after, expected, app.Now()) &&
			ad.CompareManagedLoginGrants(after, capture) == codex.ManagedLoginGrantIndependent &&
			app.managedLoginGrantRelationToGlobal(ctx, ad, name, after) == codex.ManagedLoginGrantIndependent &&
			mappingCurrent() && bytes.Equal(capture, app.sharedCodexCapture(ctx, name)) && updated.current(ctx)
	}
	renewed := func(resident codex.OfficialQuotaPrincipal) bool {
		return resident.Same(expected) && codexManagedAuthLockIdle(origin.ConfigDir) && readback()
	}
	if begin != nil {
		if !begin(ctx) {
			return report, errManagedCodexRefreshNotDue
		}
		if !authorized(expected) {
			if denied != nil {
				return report, denied
			}
			return report, unavailable
		}
	}
	err = codex.RefreshIdleManagedCodexLogin(ctx, binary, work, childEnv, append(leases, toolLocks...), before, authorized, renewed)
	if err != nil {
		if errors.Is(err, codex.ErrManagedCodexBrowserRequired) && authorized(expected) {
			return report, errManagedCodexBrowserNeeded
		}
		if errors.Is(err, runner.ErrOwnedGroupStillRunning) {
			stillRunning = true
			if eligible != nil && errors.Is(ctx.Err(), context.Canceled) {
				// An interrupted watch prints no row to say so.
				notef("Codex is still finishing an authentication refresh for codex/%s, so kae left it running. Until it exits, usually within two minutes, other kae commands for Codex stop with exit code 4.", name)
			}
			return report, errf(constants.ExitAuthMissing, "Codex is still finishing an authentication refresh for codex/%s, so kae left it running and could not confirm the result. Wait two minutes before you run kae relogin codex %s again.", name, name).
				withReason(constants.ReloginReasonManagedRefreshUnconfirmed)
		}
		if denied != nil {
			return report, denied
		}
		return report, unconfirmed
	}
	if !readback() {
		return report, unconfirmed
	}
	report = sharedCodexReloginReport(name)
	report.Method = constants.ReloginMethodAppServerRefresh
	return report, nil
}

// managedCodexRenewal is what kae relogin codex <account> can do with the account's
// shared-config login.
type managedCodexRenewal uint8

const (
	// managedCodexRenewalBlocked: kae cannot verify the store, or it holds another
	// owner's login. No re-login of the store goes through.
	managedCodexRenewalBlocked managedCodexRenewal = iota
	// managedCodexRenewalNoStore: kae run codex <account> has not made the store.
	managedCodexRenewalNoStore
	// managedCodexRenewalUnverified: the command refuses the login, because kae cannot
	// tell whether it is independent of the saved one and the ordinary one, or because
	// it is not a plain ChatGPT login. Only an approval made apart from it
	// (--browser-login, --device-code) replaces it.
	managedCodexRenewalUnverified
	// managedCodexRenewalApproval: the command gets a new login with an approval.
	managedCodexRenewalApproval
	// managedCodexRenewalDirect: Codex renews the login by itself.
	managedCodexRenewalDirect
)

// managedCodexRenewalOf decides between the last three for login, which has the same
// owner as capture.
func (app *App) managedCodexRenewalOf(ctx context.Context, name string, login, capture []byte) managedCodexRenewal {
	ad := codex.Codex{}
	captureGrant := ad.CompareManagedLoginGrants(login, capture)
	if captureGrant == codex.ManagedLoginGrantShared || ad.ExpiredManagedLoginWithoutRefresh(login, app.Now()) {
		return managedCodexRenewalApproval
	}
	globalGrant := app.managedLoginGrantRelationToGlobal(ctx, ad, name, login)
	switch {
	case globalGrant == codex.ManagedLoginGrantShared:
		return managedCodexRenewalApproval
	case captureGrant == codex.ManagedLoginGrantIndependent && globalGrant == codex.ManagedLoginGrantIndependent && !ad.ManagedLoginRefreshDeadline(login).IsZero():
		return managedCodexRenewalDirect
	}
	return managedCodexRenewalUnverified
}

// codexLoginRenewal reads the store and the logins of codex/name without the locks
// of a re-login, to say what one would do. capture is the saved login.
func (app *App) codexLoginRenewal(ctx context.Context, name string, capture []byte) managedCodexRenewal {
	if target, err := app.reloginCodexSharedTarget(ctx, name); err == nil && target.scope == "" {
		return managedCodexRenewalNoStore
	}
	_, spec, err := app.codexSharedStoreOrigin(ctx, name)
	if err != nil {
		return managedCodexRenewalBlocked
	}
	ad := codex.Codex{}
	saved, ok := ad.CapturedQuotaPrincipal(capture)
	if !ok {
		return managedCodexRenewalBlocked
	}
	var file quotaSourceFile
	login, err := file.read(ctx, spec.Target, true)
	if errors.Is(err, fs.ErrNotExist) {
		return managedCodexRenewalApproval
	}
	owner, ok := ad.CapturedQuotaPrincipal(login)
	if err != nil || !ok || !saved.Same(owner) {
		return managedCodexRenewalBlocked
	}
	if !codexSharedAuthAllowed(login) {
		return managedCodexRenewalUnverified
	}
	return app.managedCodexRenewalOf(ctx, name, login, capture)
}

// codexLoginRenewable reports whether the login watch can renew codex/name's
// shared-config login, whose renewal is codexLoginRenewal's, without a browser. A store
// that a running shared server uses is renewed through that server.
func (app *App) codexLoginRenewable(ctx context.Context, name string, renewal managedCodexRenewal) bool {
	if renewal != managedCodexRenewalDirect {
		return false
	}
	if app.hasRunningCodexReference(name) && lock.ExistingBusy(app.Paths.LocksDir(), codexSharedRunLockName(name)) {
		return true
	}
	origin, _, err := app.codexSharedStoreOrigin(ctx, name)
	if err != nil || codexQuotaResidentWriter(codex.Codex{}, origin.ConfigDir) {
		return false
	}
	// The watch removes the reference of a server that ended once a renewal is due, so
	// one that is still there then may be one it cannot confirm.
	return checkCodexSharedCredentialIdle(origin.ConfigDir) == nil ||
		(codex.Codex{}).ManagedLoginRefreshStart(app.readCodexSharedRunLogin(ctx, name)).After(app.Now())
}

// codexApprovedLoginRenewable reports whether the login watch can renew the login
// that a new approval gives codex/name. It cannot while the saved login, capture, or
// the ordinary one is the same user's and records neither its grant nor its sign-in time:
// the new login cannot be told apart from that one either.
func (app *App) codexApprovedLoginRenewable(ctx context.Context, name string, capture []byte) bool {
	ad, next := codex.Codex{}, codex.NextManagedLogin(capture)
	return ad.CompareManagedLoginGrants(next, capture) == codex.ManagedLoginGrantIndependent &&
		app.managedLoginGrantRelationToGlobal(ctx, ad, name, next) == codex.ManagedLoginGrantIndependent
}

func codexManagedAuthLockIdle(home string) bool {
	const flags = unix.O_RDONLY | unix.O_NOFOLLOW | unix.O_CLOEXEC | unix.O_NONBLOCK
	fd, err := unix.Open(filepath.Join(home, "auth.lock"), flags, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return true
	}
	if err != nil {
		return false
	}
	defer unix.Close(fd)
	var info unix.Stat_t
	return unix.Fstat(fd, &info) == nil && info.Mode&unix.S_IFMT == unix.S_IFREG &&
		info.Uid == uint32(os.Geteuid()) && info.Nlink == 1 && info.Mode&0o022 == 0 && unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB) == nil
}

// An executable reached through PATH may be a user-installed shim. Refuse
// one whose resolved contents can be written by another unprivileged user.
func codexManagedExecutable(path string) bool {
	var info unix.Stat_t
	return unix.Stat(path, &info) == nil && info.Mode&unix.S_IFMT == unix.S_IFREG &&
		info.Mode&0o111 != 0 && info.Mode&0o022 == 0 && (info.Uid == 0 || info.Uid == uint32(os.Geteuid()))
}
