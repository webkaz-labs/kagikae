package cmd

import (
	"context"
	"path/filepath"
	"slices"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/secret"
)

// claudePlaintextFallbackChecks reports a plaintext Claude credential in a
// Keychain-only store (claudeKeychainOnlyStore) on macOS under the Keychain
// driver (docs/CLI.md § `kae doctor --json`). The message carries the path and
// the names of the registered accounts the file's account matches, never a token,
// id or email. A nil backend, or one that fails a read, leaves the file
// unattributed. kae does not remove the file.
func (app *App) claudePlaintextFallbackChecks(ctx context.Context, be secret.Backend, toolFilter string) []adapter.Check {
	if toolFilter != "" && toolFilter != constants.ToolClaude || !slices.Contains(app.enabledTools(), constants.ToolClaude) ||
		!claudeKeychainOnlyStore(app.Paths, app.Env) {
		return nil
	}
	path, present := claude.PlaintextFallback(app.Env)
	if !present {
		return nil
	}
	tail := l10n.Msgf("kae cannot attribute it to an account")
	if fileAccount, attributed := claude.ReadPlaintextAttribution(path); attributed {
		if matches, complete := app.claudeAccountsOwning(ctx, be, fileAccount); len(matches) > 0 {
			tail = l10n.Msgf("it matches registered account %s", l10n.List(matches))
		} else if complete {
			tail = l10n.Msgf("it matches no registered account")
		}
	}
	return []adapter.Check{{
		Tool: constants.ToolClaude, Code: constants.CheckPlaintextFallback, Status: constants.StatusWarn,
		Message: l10n.Msgf("a plaintext Claude credential is at %s while the Keychain is the primary store;"+
			" Claude started without Keychain access runs on it; %s", app.displayPath(path), l10n.Unstopped(tail)),
	}}
}

// claudeAccountsOwning names the registered Claude accounts whose recorded
// identity, or saved credential, carries the file account's provider user and
// organization. complete is false when a payload could not be read, since an
// unread account may be the owner: "no match" then would be a guess.
func (app *App) claudeAccountsOwning(ctx context.Context, be secret.Backend, fileAccount claude.OAuthCredentialAttribution) (names []string, complete bool) {
	if be == nil {
		return nil, false
	}
	accounts, err := account.List(app.Paths.AccountsDir())
	if err != nil {
		return nil, false
	}
	complete = true
	// Not storedPayload: a failed read must stay distinguishable from no payload.
	read := func(acc account.Account, name string) []byte {
		art, ok := acc.Artifacts[name]
		if !ok || !art.Present {
			return nil
		}
		data, found, err := be.Get(ctx, art.SecretRef)
		if err != nil || !found {
			complete = false
			return nil
		}
		return data
	}
	for _, acc := range accounts {
		if acc.Tool != constants.ToolClaude {
			continue
		}
		identity := claude.ParseOAuthAccountIdentity(read(acc, claude.OAuthIdentityArtifact))
		if identity.User == fileAccount.User && (identity.Organization == "" || identity.Organization == fileAccount.Organization) {
			names = append(names, acc.Name)
			continue
		}
		if saved, known := claude.ParseOAuthCredentialAttribution(read(acc, credentialArtifactName(constants.ToolClaude))); known &&
			saved.User == fileAccount.User && saved.Organization == fileAccount.Organization {
			names = append(names, acc.Name)
		}
	}
	slices.Sort(names)
	return names, complete
}

// claudeKeychainOnlyStore reports whether the launch's credential base dir is a
// store kae keeps in the Keychain alone: the real home's default or an account's
// credential store. Another config dir, such as a managed launch's home, may hold
// its login in that file on purpose.
func claudeKeychainOnlyStore(p paths.Paths, env adapter.Env) bool {
	if store := env.Getenv(credentialEnvVar(constants.ToolClaude)); store != "" {
		name := filepath.Base(store)
		return config.ValidName(name) && p.CredStoreDir(constants.ToolClaude, name) == store
	}
	dir := env.Getenv(isolationEnvVar(constants.ToolClaude))
	return dir == "" || filepath.IsAbs(dir) && filepath.Clean(dir) == filepath.Join(env.Home, ".claude")
}

// claudeStatuslinePlaintextFallback reports a plaintext Claude credential the
// launch may run on (docs/CLI.md § Claude statusline input).
func claudeStatuslinePlaintextFallback(p paths.Paths, env adapter.Env, configPath string) bool {
	// An existence check first, so the configuration is read only when a file is there.
	if _, present := claude.PlaintextFallback(env); !present || !claudeKeychainOnlyStore(p, env) {
		return false
	}
	if configPath == "" {
		configPath = p.ConfigFile()
	}
	cfg, _, err := config.Load(configPath)
	if err != nil {
		// An unreadable configuration cannot show the file is the primary store.
		return true
	}
	// Re-check with the configured driver.
	env.Getenv = claudeDriverGetenv(env.Getenv, cfg)
	_, present := claude.PlaintextFallback(env)
	return present
}
