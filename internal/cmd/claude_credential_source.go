package cmd

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/secret"
	"github.com/webkaz-labs/kagikae/internal/state"
)

// credentialSource selects what a route's credential variable points at
// (docs/ADAPTERS.md § Managed login source).
type credentialSource uint8

const (
	// credentialSourceStore is the account's credential store (credentialEntry),
	// for a binding or a home that does not use a managed login.
	credentialSourceStore credentialSource = iota
	// credentialSourceManaged is the generation of the account's managed Claude
	// login that its selector names.
	credentialSourceManaged
)

// resolveCredentialEntry returns the credential entry of tool/account from
// source. The managed entry is the exact selected generation path: Claude names
// the Keychain item from a hash of that path, so no stable link can stand in for
// it. An account with no selected managed login is refused rather than given its
// store. A caller that renders the result holds the account's relogin lease, so
// the selection cannot change before the binding is recorded.
func (app *App) resolveCredentialEntry(ctx context.Context, tool, account string, source credentialSource) (envDir, bool, error) {
	if source == credentialSourceStore {
		entry, ok := app.credentialEntry(tool, account)
		return entry, ok, nil
	}
	if tool != constants.ToolClaude || !config.ValidFileName(account) {
		return envDir{}, false, errf(constants.ExitUnsupported, "only a Claude account can use a managed login as its credential source")
	}
	st, err := app.loadClaudeLoginState()
	if err != nil {
		return envDir{}, false, err
	}
	var generation guardedSourceRoot
	canonical, err := app.canonicalClaudeApp(ctx)
	if err == nil {
		var loginHome string
		if loginHome, err = claudeLoginHomeIn(canonical.Paths, st, account); err != nil {
			return envDir{}, false, err
		}
		generation, err = canonical.selectedClaudeNativeGeneration(loginHome)
	}
	// A data directory that does not exist yet holds no managed login either.
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return envDir{}, false, err
	}
	if generation.path == "" {
		return envDir{}, false, app.claudeManagedLoginRequiredHere(ctx, account)
	}
	return envDir{credentialEnvVar(tool), generation.path}, true, nil
}

// resolveClaudeAdoption resolves account's selected generation for a binding
// and refuses it unless it signs in as the account captured under the name:
// a name freed after a rename can hold generations of the account that used
// it before. read decides whether a capture that records no digest is read
// from the secret backend; claudeIdentityRecorded leaves that capture to the
// apply, so a preview never opens the backend.
func (app *App) resolveClaudeAdoption(ctx context.Context, account string, read claudeIdentityRead) (envDir, error) {
	entry, _, err := app.resolveCredentialEntry(ctx, constants.ToolClaude, account, credentialSourceManaged)
	if err != nil {
		return envDir{}, err
	}
	return entry, app.checkClaudeAdoptionIdentity(ctx, account, entry.dir, read)
}

// checkClaudeAdoptionIdentity compares the identity home, a generation, signs
// in as with the one claude/account's capture records. A generation without
// one, or another account's, takes a login of the account's own; a capture
// known to record none takes a new capture, and one whose identity is out of
// reach now, as with a busy secret backend, takes another try first.
func (app *App) checkClaudeAdoptionIdentity(ctx context.Context, account, home string, read claudeIdentityRead) error {
	enroll := claudeReloginCommand(account)
	actual := claudeadapter.NativeConfigWorkspaceDigest(home)
	if actual == "" {
		return errf(constants.ExitUnsafeRefused,
			"the managed Claude login selected for claude/%s names no account kae can read; to enroll its own, run: %s", account, enroll).
			withReason(constants.ReloginReasonOwnershipUnverified).withClaudeRelogin(account)
	}
	expected, saved := app.savedClaudeIdentity(ctx, account, read)
	if expected == "" {
		if saved && read == claudeIdentityRecorded {
			return nil
		}
		if err := app.checkClaudeIdentityRecorded(ctx, account); err != nil {
			return err
		}
		_, remedy := app.claudeRecaptureRemedy(account)
		return errf(constants.ExitUnsafeRefused, "kae could not read the account identity saved for claude/%s to compare its managed Claude login with; run the command again, and if it still fails, capture the account again: %s", account, remedy).
			withReason(constants.RunAuthUnverified)
	}
	if actual != expected {
		return claudeLoginOfAnotherAccount(account)
	}
	return nil
}

// claudeIdentityUnrecorded is the refusal to use the managed login of an account
// whose capture gives no identity to compare it with; callers pick the exit code and
// reason.
func (app *App) claudeIdentityUnrecorded(exit int, account string) *cmdError {
	recapture, remedy := app.claudeRecaptureRemedy(account)
	return errf(exit, "kae has no account identity for claude/%s to compare its managed Claude login with; capture the account again: %s", account, remedy).
		withClaudeRecapture(recapture)
}

func claudeLoginOfAnotherAccount(account string) error {
	return errf(constants.ExitUnsafeRefused,
		"the managed Claude login selected for claude/%s signs in as another account; to enroll its own, run: %s", account, claudeReloginCommand(account)).
		withReason(constants.ReloginReasonOwnershipMismatch).withClaudeRelogin(account)
}

