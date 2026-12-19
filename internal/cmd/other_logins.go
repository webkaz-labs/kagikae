package cmd

import (
	"context"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/artifact"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/secret"
)

// otherLoginsHolder is tool's adapter when it can carry a second saved login
// beside the one it names (adapter.OtherLoginsHolder).
func otherLoginsHolder(tool string) (adapter.OtherLoginsHolder, bool) {
	ad, err := adapter.ForTool(tool)
	if err != nil {
		return nil, false
	}
	h, ok := ad.(adapter.OtherLoginsHolder)
	return h, ok
}

// holdsOtherLogins reports whether a credential artifact among values, read for
// specs, carries a second saved login. A tool without the hook never does.
// Identity-only artifacts are not credentials and are not asked.
func holdsOtherLogins(tool string, specs []artifact.Spec, values []artifact.Value) bool {
	h, ok := otherLoginsHolder(tool)
	if !ok {
		return false
	}
	for i, sp := range specs {
		if !sp.IdentityOnly && values[i].Present && h.HoldsOtherLogins(values[i].Data) {
			return true
		}
	}
	return false
}

// otherLoginsRemedy is the remedy for a live login that holds a second saved login.
// Codex has no command that removes a single saved login, and its logout revokes
// every one of them, the grant kae saved for the current account included
// (docs/ADAPTERS.md § Live auth locations).
func otherLoginsRemedy(tool string) message {
	return msgf("sign out in %s (this revokes every saved login, including the one kae saved for the current account), "+
		"then run kae add %s <account> for each account again", tool, tool)
}

// savedLoginRemedy is the remedy for a saved login that holds one: the account is
// logged in again, which replaces the snapshot.
func savedLoginRemedy(tool, accountName string) message {
	return msgf("to log in to %s again as account %s, run: kae add %s %s", tool, accountName, tool, accountName)
}

// storeRemedy is the remedy for a bound or isolated store that holds one: the
// sign-out happens inside that store, which only holds its own login.
func storeRemedy(tool, configDir string) message {
	return msgf("sign out inside that store (%s=%s %s logout, or in the bound directory), which revokes every saved login in it, then run the command again",
		isolationEnvVar(tool), configDir, tool)
}

// errLiveOtherLogins refuses a switch whose live login holds a second saved login:
// replacing the file would move that login away with the account it was saved under.
func errLiveOtherLogins(tool string) *cmdError {
	return errf(constants.ExitUnsafeRefused,
		"the live %s login holds other saved logins, which a switch would move away, so kae will not switch it; %s",
		tool, otherLoginsRemedy(tool))
}

// errSavedOtherLogins refuses applying a snapshot that holds a second saved login:
// the switch would bring another account's login in.
func errSavedOtherLogins(tool, accountName string) *cmdError {
	return errf(constants.ExitUnsafeRefused,
		"snapshot %s/%s holds other saved logins, which a switch would bring in, so kae will not apply it; %s",
		tool, accountName, savedLoginRemedy(tool, accountName))
}

// errStoreOtherLogins refuses writing a snapshot over a bound or isolated store
// that already holds a second saved login, which the write would move away.
func errStoreOtherLogins(tool, accountName, configDir string) *cmdError {
	return errf(constants.ExitUnsafeRefused,
		"the %s store of account %s holds other saved logins, which writing its saved login would move away, so kae will not write it; %s",
		tool, accountName, storeRemedy(tool, configDir))
}

// otherLoginsReason is why a recapture declined a login that holds a second saved
// login: no account owns it whole, so filing it under any name would record
// another account's login too.
func otherLoginsReason(tool, accountName string) message {
	return msgf("the live %s login holds other saved logins, so kae cannot file it as %s/%s", tool, tool, accountName)
}

