package cmd

import (
	"context"
	"slices"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

// claudeFailureLasting is how long the checks of an account fail before kae doctor, the
// statusline and the app report it, and the longest gap between two checks of one
// failure. A loaded Mac fails a few checks and recovers by itself.
const claudeFailureLasting = 30 * reloginWatchInterval

// claudeCheckFailures are the reasons of a Claude check that read no login or renewed none.
var claudeCheckFailures = []constants.ReloginAutomaticCheckReason{
	constants.ReloginAutomaticIdentityMissing, constants.ReloginAutomaticClientMissing,
	constants.ReloginAutomaticKeychainItemUnverified, constants.ReloginAutomaticStoreUnverified,
	constants.ReloginAutomaticCheckTimedOut, constants.ReloginAutomaticStatusFailed,
	constants.ReloginAutomaticBrowserLoginFailed,
}

// continueFailure carries the failure of the account's previous check into check when
// check fails too, or only waits: a wait that read no login, or that follows a failed
// browser login, does not end the failure.
func (check *automaticAccountCheck) continueFailure(previous automaticAccountCheck) {
	gap := check.CheckedAt.Sub(previous.CheckedAt)
	if previous.FailingSince.IsZero() || gap < 0 || gap > claudeFailureLasting {
		return
	}
	if check.Reason == "" && check.Result == constants.ReloginWatchRetryLater &&
		(check.LoginExpiresAt.IsZero() || previous.Reason == constants.ReloginAutomaticBrowserLoginFailed) {
		check.Reason = previous.Reason
	}
	if slices.Contains(claudeCheckFailures, check.Reason) {
		check.FailingSince = previous.FailingSince
	}
}

// startFailure dates a failure that continues none.
func (check *automaticAccountCheck) startFailure() {
	if check.FailingSince.IsZero() && slices.Contains(claudeCheckFailures, check.Reason) {
		check.FailingSince = check.CheckedAt
	}
}

// failureLasts reports whether the checks have failed for claudeFailureLasting.
func (check automaticAccountCheck) failureLasts() bool {
	return !check.FailingSince.IsZero() && check.CheckedAt.Sub(check.FailingSince) >= claudeFailureLasting
}

// lastingClaudeFailure reports a lasting failure of row that is still news. The job checks
// one of its accounts per pass.
func lastingClaudeFailure(record automaticCheckRecord, row automaticAccountCheck, now time.Time) bool {
	return row.failureLasts() && now.Sub(row.CheckedAt) <= automaticCheckCurrent+time.Duration(len(record.Accounts))*reloginWatchInterval
}

// claudeCheckFailedMessage says why the automatic job could not check or renew the login
// of claude/name and what to do. ok is false for another reason.
func (app *App) claudeCheckFailedMessage(name string, reason constants.ReloginAutomaticCheckReason) (m message, ok bool) {
	switch reason {
	case constants.ReloginAutomaticIdentityMissing:
		_, remedy := app.claudeRecaptureRemedy(name)
		return msgf("kae could not check the login of claude/%s because the saved account lacks the identity to compare it with; capture the account again: %s", name, remedy), true
	case constants.ReloginAutomaticClientMissing:
		return msgf("kae could not check the login of claude/%s because it could not find Claude Code; to see whether it starts, run: claude --version", name), true
	case constants.ReloginAutomaticKeychainItemUnverified:
		return msgf("kae could not check the login of claude/%s because it could not verify its Keychain item; unlock the login Keychain, and if this remains, %s", name, claudeReloginGuide(name)), true
	case constants.ReloginAutomaticStoreUnverified:
		return msgf("kae could not check the login of claude/%s because it could not verify the login or its store; for the cause or a new sign-in, run: kae relogin claude %s", name, name), true
	case constants.ReloginAutomaticCheckTimedOut:
		return msgf("kae could not check the login of claude/%s in time; to see whether Claude Code answers, run: claude auth status; if this remains, %s", name, claudeReloginGuide(name)), true
	case constants.ReloginAutomaticStatusFailed:
		return msgf("kae could not check the login of claude/%s because Claude Code did not report its sign-in status; to see whether it answers, run: claude auth status; if this remains, %s", name, claudeReloginGuide(name)), true
	case constants.ReloginAutomaticBrowserLoginFailed:
		return msgf("kae could not renew the login of claude/%s because the browser sign-in failed; %s", name, claudeReloginGuide(name)), true
	}
	return message{}, false
}

// claudeCheckFailedNote is the cause as the statusline names it.
func claudeCheckFailedNote(reason constants.ReloginAutomaticCheckReason) message {
	switch reason {
	case constants.ReloginAutomaticIdentityMissing:
		return msgf("no saved identity")
	case constants.ReloginAutomaticClientMissing:
		return msgf("Claude Code not found")
	case constants.ReloginAutomaticKeychainItemUnverified:
		return msgf("Keychain item not verified")
	case constants.ReloginAutomaticCheckTimedOut:
		return msgf("no answer in time")
	case constants.ReloginAutomaticStatusFailed:
		return msgf("no sign-in status from Claude Code")
	case constants.ReloginAutomaticBrowserLoginFailed:
		return msgf("browser sign-in failed")
	default:
		return msgf("login or its store not verified")
	}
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
		} else if m, ok := app.claudeCheckFailedMessage(check.Account, check.Reason); ok {
			reportMessage(m)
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
		if !lastingClaudeFailure(record, row, app.Now()) {
			continue
		}
		if m, ok := app.claudeCheckFailedMessage(row.Account, row.Reason); ok {
			checks = append(checks, adapter.Check{
				Tool: constants.ToolClaude, Code: constants.CheckLoginNotRenewed, Status: constants.StatusWarn, Message: m,
			})
		}
	}
	return checks
}
