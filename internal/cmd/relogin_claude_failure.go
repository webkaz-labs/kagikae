package cmd

import (
	"context"
	"slices"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

// claudeFailureLasting is how long the checks of an account fail before kae doctor, the
// statusline and the app report it. A loaded Mac fails a few checks and recovers by itself.
const claudeFailureLasting = 30 * reloginWatchInterval

// claudeCheckFailure is a reason of a Claude check that read no login or renewed none:
// the cause as the statusline names it, and the sentence with what to do.
type claudeCheckFailure struct {
	reason  constants.ReloginAutomaticCheckReason
	note    message
	explain func(app *App, name string) message
}

var claudeCheckFailures = []claudeCheckFailure{
	{constants.ReloginAutomaticIdentityMissing, msgf("no saved identity"), func(app *App, name string) message {
		_, remedy := app.claudeRecaptureRemedy(name)
		return msgf("kae could not check the login of claude/%s because the saved account lacks the identity to compare it with; capture the account again: %s", name, remedy)
	}},
	{constants.ReloginAutomaticClientMissing, msgf("Claude Code not found"), func(_ *App, name string) message {
		return msgf("kae could not check the login of claude/%s because it could not find Claude Code; to see whether it starts, run: claude --version", name)
	}},
	{constants.ReloginAutomaticStoreUnverified, msgf("login or its store not verified"), func(_ *App, name string) message {
		return msgf("kae could not check the login of claude/%s because it could not verify the login or its store; for the cause or a new sign-in, run: kae relogin claude %s", name, name)
	}},
	{constants.ReloginAutomaticKeychainItemUnverified, msgf("Keychain item not verified"), func(_ *App, name string) message {
		return msgf("kae could not check the login of claude/%s because it could not verify its Keychain item; unlock the login Keychain, and if this remains, %s", name, claudeReloginGuide(name))
	}},
	{constants.ReloginAutomaticCheckTimedOut, msgf("no answer in time"), func(_ *App, name string) message {
		return msgf("kae could not check the login of claude/%s in time; to see whether Claude Code answers, run: claude auth status; if this remains, %s", name, claudeReloginGuide(name))
	}},
	{constants.ReloginAutomaticStatusFailed, msgf("no sign-in status from Claude Code"), func(_ *App, name string) message {
		return msgf("kae could not check the login of claude/%s because Claude Code did not report its sign-in status; to see whether it answers, run: claude auth status; if this remains, %s", name, claudeReloginGuide(name))
	}},
	{constants.ReloginAutomaticRenewalFailed, msgf("renewal failed"), func(_ *App, name string) message {
		return msgf("kae read the login of claude/%s but could not renew it; %s", name, claudeReloginGuide(name))
	}},
}

// claudeCheckFailureOf is the failure that reason names. ok is false for another reason.
func claudeCheckFailureOf(reason constants.ReloginAutomaticCheckReason) (failure claudeCheckFailure, ok bool) {
	i := slices.IndexFunc(claudeCheckFailures, func(failure claudeCheckFailure) bool { return failure.reason == reason })
	if i < 0 {
		return claudeCheckFailure{}, false
	}
	return claudeCheckFailures[i], true
}

// claudeCheckCurrent is how long a check stands for the present state among accounts
// that the job checks in turn, one per pass. A pass on a loaded Mac can miss its minute.
func claudeCheckCurrent(accounts int) time.Duration {
	return automaticCheckCurrent + 2*time.Duration(accounts)*reloginWatchInterval
}

// trackFailure dates a failure of check, from the account's previous check when that one
// was still current: a Mac that slept between them says nothing about the time asleep. A
// wait that read no login continues the previous failure with its reason, and so does any
// wait after a failed renewal, which only another try can end.
func (check *automaticAccountCheck) trackFailure(previous automaticAccountCheck, accounts int) {
	gap := check.CheckedAt.Sub(previous.CheckedAt)
	continues := !previous.FailingSince.IsZero() && gap >= 0 && gap <= claudeCheckCurrent(accounts)
	if continues && check.Reason == "" && check.Result == constants.ReloginWatchRetryLater &&
		(!check.loginRead || previous.Reason == constants.ReloginAutomaticRenewalFailed) {
		check.Reason = previous.Reason
	}
	if _, failed := claudeCheckFailureOf(check.Reason); !failed {
		return
	}
	if !check.FailingSince.IsZero() {
		return
	}
	check.FailingSince = check.CheckedAt
	if continues {
		check.FailingSince = previous.FailingSince
	}
}

// lastingClaudeFailure reports a failure of row that has lasted and is still news. It took
// more than two checks, however many accounts take turns.
func (record automaticCheckRecord) lastingClaudeFailure(row automaticAccountCheck, now time.Time) bool {
	current := claudeCheckCurrent(len(record.Accounts))
	lasted := row.CheckedAt.Sub(row.FailingSince)
	return !row.FailingSince.IsZero() && lasted >= claudeFailureLasting && lasted > current && now.Sub(row.CheckedAt) <= current
}

// printClaudeCheckFailures follows the text status of an active job, for each account the
// job does not renew or could not check. Between two passes that job is not Running.
func (app *App) printClaudeCheckFailures(ctx context.Context, report automaticReloginReport) {
	if report.Status != constants.ReloginAutomaticActive {
		return
	}
	for _, check := range report.LastChecks {
		if check.Reason == constants.ReloginAutomaticManagedLoginMissing {
			reportMessage(app.claudeManagedLoginMissingHere(ctx, constants.ExitUnsafeRefused, check.Account))
		} else if failure, ok := claudeCheckFailureOf(check.Reason); ok {
			reportMessage(failure.explain(app, check.Account))
		}
	}
}

// claudeCheckFailedChecks is doctor's login_not_renewed finding for Claude: the job is on,
// and its checks of an account keep failing. reported are doctor's earlier findings.
func (app *App) claudeCheckFailedChecks(ctx context.Context, reported []adapter.Check) []adapter.Check {
	if !app.claudeAutomaticConsented() || slices.ContainsFunc(reported, func(check adapter.Check) bool {
		return check.Tool == constants.ToolClaude && check.Code == constants.CheckLoginMaintenanceStopped
	}) {
		return nil
	}
	var checks []adapter.Check
	record := app.readAutomaticChecks(ctx, constants.ToolClaude)
	for _, row := range record.Accounts {
		if failure, ok := claudeCheckFailureOf(row.Reason); ok && record.lastingClaudeFailure(row, app.Now()) {
			checks = append(checks, adapter.Check{
				Tool: constants.ToolClaude, Code: constants.CheckLoginNotRenewed, Status: constants.StatusWarn,
				Message: failure.explain(app, row.Account),
			})
		}
	}
	return checks
}