func claudeManagedLoginRequired(account string) error {
	return claudeManagedLoginMissing(constants.ExitUnsafeRefused, account).withReason(constants.ReloginReasonManagedLoginRequired)
}

// claudeManagedLoginMissing is the refusal for an account with no managed
// login yet, naming the re-login that enrolls one; callers pick the exit code
// and reason.
func claudeManagedLoginMissing(exit int, account string) *cmdError {
	return errf(exit, "claude/%s has no managed login kae can use yet; %s", account, claudeReloginGuide(account)).
		withClaudeRelogin(account)
}

// claudeManagedLoginRequiredHere is claudeManagedLoginRequired where kae can enroll a
// managed login; elsewhere it names no re-login, which would not enroll one there.
func (app *App) claudeManagedLoginRequiredHere(ctx context.Context, account string) error {
	return app.claudeManagedLoginMissingHere(ctx, constants.ExitUnsafeRefused, account).withReason(constants.ReloginReasonManagedLoginRequired)
}

// claudeManagedLoginMissingHere is claudeManagedLoginMissing where kae can enroll a
// managed login (claudeManagedLoginPlatform); elsewhere it says where one is enrolled.
// The re-login refuses a capture that records no identity, so for that account it names
// the capture that comes first.
func (app *App) claudeManagedLoginMissingHere(ctx context.Context, exit int, account string) *cmdError {
	if !app.claudeManagedLoginPlatform() {
		return errf(exit, "claude/%s has no managed login kae can use; kae enrolls managed logins only on macOS", account)
	}
	if recorded, err := app.claudeCaptureRecordsIdentity(ctx, account); err != nil || recorded {
		return claudeManagedLoginMissing(exit, account)
	}
	recapture, remedy := app.claudeRecaptureRemedy(account)
	return errf(exit, "claude/%s has no managed login kae can use yet, and kae has no account identity to compare a new one with; first capture the account again: %s; after that, run: %s",
		account, remedy, claudeReloginCommand(account)).
		withClaudeRecapture(recapture)
}

// claudeCaptureRecordsIdentity reports whether claude/account's capture saved an
// identity, going by its metadata alone: a record from before the digest was kept says
// only that one was saved.
func (app *App) claudeCaptureRecordsIdentity(ctx context.Context, account string) (bool, error) {
	record, err := app.readAccountMetadata(ctx, constants.ToolClaude, account)
	return err == nil && claudeRecordHasIdentity(record), err
}

// claudeRecordHasIdentity is claudeCaptureRecordsIdentity for a record already read.
func claudeRecordHasIdentity(record account.Account) bool {
	return record.ClaudeIdentityDigest != "" || record.Artifacts[claudeadapter.OAuthIdentityArtifact].Present
}

// checkClaudeIdentityRecorded refuses to compare a managed login with an account whose
// capture is known to record no identity. A record it cannot read is left to the caller.
func (app *App) checkClaudeIdentityRecorded(ctx context.Context, account string) error {
	if recorded, err := app.claudeCaptureRecordsIdentity(ctx, account); err != nil || recorded {
		return nil
	}
	return app.claudeIdentityUnrecorded(constants.ExitUnsafeRefused, account).withReason(constants.ReloginReasonOwnershipUnverified)
}

// claudeSwitchNeedsManagedLogin reports whether kae use claude refuses an account
// without a managed login and the re-login that enrolls one can run here: Claude is
// enabled, the platform has managed logins, and the environment does not block it.
func (app *App) claudeSwitchNeedsManagedLogin() bool {
	return slices.Contains(app.enabledTools(), constants.ToolClaude) &&
		app.claudeManagedLoginPlatform() && app.claudeManagedReloginAvailable()
}

// claudeAccountsWithoutManagedLogin is the part of accounts a claude switch would
// refuse for want of a managed login (claudeManagedLoginRequiredHere) and
// kae relogin claude would give one, in order. Left out are an account whose
// selection cannot be read, which the commands that use it report, and one whose
// capture records no identity, which that re-login refuses. The everyday listings call
// it, so it goes by the record alone and never opens the secret backend.
func (app *App) claudeAccountsWithoutManagedLogin(ctx context.Context, accounts []string) []string {
	if len(accounts) == 0 || !app.claudeSwitchNeedsManagedLogin() {
		return nil
	}
	var missing []string
	for _, account := range accounts {
		_, _, err := app.resolveCredentialEntry(ctx, constants.ToolClaude, account, credentialSourceManaged)
		var refusal *cmdError
		if !errors.As(err, &refusal) || refusal.reason != constants.ReloginReasonManagedLoginRequired {
			continue
		}
		if recorded, _ := app.claudeCaptureRecordsIdentity(ctx, account); recorded {
			missing = append(missing, account)
		}
	}
	return missing
}

// printClaudeManagedLoginNote says ahead of the switch what claudeManagedLoginRequired
// would refuse it for, and lists the re-login of each account. JSON reports carry no
// such line: doctor's managed_login_missing does.
func printClaudeManagedLoginNote(accounts []string) {
	if len(accounts) == 0 {
		return
	}
	reportf("kae use cannot switch to a Claude account without a managed login; to sign in, run:")
	for _, account := range accounts {
		fmt.Println("  " + claudeReloginCommand(account))
	}
}

