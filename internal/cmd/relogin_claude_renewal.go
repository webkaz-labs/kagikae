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
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/state"
)

const (
	claudeRenewalLead   = 5 * time.Minute
	claudeRenewalBudget = 45 * time.Second
)

// Waiting for a renewal that Claude Code runs itself. claudeRenewalBudget's
// context bounds the attempt's wall-clock time: this wait, the version check
// (5 s), the Keychain, routing and namespace checks, and the wait for the
// client the attempt starts. A client still running when the budget ends
// reports retry-later and finishes under its guard.
const (
	claudeUpstreamRefreshLimit = 5 * time.Second
	claudeUpstreamRefreshPoll  = 250 * time.Millisecond
)

// The readers are fresh and non-interactive. managedLogin reads the selected
// login's item for its owner check; keychain reads comparison items. Provider
// namespace evidence covers the stock child's reads and write independently of
// both readers.
type claudeRenewalStores struct {
	managedLogin                func(context.Context, string, string) ([]byte, bool, error)
	keychain                    func(context.Context, string, string) ([]byte, bool, error)
	snapshot                    func(ctx context.Context, dir, ref string, root *guardedSourceRoot) ([]byte, bool, error)
	namespaceVerified           func(ctx context.Context, binary, home, service, account string) bool
	replacementIdentityVerified func(ctx context.Context, item []byte, workspace string) bool
	// writersStopped returns nil only when no writer that renews this data
	// root's Claude logins without Claude Code's renewal lock can run: older
	// kae builds that exchanged a grant directly, and the Claude Code releases
	// they launched. Normal builds leave it unset pending live acceptance.
	writersStopped func(ctx context.Context, dataDir string) error
}

// claudeRenewalRejection reports what kae read before starting a renewal that
// the provider rejected. It holds no token; state.json also records the
// identity digest.
type claudeRenewalRejection struct {
	AccessExpiresAt time.Time `json:"access_expires_at"`
	LoginEndsAt     time.Time `json:"login_ends_at,omitzero"`
}

type claudeRenewalOutcome struct {
	Status   string
	Rejected *claudeRenewalRejection
}

