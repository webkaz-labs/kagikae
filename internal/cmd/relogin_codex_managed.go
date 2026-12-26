package cmd

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/preservation"
)

type managedCodexReloginReport struct {
	SchemaVersion  int    `json:"schema_version"`
	Tool           string `json:"tool"`
	Account        string `json:"account"`
	Scope          string `json:"scope"`
	PreservationID string `json:"preservation_id,omitempty"`
	Method         string `json:"method,omitempty"`
	Status         string `json:"status,omitempty"`
	PreparedID     string `json:"prepared_id,omitempty"`
	// ExpiresAt is the deadline of the saved approval, which a repeated command
	// that keeps the approval does not extend.
	ExpiresAt time.Time `json:"expires_at,omitzero"`
	// UnverifiedCodexVersion is the version of the running Codex, which kae has not
	// verified, when an approval was saved instead of applied there.
	UnverifiedCodexVersion string `json:"unverified_codex_version,omitempty"`
	// retained selects the text output for a kept approval; JSON omits it.
	retained bool
}

type codexRunSelection struct {
	name, home string
	dir        *os.File
	info       fs.FileInfo
}

type codexRunSelectionKey struct{}

func withCodexRunSelection(ctx context.Context, selection codexRunSelection) context.Context {
	return context.WithValue(ctx, codexRunSelectionKey{}, selection)
}

func (app *App) selectCodexRunHome() (codexRunSelection, error) {
	home := app.Env.Getenv(isolationEnvVar(constants.ToolCodex))
	if home == "" {
		return codexRunSelection{}, nil
	}

	configuredRoot := app.Paths.GlobalIsolatedHomeDir(constants.ToolCodex, "")
	dataRoot, rootErr := filepath.EvalSymlinks(app.Paths.DataDir)
	name, codexLabel := strings.CutPrefix(app.Env.Getenv(constants.EnvKaeAccount), constants.ToolCodex+"/")
	if !codexLabel || !config.ValidFileName(name) || rootErr != nil ||
		home != app.codexSharedHomeAt(dataRoot, name) {
		absolute := home
		if !filepath.IsAbs(home) {
			cwd, err := cwdAbs()
			if err != nil {
				return codexRunSelection{}, errCodexReloginRunContext()
			}
			absolute = cwd + string(filepath.Separator) + home
		}
		resolved, err := filepath.EvalSymlinks(absolute)
		if err != nil {
			if codexLabel {
				return codexRunSelection{}, errCodexReloginRunContext()
			}
			resolved = runHomeClassificationPath(absolute)
		}
		if rootErr != nil {
			dataRoot = runHomeClassificationPath(app.Paths.DataDir)
		}
		canonicalRoot := app.codexSharedPathAt(dataRoot, configuredRoot)
		absolute = filepath.Clean(absolute)
		if codexRunHomeCandidate(configuredRoot, absolute) || codexRunHomeCandidate(configuredRoot, resolved) ||
			codexRunHomeCandidate(canonicalRoot, absolute) || codexRunHomeCandidate(canonicalRoot, resolved) {
			return codexRunSelection{}, errCodexReloginRunContext()
		}
		return codexRunSelection{}, nil
	}
	dir, err := os.OpenFile(home, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return codexRunSelection{}, errf(constants.ExitNotFound, "the %s store is unavailable for %s/%s", constants.ReloginScopeSharedRun, constants.ToolCodex, name).
			withReason(constants.ReloginReasonUnavailable)
	}
	if err != nil {
		return codexRunSelection{}, errCodexReloginRunContext()
	}
	info, err := dir.Stat()
	if err != nil {
		dir.Close()
		return codexRunSelection{}, errCodexReloginRunContext()
	}
	// Keep the inode alive while the launch selection is in use.
	return codexRunSelection{name: name, home: home, dir: dir, info: info}, nil
}

// Resolve aliases for classification even if the account or the store no longer
// exists. Acceptance still requires the exact extant managed home.
func runHomeClassificationPath(path string) string {
	for end := len(path); ; {
		ancestor := path[:end]
		if resolved, err := filepath.EvalSymlinks(ancestor); err == nil {
			return filepath.Join(resolved, path[end:])
		}
		if end <= 1 {
			return filepath.Clean(path)
		}
		end = max(1, strings.LastIndexByte(ancestor, filepath.Separator))
	}
}

