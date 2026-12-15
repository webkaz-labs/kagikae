package cmd

import (
	"context"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/secret"
)

// claudeOwnerMismatchChecks is doctor's credential_owner_mismatch (docs/CLI.md
// § `kae doctor --json`): every claude snapshot, inactive ones included, whose saved
// credential names another account than its own identity record. be is the cached
// view credentialHealthChecks passes, which has already read each credential.
//
// referenced is whether the real user settings name a managed login: the finding
// stays, because kae use -i, kae run -i and bound directories still build the
// account's credential store from the saved credential, but its remedy then
// leaves out the global relogin, which exits 10 there (claudeOwnerReferencedRemedy).
func claudeOwnerMismatchChecks(ctx context.Context, be secret.Backend, accounts []account.Account, active map[string]string, toolFilter string, referenced bool) []adapter.Check {
	checks := []adapter.Check{}
	for _, acc := range accounts {
		if acc.Tool != constants.ToolClaude || toolFilter != "" && acc.Tool != toolFilter {
			continue
		}
		if !claudeSnapshotDisowned(ctx, be, acc) {
			continue
		}
		remedy := claudeOwnerRepairRemedy(acc.Name, isActive(active, acc))
		if referenced {
			remedy = claudeOwnerReferencedRemedy()
		}
		checks = append(checks, adapter.Check{
			Tool: acc.Tool, Code: constants.CheckCredentialOwnerMismatch, Status: constants.StatusWarn,
			Message: msgf("snapshot %q holds a saved credential of another account than the one it records, so kae declines that account's own later logins; %s",
				acc.Name, remedy),
		})
	}
	return checks
}

// claudeSnapshotDisowned reports whether acc's saved credential provably names
// another account than acc's identity record. The record counts only as the one
// captured: the snapshot must have recorded its digest and the stored record must
// still match it, which is what claudeReloginProfile requires of the verified
// registered profile. Without that the repair the finding names cannot use the
// record, so a finding would never clear. Anything kae cannot read is no
// evidence. The credential is read first, so a snapshot without ids costs no
// identity read.
func claudeSnapshotDisowned(ctx context.Context, be secret.Backend, acc account.Account) bool {
	saved, ok := storedPayload(ctx, be, acc, credentialArtifactName(constants.ToolClaude))
	if !ok {
		return false
	}
	owner, known := claudeadapter.ParseOAuthCredentialAttribution(saved)
	if !known {
		return false
	}
	recorded, ok := storedPayload(ctx, be, acc, claudeadapter.OAuthIdentityArtifact)
	if !ok {
		return false
	}
	profile := claudeadapter.ParseOAuthAccountIdentity(recorded)
	if profile.User == "" || acc.ClaudeIdentityDigest == "" || profile.Digest != acc.ClaudeIdentityDigest {
		return false
	}
	return claudeProfileDisowns(profile, owner)
}

// claudeProfileDisowns reports whether a claude account profile names another
// account than a credential's own ids: the user differs, or the organization differs
// from one the profile holds. A profile without an organization does not decide it.
func claudeProfileDisowns(profile claudeadapter.OAuthAccountIdentity, owner claudeadapter.OAuthCredentialAttribution) bool {
	return profile.User != owner.User || profile.Organization != "" && profile.Organization != owner.Organization
}

// claudeOwnerRepairRemedy is the named global relogin that replaces the saved
// credential (docs/CLI.md § Named Claude relogin). It acts on the active account
// only, so an inactive one is switched to first.
func claudeOwnerRepairRemedy(accountName string, active bool) message {
	if active {
		return msgf("to replace it with a new login of that account, run outside a bound directory: kae relogin claude %s --scope global", accountName)
	}
	return msgf("to replace it with a new login of that account, run outside a bound directory: kae use claude %s, then kae relogin claude %s --scope global", accountName, accountName)
}

// claudeOwnerReferencedRemedy is the remedy while the user settings name a managed
// login. Ordinary terminals, kae use and kae run -s read that login, so the saved
// credential matters only to the routes that build the account's credential store
// from it; a relogin in a directory bound to the account replaces that store's login
// and harvests it into the snapshot (docs/CLI.md § kae relogin Semantics). The global
// relogin and kae add are not named: the first exits 10 under a reference and the
// second declines this account's own login.
func claudeOwnerReferencedRemedy() message {
	return msgf("ordinary terminals, kae use and kae run -s use the managed login and are not affected, but kae use -i, kae run -i and directories bound to this account's own store (not its managed login) build the store from the saved credential and may run as that other account; to replace it with a new login, run in such a directory: kae relogin claude")
}
