package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/artifact"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/patch"
)

// claudeManagedCredential is the selected managed login generation that an
// isolated run reads its credential from (ADAPTERS.md § Claude shared-config
// launch). dir is the exact spelling Claude hashes into the credential address,
// so it must reach the child unchanged.
type claudeManagedCredential struct {
	// native addresses the data directory through its canonical spelling,
	// which the selection and the shared-config launch both use.
	native       *App
	sharedRunDir string
	generation   guardedSourceRoot
	dir          string
	// expected is the saved account's identity digest, read once per launch.
	expected string
	// profile is the selected generation's /oauthAccount, verified against
	// expected.
	profile json.RawMessage
	lease   *lock.Lock
}

func (managed *claudeManagedCredential) active() bool { return managed.dir != "" }

// scopeEnv scopes the launch to the account, so the statusline attributes it,
// and keeps the agent view off as the shared-config launch does. The caller
// exports the credential variable from credentialEntry with dir in place of
// the account store.
func (managed *claudeManagedCredential) scopeEnv(account, home string) []string {
	env := map[string]string{isolationEnvVar(constants.ToolClaude): home, credentialEnvVar(constants.ToolClaude): managed.dir}
	scope := claudeRunScope(account, func(key string) string { return env[key] })
	return []string{constants.EnvKaeClaudeRunAccount + "=" + scope, "CLAUDE_CODE_DISABLE_AGENT_VIEW=1"}
}

// beginClaudeManagedCredential takes the native account lease after the
// caller's shared-run lease, in the order renewal uses, and verifies the
// selected generation before isolated preparation: its settings and the
// project's, the saved account's profile, the credential itself, then
// official sign-in status. The child arguments get the same foreground and
// settings checks as the shared-config launch because the child must not
// outlive the lease or redirect its credential.
func (app *App) beginClaudeManagedCredential(ctx context.Context, account string, child []string, parallel bool) (claudeManagedCredential, []string, error) {
	var managed claudeManagedCredential
	warnings := (claudeadapter.Claude{}).CredentialOverrideWarnings(app.Env)
	for _, warning := range warnings {
		warnMessage(warning)
	}
	if claudeNativeRoutingOverride(app.Env) || len(warnings) > 0 {
		return managed, nil, errf(constants.ExitUnsafeRefused, "remove the Claude authentication overrides before using --managed-login")
	}
	if err := app.checkClaudeNativeLaunchPolicy(); err != nil {
		return managed, nil, err
	}
	if filepath.Base(child[0]) != toolBinary(constants.ToolClaude) || !claudeNativeForegroundArgs(child[1:]) {
		return managed, nil, errf(constants.ExitUnsupported, "the managed Claude login requires a foreground Claude Code session")
	}
	child, err := claudeSharedRunArgs(child)
	if err != nil {
		return managed, nil, err
	}
	binary, err := app.claudeNativeRunBinary(ctx, child[0])
	if err != nil {
		return managed, nil, err
	}
	native, err := app.withCanonicalClaudeData(ctx)
	if err != nil {
		return managed, nil, err
	}
	// The child only reads the generation, so concurrent launches share the
	// lease. Explicit macOS file mode keeps every Claude launch of the account
	// exclusive, as the other fixed routes do.
	lease, err := native.acquireClaudeNativeLease(ctx, account, parallel, false)
	if err != nil {
		return managed, nil, err
	}
	managed = claudeManagedCredential{native: native, lease: lease}
	managed.sharedRunDir, managed.generation, err = native.selectedClaudeLoginGeneration(account)
	managed.dir = managed.generation.path
	if err == nil && managed.dir == "" {
		err = app.claudeManagedLoginMissingHere(ctx, constants.ExitAuthMissing, account)
	}
	if err == nil {
		err = validateClaudeAuthSettings(ctx, managed.dir, app.Env.Home, claudeAuthNative, app.claudeKaeReferenceFile())
	}
	if err == nil {
		managed.expected, err = app.savedClaudeIdentityDigest(ctx, account)
	}
	if err == nil {
		err = managed.readProfile(ctx, app, account)
	}
	if err == nil {
		err = managed.bind(ctx, app, account)
	}
	if err == nil {
		err = native.checkClaudeNativeRunLogin(ctx, app.Paths.DataDir, account, managed.dir, binary)
	}
	if err == nil {
		// The generation also goes in --settings, which wins over a reference in the
		// real user settings that a run from the home directory reads as its project's.
		child, err = app.withCredentialSettings(append([]string{binary}, child[1:]...), managed.dir)
	}
	if err = native.claudeLaunchLoginError(account, managed.dir, err); err != nil {
		lease.Release()
		return claudeManagedCredential{}, nil, err
	}
	return managed, child, nil
}

