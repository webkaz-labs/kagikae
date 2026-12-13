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
// A binding that does not name the selected generation exactly as kae renders
// it, or of an account with none selected, is a managed_binding finding: Claude
// names the Keychain item from the literal path, so another spelling of the
// selected generation reads another item. The selected login itself is judged
// by its dated deadline observation, once per account like the store findings;
// no secret is read here.
func (app *App) managedBindingChecks(ctx context.Context, stores []boundDirStore) []adapter.Check {
	const tool = constants.ToolClaude
	checks := []adapter.Check{}
	observationCtx, cancel := context.WithTimeout(ctx, app.residentProbeLimit())
	defer cancel()
	type accountLogin struct {
		selected string
		reported bool
	}
	logins := map[string]*accountLogin{}
	recorded := claudeLoginStateForDisplay(app.Paths)
	for _, bound := range stores {
		if !bound.Managed {
			continue
		}
		login := logins[bound.Account]
		if login == nil {
			login = &accountLogin{}
			login.selected, _ = app.selectedManagedLogin(ctx, recorded, bound.Account)
			logins[bound.Account] = login
		}
		switch {
		case login.selected == "":
			checks = append(checks, adapter.Check{
				Tool: tool, Code: constants.CheckManagedBinding, Status: constants.StatusWarn,
				Message: msgf("%s uses the managed Claude login of claude/%s, but kae finds no selected managed login; run: %s",
					bound.Dir, bound.Account, claudeManagedEnrollCommand(bound.Account)),
			})
			continue
		case bound.CredDir != login.selected:
			checks = append(checks, adapter.Check{
				Tool: tool, Code: constants.CheckManagedBinding, Status: constants.StatusWarn,
				Message: msgf("%s does not name the selected managed Claude login of claude/%s as kae renders it; to adopt it, run: %s",
					bound.Dir, bound.Account, claudeManagedPinCommand(bound.Dir, bound.Account)),
			})
			continue
		}
		if login.reported {
			continue
		}
		login.reported = true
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