// claudeManagedLoginChecks is doctor's managed_login_missing finding per registered
// Claude account.
func (app *App) claudeManagedLoginChecks(ctx context.Context, toolFilter string) []adapter.Check {
	if toolFilter != "" && toolFilter != constants.ToolClaude {
		return nil
	}
	var checks []adapter.Check
	for _, account := range app.claudeAccountsWithoutManagedLogin(ctx, app.registeredClaudeAccounts()) {
		checks = append(checks, adapter.Check{
			Tool: constants.ToolClaude, Code: constants.CheckManagedLoginMissing, Status: constants.StatusWarn,
			Message: l10n.Of(claudeManagedLoginMissing(constants.ExitUnsafeRefused, account)), ReloginCommand: claudeReloginArgv(account),
		})
	}
	return checks
}

// registeredClaudeAccounts names the registered Claude accounts, or none when they
// cannot be listed: its callers only add guidance to a report.
func (app *App) registeredClaudeAccounts() []string {
	accounts, err := account.ListForTool(app.Paths.AccountsDir(), constants.ToolClaude)
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(accounts))
	for _, acc := range accounts {
		names = append(names, acc.Name)
	}
	return names
}

func claudeNotBound(dir, account string) error {
	return errf(constants.ExitUnsafeRefused, "%s is not bound to %s/%s; run kae pin there first", dir, constants.ToolClaude, account)
}

func (app *App) canonicalClaudeApp(ctx context.Context) (*App, error) {
	if app.claudeNativeData != nil {
		return app, nil
	}
	canonical, err := app.withCanonicalClaudeData(ctx)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if err != nil {
		return nil, errf(constants.ExitUnsafeRefused, "cannot verify the selected Claude login directory")
	}
	return canonical, nil
}

// withConfiguredData is the inverse of withCanonicalClaudeData for writers whose
// output names kae's data directory as configured: the global fragment spells
// homes the way every other writer of it does.
func (app *App) withConfiguredData(dir string) *App {
	scoped := *app
	scoped.Paths.DataDir = dir
	scoped.claudeNativeData = nil
	return &scoped
}

// dropStaleGlobalManagedBinding removes the global record once state.synced no
// longer names its account. mutateSyncedWithRegenerator calls it for every
// synced write.
func dropStaleGlobalManagedBinding(st *state.State) bool {
	record, ok := st.ClaudeManagedBindings[constants.ClaudeManagedBindingGlobal]
	if !ok || st.Synced[constants.ToolClaude] == record.Account {
		return false
	}
	deleteClaudeManagedBinding(st, constants.ClaudeManagedBindingGlobal)
	return true
}

func setClaudeManagedBinding(st *state.State, key string, record state.ClaudeManagedBinding) {
	if st.ClaudeManagedBindings == nil {
		st.ClaudeManagedBindings = map[string]state.ClaudeManagedBinding{}
	}
	st.ClaudeManagedBindings[key] = record
}

func deleteClaudeManagedBinding(st *state.State, key string) {
	delete(st.ClaudeManagedBindings, key)
	if len(st.ClaudeManagedBindings) == 0 {
		st.ClaudeManagedBindings = nil
	}
}

// claudeManagedAdoption is the shared start of everything that writes a reference
// to account's selected generation: it takes the account's relogin lease shared,
// which a selection change holds exclusively, then its native lease shared, and
// resolves the generation under them. The caller releases them once the reference
// is written.
func (app *App) claudeManagedAdoption(ctx context.Context, account string) (envDir, func(), error) {
	return app.useClaudeManagedLogin(ctx, account, true)
}

// useClaudeManagedLogin is claudeManagedAdoption; without writes it takes only the
// native lease, for a child that uses the generation and writes no reference to it.
// Such a child can stay open for days, and must not keep a relogin waiting.
func (app *App) useClaudeManagedLogin(ctx context.Context, account string, writes bool) (envDir, func(), error) {
	canonical, err := app.canonicalClaudeApp(ctx)
	if errors.Is(err, fs.ErrNotExist) {
		return envDir{}, nil, app.claudeManagedLoginRequiredHere(ctx, account)
	}
	if err != nil {
		return envDir{}, nil, err
	}
	var relogin *lock.Lock
	if writes {
		if relogin, err = canonical.acquireClaudeReloginLease(ctx, account, true, false); err != nil {
			return envDir{}, nil, err
		}
	}
	lease, err := canonical.acquireClaudeNativeLease(ctx, account, true, false)
	if err != nil {
		relogin.Release()
		return envDir{}, nil, err
	}
	release := func() {
		lease.Release()
		relogin.Release()
	}
	entry, err := canonical.resolveClaudeAdoption(ctx, account, claudeIdentityWithBackend)
	if err != nil {
		release()
		return envDir{}, nil, err
	}
	return entry, release, nil
}

