package cmd

import (
	"context"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/artifact"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/secret"
	"github.com/webkaz-labs/kagikae/internal/state"
)

// recaptureTargetBeforeSwitch refreshes the switch target's snapshot from the live
// store when the live login is the target's own and later than that snapshot
// (targetRecaptureValues), so the apply that follows writes the live login back
// rather than an older one over it. It returns the tools it refreshed; the caller
// leaves those out of the switch-away recapture, whose refusal would otherwise
// name a backup and a remedy for a login kae has just kept.
//
// It keeps each refreshed plan's Meta the account just saved: the apply and the
// freshness warning read the snapshot through it, and an older record can lack an
// artifact the new one has.
//
// Best-effort like the switch-away recapture: a failed write warns and leaves the
// switch to apply the snapshot as before. The switch's backup, taken before this
// runs, holds the live copy either way.
func (app *App) recaptureTargetBeforeSwitch(ctx context.Context, be secret.Backend, st *state.State, plans []toolPlan) map[string]bool {
	refreshed := map[string]bool{}
	for i, plan := range plans {
		values := app.targetRecaptureValues(ctx, be, plan, st.Active[plan.Tool])
		if values == nil {
			continue
		}
		// The snapshot being rewritten is the target's own, so its identity is
		// plan.Meta's (toolPlan.Identity says why a recapture must fill it).
		targetPlan := plan
		targetPlan.Identity = plan.Meta.Identity
		acc, err := app.persistSnapshot(ctx, be, targetPlan, values)
		if err != nil {
			warnRecaptureFailed(plan.Tool, plan.Account, err)
			continue
		}
		plans[i].Meta = acc
		refreshed[plan.Tool] = true
		infof("refreshed %s/%s snapshot from the live store, which holds a later login of that account; the switch keeps it live",
			plan.Tool, plan.Account)
	}
	return refreshed
}

// targetRecaptureValues returns the live values when a switch to plan.Account
// should file them into that account's snapshot instead of overwriting them with
// it, or nil. activeAccount is the tool's account before the switch.
// docs/CREDENTIAL-RULES.md § Recapturing the switch target's own live login owns
// the conditions; in the order checked here:
//   - **not the active account**, which is the switch-away recapture's case.
//   - **claude**, whose refresh token rotates (rotatesSingleUse); laterTargetLogin
//     answers for a tool that laterLogin orders.
//   - **no real-home plaintext fallback**: Claude without Keychain access logs in to
//     that file, so the identity record can name a login the Keychain item is not.
//   - **a judgeable snapshot**: known to the parser, and a tombstone or dated. This
//     overwrites the one copy nothing backs up, and an undated snapshot is the shape
//     an upstream expiresAt type change leaves, where kae cannot tell which is newer.
//   - **attributable**: the identity records confirm the target (liveIdentityConfirms)
//     and the credential's own ids agree (liveClaudeCredentialAgrees). The identity
//     record is a separate file from the credential, so it alone is not evidence of
//     whose credential is live.
//   - **not also the active account's**: an identity that confirms both accounts
//     cannot say which of the two the login belongs to.
//   - **not a downgrade**: the live copy does not need a re-login while the
//     snapshot still holds a usable one (recaptureWouldDowngrade's first refusal).
//   - **later**: supersedes with the live copy as the newer side.
//
// Read-only. The plaintext lstat and the snapshot-side checks come first, so a
// switch that cannot recapture reads nothing live.
func (app *App) targetRecaptureValues(ctx context.Context, be secret.Backend, plan toolPlan, activeAccount string) []artifact.Value {
	if activeAccount == plan.Account || app.globalLoginUnread(plan) {
		return nil
	}
	if !rotatesSingleUse(plan.Tool) {
		return app.laterTargetLogin(ctx, be, plan, activeAccount)
	}
	if app.claudeRealHomePlaintextExists() {
		return nil
	}
	stored, err := app.accountFreshness(ctx, be, plan.Meta)
	if err != nil || !stored.Known || (!stored.Revoked && stored.ExpiresAt.IsZero()) {
		return nil
	}
	values, anyPresent, err := readLiveValues(ctx, app.Env.Keychain(), plan.Specs)
	if err != nil || !anyPresent {
		return nil
	}
	if !liveIdentityConfirms(ctx, be, plan.Specs, plan.Meta, values) || !liveClaudeCredentialAgrees(ctx, be, plan, values) {
		return nil
	}
	if activeAccount != "" {
		activeAcc, found, err := account.Load(app.Paths.AccountDir(plan.Tool, activeAccount))
		if err != nil || found && liveIdentityConfirms(ctx, be, plan.Specs, activeAcc, values) {
			return nil
		}
	}
	live, now := liveValuesFreshness(plan.Tool, values), app.Now()
	if needsRelogin(live, now) && !needsRelogin(stored, now) || !supersedes(live, stored) {
		return nil
	}
	return values
}

