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
	// profile is the selected generation's /oauthAccount, verified against the
	// saved account; identity holds the user and organization it names.
	profile  json.RawMessage
	identity claudeadapter.OAuthAccountIdentity
	lease    *lock.Lock
}

func (managed claudeManagedCredential) active() bool { return managed.dir != "" }

// scopeEnv scopes the launch to the account, so the statusline attributes it,
// and keeps the agent view off as the shared-config launch does. The caller
// exports the credential variable from credentialEntry with dir in place of
// the account store.
func (managed claudeManagedCredential) scopeEnv(account, home string) []string {
	credVar := credentialEnvVar(constants.ToolClaude)
	scope := claudeRunScope(account, func(key string) string {
		switch key {
		case isolationEnvVar(constants.ToolClaude):
			return home
		case credVar:
			return managed.dir
		}
		return ""
	})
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
	managed = claudeManagedCredential{native: native, sharedRunDir: native.Paths.ClaudeSharedRunDir(account), lease: lease}
	managed.generation, err = native.selectedClaudeNativeGeneration(managed.sharedRunDir)
	managed.dir = managed.generation.path
	if err == nil && managed.dir == "" {
		err = sharedLoginRequired(constants.ToolClaude, account)
	}
	if err == nil {
		err = validateClaudeAuthSettings(ctx, managed.dir, app.Env.Home, claudeAuthNative)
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
	if err != nil {
		lease.Release()
		return claudeManagedCredential{}, nil, err
	}
	return managed, append([]string{binary}, child[1:]...), nil
}

// readProfile reads the selected generation's profile and requires it to name
// the saved account's user and organization.
func (managed *claudeManagedCredential) readProfile(ctx context.Context, app *App, account string) error {
	expected, err := app.savedClaudeIdentityDigest(ctx, account)
	if err != nil {
		return err
	}
	unverified := claudeRunLoginError(constants.RunAuthUnverified)
	source := quotaSourceFile{root: &managed.generation, maxBytes: claudeadapter.BrowserLoginIdentityLimit}
	data, err := source.readInParent(ctx, filepath.Join(managed.dir, claudeRunConfigName), false, &managed.generation.dir)
	if err != nil {
		return unverified
	}
	profile, found, err := patch.GetPointerJSONC(data, "/oauthAccount")
	identity := claudeadapter.ParseOAuthAccountIdentity(profile)
	if err != nil || !found || identity.User == "" || identity.Organization == "" {
		return unverified
	}
	if identity.Digest != expected {
		return claudeCredentialUnconfirmed(account)
	}
	managed.profile, managed.identity = profile, identity
	return nil
}

// bind reads the credential the child will send, where Claude resolves it from
// the selected directory, and requires the user and organization stored beside
// the grant to be those the selected directory records, in the same read that
// must name the saved account (claudeadapter.NativeConfigCredentialOwner, as
// managed renewal checks). A cached profile or official status cannot attest
// this (ACCEPTANCE.md § Claude same-store relogin with ordinary launches).
func (managed claudeManagedCredential) bind(ctx context.Context, app *App, account string) error {
	expected, err := app.savedClaudeIdentityDigest(ctx, account)
	if err != nil {
		return err
	}
	raw, err := managed.readCredential(ctx, app)
	defer clear(raw)
	if err != nil {
		return claudeRunLoginError(constants.RunAuthUnverified)
	}
	switch claudeadapter.NativeConfigCredentialOwner(managed.dir, expected, raw) {
	case adapter.OwnerSame:
		return nil
	case adapter.OwnerDifferent:
		return claudeCredentialUnconfirmed(account)
	default:
		return claudeRunLoginError(constants.RunAuthUnverified)
	}
}

var errClaudeManagedCredentialUnreadable = l10n.Errorf("the selected Claude credential cannot be read silently")

// readCredential follows Claude's own order: the Keychain item named by the
// directory, then its credential file. The item is read only through the
// managed login's /usr/bin/security reader, whose three-second limit leaves a
// dialog or timeout unverified (SECURITY.md § Unattended Keychain reads).
// Stock Claude reads the item first on macOS whatever kae's driver, so the
// store check first refuses an item beside the file, which a file read could
// not see.
func (managed claudeManagedCredential) readCredential(ctx context.Context, app *App) ([]byte, error) {
	if err := claudeadapter.CheckNativeConfigStore(ctx, app.Env, managed.dir); err != nil {
		return nil, errClaudeManagedCredentialUnreadable
	}
	sp, found, err := app.dirCredentialSpec(ctx, constants.ToolClaude, credentialArtifactName(constants.ToolClaude),
		bindDirs{Config: managed.dir, Cred: managed.dir})
	if err != nil || !found {
		return nil, errClaudeManagedCredentialUnreadable
	}
	path := filepath.Join(managed.dir, claudeCredentialFileName)
	switch sp.Kind {
	case constants.KindKeychain:
		if app.claudeRenewal == nil || app.claudeRenewal.managedLogin == nil {
			return nil, errClaudeManagedCredentialUnreadable
		}
		raw, found, err := app.claudeRenewal.managedLogin(ctx, sp.Target, sp.KeychainAccount)
		if err != nil {
			clear(raw)
			return nil, errClaudeManagedCredentialUnreadable
		}
		if found {
			return raw, nil
		}
	case constants.KindFile, constants.KindJSONPointer:
		path = sp.Target
	default:
		return nil, errClaudeManagedCredentialUnreadable
	}
	source := quotaSourceFile{root: &managed.generation}
	return source.readInParent(ctx, path, true, &managed.generation.dir)
}

// prepareHome readies the isolated home for this route without the account
// store: it writes only the identity file, from the selected generation's
// verified profile, and only when the home does not already name that
// account. Writing needs the exclusive run lease; a parallel launch then
// keeps the shared side.
func (managed claudeManagedCredential) prepareHome(ctx context.Context, app *App, account string, lease *lock.Lock, prepare, parallel bool) (string, error) {
	home := app.Paths.GlobalIsolatedHomeDir(constants.ToolClaude, account)
	if claudeadapter.NativeConfigWorkspaceDigest(home) != managed.identity.Digest {
		if !prepare {
			return "", errf(constants.ExitLockBusy, claudeStoreNeedsPrep, account)
		}
		if err := managed.writeHomeIdentity(ctx, app, account, home); err != nil {
			return "", err
		}
	}
	if prepare && parallel {
		if err := lease.Downgrade(); err != nil {
			if errors.Is(err, lock.ErrBusy) {
				return "", errf(constants.ExitLockBusy, claudePreparationBusy, account)
			}
			return "", err
		}
	}
	// confirm rechecks the home under the lease that protects the child.
	return home, nil
}

func (managed claudeManagedCredential) writeHomeIdentity(ctx context.Context, app *App, account, home string) error {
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
		return claudeCredentialUnconfirmed(account)
	}
	if outside, err := identityTargetEscapes(sp.Target, home); err != nil || outside {
		return claudeCredentialUnconfirmed(account)
	}
	if err := artifact.ApplyLive(ctx, sp, artifact.Value{Data: managed.profile, Present: true}); err != nil {
		return l10n.Errorf("write %s identity for account %s: %w", constants.ToolClaude, account, err)
	}
	return nil
}