func runManagedClaudeRenewal(ctx context.Context, app *App, opts commonOpts, name string) int {
	ctx, stop := context.WithTimeout(ctx, claudeRenewalBudget)
	defer stop()
	outcome, err := app.renewManagedClaude(ctx, app.Paths, account.Account{Name: name}, opts.DryRun, nil, nil)
	if err != nil {
		return finish(opts, err)
	}
	status := outcome.Status
	if opts.Format == formatJSON {
		code := encodeJSON(managedClaudeReloginReport{
			SchemaVersion: constants.SchemaVersion, Tool: constants.ToolClaude, Account: name,
			Scope: constants.ReloginScopeSharedRun, Status: status, Rejected: outcome.Rejected,
		})
		if code == constants.ExitOK && outcome.Rejected != nil {
			return constants.ExitAuthMissing
		}
		return code
	}
	if outcome.Rejected != nil {
		reportMessage(msgf("The provider rejected the Claude login for claude/%s; %s", name, claudeReloginGuide(name)))
		return constants.ExitAuthMissing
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
	return app.Env.GOOS == "darwin" && app.claudeRenewal != nil && app.claudeRenewal.managedLogin != nil &&
		app.claudeRenewal.keychain != nil && app.claudeRenewal.snapshot != nil
}

func (app *App) renewManagedClaude(ctx context.Context, configured paths.Paths, selected account.Account, preview bool,
	authorize func(context.Context) bool, observeSnapshot func([]byte),
) (claudeRenewalOutcome, error) {
	if err := ctx.Err(); err != nil {
		return claudeRenewalOutcome{}, err
	}
	if !app.claudeRenewalSupported() {
		return claudeRenewalOutcome{}, errf(constants.ExitUnsupported, "managed Claude Keychain renewal requires macOS")
	}
	if err := app.requireConfig(); err != nil {
		return claudeRenewalOutcome{}, err
	}
	if !app.Config.ToolEnabled(constants.ToolClaude) {
		return claudeRenewalOutcome{}, errf(constants.ExitUnsupported, "Claude is disabled")
	}
	// Foreground renewal starts with an account name. The scheduler already
	// has a pinned root and the capture selected by its cursor.
	if app.claudeNativeData == nil {
		var err error
		app, err = app.withCanonicalClaudeData(ctx)
		if err != nil {
			return claudeRenewalOutcome{}, err
		}
	}
	if err := app.checkClaudeConfiguredData(configured.DataDir); err != nil {
		return claudeRenewalOutcome{}, err
	}
	name := selected.Name
	// A renamed account renews the login its earlier name made, in place.
	shared, generation, selectionErr := app.selectedClaudeLoginGeneration(name)
	unavailable := errf(constants.ExitUnsafeRefused, "cannot verify the selected Claude Keychain login for renewal").
		withReason(constants.ReloginReasonUnavailable)
	if authorize != nil && (!authorize(ctx) || app.checkClaudeConfiguredData(configured.DataDir) != nil) {
		return claudeRenewalOutcome{}, unavailable
	}
	held, guardLeases, err := app.acquireClaudeRenewalLocks(ctx, name, preview)
	if err != nil {
		return claudeRenewalOutcome{}, err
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
		return claudeRenewalOutcome{}, unavailable
	}
	if generation.path == "" {
		if err := app.checkReloginPreviewAccount(ctx, constants.ToolClaude, name); err != nil {
			return claudeRenewalOutcome{}, unavailable
		}
		current, err := app.selectedClaudeNativeGeneration(shared)
		if err != nil || current.path != "" || ctx.Err() != nil || app.checkClaudeConfiguredData(configured.DataDir) != nil {
			return claudeRenewalOutcome{}, unavailable
		}
		return claudeRenewalOutcome{}, claudeManagedLoginRequired(name)
	}
	home := generation.path
	specs, err := (claude.Claude{}).Artifacts(ctx, app.Env)
	spec, ok := specByName(specs, credentialArtifactName(constants.ToolClaude))
	if err != nil || !ok || spec.Kind != constants.KindKeychain || spec.Target != claude.KeychainService {
		return claudeRenewalOutcome{}, unavailable
	}
	service, keyAccount := claude.NativeConfigKeychainNamespace(home), spec.KeychainAccount
	if keyAccount == "" {
		return claudeRenewalOutcome{}, unavailable
	}
	capture, err := app.readAccountMetadata(ctx, constants.ToolClaude, name)
	if err != nil || capture.Tool != constants.ToolClaude || capture.Name != name || capture.CapturedAt.IsZero() ||
		(selected.Tool != "" && !sameClaudeRenewalCapture(selected, capture)) {
		return claudeRenewalOutcome{}, unavailable
	}
	stillSelected := func(ctx context.Context) bool {
		if ctx.Err() != nil || app.checkClaudeConfiguredData(configured.DataDir) != nil {
			return false
		}
		// Resolved again under the native lease a rename takes exclusively.
		if loginHome, err := app.claudeLoginHome(name); err != nil || loginHome != shared {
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
		return claudeRenewalOutcome{}, unavailable
	}
	if observeSnapshot != nil {
		if raw, ok := app.claudeRenewalSnapshot(ctx, capture, credentialArtifactName(constants.ToolClaude)); ok {
			observeSnapshot(raw)
		}
	}
	if !stillSelected(ctx) || !app.claudeRenewalRouting(ctx, home) {
		return claudeRenewalOutcome{}, unavailable
	}
	expectedIdentity := app.claudeRenewalCaptureIdentity(ctx, capture)
	if expectedIdentity == "" || claude.NativeConfigWorkspaceDigest(home) != expectedIdentity || !stillSelected(ctx) {
		return claudeRenewalOutcome{}, unavailable
	}
	// A client renewing this login itself would exchange the same grant. Read
	// the item after that renewal, so one it extended is not renewed again.
	upstreamBusy := func() error {
		return errf(constants.ExitLockBusy, "Claude Code is renewing the login for %s; retry shortly", name)
	}
	if !preview && !app.awaitClaudeUpstreamRefresh(ctx, home) {
		if err := ctx.Err(); err != nil {
			return claudeRenewalOutcome{}, err
		}
		return claudeRenewalOutcome{}, upstreamBusy()
	}
	raw, found, err := app.claudeRenewal.managedLogin(ctx, service, keyAccount)
	if err != nil {
		return claudeRenewalOutcome{}, keychainUnverified
	}
	before, valid := claude.ReadNativeRenewalGrant(raw)
	beforeDigest := sha256.Sum256(raw)
	if !found || !valid || before.LoginExpired(app.Now()) || claude.NativeConfigCredentialOwner(home, expectedIdentity, raw) != adapter.OwnerSame {
		return claudeRenewalOutcome{}, unavailable
	}
	var replacementDigest [sha256.Size]byte
	var replacementSeen, upstreamSeen bool
	verify := func(ctx context.Context, replaced bool) bool {
		// A client that started renewing this login after the wait would
		// renew the same grant as the client kae starts.
		if !replaced && !preview && claude.UpstreamRefreshHeld(home, time.Now()) {
			upstreamSeen = true
			return false
		}
		if !stillSelected(ctx) || !app.claudeRenewalRouting(ctx, home) ||
			claude.NativeConfigWorkspaceDigest(home) != expectedIdentity || !stillSelected(ctx) {
			return false
		}
		raw, found, err := app.claudeRenewal.managedLogin(ctx, service, keyAccount)
		digest := sha256.Sum256(raw)
		grant, valid := claude.ReadNativeRenewalGrant(raw)
		if err != nil || !found || !valid || grant.LoginExpired(app.Now()) ||
			claude.NativeConfigCredentialOwner(home, expectedIdentity, raw) != adapter.OwnerSame || !stillSelected(ctx) ||
			!app.claudeRenewalIndependent(ctx, capture, expectedIdentity, grant, keyAccount, home, service, configured) || !stillSelected(ctx) {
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
		current, found, err := app.claudeRenewal.managedLogin(ctx, service, keyAccount)
		if err != nil || !found || sha256.Sum256(current) != digest ||
			!app.claudeRenewalRouting(ctx, home) || !stillSelected(ctx) {
			return false
		}
		replacementDigest, replacementSeen = digest, true
		return true
	}
	if app.claudeRenewal.namespaceVerified == nil {
		return claudeRenewalOutcome{}, namespaceUnverified
	}
	binary, err := app.claudeBrowserPath()
	if err != nil {
		return claudeRenewalOutcome{}, namespaceUnverified
	}
	namespaceVerified := func(ctx context.Context) bool {
		return stillSelected(ctx) && app.claudeRenewal.namespaceVerified(ctx, binary, home, service, keyAccount)
	}
	if !namespaceVerified(ctx) {
		return claudeRenewalOutcome{}, namespaceUnverified
	}
	if app.claudeRenewal.replacementIdentityVerified == nil {
		return claudeRenewalOutcome{}, errf(constants.ExitUnsafeRefused, "cannot verify the user and workspace of a replacement Claude grant").
			withReason(constants.ReloginReasonManagedNamespaceUnverified)
	}
	if !verify(ctx, false) {
		if upstreamSeen {
			return claudeRenewalOutcome{}, upstreamBusy()
		}
		return claudeRenewalOutcome{}, unavailable
	}
	if !before.Due(app.Now(), claudeRenewalLead) {
		return claudeRenewalOutcome{Status: constants.ReloginWatchNotDue}, nil
	}
	if err := app.claudeRenewalWritersStopped(ctx); err != nil || !stillSelected(ctx) {
		return claudeRenewalOutcome{}, unavailable
	}
	if preview {
		return claudeRenewalOutcome{Status: constants.ReloginWatchRenewalDue}, nil
	}
	// The guard needs only the shared leases: Claude Code's own lock orders the
	// renewal against open sessions.
	started, err := claude.NativeConfigRenewal(ctx, binary, app.Env, home, guardLeases, func(ctx context.Context) bool {
		return namespaceVerified(ctx) && verify(ctx, false)
	}, func(ctx context.Context) bool {
		return (authorize == nil || authorize(ctx)) && stillSelected(ctx)
	})
	unconfirmed := errf(constants.ExitAuthMissing, "could not confirm Claude renewal in the selected Keychain item").
		withReason(constants.ReloginReasonManagedRefreshUnconfirmed)
	switch {
	case !started && upstreamSeen:
		return claudeRenewalOutcome{}, upstreamBusy()
	case !started:
		return claudeRenewalOutcome{}, unavailable
	case errors.Is(err, claude.ErrNativeConfigRenewalUnfinished):
		return claudeRenewalOutcome{}, upstreamBusy()
	case err != nil:
		return claudeRenewalOutcome{}, unconfirmed
	}
	if raw, found, err := app.claudeRenewal.managedLogin(ctx, service, keyAccount); err == nil && found &&
		claude.NativeRenewalGrantCleared(raw) && stillSelected(ctx) {
		// Claude Code signed the login out after the provider rejected the
		// grant. Leave the store as it is for the browser route.
		rejected := &claudeRenewalRejection{AccessExpiresAt: before.AccessExpiresAt(), LoginEndsAt: before.LoginEndsAt()}
		binding := ""
		if owner := app.claudeDeadlineOwner(ctx, capture, home); owner != "" {
			if revision, err := probeClaudeLoginRevision(app, ctx, configured.DataDir, name, owner); err == nil && !revision.Modified.IsZero() {
				binding = claudeLoginRejectedBinding(owner, revision)
			}
		}
		app.recordClaudeRenewalRejection(name, rejected, expectedIdentity, binding, false)
		return claudeRenewalOutcome{Status: constants.ReloginWatchReloginNeeded, Rejected: rejected}, nil
	}
	if namespaceVerified(ctx) && verify(ctx, true) {
		return claudeRenewalOutcome{Status: constants.ReloginWatchRefreshed}, nil
	}
	if raw, found, err := app.claudeRenewal.managedLogin(ctx, service, keyAccount); err == nil && found &&
		sha256.Sum256(raw) == beforeDigest && stillSelected(ctx) {
		return claudeRenewalOutcome{}, errf(constants.ExitLockBusy, "Claude Code did not renew the login for %s; retry later", name)
	}
	return claudeRenewalOutcome{}, unconfirmed
}

// recordClaudeRenewalRejection keeps the latest rejection for name in
// state.json, with the identity digest the reports leave out. fromStatus
// marks one read from a signed-out official status (state.ClaudeRenewalRejection).
func (app *App) recordClaudeRenewalRejection(name string, rejected *claudeRenewalRejection, identity, binding string, fromStatus bool) {
	_, err := app.mutateState(func(st *state.State) {
		if st.ClaudeRenewalRejections == nil {
			st.ClaudeRenewalRejections = map[string]state.ClaudeRenewalRejection{}
		}
		st.ClaudeRenewalRejections[name] = state.ClaudeRenewalRejection{
			At: app.Now().UTC(), AccessExpiresAt: rejected.AccessExpiresAt, LoginEndsAt: rejected.LoginEndsAt, IdentityDigest: identity,
			Binding: binding, FromStatus: fromStatus,
		}
	})
	if err != nil {
		warnf("could not record the rejected Claude renewal for claude/%s in the state file", name)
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

// acquireClaudeRenewalLocks returns every lease it holds and the shared ones a
// renewal's guard keeps while Claude Code runs. Open sessions hold the account
// and native leases shared too, so an attempt neither waits for them nor
// blocks their launches; the exclusive tool lease stays with this process.
func (app *App) acquireClaudeRenewalLocks(ctx context.Context, name string, preview bool) (held, guard []*lock.Lock, err error) {
	shared, exclusive := lock.AcquireShared, lock.Acquire
	if preview {
		dir, err := resolveCodexWatchRetryDir(ctx, app.Paths.LocksDir())
		if err != nil {
			return nil, nil, err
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
		return nil, nil, err
	}
	global, err := app.acquireNamed(exclusive, tool, "another kae process is switching %s; retry shortly", tool)
	if err != nil {
		lifecycle.Release()
		return nil, nil, err
	}
	account, err := app.acquireNamed(shared, claudeSharedRunLockName(name), claudeSharedRunBusy, name)
	if err != nil {
		lifecycle.Release()
		global.Release()
		return nil, nil, err
	}
	native, err := app.acquireClaudeNativeLease(ctx, name, true, preview)
	if err != nil {
		releaseLocks([]*lock.Lock{lifecycle, global, account})
		return nil, nil, err
	}
	return []*lock.Lock{lifecycle, global, account, native}, []*lock.Lock{lifecycle, account, native}, nil
}

// claudeRenewalWritersStopped checks that nothing renews this data root's
// logins without Claude Code's lock; see claudeRenewalStores.writersStopped.
func (app *App) claudeRenewalWritersStopped(ctx context.Context) error {
	if app.claudeRenewal.writersStopped == nil {
		return quotaSourceUnsafe
	}
	dir, err := app.claudeNativeDataDir()
	if err != nil {
		return err
	}
	return app.claudeRenewal.writersStopped(ctx, dir)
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
	return validateClaudeAuthSettingsFiles(ctx, claudeAuthNative, app.claudeKaeReferenceFile(),
		filepath.Join(home, "settings.json"), filepath.Join(home, "settings.local.json"),
		filepath.Join(global, "settings.json"), filepath.Join(global, "settings.local.json")) == nil
}

func (app *App) claudeRenewalIndependent(ctx context.Context, capture account.Account, expectedIdentity string, grant claude.NativeRenewalGrant,
	keyAccount, selectedHome, selectedService string, configured paths.Paths,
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
	dirs, err := app.claudeRenewalComparisonDirs(ctx, configured, capture.Name, selectedHome)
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