// laterTargetLogin is targetRecaptureValues for a tool whose credential names its owner:
// the live login is the target's own and later than its snapshot (laterLogin), holds no
// other saved login, and is not the active account's too.
func (app *App) laterTargetLogin(ctx context.Context, be secret.Backend, plan toolPlan, activeAccount string) []artifact.Value {
	reader, ok := loginDaterFor(plan.Tool)
	if !ok {
		return nil
	}
	name := credentialArtifactName(plan.Tool)
	saved, ok := storedPayload(ctx, be, plan.Meta, name)
	if !ok {
		return nil
	}
	values, _, err := readLiveValues(ctx, app.Env.Keychain(), plan.Specs)
	if err != nil {
		return nil
	}
	live, _ := liveValuesCredential(plan.Tool, values)
	if !laterLogin(plan.Tool, live, saved) || holdsOtherLogins(plan.Tool, plan.Specs, values) {
		return nil
	}
	if activeAccount != "" {
		active, found, err := account.Load(app.Paths.AccountDir(plan.Tool, activeAccount))
		if err != nil {
			return nil
		}
		if found {
			if owned, ok := storedPayload(ctx, be, active, name); ok && reader.CompareOwner(owned, live) == adapter.OwnerSame {
				return nil
			}
		}
	}
	return values
}

// liveIdentityConfirms reports whether the live identity records among values name
// the account acc's snapshot records: every identity-only artifact recorded, live,
// and agreeing (compareIdentityRecords). Like liveLoginMatchesBackup it requires
// positive evidence: an absent or unreadable side answers false, and so does a tool
// that declares no identity-only artifact.
func liveIdentityConfirms(ctx context.Context, be secret.Backend, specs []artifact.Spec,
	acc account.Account, values []artifact.Value,
) bool {
	confirmed := false
	for i, sp := range specs {
		if !sp.IdentityOnly {
			continue
		}
		stored, ok := storedPayload(ctx, be, acc, sp.Name)
		if !ok || !values[i].Present || compareIdentityRecords(sp, stored, values[i].Data) != identityRecordsAgree {
			return false
		}
		confirmed = true
	}
	return confirmed
}

// liveClaudeCredentialAgrees reports whether the live claude credential carries its
// own account and organization ids, the live identity record names the same pair,
// and plan.Meta's snapshot credential, when it carries ids, names them too. Any id
// kae cannot read answers false. claudeReloginProfile makes the same comparison for
// a re-login.
func liveClaudeCredentialAgrees(ctx context.Context, be secret.Backend, plan toolPlan, values []artifact.Value) bool {
	credential, owner, known := liveClaudeCredentialOwner(plan, values)
	if !known {
		return false
	}
	live := claude.ParseOAuthAccountIdentity(claudeCaptureProfile(plan, values))
	if live.User != owner.User || live.Organization != owner.Organization {
		return false
	}
	saved, ok := storedPayload(ctx, be, plan.Meta, credentialArtifactName(plan.Tool))
	return !ok || (claude.Claude{}).CompareOwner(saved, credential) != adapter.OwnerDifferent
}

// liveClaudeCredentialOwner is the live claude credential in values and the account and
// organization ids it carries; known is false without a credential that has both.
func liveClaudeCredentialOwner(plan toolPlan, values []artifact.Value) (credential []byte, owner claude.OAuthCredentialAttribution, known bool) {
	for i, sp := range plan.Specs {
		if sp.Name == credentialArtifactName(constants.ToolClaude) && values[i].Present {
			owner, known = claude.ParseOAuthCredentialAttribution(values[i].Data)
			return values[i].Data, owner, known
		}
	}
	return nil, claude.OAuthCredentialAttribution{}, false
}
