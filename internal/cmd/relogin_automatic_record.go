package cmd

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/paths"
)

const (
	automaticCheckLock  = "relogin-automatic-checks"
	automaticCheckLimit = 64 << 10
)

// automaticCheckCurrent is how long a check stands for the present state. A running job
// checks every reloginWatchInterval.
const automaticCheckCurrent = 10 * reloginWatchInterval

// automaticCheckRecord is the automatic job's last result per registered
// account, overwritten in place, plus the reason the job last stopped. It
// holds account names, tokens and times only: no credential, email or path.
type automaticCheckRecord struct {
	SchemaVersion    int                            `json:"schema_version"`
	JobStoppedReason constants.ReloginAutomaticStop `json:"job_stopped_reason,omitempty"`
	JobStoppedAt     time.Time                      `json:"job_stopped_at,omitzero"`
	Accounts         []automaticAccountCheck        `json:"accounts"`
	// JobResumedAt is when kae last tried to start the stopped job by itself,
	// JobResumeTries how many such tries in a row no completed pass followed, and
	// JobResumeFailed that the last one did not start it.
	JobResumedAt    time.Time `json:"job_resumed_at,omitzero"`
	JobResumeTries  int       `json:"job_resume_tries,omitzero"`
	JobResumeFailed bool      `json:"job_resume_failed,omitzero"`
	// ClaudeFailures has the runs of failures by Claude account (updateFailures).
	ClaudeFailures map[string]claudeFailureRuns `json:"claude_failures,omitempty"`
}

type automaticAccountCheck struct {
	Account        string                                `json:"account"`
	CheckedAt      time.Time                             `json:"checked_at"`
	Result         constants.ReloginAutomaticCheckResult `json:"result"`
	Reason         constants.ReloginAutomaticCheckReason `json:"reason,omitempty"`
	LoginExpiresAt time.Time                             `json:"login_expires_at,omitzero"`
	// FailingSince is when a lasting failure of a Claude account began. Only a status
	// report has it (setAutomaticChecks).
	FailingSince time.Time `json:"failing_since,omitzero"`
	// loginRead: this pass read the login or its sign-out, whether or not it has a
	// deadline.
	loginRead bool
	// failure is why this pass failed, also when Reason names something else.
	failure constants.ReloginAutomaticCheckReason
}

// validToken reports whether value is one of its enum's tokens.
func validToken[T interface {
	~string
	constants.Enum
}](value T) bool {
	_, ok := constants.Parse[T](string(value))
	return ok
}

func automaticCheckFile(tool string) string {
	return "relogin-automatic-" + tool + ".json"
}

func emptyAutomaticCheckRecord() automaticCheckRecord {
	return automaticCheckRecord{SchemaVersion: constants.SchemaVersion, Accounts: []automaticAccountCheck{}}
}

func decodeAutomaticCheckRecord(raw []byte, err error) (automaticCheckRecord, error) {
	var record automaticCheckRecord
	if err != nil {
		return record, err
	}
	if len(raw) > automaticCheckLimit || json.Unmarshal(raw, &record, json.RejectUnknownMembers(true)) != nil ||
		record.SchemaVersion != constants.SchemaVersion || record.Accounts == nil ||
		(record.JobStoppedReason == "") != record.JobStoppedAt.IsZero() ||
		record.JobStoppedReason != "" && !validToken(record.JobStoppedReason) ||
		record.JobResumeTries < 0 || record.JobResumeTries > 0 && record.JobResumedAt.IsZero() {
		return automaticCheckRecord{}, fs.ErrInvalid
	}
	for _, check := range record.Accounts {
		if !config.ValidFileName(check.Account) || check.CheckedAt.IsZero() || !validToken(check.Result) ||
			check.Reason != "" && !validToken(check.Reason) {
			return automaticCheckRecord{}, fs.ErrInvalid
		}
	}
	for account, runs := range record.ClaudeFailures {
		if !config.ValidFileName(account) || !runs.Checks.valid() || !runs.Renewals.valid() {
			return automaticCheckRecord{}, fs.ErrInvalid
		}
	}
	return record, nil
}

