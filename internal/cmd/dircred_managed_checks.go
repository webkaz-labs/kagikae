package cmd

import (
	"context"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

// managedBindingChecks reports the login of every bound directory whose Claude
// credential line names a generation of its account's managed login, which the
// bound-credential checks leave out (docs/ADAPTERS.md § Managed login source).
// A binding on a generation that is not selected, or of an account with none
// selected, is a managed_binding finding. The selected login itself is judged
// by its dated deadline observation, once per account like the store findings,
// so no Keychain item is read here.
func (app *App) managedBindingChecks(ctx context.Context, stores []boundDirStore) []adapter.Check {
	const tool = constants.ToolClaude
	checks := []adapter.Check{}
	canonical, err := app.canonicalClaudeApp(ctx)
	if err != nil {
		canonical = nil
	}
	observationCtx, cancel := context.WithTimeout(ctx, app.residentProbeLimit())
	defer cancel()
	reported := map[string]bool{}
	for _, bound := range stores {
		if !bound.Managed {
			continue
		}
		selected := ""
		if canonical != nil {
			selected, _ = canonical.selectedClaudeNativeHome(canonical.Paths.ClaudeSharedRunDir(bound.Account))
		}
		switch {
		case selected == "":
			checks = append(checks, adapter.Check{
				Tool: tool, Code: constants.CheckManagedBinding, Status: constants.StatusWarn,
				Message: msgf("%s uses the managed Claude login of claude/%s, but kae finds no selected managed login; run: kae relogin claude %s --scope shared-config",
					bound.Dir, bound.Account, bound.Account),
			})
			continue
		case !sameClaudeGeneration(app.Paths, bound.CredDir, selected):
			checks = append(checks, adapter.Check{
				Tool: tool, Code: constants.CheckManagedBinding, Status: constants.StatusWarn,
				Message: msgf("%s still names a previous managed Claude login of claude/%s; to adopt the selected login, run: cd %s && kae pin claude %s",
					bound.Dir, bound.Account, bound.Dir, bound.Account),
			})
			continue
		}
		if reported[bound.Account] {
			continue
		}
		reported[bound.Account] = true
		capture, found, err := account.Load(app.Paths.AccountDir(tool, bound.Account))
		if err != nil || !found {
			continue
		}
		now := app.Now()
		if check, ok := managedLoginDeadlineCheck(bound, app.readClaudeLoginObservation(observationCtx, capture, now), now); ok {
			checks = append(checks, check)
		}
	}
	return checks
}

// managedLoginDeadlineCheck is the credential_stale or credential_expiring
// finding for a bound directory's selected managed login, judged by its dated
// deadline as quota decisions are; an undated login reports nothing.
func managedLoginDeadlineCheck(bound boundDirStore, observed *claudeLoginObservation, now time.Time) (adapter.Check, bool) {
	cred := quotaDecisionCredential(credentialState{}, constants.ReloginWarningStoreManaged, observed, now)
	switch cred.State {
	case constants.CredentialStale:
		return adapter.Check{
			Tool: bound.Tool, Code: constants.CheckCredentialStale, Status: constants.StatusWarn,
			Message: msgf("the managed Claude login of claude/%s bound to %s passed its sign-in deadline (%s); to log in again, run: cd %s && kae relogin claude",
				bound.Account, bound.Dir, utcStamp(cred.ReloginBy), bound.Dir),
		}, true
	case constants.CredentialExpiring:
		return adapter.Check{
			Tool: bound.Tool, Code: constants.CheckCredentialExpiring, Status: constants.StatusWarn,
			Message: msgf("the managed Claude login of claude/%s bound to %s needs an interactive re-login in %s (%s); to log in again, run: cd %s && kae relogin claude",
				bound.Account, bound.Dir, leadTimeMessage(cred.ReloginBy.Sub(now)), utcStamp(cred.ReloginBy), bound.Dir),
		}, true
	}
	return adapter.Check{}, false
}