// forPinLogin is the App that prepares tool's store for a binding whose credential
// variable names loginDir, a managed login, or app itself for any other binding.
func (app *App) forPinLogin(tool, loginDir string) *App {
	if tool != constants.ToolClaude || loginDir == "" {
		return app
	}
	scoped := *app
	scoped.claudePinLogin = loginDir
	return &scoped
}

// labelManagedPin is writeDirCredential for a binding on the managed login
// app.claudePinLogin: configDir gets the account's identity cache alone, and no
// credential is written or removed. The directory's earlier copy was judged before
// (harvestSupersededDirCredentials), while its own label could still speak for it.
func (app *App) labelManagedPin(ctx context.Context, be secret.Backend, accountName, configDir string) error {
	const tool = constants.ToolClaude
	artName := credentialArtifactName(tool)
	acc, _, err := app.snapshotCredentialMetadata(tool, accountName, artName)
	if err != nil {
		return err
	}
	if err := checkGuardedCapture(ctx, acc, tool, accountName); err != nil {
		return err
	}
	specs, err := app.dirSpecs(ctx, tool, bindDirs{Config: configDir, Cred: app.claudePinLogin})
	if err != nil {
		return err
	}
	app.applyDirIdentity(ctx, be, specs, acc, configDir)
	return nil
}

// adoptClaudeManagedGlobal puts the global isolated home on the managed login. The
// record goes through the synced seam, so the fragment derived from it changes
// in the same state critical section.
func (app *App) adoptClaudeManagedGlobal(ctx context.Context, account string) error {
	const tool = constants.ToolClaude
	entry, release, err := app.claudeManagedAdoption(ctx, account)
	if err != nil {
		return err
	}
	defer release()
	var refused error
	_, err = app.mutateSyncedAndFragment(nil, func(st *state.State) bool {
		if st.Synced[tool] != account {
			refused = errf(constants.ExitUnsafeRefused, "the global isolated Claude home is not selected for %s/%s; run kae use -i %s %s first", tool, account, tool, account)
			return false
		}
		want := state.ClaudeManagedBinding{Account: account, LoginDir: entry.dir}
		if st.ClaudeManagedBindings[constants.ClaudeManagedBindingGlobal] == want {
			return false
		}
		setClaudeManagedBinding(st, constants.ClaudeManagedBindingGlobal, want)
		return true
	})
	if refused != nil {
		return refused
	}
	return err
}

// claudePinUsesManaged reports whether a bind of tool/account in absDir over
// prev, the binding it replaces, takes the managed login source: the account has
// a selected managed login, or prev already uses it, including under the name a
// rename left in the fragment. The second refuses an account whose selection is
// gone instead of moving it to its credential store
// (docs/ADAPTERS.md § Managed login source).
func (app *App) claudePinUsesManaged(ctx context.Context, absDir, tool, account string, prev fragmentInfo) (bool, error) {
	if tool != constants.ToolClaude || account == "" {
		return false, nil
	}
	owner, err := app.claudeDirManagedAccount(absDir, prev.Accounts[tool], prev.CredDirs[tool])
	if err != nil || owner == account {
		return err == nil, err
	}
	if !app.claudeManagedLoginPlatform() {
		return false, nil
	}
	st, err := app.loadClaudeLoginState()
	if err != nil {
		return false, err
	}
	selected, err := app.selectedManagedLogin(ctx, st, account)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return selected != "", err
}

// previewPinLogin is the managed login a bind of tool/account in absDir over prev
// would use, or "" for the credential store. It takes no lease and reads no secret
// backend: the apply resolves the login again under the leases, and checks a capture
// without a recorded digest before it writes anything.
func (app *App) previewPinLogin(ctx context.Context, absDir, tool, account string, prev fragmentInfo) (string, error) {
	managed, err := app.claudePinUsesManaged(ctx, absDir, tool, account, prev)
	if err != nil || !managed {
		return "", err
	}
	entry, err := app.resolveClaudeAdoption(ctx, account, claudeIdentityRecorded)
	return entry.dir, err
}

