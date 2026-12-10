package cmd

import (
	"context"
	"crypto/sha256"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/paths"
)

const (
	claudeRenewalLead   = 5 * time.Minute
	claudeRenewalBudget = 45 * time.Second
)

// Waiting for a renewal that Claude Code runs itself. claudeRenewalBudget's
// context bounds the attempt's wall-clock time. Its timed steps are this wait,
// the version check (5 s), the exchange (25 s), the guard's exit wait (up to
// 3 s) and the status readback (8 s), 46 s in all, besides the Keychain,
// routing and namespace checks. A run that uses every step's limit therefore
// ends before its readback and reports managed_refresh_unconfirmed; the grant
// is not lost, since the exchange itself still completes under its guard.
const (
	claudeUpstreamRefreshLimit = 5 * time.Second
	claudeUpstreamRefreshPoll  = 250 * time.Millisecond
)

// The readers are fresh and non-interactive. Provider namespace evidence
// covers the stock child's reads and write independently of the local reader.
type claudeRenewalStores struct {
	keychain                    func(context.Context, string, string) ([]byte, bool, error)
	snapshot                    func(ctx context.Context, dir, ref string, root *guardedSourceRoot) ([]byte, bool, error)
	namespaceVerified           func(ctx context.Context, binary, home, service, account string) bool
	replacementIdentityVerified func(ctx context.Context, item []byte, workspace string) bool
	// Supplies all prior state roots for this data root, with older writers stopped.
	legacyStateRoots func(ctx context.Context, dataDir string) ([]string, error)
}

var errClaudeRenewalReserved = l10n.Errorf("this Claude grant already has a renewal reservation")

func runManagedClaudeRenewal(ctx context.Context, app *App, opts commonOpts, name string) int {
	ctx, stop := context.WithTimeout(ctx, claudeRenewalBudget)
	defer stop()
	status, err := app.renewManagedClaude(ctx, app.Paths, account.Account{Name: name}, opts.DryRun, nil, nil)
	if err != nil {
		return finish(opts, err)
	}
	if opts.Format == formatJSON {
		return encodeJSON(managedClaudeReloginReport{
			SchemaVersion: constants.SchemaVersion, Tool: constants.ToolClaude, Account: name,
			Scope: constants.ReloginScopeSharedRun, Status: status,
		})
	}
	row := reloginWatchRow{Status: status}
	if status == constants.ReloginWatchRenewalDue {
		reportf("Claude access-token renewal is due for claude/%s.", name)
	} else {
		reportf("Claude renewal for %s [%s]", name, row.statusLabel())
	}
	return constants.ExitOK
}

func (app *App) claudeRenewalSupported() bool {
	return app.Env.GOOS == "darwin" && app.claudeRenewal != nil &&
		app.claudeRenewal.keychain != nil && app.claudeRenewal.snapshot != nil
}

