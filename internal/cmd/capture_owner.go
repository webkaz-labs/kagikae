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
// set-identity with the address of the live login lets it in.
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
	live := plan.Identity
	if plan.Tool == constants.ToolClaude {
		login := liveClaudeLogin(plan, values)
		var verdict adapter.OwnerVerdict
		if verdict, why, byEmail = app.claudeRecordsVerdict(ctx, plan, acc, login); verdict != adapter.OwnerUnknown {
			return why, byEmail
		}
		live = login.Email
	}
	// An --identity the user gave states whose login this is, so an older recorded
	// address does not speak against it.
	if !plan.IdentityGiven && isEmail(acc.Identity) && isEmail(live) && !sameEmail(acc.Identity, live) {
		return msgf("the identity recorded for %s/%s is another address", plan.Tool, plan.Account), true
	}
	return message{}, false
}

// claudeRecordsVerdict compares login with the digest in acc's metadata and then with
// the account's managed login. why and byEmail are recordedElsewhereDiffers's, for
// OwnerDifferent.
func (app *App) claudeRecordsVerdict(ctx context.Context, plan toolPlan, acc account.Account,
	login claudeadapter.OAuthAccountIdentity,
) (verdict adapter.OwnerVerdict, why message, byEmail bool) {
	switch {
	case acc.ClaudeIdentityDigest == "" || login.Digest == "":
	case login.MatchesDigest(acc.ClaudeIdentityDigest):
		return adapter.OwnerSame, message{}, false
	case login.Organization != "":
		return adapter.OwnerDifferent, msgf("it is not the account kae recorded when it captured %s/%s", plan.Tool, plan.Account), false
	}
	managed := app.managedClaudeLoginIdentity(ctx, plan.Account)
	switch {
	case login.User == "" || managed.User == "":
		return adapter.OwnerUnknown, message{}, false
	case managed.User == login.User && (login.Organization == "" || managed.Organization == login.Organization):
		return adapter.OwnerSame, message{}, false
	case managed.User != login.User &&
		(sameEmail(acc.Identity, login.Email) || plan.IdentityGiven && sameEmail(plan.Identity, login.Email)):
		// A /login inside the managed login can have made it another account's: the
		// address recorded for the account, or given for it, then speaks for the live
		// login.
		return adapter.OwnerUnknown, message{}, false
	}
	return adapter.OwnerDifferent, msgf("it is not the account the managed login of %s/%s signs in as", plan.Tool, plan.Account),
		managed.User != login.User && isEmail(login.Email)
}

// liveClaudeLogin is the account of the live claude login: the ids the credential
// itself stores, with the address of the live identity record, or else that record.
// Without a record that names an account it has no address and no digest.
// liveClaudeRecordOfAnother has refused a record of another user before.
func liveClaudeLogin(plan toolPlan, values []artifact.Value) claudeadapter.OAuthAccountIdentity {
	record := claudeadapter.ParseOAuthAccountIdentity(claudeCaptureProfile(plan, values))
	_, owner, known := liveClaudeCredentialOwner(plan, values)
	switch {
	case !known:
		return record
	case record.User == owner.User:
		return record.InOrganization(owner.Organization)
	}
	return claudeadapter.OAuthAccountIdentity{User: owner.User, Organization: owner.Organization}
}

// liveClaudeRecordOfAnother reports whether the live identity record names another user
// than the ids the live claude credential carries. One of the two is older, so a capture
// would save a login of one account with the record of another.
func liveClaudeRecordOfAnother(plan toolPlan, values []artifact.Value) bool {
	_, owner, known := liveClaudeCredentialOwner(plan, values)
	record := claudeadapter.ParseOAuthAccountIdentity(claudeCaptureProfile(plan, values))
	return known && record.User != "" && record.User != owner.User
}

// liveClaudeCredentialOwner is the live claude credential in values and the account and
// organization ids it carries; known is false without a credential that has both.
func liveClaudeCredentialOwner(plan toolPlan, values []artifact.Value) (credential []byte, owner claudeadapter.OAuthCredentialAttribution, known bool) {
	for i, sp := range plan.Specs {
		if sp.Name == credentialArtifactName(constants.ToolClaude) && values[i].Present {
			owner, known = claudeadapter.ParseOAuthCredentialAttribution(values[i].Data)
			return values[i].Data, owner, known
		}
	}
	return nil, claudeadapter.OAuthCredentialAttribution{}, false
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
