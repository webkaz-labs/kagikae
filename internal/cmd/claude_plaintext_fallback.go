package cmd

import (
	"context"
	"slices"
	"strings"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/secret"
)

// claudePlaintextFallbackChecks reports a plaintext Claude credential in the
// credential base dir on macOS under the Keychain driver (docs/CLI.md
// § `kae doctor --json`). The message carries the path and the names of the
// registered accounts the file's account matches, never a token, id or email.
// A nil backend leaves the file unattributed. kae does not remove the file.
func (app *App) claudePlaintextFallbackChecks(ctx context.Context, be secret.Backend, toolFilter string) []adapter.Check {
	if toolFilter != "" && toolFilter != constants.ToolClaude || !slices.Contains(app.enabledTools(), constants.ToolClaude) {
		return nil
	}
	path, present := claude.PlaintextFallback(app.Env)
	if !present {
		return nil
	}
	display := app.displayPath(path)
	owner, attributed := claude.ReadPlaintextAttribution(path)
	var message l10n.Msg
	switch matches := app.claudeAccountsOwning(ctx, be, owner); {
	case !attributed || be == nil:
		message = l10n.Msgf("a plaintext Claude credential is at %s while the Keychain is the primary store;"+
			" Claude started without Keychain access runs on it; kae cannot attribute it to an account", display)
	case len(matches) > 0:
		message = l10n.Msgf("a plaintext Claude credential is at %s while the Keychain is the primary store;"+
			" Claude started without Keychain access runs on it; it matches registered account %s", display, strings.Join(matches, ", "))
	default:
		message = l10n.Msgf("a plaintext Claude credential is at %s while the Keychain is the primary store;"+
			" Claude started without Keychain access runs on it; it matches no registered account", display)
	}
	return []adapter.Check{{
		Tool: constants.ToolClaude, Code: constants.CheckPlaintextFallback,
		Status: constants.StatusWarn, Message: message,
	}}
}

// claudeAccountsOwning names the registered Claude accounts whose recorded
// identity, or saved credential, carries owner's provider user and organization.
func (app *App) claudeAccountsOwning(ctx context.Context, be secret.Backend, owner claude.OAuthCredentialAttribution) []string {
	if be == nil || owner.User == "" {
		return nil
	}
	accounts, err := account.List(app.Paths.AccountsDir())
	if err != nil {
		return nil
	}
	names := []string{}
	for _, acc := range accounts {
		if acc.Tool != constants.ToolClaude {
			continue
		}
		if recorded, ok := storedPayload(ctx, be, acc, claude.OAuthIdentityArtifact); ok {
			if identity := claude.ParseOAuthAccountIdentity(recorded); identity.User == owner.User &&
				(identity.Organization == "" || identity.Organization == owner.Organization) {
				names = append(names, acc.Name)
				continue
			}
		}
		if saved, ok := storedPayload(ctx, be, acc, credentialArtifactName(constants.ToolClaude)); ok {
			if attribution, known := claude.ParseOAuthCredentialAttribution(saved); known &&
				attribution.User == owner.User && attribution.Organization == owner.Organization {
				names = append(names, acc.Name)
			}
		}
	}
	slices.Sort(names)
	return names
}

// claudeStatuslinePlaintextFallback reports a plaintext Claude credential the
// launch may run on (docs/CLI.md § Claude statusline input). The configured
// driver decides whether the file is the primary store, and the configuration
// is read only when an entry exists.
func claudeStatuslinePlaintextFallback(p paths.Paths, env adapter.Env, configPath string) bool {
	if _, present := claude.PlaintextFallback(env); !present {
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
	env.Getenv = claudeDriverGetenv(env.Getenv, cfg)
	_, present := claude.PlaintextFallback(env)
	return present
}