func codexRunHomeCandidate(root, home string) bool {
	if root == "" {
		return false
	}
	for store := home; store != filepath.Dir(store); store = filepath.Dir(store) {
		leaf := filepath.Base(store)
		at := slices.IndexFunc(codexRunHomeLeaves, func(name string) bool { return strings.EqualFold(leaf, name) })
		if at < 0 {
			continue
		}
		accountDir := filepath.Dir(store)
		parent := filepath.Dir(accountDir)
		if parent != root {
			if !strings.EqualFold(parent, root) {
				continue
			}
			if info, err := os.Stat(parent); err == nil {
				canonical, err := os.Stat(root)
				if errors.Is(err, fs.ErrNotExist) || err == nil && !os.SameFile(info, canonical) {
					continue
				}
			}
		}
		if leaf == codexRunHomeLeaves[at] {
			return true
		}
		info, err := os.Lstat(store)
		if err != nil {
			// Only an existing distinct entry disproves a case-folded match.
			return true
		}
		canonical, err := os.Lstat(filepath.Join(accountDir, codexRunHomeLeaves[at]))
		if err != nil {
			return !errors.Is(err, fs.ErrNotExist)
		}
		return os.SameFile(info, canonical)
	}
	return false
}

func checkCodexRunSelection(ctx context.Context, name, home string, info fs.FileInfo) error {
	selected, ok := ctx.Value(codexRunSelectionKey{}).(codexRunSelection)
	if ok && (name != selected.name || home != selected.home || info == nil || !os.SameFile(info, selected.info)) {
		return errCodexReloginRunContext()
	}
	return nil
}

func (app *App) recheckCodexRunSelection(ctx context.Context, name string) error {
	if _, ok := ctx.Value(codexRunSelectionKey{}).(codexRunSelection); !ok {
		return nil
	}
	home, err := filepath.EvalSymlinks(app.codexSharedRunHome(name))
	if err != nil {
		return errCodexReloginRunContext()
	}
	info, err := os.Lstat(home)
	if err != nil {
		return errCodexReloginRunContext()
	}
	return checkCodexRunSelection(ctx, name, home, info)
}

func codexSharedUnavailable(err error) *cmdError {
	var failure *cmdError
	if errors.As(err, &failure) && failure.reason == constants.ReloginReasonUnavailable {
		return failure
	}
	return nil
}

func errCodexReloginSourceUnavailable() *cmdError {
	return errf(constants.ExitUnsafeRefused, "Cannot verify the shared Codex source home. From outside this launch, set CODEX_HOME to the original source and run kae relogin codex <account>, or close its clients and relaunch with that source.").
		withReason(constants.ReloginReasonUnavailable)
}

func errCodexReloginRunContext() error {
	return errf(constants.ExitUnsafeRefused, "cannot verify the Codex shared-config launch context").
		withReason(constants.ReloginReasonUnavailable)
}

func runManagedCodexRelogin(ctx context.Context, app *App, opts commonOpts, name string) int {
	if err := app.checkReviewedChromeProfile(ctx, constants.ToolCodex, name); err != nil {
		return finish(opts, err)
	}
	enroll := app.allowsManagedChromeEnrollment(opts)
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
		return app.codexReloginLacksChrome(name)
	}
	return app.Env.GOOS == "linux" && failure.reason == constants.ReloginReasonDeviceCodeRequired
}

// codexReloginLacksChrome reports whether kae has no Chrome profile to approve a
// login of codex/name in.
func (app *App) codexReloginLacksChrome(name string) bool {
	profile := app.reloginChromeProfile(constants.ToolCodex, name)
	return profile == nil || profile.DirectoryStatus == constants.ReloginChromeDirectoryMissing
}