// errCaptureOtherLogins is captureSnapshot's refusal of such a login.
func errCaptureOtherLogins(tool, accountName string) *cmdError {
	return errf(constants.ExitUnsafeRefused,
		"the live %s login holds other saved logins, so kae will not capture it as %s/%s; %s",
		tool, tool, accountName, otherLoginsRemedy(tool))
}

// preflightOtherLogins runs the refusals that precede a switch's backup and first
// write, once per path: every snapshot a plan would apply (snapshotValues, which
// refuses one that holds a second saved login; skipped when be is nil), then the
// live login each plan would replace. A live read that fails is not this refusal:
// the switch's own reads report it.
func (app *App) preflightOtherLogins(ctx context.Context, be secret.Backend, plans []toolPlan) error {
	if be != nil {
		for _, plan := range plans {
			if _, err := snapshotValues(ctx, be, plan); err != nil {
				return err
			}
		}
	}
	for _, plan := range plans {
		if h, ok := otherLoginsHolder(plan.Tool); ok && app.liveHoldsOtherLogins(ctx, h, plan) {
			return errLiveOtherLogins(plan.Tool)
		}
	}
	return nil
}

// liveHoldsOtherLogins reads the credential artifact alone of the live login plan
// would replace. A read that fails is not this refusal.
func (app *App) liveHoldsOtherLogins(ctx context.Context, h adapter.OtherLoginsHolder, plan toolPlan) bool {
	sp, ok := specByName(plan.Specs, credentialArtifactName(plan.Tool))
	if !ok {
		return false
	}
	live, err := artifact.ReadLive(ctx, app.Env.Keychain(), sp)
	return err == nil && live.Present && h.HoldsOtherLogins(live.Data)
}

// refuseStoreOtherLogins refuses writing the saved login of tool/accountName into
// the bound or isolated store at configDir when either the saved login (stored) or
// the store's own copy holds a second saved login. sp is the store's credential spec.
func refuseStoreOtherLogins(ctx context.Context, kc keychain.Keychain, tool, accountName, configDir string, sp artifact.Spec, stored []byte) error {
	h, ok := otherLoginsHolder(tool)
	if !ok {
		return nil
	}
	if h.HoldsOtherLogins(stored) {
		return errSavedOtherLogins(tool, accountName)
	}
	if existing, err := artifact.ReadLive(ctx, kc, sp); err == nil && existing.Present && h.HoldsOtherLogins(existing.Data) {
		return errStoreOtherLogins(tool, accountName, configDir)
	}
	return nil
}

// preflightBindOtherLogins is that refusal for one tool of a profile-wide bind, run
// for every tool before the first one is written so a refused profile writes
// nothing. What it cannot resolve is left to the writer, which reports it.
func (app *App) preflightBindOtherLogins(ctx context.Context, be secret.Backend, tool, accountName string, dirs bindDirs) error {
	if _, ok := otherLoginsHolder(tool); !ok {
		return nil
	}
	artName := credentialArtifactName(tool)
	specs, err := app.dirSpecs(ctx, tool, dirs)
	if err != nil {
		return nil
	}
	sp, ok := specByName(specs, artName)
	if !ok {
		return nil
	}
	_, data, _, err := app.snapshotCredential(ctx, be, tool, accountName, artName)
	if err != nil {
		return nil
	}
	return refuseStoreOtherLogins(ctx, app.Env.Keychain(), tool, accountName, dirs.Config, sp, data)
}

// preflightGlobalIsolatedOtherLogins is preflightBindOtherLogins for the global
// isolated homes of targets (kae use -i, kae run -i).
func (app *App) preflightGlobalIsolatedOtherLogins(ctx context.Context, be secret.Backend, targets []runTarget) error {
	for _, target := range targets {
		dirs := bindDirs{Config: app.Paths.GlobalIsolatedHomeDir(target.Tool, target.Account), Cred: app.credStoreDir(target.Tool, target.Account)}
		if err := app.preflightBindOtherLogins(ctx, be, target.Tool, target.Account, dirs); err != nil {
			return err
		}
	}
	return nil
}
