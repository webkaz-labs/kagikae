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

// claudePlaintextFallbackChecks reports each plaintext Claude credential in a
// store kae keeps in the Keychain alone — the real home's ~/.claude and every
// registered account's credential store, wherever doctor runs — on macOS under
// the Keychain driver (docs/CLI.md § `kae doctor --json`). The existence check
// is a stat alone and starts no process; for a file it finds, the attribution
// reads each registered account's saved identity and credential once. The
// message carries the path and the names of the registered accounts the file's
// account matches, never a token, id or email.
// An unavailable backend (be nil or beErr set), or one that fails a read, leaves
// the file unattributed. A kae launch of Claude moves the file
// (moveClaudePlaintextFallbacks); doctor only reports it.
func (app *App) claudePlaintextFallbackChecks(ctx context.Context, be secret.Backend, beErr error, toolFilter string) []adapter.Check {
	if toolFilter != "" && toolFilter != constants.ToolClaude || !slices.Contains(app.enabledTools(), constants.ToolClaude) {
		return nil
	}
	accounts, listErr := account.List(app.Paths.AccountsDir())
	claudeAccounts := slices.DeleteFunc(accounts, func(acc account.Account) bool { return acc.Tool != constants.ToolClaude })
	paths := claudeKeychainOnlyFallbacks(app, claudeAccounts, accountToolName)
	if len(paths) == 0 {
		return nil
	}
	if beErr != nil {
		be = nil
	}
	if be != nil {
		// One pass reads each account's payloads once for every file, a failed
		// read included, so a refused Keychain is not asked again per file.
		ctx = secret.WithReadAttemptCache(ctx)
		be = secret.Cached(be)
	}
	checks := make([]adapter.Check, 0, len(paths))
	for _, path := range paths {
		tail := l10n.Msgf("kae cannot attribute it to an account")
		if fileAccount, attributed := claude.ReadPlaintextAttribution(path); attributed && listErr == nil {
			if matches, complete := claudeAccountsOwning(ctx, be, claudeAccounts, fileAccount); len(matches) > 0 {
				tail = l10n.Msgf("it matches registered account %s", l10n.List(matches))
			} else if complete {
				tail = l10n.Msgf("it matches no registered account")
			}
		}
		checks = append(checks, adapter.Check{
			Tool: constants.ToolClaude, Code: constants.CheckPlaintextFallback, Status: constants.StatusWarn,
			Message: l10n.Msgf("a plaintext Claude credential is at %s while the Keychain is the primary store;"+
				" Claude started without Keychain access runs on it; %s", app.displayPath(path), l10n.Unstopped(tail)),
		})
	}
	return checks
}

// claudePlaintextSwitchWarnings is the warning of each plaintext Claude
// credential beside the Keychain store a switch to claude/accountName meets: the
// real home's ~/.claude and that account's credential store (docs/CLI.md § kae
// use). The check is an lstat, so it reads no content and starts no process, and
// the message carries the path alone. Another tool has none.
func (app *App) claudePlaintextSwitchWarnings(tool, accountName string) []message {
	if tool != constants.ToolClaude {
		return nil
	}
	target := []account.Account{{Tool: tool, Name: accountName}}
	var warnings []message
	for _, path := range claudeKeychainOnlyFallbacks(app, target, accountToolName) {
		warnings = append(warnings, msgf("a plaintext Claude credential is at %s; Claude started without Keychain access"+
			" runs on it instead of the selected account; see docs/CLI.md Recovery guidance", app.displayPath(path)))
	}
	return warnings
}

// claudeKeychainOnlyFallbacks is the path of each plaintext Claude credential
// in a store kae keeps in the Keychain alone — the real home's ~/.claude, then
// the credential store of each Claude account in rows, which key names by tool
// and account — found by an lstat alone and never read (docs/CLI.md § kae ls
// Semantics). It is empty, never nil, when Claude is not an enabled tool or no
// such file exists.
func claudeKeychainOnlyFallbacks[T any](app *App, rows []T, key func(T) (tool, name string)) []string {
	return slices.DeleteFunc(claudeKeychainOnlyPaths(app, rows, key), claudePlaintextAbsent)
}