func (app *App) renewManagedClaude(ctx context.Context, configured paths.Paths, selected account.Account, preview bool,
	authorize func(context.Context) bool, observeSnapshot func([]byte),
) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if !app.claudeRenewalSupported() {
		return "", errf(constants.ExitUnsupported, "managed Claude Keychain renewal requires macOS")
	}
	if err := app.requireConfig(); err != nil {
		return "", err
	}
	if !app.Config.ToolEnabled(constants.ToolClaude) {
		return "", errf(constants.ExitUnsupported, "Claude is disabled")
	}
	// Foreground renewal starts with an account name. The scheduler already
	// has a pinned root and the capture selected by its cursor.
	if app.claudeNativeData == nil {
		var err error
		app, err = app.withCanonicalClaudeData(ctx)
		if err != nil {
			return "", err
		}
	}
	if err := app.checkClaudeConfiguredData(configured.DataDir); err != nil {
		return "", err
	}
	name := selected.Name
	shared := app.Paths.ClaudeSharedRunDir(name)
	generation, selectionErr := app.selectedClaudeNativeGeneration(shared)
	unavailable := errf(constants.ExitUnsafeRefused, "cannot verify the selected Claude Keychain login for renewal").
		withReason(constants.ReloginReasonUnavailable)
	if authorize != nil && (!authorize(ctx) || app.checkClaudeConfiguredData(configured.DataDir) != nil) {
		return "", unavailable
	}
	held, err := app.acquireClaudeRenewalLocks(ctx, name, preview)
	if err != nil {
		return "", err
	}
	defer func() {
		for _, lease := range held {
			lease.Close()
		}
	}()

	keychainUnverified := errf(constants.ExitUnsafeRefused, "cannot verify a silent read of the selected Claude login from the ordinary login Keychain").
		withReason(constants.ReloginReasonManagedKeychainUnverified)
	namespaceUnverified := errf(constants.ExitUnsafeRefused, "cannot verify which Keychain namespace Claude Code uses for the renewal exchange").
		withReason(constants.ReloginReasonManagedNamespaceUnverified)
	if selectionErr != nil {
		return "", unavailable
	}
	if generation.path == "" {
		if err := app.checkReloginPreviewAccount(ctx, constants.ToolClaude, name); err != nil {
			return "", unavailable
		}
		current, err := app.selectedClaudeNativeGeneration(shared)
		if err != nil || current.path != "" || ctx.Err() != nil || app.checkClaudeConfiguredData(configured.DataDir) != nil {
			return "", unavailable
		}
		return "", errf(constants.ExitUnsafeRefused, "no managed Claude login is selected; run kae relogin claude %s --scope shared-config to enroll one", name).
			withReason(constants.ReloginReasonManagedLoginRequired)
	}
	home := generation.path
	specs, err := (claude.Claude{}).Artifacts(ctx, app.Env)
	spec, ok := specByName(specs, credentialArtifactName(constants.ToolClaude))
	if err != nil || !ok || spec.Kind != constants.KindKeychain || spec.Target != claude.KeychainService {
		return "", unavailable
	}
	service, keyAccount := claude.NativeConfigKeychainNamespace(home), spec.KeychainAccount
	if keyAccount == "" {
		return "", unavailable
	}
	capture, err := app.readAccountMetadata(ctx, constants.ToolClaude, name)
	if err != nil || capture.Tool != constants.ToolClaude || capture.Name != name || capture.CapturedAt.IsZero() ||
		(selected.Tool != "" && !sameClaudeRenewalCapture(selected, capture)) {
		return "", unavailable
	}
	stillSelected := func(ctx context.Context) bool {
		if ctx.Err() != nil || app.checkClaudeConfiguredData(configured.DataDir) != nil {
			return false
		}
		current, err := app.selectedClaudeNativeGeneration(shared)
		if err != nil || current.path != home || !generation.matches(current.dir) {
			return false
		}
		currentCapture, err := app.readAccountMetadata(ctx, capture.Tool, name)
		return err == nil && sameClaudeRenewalCapture(capture, currentCapture)
	}
	if !stillSelected(ctx) {
		return "", unavailable
	}
	if observeSnapshot != nil {
		if raw, ok := app.claudeRenewalSnapshot(ctx, capture, credentialArtifactName(constants.ToolClaude)); ok {
			observeSnapshot(raw)
		}
	}
	if !stillSelected(ctx) || !app.claudeRenewalRouting(ctx, home) {
		return "", unavailable
	}
	expectedIdentity := app.claudeRenewalCaptureIdentity(ctx, capture)
	if expectedIdentity == "" || claude.NativeConfigWorkspaceDigest(home) != expectedIdentity || !stillSelected(ctx) {
		return "", unavailable
	}
	// A client renewing this login itself would exchange the same grant. Read
	// the item after that renewal, so one it extended is not renewed again.
	upstreamBusy := func() error {
		return errf(constants.ExitLockBusy, "Claude Code is renewing the login for %s; retry shortly", name)
	}
	if !preview && !app.awaitClaudeUpstreamRefresh(ctx, home) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		return "", upstreamBusy()
	}
	raw, found, err := app.claudeRenewal.keychain(ctx, service, keyAccount)
	if err != nil {
		return "", keychainUnverified
	}
	before, valid := claude.ReadNativeRenewalGrant(raw)
	beforeDigest := sha256.Sum256(raw)
	if !found || !valid || before.LoginExpired(app.Now()) {
		return "", unavailable
	}
	var replacementDigest [sha256.Size]byte
	var replacementSeen, upstreamSeen bool
	verify := func(ctx context.Context, replaced bool) bool {
		// A renewal that started after the wait would exchange the same grant.
		if !replaced && !preview && claude.UpstreamRefreshHeld(home, time.Now()) {
			upstreamSeen = true
			return false
		}
		if !stillSelected(ctx) || !app.claudeRenewalRouting(ctx, home) ||
			claude.NativeConfigWorkspaceDigest(home) != expectedIdentity || !stillSelected(ctx) {
			return false
		}
		raw, found, err := app.claudeRenewal.keychain(ctx, service, keyAccount)
		digest := sha256.Sum256(raw)
		grant, valid := claude.ReadNativeRenewalGrant(raw)
		if err != nil || !found || !valid || grant.LoginExpired(app.Now()) || !stillSelected(ctx) ||
			!app.claudeRenewalIndependent(ctx, capture, expectedIdentity, grant, keyAccount, service, configured) || !stillSelected(ctx) {
			return false
		}
		if !replaced {
			return digest == beforeDigest
		}
		if !before.ReplacedBy(grant) || grant.Due(app.Now(), claudeRenewalLead) ||
			(replacementSeen && replacementDigest != digest) ||
			!app.claudeRenewal.replacementIdentityVerified(ctx, raw, expectedIdentity) || !stillSelected(ctx) {
			return false
		}
		current, found, err := app.claudeRenewal.keychain(ctx, service, keyAccount)
		if err != nil || !found || sha256.Sum256(current) != digest ||
			!app.claudeRenewalRouting(ctx, home) || !stillSelected(ctx) {
			return false
		}
		replacementDigest, replacementSeen = digest, true
		return true
	}
	if app.claudeRenewal.namespaceVerified == nil {
		return "", namespaceUnverified
	}
	binary, err := app.claudeBrowserPath()
	if err != nil {
		return "", namespaceUnverified
	}
	namespaceVerified := func(ctx context.Context) bool {
		return stillSelected(ctx) && app.claudeRenewal.namespaceVerified(ctx, binary, home, service, keyAccount)
	}
	if !namespaceVerified(ctx) {
		return "", namespaceUnverified
	}
	if app.claudeRenewal.replacementIdentityVerified == nil {
		return "", errf(constants.ExitUnsafeRefused, "cannot verify the user and workspace of a replacement Claude grant").
			withReason(constants.ReloginReasonManagedNamespaceUnverified)
	}
	if !verify(ctx, false) {
		if upstreamSeen {
			return "", upstreamBusy()
		}
		return "", unavailable
	}
	if !before.Due(app.Now(), claudeRenewalLead) {
		return constants.ReloginWatchNotDue, nil
	}
	marker := "claude-renewal-" + before.ReservationID()
	alreadyReserved := errf(constants.ExitUnsafeRefused, "this Claude grant already has a renewal reservation").
		withReason(constants.ReloginReasonManagedRefreshUnconfirmed)
	legacy, err := app.claudeRenewalReservation(ctx, marker)
	if errors.Is(err, errClaudeRenewalReserved) {
		return "", alreadyReserved
	}
	if err != nil || !stillSelected(ctx) {
		return "", unavailable
	}
	if legacy {
		if !preview {
			if err := app.reserveClaudeRenewal(ctx, marker); err != nil && !errors.Is(err, errClaudeRenewalReserved) {
				return "", unavailable
			}
		}
		return "", alreadyReserved
	}
	if preview {
		return constants.ReloginWatchRenewalDue, nil
	}
	var reservedHere bool
	reserved, err := claude.NativeConfigRenewal(ctx, binary, app.Env, home, before, held, func() error {
		legacy, err := app.claudeRenewalReservation(ctx, marker)
		if err != nil {
			return err
		}
		if !stillSelected(ctx) {
			return unavailable
		}
		err = app.reserveClaudeRenewal(ctx, marker)
		if legacy && err == nil {
			return errClaudeRenewalReserved
		}
		reservedHere = err == nil
		return err
	}, func(ctx context.Context, replaced bool) bool {
		return namespaceVerified(ctx) && verify(ctx, replaced)
	}, func(ctx context.Context) bool {
		return (authorize == nil || authorize(ctx)) && stillSelected(ctx)
	})
	switch {
	case err == nil:
		return constants.ReloginWatchRefreshed, nil
	case errors.Is(err, errClaudeRenewalReserved):
		return "", alreadyReserved
	// Only the check before the exchange sees an upstream renewal, so this
	// attempt sent no grant and its own reservation can go.
	case reserved && upstreamSeen && reservedHere && app.releaseClaudeRenewal(ctx, marker) == nil:
		return "", upstreamBusy()
	case reserved:
		return "", errf(constants.ExitAuthMissing, "could not confirm Claude renewal in the selected Keychain item").
			withReason(constants.ReloginReasonManagedRefreshUnconfirmed)
	case upstreamSeen:
		return "", upstreamBusy()
	default:
		return "", unavailable
	}
}