// recordAutomaticChecks overwrites the rows of the accounts a pass checked and
// drops rows of accounts that are no longer registered. A stop recorded
// earlier is cleared: the job ran a pass again, with or without accounts.
func (app *App) recordAutomaticChecks(ctx context.Context, tool string, registered []string, checks []automaticAccountCheck) {
	if len(checks) == 0 {
		app.clearAutomaticStop(ctx, tool)
		return
	}
	app.changeAutomaticChecks(ctx, tool, func(record *automaticCheckRecord) bool {
		record.clearStop()
		if tool == constants.ToolClaude {
			for _, check := range checks {
				record.updateFailures(check, len(registered))
			}
			maps.DeleteFunc(record.ClaudeFailures, func(account string, _ claudeFailureRuns) bool {
				return !slices.Contains(registered, account)
			})
		}
		kept := record.Accounts[:0]
		for _, row := range record.Accounts {
			if slices.Contains(registered, row.Account) && !slices.ContainsFunc(checks, func(check automaticAccountCheck) bool {
				return check.Account == row.Account
			}) {
				kept = append(kept, row)
			}
		}
		for _, check := range checks {
			if config.ValidFileName(check.Account) && validToken(check.Result) {
				kept = append(kept, check)
			}
		}
		slices.SortFunc(kept, func(a, b automaticAccountCheck) int { return strings.Compare(a.Account, b.Account) })
		record.Accounts = kept
		return true
	})
}

// recordAutomaticStop notes why the job stopped and keeps the account rows.
func (app *App) recordAutomaticStop(ctx context.Context, tool string, reason constants.ReloginAutomaticStop) {
	app.changeAutomaticChecks(ctx, tool, func(record *automaticCheckRecord) bool {
		record.JobStoppedReason, record.JobStoppedAt = reason, app.Now().UTC()
		return true
	})
}

// clearStop drops the stop and the count of failed starts, and reports whether
// there was one: the job works again.
func (record *automaticCheckRecord) clearStop() bool {
	stopped := record.JobStoppedReason != "" || record.JobResumeTries != 0
	record.JobStoppedReason, record.JobStoppedAt, record.JobResumeTries = "", time.Time{}, 0
	return stopped
}

// noteResumed records that the counted start succeeded.
func (record *automaticCheckRecord) noteResumed() bool {
	record.JobResumeFailed = false
	return true
}

// clearAutomaticStop drops a recorded stop and keeps the account rows: the
// job ran again, or enabling it started it again. Without a recorded stop it
// writes nothing.
func (app *App) clearAutomaticStop(ctx context.Context, tool string) {
	if record := app.readAutomaticChecks(ctx, tool); !record.clearStop() {
		return
	}
	app.changeAutomaticChecks(ctx, tool, (*automaticCheckRecord).clearStop)
}

// changeAutomaticChecks applies update to tool's check record under its lock
// and writes the record when update reports a change. A record kae read but
// cannot decode, such as one a newer kae wrote, counts as absent: the pass
// starts it again instead of leaving it unread for good (docs/DATA-MODEL.md).
// A read that failed still writes nothing.
// It returns whether the change is on disk.
func (app *App) changeAutomaticChecks(ctx context.Context, tool string, update func(*automaticCheckRecord) bool) bool {
	decode := func(raw []byte, err error) (automaticCheckRecord, error) {
		if err != nil {
			return automaticCheckRecord{}, err
		}
		record, err := decodeAutomaticCheckRecord(raw, nil)
		if errors.Is(err, fs.ErrInvalid) {
			return emptyAutomaticCheckRecord(), nil
		}
		return record, err
	}
	const unchanged = "unchanged"
	return changeStateRecord(ctx, app, automaticCheckFile(tool), automaticCheckLock, automaticCheckLimit,
		decode, emptyAutomaticCheckRecord, func(record *automaticCheckRecord) (string, bool) {
			if !update(record) {
				return unchanged, false
			}
			return "", true
		}) == ""
}

// noteAutomaticToolMissing records that the job waits for its tool and says so on
// stderr. A job that misses it again keeps the first time and says nothing more.
func (app *App) noteAutomaticToolMissing(ctx context.Context, tool string) {
	if app.readAutomaticChecks(ctx, tool).JobStoppedReason == constants.ReloginAutomaticStopBindingStale {
		return
	}
	app.recordAutomaticStop(ctx, tool, constants.ReloginAutomaticStopBindingStale)
	status := "kae relogin --automatic status"
	if tool == constants.ToolClaude {
		status += " claude"
	}
	infof("automatic login maintenance waits: the %s executable is missing or no longer trusted; to check, run: %s", tool, status)
}