// confirm rechecks, under every lease the child keeps, that the isolated home
// applies no settings that could move the credential or the provider, that
// its identity file names the saved account, that the selection did not
// change during preparation and that the credential still belongs to the
// account. The home and generation must stay inside the data directory.
func (managed claudeManagedCredential) confirm(ctx context.Context, app *App, account, home string) error {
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
	if err := validateClaudeAuthSettings(ctx, home, app.Env.Home, claudeAuthNative); err != nil {
		return err
	}
	if err := app.verifyClaudeHomeOwner(ctx, account, home); err != nil {
		return err
	}
	return managed.bind(ctx, app, account)
}

// afterExit reports a session that left the shared credential to another
// account or without one, for example through /login or /logout. Other
// sessions of the account share that credential under their own profile.
// The check runs even when an interrupt that ended the child cancelled ctx.
func (managed claudeManagedCredential) afterExit(ctx context.Context, app *App, account string) {
	if managed.bind(context.WithoutCancel(ctx), app, account) != nil {
		warnf(claudeManagedLoginChanged, account, account)
	}
}

const claudeManagedLoginChanged = "kae cannot confirm that the managed login of %s still belongs to that account after Claude exited; before other sessions use it, run: kae relogin claude %s --scope shared-config"

// claudeCredentialFileName is the credential file Claude keeps in a credential
// directory without a Keychain item.
const claudeCredentialFileName = ".credentials.json"

func claudeCredentialUnconfirmed(account string) *cmdError {
	return errf(constants.ExitUnsafeRefused, "kae cannot confirm the existing credential for %s/%s; the command was not started", constants.ToolClaude, account)
}