// awaitClaudeUpstreamRefresh waits while Claude Code holds its renewal lock in
// dir and reports whether the lock was released. It counts polls rather than
// reading the clock so App.sleepForTest controls it; the lock's file times are
// compared with the wall clock. It stops early when ctx ends.
func (app *App) awaitClaudeUpstreamRefresh(ctx context.Context, dir string) bool {
	for waited := time.Duration(0); claude.UpstreamRefreshHeld(dir, time.Now()); waited += claudeUpstreamRefreshPoll {
		if waited >= claudeUpstreamRefreshLimit {
			return false
		}
		app.sleep(ctx, claudeUpstreamRefreshPoll)
		if ctx.Err() != nil {
			return false
		}
	}
	return true
}

func sameClaudeRenewalCapture(a, b account.Account) bool {
	return a.Tool == b.Tool && a.Name == b.Name && a.CapturedAt.Equal(b.CapturedAt) &&
		a.ClaudeIdentityDigest == b.ClaudeIdentityDigest && maps.Equal(a.Artifacts, b.Artifacts)
}

func (app *App) acquireClaudeRenewalLocks(ctx context.Context, name string, preview bool) ([]*lock.Lock, error) {
	shared, exclusive := lock.AcquireShared, lock.Acquire
	if preview {
		dir, err := resolveCodexWatchRetryDir(ctx, app.Paths.LocksDir())
		if err != nil {
			return nil, err
		}
		openExisting := func(acquire func(*os.File) (*lock.Lock, error)) func(string, string) (*lock.Lock, error) {
			return func(_, name string) (*lock.Lock, error) {
				source := quotaSourceFile{allowMissingParent: true}
				file, err := source.open(ctx, lock.Path(dir, name), true, nil, false)
				if errors.Is(err, fs.ErrNotExist) && source.current(ctx) {
					return nil, nil
				}
				if err != nil {
					return nil, err
				}
				return acquire(file)
			}
		}
		shared, exclusive = openExisting(lock.AcquireSharedFile), openExisting(lock.AcquireFile)
	}
	const tool = constants.ToolClaude
	lifecycle, err := app.acquireNamed(shared, isolationLifecycleLockName(tool),
		"another kae process is changing %s isolated account paths; retry shortly", tool)
	if err != nil {
		return nil, err
	}
	global, err := app.acquireNamed(exclusive, tool, "another kae process is switching %s; retry shortly", tool)
	if err != nil {
		lifecycle.Release()
		return nil, err
	}
	account, err := app.acquireNamed(exclusive, claudeSharedRunLockName(name), claudeSharedRunBusy, name)
	if err != nil {
		lifecycle.Release()
		global.Release()
		return nil, err
	}
	held := []*lock.Lock{lifecycle, global, account}
	native, err := app.acquireClaudeNativeLease(ctx, name, false, preview)
	if err != nil {
		releaseLocks(held)
		return nil, err
	}
	return append(held, native), nil
}

