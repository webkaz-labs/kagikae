package cmd

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

// claudeFailureLasting is the least time from the first to the last of the failures that
// kae doctor, the statusline and the app report (claudeFailureRun.lasts). A loaded Mac
// fails a few checks and recovers by itself.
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
		return msgf("kae read the login of claude/%s but could not renew it; check the network connection, and if this remains, %s", name, claudeReloginGuide(name))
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

// claudeFailureRun is a run of failures of one kind of an account in the check record:
// checks that read no login, or renewals that failed. Only a failure counts, so a job that
// waits makes no run last longer.
type claudeFailureRun struct {
	// Reason is that of the last failure.
	Reason constants.ReloginAutomaticCheckReason `json:"reason"`
	First  time.Time                             `json:"first"`
	Last   time.Time                             `json:"last"`
	Count  int                                   `json:"count"`
}

// valid reports whether run is empty or one that add made. It is not compared with the
// clock or the row, which can be earlier after the clock was set back.
func (run claudeFailureRun) valid() bool {
	_, failed := claudeCheckFailureOf(run.Reason)
	return run == claudeFailureRun{} || failed && run.Count > 0 && !run.First.IsZero() && !run.Last.Before(run.First)
}

// current is how long a failure of run stands for the present state among accounts that
// the job checks in turn, one per pass. A pass on a loaded Mac can miss its minute, and
// after a failed renewal the job waits before it tries again.
func (run claudeFailureRun) current(accounts int) time.Duration {
	current := automaticCheckCurrent + 2*time.Duration(accounts)*reloginWatchInterval
	if run.Reason == constants.ReloginAutomaticRenewalFailed {
		current += reloginWatchRetryWait
	}
	return current
}

// add counts a failure. One that comes too long after the last, as after a sleep, or
// before it, after the clock was set back, starts the run again.
func (run *claudeFailureRun) add(reason constants.ReloginAutomaticCheckReason, at time.Time, accounts int) {
	if gap := at.Sub(run.Last); run.Count == 0 || gap < 0 || gap > run.current(accounts) {
		*run = claudeFailureRun{First: at}
	}
	run.Reason, run.Last = reason, at
	run.Count++
}

// lasts reports a run of three failures or more over claudeFailureLasting, the last of
// which is still current.
func (run claudeFailureRun) lasts(accounts int, now time.Time) bool {
	age := now.Sub(run.Last)
	return run.Count >= 3 && run.Last.Sub(run.First) >= claudeFailureLasting && age >= 0 && age <= run.current(accounts)
}

// claudeFailureRuns are the runs of an account.
type claudeFailureRuns struct {
	Checks   claudeFailureRun `json:"checks,omitzero"`
	Renewals claudeFailureRun `json:"renewals,omitzero"`
}

// updateFailures counts check's failure, or ends the runs of its account. The cause of a
// failure counts also when the row's reason is another. A failed renewal, or a check that
// read the login and did not fail after it, ends the run of failed checks. A result other
// than a wait or a failure ends both: the login was renewed or is not due, the account has
// no managed login, or a person has to act.
func (record *automaticCheckRecord) updateFailures(check automaticAccountCheck, accounts int) {
	runs := record.ClaudeFailures[check.Account]
	cause := cmp.Or(check.failure, check.Reason)
	_, failed := claudeCheckFailureOf(cause)
	switch {
	case check.Result != constants.ReloginWatchRetryLater && check.Result != constants.ReloginWatchUnavailable:
		runs = claudeFailureRuns{}
	case cause == constants.ReloginAutomaticRenewalFailed:
		runs.Checks = claudeFailureRun{}
		runs.Renewals.add(cause, check.CheckedAt, accounts)
	case failed:
		runs.Checks.add(cause, check.CheckedAt, accounts)
	case check.loginRead:
		runs.Checks = claudeFailureRun{}
	}
	if runs == (claudeFailureRuns{}) {
		delete(record.ClaudeFailures, check.Account)
		return
	}
	if record.ClaudeFailures == nil {
		record.ClaudeFailures = map[string]claudeFailureRuns{}
	}
	record.ClaudeFailures[check.Account] = runs
}

// lastingClaudeFailure is the run of failures of account that kae reports, if one lasts.
func (record automaticCheckRecord) lastingClaudeFailure(account string, now time.Time) (claudeFailureRun, bool) {
	runs := record.ClaudeFailures[account]
	for _, run := range []claudeFailureRun{runs.Checks, runs.Renewals} {
		if run.lasts(len(record.Accounts), now) {
			return run, true
		}
	}
	return claudeFailureRun{}, false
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

// claudeFailingLoginChecks is doctor's login_not_renewed finding for Claude: the job is on,
// and its checks or renewals of an account keep failing. reported are doctor's earlier findings.
func (app *App) claudeFailingLoginChecks(ctx context.Context, reported []adapter.Check) []adapter.Check {
	if !app.claudeAutomaticConsented() || slices.ContainsFunc(reported, func(check adapter.Check) bool {
		return check.Tool == constants.ToolClaude && check.Code == constants.CheckLoginMaintenanceStopped
	}) {
		return nil
	}
	var checks []adapter.Check
	record := app.readAutomaticChecks(ctx, constants.ToolClaude)
	for _, row := range record.Accounts {
		if run, ok := record.lastingClaudeFailure(row.Account, app.Now()); ok {
			failure, _ := claudeCheckFailureOf(run.Reason)
			checks = append(checks, adapter.Check{
				Tool: constants.ToolClaude, Code: constants.CheckLoginNotRenewed, Status: constants.StatusWarn,
				Message: failure.explain(app, row.Account),
			})
		}
	}
	return checks
}