// readProfile reads the selected generation's profile and requires it to name
// the saved account's user and organization.
func (managed *claudeManagedCredential) readProfile(ctx context.Context, app *App, account string) error {
	unverified := func() error { return app.claudeRunLoginError(constants.RunAuthUnverified, account) }
	data, _, err := readClaudeGenerationConfig(ctx, &managed.generation)
	if err != nil {
		return unverified()
	}
	profile, found, err := patch.GetPointerJSONC(data, "/oauthAccount")
	identity := claudeadapter.ParseOAuthAccountIdentity(profile)
	if err != nil || !found || identity.User == "" || identity.Organization == "" {
		return unverified()
	}
	if identity.Digest != managed.expected {
		return credentialUnconfirmed(constants.ToolClaude, account)
	}
	managed.profile = profile
	return nil
}

// bind reads the credential the child will send, where Claude resolves it from
// the selected directory, and requires the user and organization stored beside
// the grant to be those the selected directory records, in the same read that
// must name the saved account (claudeadapter.NativeConfigCredentialOwner, as
// managed renewal checks). A cached profile or official status cannot attest
// this: with Claude Code 2.1.339 (2026-12-10), claude auth status reported the
// identity cached in the configuration directory while the request used another
// directory's login.
func (managed *claudeManagedCredential) bind(ctx context.Context, app *App, account string) error {
	switch managed.owner(ctx, app) {
	case adapter.OwnerSame:
		return nil
	case adapter.OwnerDifferent:
		return credentialUnconfirmed(constants.ToolClaude, account)
	default:
		return app.claudeRunLoginError(constants.RunAuthUnverified, account)
	}
}

// owner compares the account stored beside the credential Claude resolves from
// the selected directory with the saved one; unknown when kae cannot read it.
func (managed *claudeManagedCredential) owner(ctx context.Context, app *App) adapter.OwnerVerdict {
	raw, err := managed.readCredential(ctx, app)
	defer clear(raw)
	if err != nil {
		return adapter.OwnerUnknown
	}
	return claudeadapter.NativeConfigCredentialOwner(managed.dir, managed.expected, raw)
}

// errClaudeManagedCredentialUnreadable never reaches output: owner reports it
// as an unknown owner.
var errClaudeManagedCredentialUnreadable = errors.New("the selected Claude credential cannot be read")

// readCredential reads the credential Claude resolves from the selected
// directory: on macOS under the Keychain driver, the directory's item, only
// through the managed login's /usr/bin/security reader, which treats an
// absent item, a dialog or a timeout as unverified (SECURITY.md § Unattended
// Keychain reads); under the file driver, the directory's credential file.
// Stock Claude reads the item first on macOS whatever kae's driver, so the
// store check first refuses an item beside the file, which a file read could
// not see. The store check stays although the sign-in status check that
// follows it in beginClaudeManagedCredential repeats it: confirm and
// afterExit call bind without that status check.
func (managed *claudeManagedCredential) readCredential(ctx context.Context, app *App) ([]byte, error) {
	if err := claudeadapter.CheckNativeConfigStore(ctx, app.Env, managed.dir); err != nil {
		return nil, errClaudeManagedCredentialUnreadable
	}
	sp, found, err := app.dirCredentialSpec(ctx, constants.ToolClaude, credentialArtifactName(constants.ToolClaude),
		bindDirs{Config: managed.dir, Cred: managed.dir})
	if err != nil || !found {
		return nil, errClaudeManagedCredentialUnreadable
	}
	switch sp.Kind {
	case constants.KindKeychain:
		if app.claudeRenewal == nil || app.claudeRenewal.managedLogin == nil {
			return nil, errClaudeManagedCredentialUnreadable
		}
		raw, found, err := app.claudeRenewal.managedLogin(ctx, sp.Target, sp.KeychainAccount)
		if err != nil || !found {
			clear(raw)
			return nil, errClaudeManagedCredentialUnreadable
		}
		return raw, nil
	case constants.KindFile, constants.KindJSONPointer:
		source := quotaSourceFile{root: &managed.generation}
		return source.readInParent(ctx, sp.Target, true, &managed.generation.dir)
	default:
		return nil, errClaudeManagedCredentialUnreadable
	}
}