func (app *App) claudeRenewalCaptureIdentity(ctx context.Context, capture account.Account) string {
	if capture.ClaudeIdentityDigest != "" {
		return capture.ClaudeIdentityDigest
	}
	raw, ok := app.claudeRenewalSnapshot(ctx, capture, claude.OAuthIdentityArtifact)
	if !ok {
		return ""
	}
	return claude.OAuthIdentityDigest(raw)
}

func (app *App) claudeRenewalSnapshot(ctx context.Context, capture account.Account, name string) ([]byte, bool) {
	art := capture.Artifacts[name]
	if !art.Present || art.SecretRef != account.SecretRef(capture.Tool, capture.Name, name) {
		return nil, false
	}
	dir, err := app.claudeNativeDataDir()
	if err != nil {
		return nil, false
	}
	roots := app.Paths
	roots.DataDir = dir
	raw, found, err := app.claudeRenewal.snapshot(ctx, roots.SecretsDir(), art.SecretRef, app.claudeNativeData)
	return raw, found && err == nil
}

func (app *App) claudeRenewalRouting(ctx context.Context, home string) bool {
	if claudeNativeRoutingOverride(app.Env) || len((claude.Claude{}).CredentialOverrideWarnings(app.Env)) != 0 ||
		checkClaudeNativePolicy(app.Env.GOOS) != nil || checkClaudeNativeFiles(home) != nil {
		return false
	}
	if _, err := os.Lstat(filepath.Join(home, ".credentials.json")); !errors.Is(err, fs.ErrNotExist) {
		return false
	}
	global := app.realToolHome(constants.ToolClaude)
	return validateClaudeAuthSettingsFiles(ctx, claudeAuthNative,
		filepath.Join(home, "settings.json"), filepath.Join(home, "settings.local.json"),
		filepath.Join(global, "settings.json"), filepath.Join(global, "settings.local.json")) == nil
}

