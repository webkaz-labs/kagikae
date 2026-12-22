package cmd

import (
	"context"
	"strings"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/artifact"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/freshness"
	"github.com/webkaz-labs/kagikae/internal/secret"
)

// recordedElsewhereDiffers is why the live login in values is another account's than
// acc although acc's snapshot holds no identity record to compare it with: another
// record of kae's that is no secret names one (docs/CLI.md § kae add Semantics). Empty
// means the same account or that nothing says. byEmail says that kae account
// set-identity with the address of the live login settles it.
//
// A snapshot with an identity record, and a saved credential that names the live
// one's owner, have decided before. be is the caller's cached view, which has read
// the credential already, and the identity record too unless the live one is absent.
func (app *App) recordedElsewhereDiffers(ctx context.Context, be secret.Backend, plan toolPlan,
	acc account.Account, values []artifact.Value,
) (why message, byEmail bool) {
	if recordsIdentity(ctx, be, plan.Specs, acc) || liveOwnerVerdict(ctx, be, plan.Tool, plan.Specs, acc, values) == adapter.OwnerSame {
		return message{}, false
	}
	// An --identity the user gave states whose login this is, so an older recorded
	// address does not speak against it.
	recorded, live := acc.Identity, plan.Identity
	if plan.IdentityGiven {
		recorded = plan.Identity
	}
	if plan.Tool == constants.ToolClaude {
		record := claudeadapter.ParseOAuthAccountIdentity(claudeCaptureProfile(plan, values))
		live = record.Email
		if acc.ClaudeIdentityDigest != "" && record.Digest != "" {
			if acc.ClaudeIdentityDigest == record.Digest || acc.ClaudeIdentityDigest == record.DigestWithoutOrganization() {
				return message{}, false
			}
			if record.Organization != "" {
				return msgf("it is not the account kae recorded when it captured %s/%s", plan.Tool, plan.Account), false
			}
		}
		user, organization := liveClaudeOwner(plan, values, record)
		if managed := app.managedClaudeLoginIdentity(ctx, plan.Account); user != "" && managed.User != "" {
			sameUser := managed.User == user
			otherOrganization := sameUser && organization != "" && managed.Organization != organization
			// A /login inside the managed login can have made it another account's: the
			// address recorded for the account then speaks for the live login.
			if otherOrganization || !sameUser && !sameEmail(recorded, live) {
				return msgf("it is not the account the managed login of %s/%s signs in as", plan.Tool, plan.Account), !sameUser
			}
			if sameUser {
				return message{}, false
			}
		}
	}
	if !plan.IdentityGiven && isEmail(recorded) && isEmail(live) && !sameEmail(recorded, live) {
		return msgf("the identity recorded for %s/%s is another address", plan.Tool, plan.Account), true
	}
	return message{}, false
}

// liveClaudeOwner is the provider's user and organization of the live claude login: the
// ids the credential itself stores, or else those of record, the live identity record,
// which can be stale.
func liveClaudeOwner(plan toolPlan, values []artifact.Value, record claudeadapter.OAuthAccountIdentity) (user, organization string) {
	for i, sp := range plan.Specs {
		if sp.Name != credentialArtifactName(constants.ToolClaude) || !values[i].Present {
			continue
		}
		if owner, known := claudeadapter.ParseOAuthCredentialAttribution(values[i].Data); known {
			return owner.User, owner.Organization
		}
	}
	return record.User, record.Organization
}

// managedClaudeLoginIdentity is the account that the identity file of account's
// managed login names, or none when kae cannot tell.
func (app *App) managedClaudeLoginIdentity(ctx context.Context, account string) claudeadapter.OAuthAccountIdentity {
	native, err := app.canonicalClaudeApp(ctx)
	if err != nil {
		return claudeadapter.OAuthAccountIdentity{}
	}
	_, home, err := native.selectedClaudeLoginHome(account)
	if err != nil || home == "" {
		return claudeadapter.OAuthAccountIdentity{}
	}
	return claudeadapter.NativeConfigIdentity(home)
}

// recordsIdentity reports whether acc's snapshot holds an identity record that names
// an account, which recordedIdentityDiffers then compares.
func recordsIdentity(ctx context.Context, be secret.Backend, specs []artifact.Spec, acc account.Account) bool {
	for _, sp := range specs {
		if !sp.IdentityOnly {
			continue
		}
		stored, ok := storedPayload(ctx, be, acc, sp.Name)
		if _, isRecord := freshness.DecodeObject(stored); ok && isRecord {
			return true
		}
	}
	return false
}

func isEmail(identity string) bool {
	local, domain, found := strings.Cut(identity, "@")
	return found && local != "" && domain != ""
}

func sameEmail(a, b string) bool { return isEmail(a) && strings.EqualFold(a, b) }
