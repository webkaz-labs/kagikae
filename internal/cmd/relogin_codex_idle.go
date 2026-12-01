package cmd

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
)

func (app *App) refreshIdleManagedCodex(ctx context.Context, name string, leases []*lock.Lock, eligible func([]byte) bool) (managedCodexReloginReport, error) {
	var report managedCodexReloginReport
	toolLocks, err := app.acquireLocks([]string{constants.ToolCodex})
	if err != nil {
		return report, err
	}
	for _, held := range toolLocks {
		defer held.Close()
	}
	ctx, cancel := context.WithTimeout(ctx, managedCodexRefreshTimeout)
	defer cancel()

	origin, spec, err := app.codexSharedPreservationOrigin(ctx, name)
	if err != nil {
		return report, err
	}
	ad := codex.Codex{}
	unavailable := errf(constants.ExitLockBusy, "Could not verify exclusive access to the idle Codex shared-config store. Close its clients and retry.").
		withReason(constants.ReloginReasonUnavailable)
	var original quotaSourceFile
	before, readErr := original.read(ctx, spec.Target, true)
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
		store, err := app.preparedCodexStore(name)
		if err != nil {
			return report, err
		}
		pending, pendingErr := store.read(ctx)
		if pendingErr != nil && !preparedCodexUnavailable(pendingErr) {
			return report, pendingErr
		}
		if pendingErr == nil && app.Now().Before(pending.ExpiresAt) &&
			pending.Identity == preparedCodexFileIdentity(&original, before, capture) {
			return report, errReloginWatchPending
		}
	}
	mappingCurrent := func() bool {
		currentOrigin, currentSpec, err := app.codexSharedPreservationOrigin(ctx, name)
		return err == nil && currentOrigin == origin && currentSpec.Target == spec.Target && ctx.Err() == nil
	}
	current := func() bool {
		return mappingCurrent() && original.current(ctx) &&
			bytes.Equal(capture, app.sharedCodexCapture(ctx, name)) && original.current(ctx)
	}
	if !current() {
		return report, ownership
	}
	captureGrant := ad.CompareManagedLoginGrants(before, capture)
	if missing || captureGrant == codex.ManagedLoginGrantShared || ad.ExpiredManagedLoginWithoutRefresh(before, app.Now()) {
		return report, errManagedCodexBrowserNeeded
	}
	globalGrant := app.managedLoginGrantRelationToGlobal(ctx, ad, before)
	if globalGrant == codex.ManagedLoginGrantShared {
		return report, errManagedCodexBrowserNeeded
	}
	deadline, _ := ad.ManagedLoginRefreshSchedule(before)
	if captureGrant != codex.ManagedLoginGrantIndependent || globalGrant != codex.ManagedLoginGrantIndependent || deadline.IsZero() {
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
	work, err := os.MkdirTemp("/tmp", "kae-codex-refresh-")
	if err != nil {
		return report, unavailable
	}
	defer os.RemoveAll(work)
	if err := os.Mkdir(filepath.Join(work, "runtime"), 0o700); err != nil {
		return report, unavailable
	}
	env := app.Env
	env.Home = work
	childEnv, validEnv := ad.OfficialQuotaEnv(env, origin.ConfigDir)
	childEnv = append(childEnv, "TMPDIR="+work, "XDG_CONFIG_HOME="+filepath.Join(work, "config"),
		"XDG_DATA_HOME="+filepath.Join(work, "data"), "XDG_STATE_HOME="+filepath.Join(work, "state"),
		"XDG_CACHE_HOME="+filepath.Join(work, "cache"), "XDG_RUNTIME_DIR="+filepath.Join(work, "runtime"))

	authorized := func(resident codex.OfficialQuotaPrincipal) bool {
		return resident.Same(expected) && current() &&
			app.managedLoginGrantRelationToGlobal(ctx, ad, before) == codex.ManagedLoginGrantIndependent &&
			codexManagedAuthLockIdle(origin.ConfigDir) && original.current(ctx)
	}
	if !validEnv || !authorized(expected) {
		return report, unavailable
	}
	unconfirmed := errf(constants.ExitAuthMissing, "Could not confirm an authentication refresh for the Codex shared-config store.").
		withReason(constants.ReloginReasonManagedRefreshUnconfirmed)
	readback := func() bool {
		var updated quotaSourceFile
		after, err := updated.readInParent(ctx, spec.Target, true, &original.dir)
		return err == nil && ad.ManagedLoginRefreshed(before, after, expected, app.Now()) &&
			ad.CompareManagedLoginGrants(after, capture) == codex.ManagedLoginGrantIndependent &&
			app.managedLoginGrantRelationToGlobal(ctx, ad, after) == codex.ManagedLoginGrantIndependent &&
			mappingCurrent() && bytes.Equal(capture, app.sharedCodexCapture(ctx, name)) && updated.current(ctx)
	}
	renewed := func(resident codex.OfficialQuotaPrincipal) bool {
		return resident.Same(expected) && codexManagedAuthLockIdle(origin.ConfigDir) && readback()
	}
	err = codex.RefreshIdleManagedCodexLogin(ctx, binary, work, childEnv, append(leases, toolLocks...), before, authorized, renewed)
	if err != nil {
		if errors.Is(err, codex.ErrManagedCodexBrowserRequired) && authorized(expected) {
			return report, errManagedCodexBrowserNeeded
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