func (app *App) claudeRenewalIndependent(ctx context.Context, capture account.Account, expectedIdentity string, grant claude.NativeRenewalGrant,
	keyAccount, selectedService string, configured paths.Paths,
) bool {
	if app.claudeRenewalCaptureIdentity(ctx, capture) != expectedIdentity {
		return false
	}
	artifact := credentialArtifactName(constants.ToolClaude)
	kind := capture.Artifacts[artifact].Kind
	raw, ok := app.claudeRenewalSnapshot(ctx, capture, artifact)
	if !ok || (kind != constants.KindKeychain && kind != constants.KindJSONPointer) ||
		!grant.IndependentOf(raw, kind == constants.KindKeychain) {
		return false
	}
	dirs, err := app.claudeRenewalComparisonDirs(ctx, configured, capture.Name)
	if err != nil {
		return false
	}
	services := []string{claude.KeychainService}
	for _, dir := range dirs {
		services = append(services, claude.NativeConfigKeychainNamespace(dir))
	}
	seen := make(map[string]bool)
	for _, service := range services {
		if service == selectedService {
			return false
		}
		if seen[service] {
			continue
		}
		seen[service] = true
		raw, found, err := app.claudeRenewal.keychain(ctx, service, keyAccount)
		if err != nil || (found && !grant.IndependentOf(raw, true)) {
			return false
		}
	}
	clear(seen)
	globalHome := app.realToolHome(constants.ToolClaude)
	for i, dir := range append(dirs, globalHome) {
		dir, err := resolveCodexWatchRetryDir(ctx, dir)
		if err != nil {
			return false
		}
		if seen[dir] {
			continue
		}
		seen[dir] = true
		source := quotaSourceFile{allowMissingParent: true}
		if i < len(dirs) {
			source.root = app.claudeNativeData
		}
		raw, err := source.read(ctx, filepath.Join(dir, ".credentials.json"), true)
		if !source.current(ctx) || (!errors.Is(err, fs.ErrNotExist) && (err != nil || !grant.IndependentOf(raw, true))) {
			return false
		}
	}
	return ctx.Err() == nil
}