// acquirePinLogin takes the Claude locks a bind of tool/account in absDir over prev
// needs and returns the managed login it uses, or "" for the credential store. The
// caller holds the directory's pin lock, and calls release once the fragment and its
// record are written and the copies the directory left are deleted.
//
// A bind to the store writes it, so it excludes the account's conversations. A bind to a
// managed login only refers to it, and shares the login with them. A bind also saves the
// logins of the stores it leaves, of any account, and deletes copies it saved: the
// credential store lock of each of those accounts keeps out another kae that does the
// same, whose older copy could be saved last. The shared lease keeps out a kae that
// writes the store the bind leaves, such as a re-login.
func (app *App) acquirePinLogin(ctx context.Context, absDir, tool, account string, prev fragmentInfo) (loginDir string, release func(), err error) {
	if tool != constants.ToolClaude {
		return "", func() {}, nil
	}
	managed, err := app.claudePinUsesManaged(ctx, absDir, tool, account, prev)
	if err != nil {
		return "", nil, err
	}
	var leases []*lock.Lock
	hold := func(lease *lock.Lock, err error) error {
		leases = append(leases, lease)
		return err
	}
	saved := app.pinSavesLoginsOf(paths.PinID(absDir), account, prev)
	switch {
	case !managed || !app.claudeRunAllowsParallel():
		if app.beforePinStoreLeaseForTest != nil {
			app.beforePinStoreLeaseForTest()
		}
		err = hold(app.acquireClaudeStorePreparation(ctx, runTarget{Tool: tool, Account: account}))
		if err == nil && !managed {
			// A login selected before the lease was held.
			managed, err = app.claudePinUsesManaged(ctx, absDir, tool, account, prev)
		}
	case slices.Contains(saved, account):
		err = hold(app.acquireNamedSharedLock(claudeSharedRunLockName(account), claudeSharedRunBusy, account))
	}
	if !managed {
		saved = append(saved, account) // the store the bind writes
	}
	slices.Sort(saved)
	for _, name := range slices.Compact(saved) {
		if err == nil {
			err = hold(app.acquireCredentialStoreLock(tool, name))
		}
	}
	if err != nil {
		releaseLocks(leases)
		return "", nil, err
	}
	if !managed {
		return "", func() { releaseLocks(leases) }, nil
	}
	entry, releaseLogin, err := app.claudeManagedAdoption(ctx, account)
	if err != nil {
		releaseLocks(leases)
		return "", nil, err
	}
	return entry.dir, func() {
		releaseLogin()
		releaseLocks(leases)
	}, nil
}

// pinSavesLoginsOf lists the accounts whose logins a bind to account over prev saves
// from the stores of the bound directory (harvestSupersededDirCredentials). Stores kae
// cannot list count as ones of account. A name no account can have is left out.
func (app *App) pinSavesLoginsOf(pinID, account string, prev fragmentInfo) []string {
	stores, err := app.supersededStores(pinID, constants.ToolClaude, prev)
	if err != nil {
		return []string{account}
	}
	var accounts []string
	for _, store := range stores {
		if name := storeAccount(store, prev); config.ValidFileName(name) {
			accounts = append(accounts, name)
		}
	}
	return accounts
}

// refuseLeavingUnattributedStore refuses to move a binding of account from the store
// credDir to that account's own managed login unless the harvest took the store's login
// or found none newer: any refusal, one to read included, leaves open whose login it is.
// The directory's identity cache is evidence of that; the move relabels it and takes the
// directory off the store's readers, after which another bind would save the login under
// account. The binding is unchanged, which the reason tells a guarded apply.
func (app *App) refuseLeavingUnattributedStore(account, dir, credDir, loginDir string, refused harvestRefusal) error {
	if refused.Why.Empty() {
		return nil
	}
	owner, err := app.claudeManagedLineOwner(loginDir)
	if err != nil || owner != account {
		return err
	}
	remedy := pinLoginRemedy(constants.ToolClaude, dir)
	switch {
	case len(refused.Disagreeing) > 0:
		// A login here leaves the other directory's name as it is.
		shown := make([]string, 0, len(refused.Disagreeing))
		for _, other := range refused.Disagreeing {
			shown = append(shown, app.displayPath(other))
		}
		remedy = msgf("kae read another account's name in %s; run kae pin here again once claude/%s is the account named there", l10n.List(shown), account)
	case !refused.Conflicting && !refused.Unattributed:
		remedy = msgf("run the command again; if it still fails, %s", remedy)
	}
	return errf(constants.ExitUnsafeRefused, "kae could not confirm that the claude credential in %s is claude/%s's (%s), so this directory stays on it and was not moved to the account's managed login; %s",
		credDir, account, refused.Why, remedy).withReason(constants.ReloginReasonOwnershipUnverified)
}

// claudeDirOwnsManagedLine reports whether the bound directory absDir uses a
// managed login through line. A state kae cannot read answers false, so
// uninstall treats the line as content kae did not write and keeps it.
func (app *App) claudeDirOwnsManagedLine(absDir, fragmentAccount, line string) bool {
	owner, err := app.claudeDirManagedAccount(absDir, fragmentAccount, line)
	return err == nil && owner != ""
}

// claudeDirManagedAccount is claudeBoundManagedAccount for the directory
// absDir, read against the current state.
func (app *App) claudeDirManagedAccount(absDir, fragmentAccount, line string) (string, error) {
	if claudeManagedLinePlace(app.Paths, line) == "" {
		return "", nil
	}
	st, err := app.loadClaudeLoginState()
	if err != nil {
		return "", err
	}
	return claudeBoundManagedAccount(app.Paths, st, paths.PinID(absDir), fragmentAccount, line), nil
}

// recordClaudePinSource brings the managed-binding record of absDir in line
// with the credential line a bind just wrote: loginDir is the generation of a
// binding that stays managed, and "" drops a record of an earlier managed one.
// The caller holds the directory's pin lock and, for a managed binding, the
// leases the generation was resolved under.
func (app *App) recordClaudePinSource(absDir, account, loginDir string) error {
	key := paths.PinID(absDir)
	if loginDir == "" {
		st, err := app.loadState()
		if err != nil {
			return nil // a state kae cannot read names no record to drop
		}
		if _, ok := st.ClaudeManagedBindings[key]; !ok {
			return nil
		}
	}
	_, err := app.mutateState(func(st *state.State) {
		if loginDir == "" {
			deleteClaudeManagedBinding(st, key)
			return
		}
		setClaudeManagedBinding(st, key, state.ClaudeManagedBinding{Account: account, LoginDir: loginDir, Dir: absDir})
	})
	return err
}