func finishManagedCodexRelogin(opts commonOpts, report managedCodexReloginReport, err error) int {
	if err != nil {
		return finishWithPreservation(opts, err, report.PreservationID)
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
		until := report.ExpiresAt.Local().Format(time.Kitchen)
		if report.UnverifiedCodexVersion != "" {
			reportf("Browser approval saved for codex/%s until %s. kae has not verified applying a login to a running Codex %s. Close its Codex clients before then and run kae relogin codex %s to apply it.",
				report.Account, until, report.UnverifiedCodexVersion, report.Account)
			return
		}
		reportf("Browser approval saved for codex/%s until %s. Close its Codex clients before then and run kae relogin codex %s to apply it.", report.Account, until, report.Account)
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
	var store preparedCodexStore
	var pendingLock *lock.Lock
	var err error
	if browserAvailable {
		store, pendingLock, err = app.lockPreparedCodexStore(ctx, name)
	} else {
		pendingLock, err = app.acquirePreparedCodexLock(ctx, name)
	}
	if err != nil {
		return report, err
	}
	defer pendingLock.Close()
	defer store.close()

	leases, fence, err := app.acquireCodexReloginLocks(ctx, name, store)
	if err != nil {
		if changed := app.recheckCodexRunSelection(ctx, name); changed != nil {
			return report, changed
		}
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
		leases, fence, err := app.acquireCodexReloginLocks(ctx, name, store)
		if err != nil {
			if changed := app.recheckCodexRunSelection(ctx, name); changed != nil {
				return report, changed
			}
			if exitOf(err) == constants.ExitLockBusy {
				return report, nil
			}
			return report, err
		}
		defer releaseLocks(leases)
		defer fence.close()
		store.fence = fence
		if err := app.recheckCodexRunSelection(ctx, name); err != nil {
			return report, err
		}
		return app.applyPreparedCodexLogin(ctx, store, name, nil)
	}
	for _, lease := range leases {
		defer lease.Close()
	}
	defer fence.close()
	store.fence = fence
	if err := app.recheckCodexRunSelection(ctx, name); err != nil {
		return report, err
	}
	if codexQuotaResidentWriter(codex.Codex{}, app.codexSharedRunHome(name)) {
		return report, errf(constants.ExitLockBusy, "Close the Codex daemon for this shared-config store and retry.").
			withReason(constants.ReloginReasonUnavailable)
	}
	if err := app.checkReviewedChromeProfile(ctx, constants.ToolCodex, name); err != nil {
		return report, err
	}
	if browserAvailable {
		pending, pendingErr := store.read(ctx)
		// A named sign-in can start fresh after the user reviews a changed
		// profile. An explicit apply still requires the original approval.
		ignorePending := pendingErr == nil &&
			!app.preparedCodexProfileCurrent(ctx, name, pending)
		if !ignorePending && !preparedCodexUnavailable(pendingErr) {
			report, err = app.applyPreparedCodexCredential(ctx, store, name, nil, pending, pendingErr)
			if !preparedCodexUnavailable(err) {
				return report, err
			}
		}
	}

	if err := store.check(ctx); err != nil {
		return report, err
	}
	report, err = app.refreshIdleManagedCodex(ctx, name, append(leases, pendingLock), store, nil, nil, nil)
	if !errors.Is(err, errManagedCodexBrowserNeeded) || ctx.Err() != nil {
		return report, err
	}
	if !browserAvailable {
		return report, errf(constants.ExitAuthMissing, "The Codex shared-config store requires sign-in. Run kae relogin codex %s from an interactive terminal.", name).
			withReason(constants.ReloginReasonDeviceCodeRequired)
	}
	report, err = app.applyManagedCodexLogin(ctx, name, fence, func(preservationObservation, []byte) (managedBrowserCredential, error) {
		return store.stage(ctx, name, stage)
	})
	if err == nil {
		report.Status = constants.ReloginStatusApplied
	}
	return report, err
}

func (app *App) requireManagedCodexReloginTarget(ctx context.Context, name string) error {
	if err := app.requireConfig(); err != nil {
		return err
	}
	target, err := app.reloginCodexSharedTarget(ctx, name)
	if err != nil {
		if unavailable := codexSharedUnavailable(err); unavailable != nil {
			return unavailable
		}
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

func (app *App) reloginManagedCodexUnderLease(ctx context.Context, name, binary string, run codexBrowserVerification, fence *codexStoreFence) (managedCodexReloginReport, error) {
	return app.applyManagedCodexLogin(ctx, name, fence, func(preservationObservation, []byte) (managedBrowserCredential, error) {
		return app.codexBrowserRelogin(ctx, name, binary, run, codexBrowserLoginOptions{stage: true})
	})
}

type managedBrowserCredential struct {
	payload       []byte
	expiresAt     time.Time
	authorize     func(context.Context) bool
	browserReview string
}

func (app *App) applyManagedCodexLogin(ctx context.Context, name string, fence *codexStoreFence, stage func(preservationObservation, []byte) (managedBrowserCredential, error)) (report managedCodexReloginReport, err error) {
	origin, spec, err := app.codexSharedPreservationOrigin(ctx, name)
	if err != nil {
		return report, err
	}
	var root *os.Root
	if fence != nil {
		if origin.ConfigDir != fence.home || !fence.current(ctx) {
			return report, errCodexStoreFenceChanged()
		}
		root = fence.homeRoot
	}
	observed, err := readPreservationObservationAt(ctx, app.Env.Keychain(), origin, spec, root)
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
	checkAuthorization := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if fence != nil && !fence.current(ctx) || staged.authorize != nil && !staged.authorize(ctx) {
			return errReviewedChromeProfileChanged()
		}
		return nil
	}
	writeAuthorized := false
	if !staged.expiresAt.IsZero() {
		defer func() {
			if err != nil && !writeAuthorized && ctx.Err() != nil && !preparedCodexUnavailable(err) && !errors.Is(err, preservation.ErrIncomplete) {
				err = preparedCodexApplyCancelled()
			}
		}()
	}
	locks, err := app.acquireLocks([]string{constants.ToolCodex})
	if err != nil {
		return report, err
	}
	defer releaseLocks(locks)
	changed := errf(constants.ExitUnsafeRefused, "the Codex shared-config store or saved login changed during approval; no credential was applied").
		withReason(constants.ReloginReasonUnavailable)
	if err := checkAuthorization(); err != nil {
		return report, err
	}
	if !ad.BrowserCredentialMatches(staged.payload, expected, app.Now()) ||
		!bytes.Equal(registered, app.sharedCodexCapture(ctx, name)) ||
		app.recheckPreservationObservation(ctx, observed) != nil {
		return report, changed
	}
	checkOnly := func() error { return nil }
	write := func(checkPreservation func(func() error) error) error {
		targetErr := checkAuthorization()
		if targetErr == nil && app.recheckPreservationObservation(ctx, observed) != nil {
			targetErr = changed
		}
		if targetErr != nil {
			if err := checkPreservation(checkOnly); err != nil {
				return err
			}
			return targetErr
		}
		checkedPreservation := false
		err := writeManagedCodexCredentialAt(ctx, root, observed.source, staged.payload, func() error {
			targetErr := app.recheckPreservationObservation(ctx, observed)
			if targetErr == nil {
				targetErr = checkAuthorization()
			}
			checkedPreservation = true
			if err := checkPreservation(func() error {
				if targetErr != nil {
					return targetErr
				}
				if !staged.expiresAt.IsZero() && !app.Now().Before(staged.expiresAt) {
					return preparedCodexChanged()
				}
				if err := ctx.Err(); err != nil {
					return err
				}
				if (fence != nil && !fence.current(ctx)) || !observed.source.current(ctx) {
					return changed
				}
				return nil
			}); err != nil {
				return err
			}
			writeAuthorized = true
			return nil
		})
		if err == nil {
			return nil
		}
		if !checkedPreservation {
			if err := checkPreservation(checkOnly); err != nil {
				return err
			}
		}
		var commandErr *cmdError
		if errors.As(err, &commandErr) {
			return commandErr
		}
		if errors.Is(err, errPreservationCredentialChanged) || errors.Is(err, errPreservationMappingChanged) {
			return changed
		}
		return errf(constants.ExitSecretStore, "could not confirm the Codex shared-config credential update; preserved copies remain available")
	}
	if observed.live.Present {
		report.PreservationID, err = app.preserveAndWriteManagedCodexLogin(ctx, observed, fence, func(recheck func(func() error) error) (bool, error) {
			err := write(recheck)
			keepBackup := writeAuthorized || exitOf(err) == constants.ExitSecretStore ||
				errors.Is(err, changed) || !observed.source.current(ctx)
			return keepBackup, err
		})
	} else {
		err = write(func(authorize func() error) error { return authorize() })
	}
	if errors.Is(err, preservation.ErrDisplaced) {
		return report, changed
	}
	if err != nil {
		return report, err
	}
	result := sharedCodexReloginReport(name)
	result.PreservationID = report.PreservationID
	return result, nil
}
