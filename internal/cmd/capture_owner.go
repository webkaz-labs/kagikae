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
	// An --identity the user gave states whose login this is, so an older recorded
	// address does not speak against it.
	recorded, live := acc.Identity, plan.Identity
	if plan.IdentityGiven {
		recorded = plan.Identity
	}
	if plan.Tool == constants.ToolClaude {
		login, disowned := liveClaudeLogin(plan, values)
		var verdict adapter.OwnerVerdict
		if verdict, why, byEmail = app.claudeRecordsVerdict(ctx, plan, acc, login, recorded); verdict != adapter.OwnerUnknown {
			return why, byEmail
		}
		// Neither the digest nor an address can be compared with this login, and the
		// capture would save the two together.
		if disowned && (acc.ClaudeIdentityDigest != "" || !plan.IdentityGiven && isEmail(recorded)) {
			return msgf("the login's credential and its identity record name different accounts"), false
		}
		live = login.Email
	}
	if !plan.IdentityGiven && isEmail(recorded) && isEmail(live) && !sameEmail(recorded, live) {
		return msgf("the identity recorded for %s/%s is another address", plan.Tool, plan.Account), true
	}
	return message{}, false
}

// claudeRecordsVerdict compares login with the digest in acc's metadata and then with
// the account's managed login. recorded is the account's address. why and byEmail are
// recordedElsewhereDiffers's, for OwnerDifferent.
func (app *App) claudeRecordsVerdict(ctx context.Context, plan toolPlan, acc account.Account,
	login claudeadapter.OAuthAccountIdentity, recorded string,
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
	case managed.User != login.User && sameEmail(recorded, login.Email):
		// A /login inside the managed login can have made it another account's: the
		// address recorded for the account then speaks for the live login.
		return adapter.OwnerUnknown, message{}, false
	}
	return adapter.OwnerDifferent, msgf("it is not the account the managed login of %s/%s signs in as", plan.Tool, plan.Account),
		managed.User != login.User && isEmail(login.Email)
}

// liveClaudeLogin is the account of the live claude login: the ids the credential
// itself stores, with the address of the live identity record when that names the same
// user, or else that record, which can be older than the credential. disowned says that
// the record names another user than the credential, so the login has no address and no
// digest.
func liveClaudeLogin(plan toolPlan, values []artifact.Value) (login claudeadapter.OAuthAccountIdentity, disowned bool) {
	record := claudeadapter.ParseOAuthAccountIdentity(claudeCaptureProfile(plan, values))
	_, owner, known := liveClaudeCredentialOwner(plan, values)
	switch {
	case !known:
		return record, false
	case record.User == owner.User:
		return record.InOrganization(owner.Organization), false
	}
	return claudeadapter.OAuthAccountIdentity{User: owner.User, Organization: owner.Organization}, record.User != ""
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