// warnClaudePinSource is recordClaudePinSource for a bind whose fragment is
// already written: a record kae could not update is a warning, because every
// reader of managed bindings also reads the fragment.
func (app *App) warnClaudePinSource(absDir, account, loginDir string) {
	err := app.recordClaudePinSource(absDir, account, loginDir)
	switch {
	case err == nil:
	case loginDir == "":
		warnf("kae could not update its record of the managed Claude login %s uses: %v", absDir, err)
	default:
		warnf("kae could not update its record of the managed Claude login %s uses: %v; to record it again, run: %s", absDir, err, claudeManagedPinCommand(absDir, account))
	}
}

// claudeGlobalStaysManaged is claudePinUsesManaged for kae use -i: when the
// global record names the Claude account the switch selects again, it resolves
// the selected generation under the leases of claudeManagedAdoption, which the
// caller releases after the synced write. The record is otherwise left to the synced
// seam, which drops it for another account.
func (app *App) claudeGlobalStaysManaged(ctx context.Context, targets []runTarget) (state.ClaudeManagedBinding, func(), error) {
	none := func() {}
	st, err := app.loadState()
	if err != nil {
		return state.ClaudeManagedBinding{}, none, err
	}
	record, ok := st.ClaudeManagedBindings[constants.ClaudeManagedBindingGlobal]
	if !ok || st.Synced[constants.ToolClaude] != record.Account {
		return state.ClaudeManagedBinding{}, none, nil
	}
	for _, target := range targets {
		if target.Tool != constants.ToolClaude || target.Account != record.Account {
			continue
		}
		entry, release, err := app.claudeManagedAdoption(ctx, record.Account)
		if err != nil {
			return state.ClaudeManagedBinding{}, none, err
		}
		return state.ClaudeManagedBinding{Account: record.Account, LoginDir: entry.dir}, release, nil
	}
	return state.ClaudeManagedBinding{}, none, nil
}

// claudeManagedStale is a binding a re-render left behind: a bound
// directory's pin id, constants.ClaudeManagedBindingGlobal or
// constants.ClaudeManagedBindingRealHome, and whether only its record lags a
// fragment that already names the selected generation.
type claudeManagedStale struct {
	binding   string
	recordLag bool
}

// claudeManagedRecordLag wraps the state write that failed after a fragment
// was rewritten to the selected generation, so the record still names the
// earlier one.
type claudeManagedRecordLag struct{ err error }

func (e claudeManagedRecordLag) Error() string { return e.err.Error() }
func (e claudeManagedRecordLag) Unwrap() error { return e.err }

// rerenderClaudeManagedBindings moves every binding of account on the managed
// login to selected, the generation a selection change has just
// published. The caller holds the account's relogin lease exclusively, so no
// adoption resolves the selection or writes a reference meanwhile, and calls
// this on an App with the configured data directory. Lock order: relogin lease,
// native lease, then each pin lock (tried, never waited for), then the state lock.
//
// It returns the bindings left behind. A missing directory, a busy pin lock,
// an unreadable fragment or a failed fragment write leaves that binding's
// fragment and record as they were, so the earlier generation stays
// referenced. An empty selected leaves every binding as it was.
func (app *App) rerenderClaudeManagedBindings(account, selected string) ([]claudeManagedStale, error) {
	st, err := app.loadState()
	if err != nil {
		return nil, err
	}
	var stale []claudeManagedStale
	for _, key := range slices.Sorted(maps.Keys(st.ClaudeManagedBindings)) {
		record := st.ClaudeManagedBindings[key]
		if record.Account != account {
			continue
		}
		label := record.Dir
		if label == "" {
			label = key
		}
		if selected == "" {
			stale = append(stale, claudeManagedStale{binding: label})
			continue
		}
		var rerr error
		switch key {
		case constants.ClaudeManagedBindingGlobal:
			rerr = app.rerenderClaudeManagedGlobal(account, selected)
		case constants.ClaudeManagedBindingRealHome:
			if record.LoginDir != selected {
				rerr = app.writeClaudeUserSettingsRef(account, selected)
			}
		default:
			rerr = app.rerenderClaudeManagedPin(key, record, selected)
		}
		if rerr != nil {
			stale = append(stale, claudeManagedStale{binding: label, recordLag: errors.As(rerr, new(claudeManagedRecordLag))})
		}
	}
	return stale, nil
}

func (app *App) rerenderClaudeManagedGlobal(account, selected string) error {
	_, err := app.mutateSyncedAndFragment(nil, func(st *state.State) bool {
		record, ok := st.ClaudeManagedBindings[constants.ClaudeManagedBindingGlobal]
		if !ok || record.Account != account || record.LoginDir == selected {
			return false
		}
		record.LoginDir = selected
		setClaudeManagedBinding(st, constants.ClaudeManagedBindingGlobal, record)
		return true
	})
	return err
}