// prepareHome readies the isolated home for this route without the account
// store: it writes only the identity file, from the selected generation's
// verified profile, and only when the home does not already name that
// account. Writing needs the exclusive run lease; a parallel launch then
// keeps the shared side.
func (managed *claudeManagedCredential) prepareHome(ctx context.Context, app *App, account string, lease *lock.Lock, prepare, parallel bool) (string, error) {
	home := app.Paths.GlobalIsolatedHomeDir(constants.ToolClaude, account)
	if claudeadapter.NativeConfigWorkspaceDigest(home) != managed.expected {
		if !prepare {
			return "", errf(constants.ExitLockBusy, claudeStoreNeedsPrep, account)
		}
		if err := managed.writeHomeIdentity(ctx, app, account, home); err != nil {
			return "", err
		}
	}
	if prepare && parallel {
		if err := downgradeClaudeRunLeases(account, lease); err != nil {
			return "", err
		}
	}
	return home, nil
}

func (managed *claudeManagedCredential) writeHomeIdentity(ctx context.Context, app *App, account, home string) error {
	if err := os.MkdirAll(home, 0o700); err != nil {
		return l10n.Errorf("create global isolated home: %w", err)
	}
	specs, err := app.dirSpecs(ctx, constants.ToolClaude, bindDirs{Config: home})
	if err != nil {
		return err
	}
	// Never write through a link out of the home (writeDirIdentity's rule).
	sp, ok := specByName(specs, claudeadapter.OAuthIdentityArtifact)
	if !ok || !sp.IdentityOnly {
		return credentialUnconfirmed(constants.ToolClaude, account)
	}
	if outside, err := identityTargetEscapes(sp.Target, home); err != nil || outside {
		return credentialUnconfirmed(constants.ToolClaude, account)
	}
	if err := app.applyLive(ctx, sp, artifact.Value{Data: managed.profile, Present: true}); err != nil {
		return l10n.Errorf("write %s identity for account %s: %w", constants.ToolClaude, account, err)
	}
	return nil
}

// confirm rechecks, under every lease the child keeps, that the isolated home
// applies no settings that could move the credential or the provider, that
// its identity file names the saved account, that the selection did not
// change during preparation and that the credential still belongs to the
// account. The home and generation must stay inside the data directory.
func (managed *claudeManagedCredential) confirm(ctx context.Context, app *App, account, home string) error {
	current, err := managed.native.selectedClaudeNativeGeneration(managed.sharedRunDir)
	if err != nil {
		return err
	}
	if current.path != managed.dir || !managed.generation.matches(current.dir) {
		return errf(constants.ExitLockBusy, claudePreparationBusy, account)
	}
	realHome, dataRoot, err := app.claudeSharedRoots()
	if err != nil {
		return err
	}
	if err := app.prepareClaudeSharedDirs(home, managed.dir, realHome, dataRoot, false); err != nil {
		return err
	}
	if err := validateClaudeAuthSettings(ctx, home, app.Env.Home, claudeAuthNative, app.claudeKaeReferenceFile()); err != nil {
		return err
	}
	if err := app.claudeHomeNames(account, home, managed.expected); err != nil {
		return err
	}
	return managed.native.claudeLaunchLoginError(account, managed.dir, managed.bind(ctx, app, account))
}

// afterExit reports a session that left the shared credential to another
// account or without one, for example through /login or /logout. Other
// sessions of the account share that credential under their own profile.
// The check runs even when an interrupt that ended the child cancelled ctx.
func (managed *claudeManagedCredential) afterExit(ctx context.Context, app *App, account string) {
	if managed.bind(context.WithoutCancel(ctx), app, account) != nil {
		warnf(claudeManagedLoginChanged, account, claudeReloginGuide(account))
	}
}

const claudeManagedLoginChanged = "kae cannot confirm that the managed login of %s still belongs to that account after Claude exited; before other sessions use it, %s"