// claudeKeychainOnlyPaths is the path of the plaintext Claude credential of
// each store claudeKeychainOnlyFallbacks looks at, whether or not a file is
// there. It is empty, never nil, when Claude is not an enabled tool.
func claudeKeychainOnlyPaths[T any](app *App, rows []T, key func(T) (tool, name string)) []string {
	paths := []string{}
	if !slices.Contains(app.enabledTools(), constants.ToolClaude) {
		return paths
	}
	stores := []string{""}
	for _, row := range rows {
		if tool, name := key(row); tool == constants.ToolClaude {
			stores = append(stores, app.Paths.CredStoreDir(constants.ToolClaude, name))
		}
	}
	for _, store := range stores {
		path, _ := claude.PlaintextFallback(claudeCredentialStoreEnv(app.Env, store))
		if path != "" && !slices.Contains(paths, path) && claudeKeychainOnlyStore(app.Paths, app.Env.Home, path) {
			paths = append(paths, path)
		}
	}
	return paths
}

// claudeRealHomePlaintextExists reports whether claudeKeychainOnlyFallbacks finds a
// plaintext Claude credential in the real home's ~/.claude, looking at no account store.
func (app *App) claudeRealHomePlaintextExists() bool {
	return len(claudeKeychainOnlyFallbacks(app, []account.Account{}, accountToolName)) > 0
}

// accountToolName is a registered account's tool and name, the key of
// claudeKeychainOnlyFallbacks.
func accountToolName(acc account.Account) (tool, name string) { return acc.Tool, acc.Name }

// claudeCredentialStoreEnv is env with Claude's credential base dir set to store
// alone, or left to the real home's default when store is empty.
func claudeCredentialStoreEnv(env adapter.Env, store string) adapter.Env {
	keys := map[string]string{isolationEnvVar(constants.ToolClaude): "", credentialEnvVar(constants.ToolClaude): store}
	getenv, lookup := env.Getenv, env.LookupEnv
	env.Getenv = func(key string) string {
		if value, ok := keys[key]; ok {
			return value
		}
		return getenv(key)
	}
	env.LookupEnv = func(key string) (string, bool) {
		if value, ok := keys[key]; ok {
			return value, value != ""
		}
		if lookup == nil {
			value := getenv(key)
			return value, value != ""
		}
		return lookup(key)
	}
	return env
}

// claudeAccountsOwning names the registered Claude accounts in accounts whose recorded
// identity, or saved credential, carries the file account's provider user and
// organization. complete is false when a payload could not be read, since an
// unread account may be the owner: "no match" then would be a guess.
func claudeAccountsOwning(ctx context.Context, be secret.Backend, accounts []account.Account, fileAccount claude.OAuthCredentialAttribution) (names []string, complete bool) {
	if be == nil {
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

// claudeKeychainOnlyStore reports whether the plaintext credential path the
// adapter resolved lies in a store kae keeps in the Keychain alone: the real
// home's ~/.claude or an account's credential store. Another config dir, such as
// a managed launch's home, may hold its login in that file on purpose.
func claudeKeychainOnlyStore(p paths.Paths, home, path string) bool {
	dir := filepath.Dir(path)
	name := filepath.Base(dir)
	return isRealClaudeHome(home, dir) || config.ValidName(name) && p.CredStoreDir(constants.ToolClaude, name) == dir
}

// claudeStatuslinePlaintextFallback reports a plaintext Claude credential the
// launch may run on (docs/CLI.md § Claude statusline input).
func claudeStatuslinePlaintextFallback(p paths.Paths, env adapter.Env, configPath string) bool {
	// An existence check first, so the configuration is read only when a file is there.
	if !claudeKeychainOnlyFallback(p, env) {
		return false
	}
	// Re-check with the configured driver.
	return claudeKeychainOnlyFallback(p, claudeStatuslineConfigEnv(p, env, configPath))
}

// claudeKeychainOnlyFallback reports a plaintext Claude credential for env, an
// environment the configured driver already applies to, in a store kae keeps
// in the Keychain alone.
func claudeKeychainOnlyFallback(p paths.Paths, env adapter.Env) bool {
	path, present := claude.PlaintextFallback(env)
	return present && claudeKeychainOnlyStore(p, env.Home, path)
}

// claudeStatuslineConfigEnv applies the configured Claude driver to env. An
// unreadable configuration leaves env as it is: it cannot show that the file
// is the primary store.
func claudeStatuslineConfigEnv(p paths.Paths, env adapter.Env, configPath string) adapter.Env {
	if configPath == "" {
		configPath = p.ConfigFile()
	}
	if cfg, _, err := config.Load(configPath); err == nil {
		env.Getenv = claudeDriverGetenv(env.Getenv, cfg)
	}
	return env
}