// rerenderClaudeManagedPin rewrites one bound directory under its pin lock. A
// directory that exists without a fragment, or whose fragment no longer names
// a generation of this account's login, has left the managed source, and its
// record is forgotten. A missing directory keeps its record: an unmounted
// volume or a temporary rename returns with the fragment still naming the
// earlier generation.
func (app *App) rerenderClaudeManagedPin(key string, record state.ClaudeManagedBinding, selected string) error {
	const tool = constants.ToolClaude
	if !filepath.IsAbs(record.Dir) || filepath.Clean(record.Dir) != record.Dir || paths.PinID(record.Dir) != key {
		return errf(constants.ExitUnsafeRefused, "the managed Claude binding record %s is invalid", key)
	}
	if info, err := os.Stat(record.Dir); err != nil || !info.IsDir() {
		return claudeNotBound(record.Dir, record.Account)
	}
	pin, err := app.acquirePinLock(record.Dir)
	if err != nil {
		return err
	}
	defer pin.Release()
	path := filepath.Join(record.Dir, fragmentRelPath)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return app.forgetClaudeManagedBinding(key, record)
	}
	if err != nil {
		return err
	}
	info := parseDirFragment(string(data))
	current := info.CredDirs[tool]
	st, err := app.loadClaudeLoginState()
	if err != nil {
		return err
	}
	if claudeBoundManagedAccount(app.Paths, st, key, info.Accounts[tool], current) != record.Account {
		return app.forgetClaudeManagedBinding(key, record)
	}
	if err := writeCredentialLine(path, string(data), current, selected); err != nil {
		return err
	}
	if _, err := app.mutateState(func(st *state.State) {
		if st.ClaudeManagedBindings[key] == record {
			record.LoginDir = selected
			setClaudeManagedBinding(st, key, record)
		}
	}); err != nil {
		return claudeManagedRecordLag{err}
	}
	return nil
}

func (app *App) forgetClaudeManagedBinding(key string, record state.ClaudeManagedBinding) error {
	_, err := app.mutateState(func(st *state.State) {
		if st.ClaudeManagedBindings[key] == record {
			deleteClaudeManagedBinding(st, key)
		}
	})
	return err
}

// selectedManagedLogin returns the canonical path of the generation selected
// for account's managed login, wherever a rename left it, or "" when none is
// selected.
func (app *App) selectedManagedLogin(ctx context.Context, st *state.State, account string) (string, error) {
	canonical, err := app.canonicalClaudeApp(ctx)
	if err != nil {
		return "", err
	}
	loginHome, err := claudeLoginHomeIn(canonical.Paths, st, account)
	if err != nil {
		return "", err
	}
	return canonical.selectedClaudeNativeHome(loginHome)
}

// The remedies the managed-login messages name.
func claudeManagedPinCommand(dir, account string) string {
	return fmt.Sprintf("cd %s && kae pin claude %s", dir, account)
}

func claudeManagedGlobalCommand(account string) string {
	return "kae use -i claude " + account
}

func claudeManagedUseCommand(account string) string {
	return "kae use claude " + account
}

// claudeManagedLinePlace returns the account whose managed login generation
// dir names, or "" when dir is not a managed line: the credential value a
// binding on the managed source exports. kae renders it with the
// canonical data directory, and every spelling that resolves to the configured
// data directory is accepted. Readers of rendered fragments classify a
// credential value through this (docs/ADAPTERS.md § Managed login source).
func claudeManagedLinePlace(p paths.Paths, dir string) string {
	return claudeManagedLinePlaceIn(p, dir, func(root string) bool {
		return root == p.DataDir || sameResolvedDir(root, p.DataDir)
	})
}

// claudeManagedLinePlaceIn is claudeManagedLinePlace with the check of the
// data directory spelling dir starts with supplied by the caller: managed
// renewal checks it against the data directory handle it holds.
func claudeManagedLinePlaceIn(p paths.Paths, dir string, dataDir func(root string) bool) string {
	if !literalBindingPath(dir) || filepath.Clean(dir) != dir || !validClaudeNativeStoreName(filepath.Base(dir)) {
		return ""
	}
	account, _, _ := claudeSharedRunHome(p, dir, dataDir)
	return account
}

// sameResolvedDir reports whether two spellings resolve to one directory.
func sameResolvedDir(a, b string) bool {
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	return errA == nil && errB == nil && ra == rb
}

// isClaudeManagedLine reports whether dir is a managed line naming a generation
// of account's own managed login, wherever a rename left it.
// A state kae cannot read answers false, so a caller treats the line as
// something kae did not write and leaves it alone.
func (app *App) isClaudeManagedLine(account, dir string) bool {
	owner, err := app.claudeManagedLineOwner(dir)
	return err == nil && account != "" && owner == account
}

// sameClaudeGeneration reports whether two managed lines name one generation
// of one account, in any spelling of the data directory. Equal values always
// match, even when kae cannot parse them now.
func sameClaudeGeneration(p paths.Paths, a, b string) bool {
	if a != "" && a == b {
		return true
	}
	account := claudeManagedLinePlace(p, a)
	return account != "" && filepath.Base(a) == filepath.Base(b) && claudeManagedLinePlace(p, b) == account
}

