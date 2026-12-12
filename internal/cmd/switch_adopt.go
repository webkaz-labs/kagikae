package cmd

import (
	"context"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/artifact"
	"github.com/webkaz-labs/kagikae/internal/secret"
	"github.com/webkaz-labs/kagikae/internal/state"
)

// adoptTargetLiveLogins files the live login into the switch target's snapshot when
// that login is the target's own and later than the snapshot (targetLiveAdoption),
// so the apply that follows writes the live copy back rather than an older one over
// it. It returns the tools it adopted for; the caller leaves those out of the
// switch-away recapture, whose decline would otherwise name a backup and a remedy
// for a login kae has just filed under its account.
//
// It writes each adopted plan's reloaded snapshot back into plans, because
// applySnapshot resolves the payloads through plan.Meta's artifact records and the
// write can change which of them are present.
//
// Best-effort like the recapture: a failed write warns and leaves the switch to
// apply the snapshot as before. The switch's backup, taken before this runs, holds
// the live copy either way.
func (app *App) adoptTargetLiveLogins(ctx context.Context, be secret.Backend, st *state.State, plans []toolPlan) map[string]bool {
	adopted := map[string]bool{}
	for i, plan := range plans {
		values := app.targetLiveAdoption(ctx, be, plan, st.Active[plan.Tool])
		if values == nil {
			continue
		}
		// The snapshot being rewritten is the target's own, so its identity is
		// plan.Meta's (toolPlan.Identity says why the recaptures must fill it).
		adoptPlan := plan
		adoptPlan.Identity = plan.Meta.Identity
		if err := app.persistSnapshot(ctx, be, adoptPlan, values); err != nil {
			warnRecaptureFailed(plan.Tool, plan.Account, err)
			continue
		}
		if acc, found, err := account.Load(app.Paths.AccountDir(plan.Tool, plan.Account)); err == nil && found {
			plans[i].Meta = acc
		}
		adopted[plan.Tool] = true
		infof("adopted the live %s login into snapshot %s/%s: it is that account's own login and later than the snapshot",
			plan.Tool, plan.Tool, plan.Account)
	}
	return adopted
}

// targetLiveAdoption returns the live values when a switch to plan.Account should
// file them into that account's snapshot instead of overwriting them with it, or
// nil. activeAccount is the tool's account before the switch; the target being the
// active account is the switch-away recapture's case, not this one.
//
// All three questions are the recaptures' own, asked with the target as the
// account (docs/CREDENTIAL-RULES.md § Recapturing the switch target's own live login):
//   - **claude only**, because the harvest of a rotating credential is
//     (rotatesSingleUse).
//   - **attributable**: liveIdentityConfirms, positive evidence only.
//   - **later**: supersedes with the live copy as the newer side. The snapshot side
//     must be judgeable too — known to the parser and either a tombstone or dated —
//     because this overwrites the one copy nothing backs up, and an undated
//     snapshot is the shape an upstream expiresAt type change leaves, where kae
//     cannot tell which copy is newer.
//
// Read-only; the switch also asks it before the locks to leave out the target's
// stale-snapshot warning, and asks again under them before writing.
func (app *App) targetLiveAdoption(ctx context.Context, be secret.Backend, plan toolPlan, activeAccount string) []artifact.Value {
	if !rotatesSingleUse(plan.Tool) || activeAccount == plan.Account {
		return nil
	}
	values, anyPresent, err := readLiveValues(ctx, plan.Specs)
	if err != nil || !anyPresent {
		return nil
	}
	if !liveIdentityConfirms(ctx, be, plan.Specs, plan.Meta, values) {
		return nil
	}
	stored, err := app.accountFreshness(ctx, be, plan.Meta)
	if err != nil || !stored.Known || (!stored.Revoked && stored.ExpiresAt.IsZero()) {
		return nil
	}
	if !supersedes(liveValuesFreshness(plan.Tool, values), stored) {
		return nil
	}
	return values
}

// liveIdentityConfirms reports whether the live identity records among values name
// the account acc's snapshot records: every identity-only artifact recorded and
// live, both sides account records (identityComparable), and agreeing
// (identityDiffers). It is liveLoginMatchesBackup's question with the snapshot as
// the reference, and like it requires positive evidence — an absent or unreadable
// side answers false, and so does a tool that declares no identity-only artifact.
func liveIdentityConfirms(ctx context.Context, be secret.Backend, specs []artifact.Spec,
	acc account.Account, values []artifact.Value,
) bool {
	confirmed := false
	for i, sp := range specs {
		if !sp.IdentityOnly {
			continue
		}
		stored, ok := storedPayload(ctx, be, acc, sp.Name)
		if !ok || !values[i].Present {
			return false
		}
		if !identityComparable(stored, values[i].Data) || identityDiffers(sp, stored, values[i].Data) {
			return false
		}
		confirmed = true
	}
	return confirmed
}