// noteAutomaticToolFound clears what noteAutomaticToolMissing recorded. The
// count of starts stays until a completed pass.
func (app *App) noteAutomaticToolFound(ctx context.Context, tool string) {
	if app.readAutomaticChecks(ctx, tool).JobStoppedReason == "" {
		return
	}
	app.changeAutomaticChecks(ctx, tool, func(record *automaticCheckRecord) bool {
		record.JobStoppedReason, record.JobStoppedAt = "", time.Time{}
		return true
	})
}

// readAutomaticChecks returns the last recorded checks of accounts that are
// still registered. It never writes.
func (app *App) readAutomaticChecks(ctx context.Context, tool string) automaticCheckRecord {
	return readAutomaticCheckRecord(ctx, app.Paths, tool)
}

// readAutomaticCheckRecord is readAutomaticChecks for a caller without an App,
// such as the statusline. It takes no lock and writes nothing.
func readAutomaticCheckRecord(ctx context.Context, p paths.Paths, tool string) automaticCheckRecord {
	dir, err := filepath.EvalSymlinks(p.StateDir)
	if err != nil {
		return automaticCheckRecord{}
	}
	var source quotaSourceFile
	record, err := decodeAutomaticCheckRecord(source.read(ctx, filepath.Join(dir, automaticCheckFile(tool)), true))
	if err != nil {
		return automaticCheckRecord{}
	}
	record.Accounts = slices.DeleteFunc(record.Accounts, func(check automaticAccountCheck) bool {
		info, err := os.Lstat(p.AccountDir(tool, check.Account))
		return err != nil || !info.IsDir()
	})
	return record
}

// setAutomaticChecks copies the checks recorded until now into a status report. A row
// with a lasting failure names it, unless a reason of its own asks for a person.
func (report *automaticReloginReport) setAutomaticChecks(record automaticCheckRecord, now time.Time) {
	if len(record.Accounts) != 0 {
		report.LastChecks = slices.Clone(record.Accounts)
		for i := range report.LastChecks {
			check := &report.LastChecks[i]
			run, _ := record.lastingClaudeFailure(check.Account, now)
			if _, failed := claudeCheckFailureOf(check.Reason); run.Count != 0 && (failed || check.Reason == "") {
				check.Reason = run.Reason
			}
			check.FailingSince = run.First
		}
	}
	report.JobStoppedReason, report.JobStoppedAt = record.JobStoppedReason, record.JobStoppedAt
	report.resumedAt, report.resumeTries, report.resumeFailed = record.JobResumedAt, record.JobResumeTries, record.JobResumeFailed
}

// printAutomaticChecks writes one line per recorded account check.
func printAutomaticChecks(tool string, checks []automaticAccountCheck) {
	for _, check := range checks {
		label := (reloginWatchRow{Status: string(check.Result)}).statusLabel()
		checked := check.CheckedAt.Local().Format(localLoginDeadlineLayout)
		if check.LoginExpiresAt.IsZero() {
			reportf("Last check of %s/%s at %s: %s", tool, check.Account, checked, label)
		} else {
			reportf("Last check of %s/%s at %s: %s, login ends %s", tool, check.Account, checked, label,
				check.LoginExpiresAt.Local().Format(localLoginDeadlineLayout))
		}
		switch check.Reason {
		case constants.ReloginAutomaticBrowserProfileNotReady:
			reportMessage(dedicatedChromeProfileUnavailable(tool, check.Account))
		case constants.ReloginAutomaticLoginRejected:
			reportMessage(claudeLoginRejectedMessage(check.Account))
		case constants.ReloginAutomaticSignedOutUnverified:
			reportMessage(msgf("Claude Code reported the login of claude/%s signed out, which kae could not confirm; %s", check.Account, claudeReloginGuide(check.Account)))
		case constants.ReloginAutomaticReferenceStale:
			reportMessage(msgf("The Claude user settings still name an earlier login of claude/%s than the selected one; to point them at the selected login, run: %s", check.Account, claudeAutomaticCheckCommand(check.Account, check.Reason)))
		}
	}
}