// writeCredentialLine replaces the one Claude credential line of a
// per-directory fragment, which must name from, and writes the result.
//
// It is deliberately stricter than renderRebindFragment: it matches the exact
// line writeEnvEntries renders and refuses a fragment with a different or a
// second credential line, because a hand-edited line is not kae's to move.
func writeCredentialLine(path, content, from, to string) error {
	if from == to {
		return nil
	}
	credVar := credentialEnvVar(constants.ToolClaude)
	lines := strings.Split(content, "\n")
	found := false
	for i, line := range lines {
		if !strings.HasPrefix(line, credVar+" = ") {
			continue
		}
		if found || line != fmt.Sprintf("%s = %q", credVar, from) {
			return errf(constants.ExitUnsafeRefused, "cannot update the Claude credential line in %s", path)
		}
		lines[i] = fmt.Sprintf("%s = %q", credVar, to)
		found = true
	}
	if !found {
		return errf(constants.ExitUnsafeRefused, "cannot update the Claude credential line in %s", path)
	}
	return patch.WriteFileAtomic(path, []byte(strings.Join(lines, "\n")), 0o644)
}

// warnClaudeManagedRerender re-renders account's managed-login bindings after a
// selection change and names each binding it could not update. A warning
// leaves the exit code unchanged.
func (app *App) warnClaudeManagedRerender(account, selected string) {
	// The account's login now lives under its own name; a place a rename left
	// no longer applies.
	if err := app.dropClaudeLoginPlace(account); err != nil {
		warnf("kae could not record that claude/%s now uses the managed login under its own name: %v; to record it, run: %s", account, err, claudeReloginCommand(account))
	}
	app.rerenderClaudeManagedLogin(account, selected)
}

// rerenderClaudeManagedLogin points account's managed-login bindings at the selected
// generation and warns about each one it could not update.
func (app *App) rerenderClaudeManagedLogin(account, selected string) {
	stale, err := app.rerenderClaudeManagedBindings(account, selected)
	if err != nil {
		warnf("could not update the bindings that use the managed Claude login of claude/%s: %v", account, err)
		return
	}
	for _, s := range stale {
		switch {
		case s.recordLag:
			warnf("%s now names the selected managed Claude login of claude/%s, but kae could not record it; the previous login stays referenced until you run: %s", s.binding, account, claudeManagedPinCommand(s.binding, account))
		case s.binding == constants.ClaudeManagedBindingRealHome:
			warnf("the Claude user settings still name the previous managed login of claude/%s; kae could not update them; to point them at the selected login, run: %s", account, claudeManagedUseCommand(account))
		case s.binding == constants.ClaudeManagedBindingGlobal:
			warnf("the global isolated Claude home still names the previous managed login of claude/%s; kae could not update it; to adopt the selected login, run: %s", account, claudeManagedGlobalCommand(account))
		default:
			warnf("%s still names the previous managed Claude login of claude/%s; kae could not update it; to adopt the selected login, run: %s", s.binding, account, claudeManagedPinCommand(s.binding, account))
		}
	}
}

// claudeGenerationReferenced reports whether a generation of account's
// managed login must be kept: it is selected, a binding record names it, or a
// bound directory's fragment or the global fragment exports it. Anything kae
// cannot read counts as a reference. It sees no process that uses a
// generation without the native lease (docs/ADAPTERS.md § Managed login source).
func (app *App) claudeGenerationReferenced(ctx context.Context, account, loginDir string) bool {
	const tool = constants.ToolClaude
	st, err := app.loadState()
	if err != nil {
		return true
	}
	selected, err := app.selectedManagedLogin(ctx, st, account)
	if err != nil || sameClaudeGeneration(app.Paths, selected, loginDir) {
		return true
	}
	for _, record := range st.ClaudeManagedBindings {
		if sameClaudeGeneration(app.Paths, record.LoginDir, loginDir) {
			return true
		}
	}
	// A record can be lost (an older kae rewrites state.json without it), so the
	// fragments are read as well.
	index := app.boundDirectoryIndex()
	if index.err != nil || !index.complete {
		return true
	}
	for _, pin := range index.directories {
		if !pin.directoryExists() {
			continue
		}
		fragment, exists, err := pin.readFragment()
		if err != nil {
			return true
		}
		if exists && sameClaudeGeneration(app.Paths, fragment.CredDirs[tool], loginDir) {
			return true
		}
	}
	global, err := readGlobalMiseFile(app.Paths.MiseGlobalFragmentFile())
	if err != nil {
		return true
	}
	isolated, _, _, err := splitGlobalMise(global.content)
	if err != nil {
		return true
	}
	env, err := globalMiseEnv(isolated)
	if err != nil || sameClaudeGeneration(app.Paths, env[credentialEnvVar(tool)], loginDir) {
		return true
	}
	// The real user settings reference outlives a lost record as well.
	ref, err := app.readClaudeUserSettingsRef()
	return err != nil || (ref.Present && sameClaudeGeneration(app.Paths, ref.Value, loginDir))
}
