package cmd

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/paths"
)

// claudeStatuslineStopAfter is how long the automatic Claude job may leave its
// record and plist unchanged while the Mac is awake before the statusline
// reports it stopped. A pass runs every reloginWatchInterval.
const claudeStatuslineStopAfter = 15 * reloginWatchInterval

// machineAwakeSince is when the machine last booted or woke, zero when
// unknown. A test replaces it.
var machineAwakeSince = platformAwakeSince

// claudeStatuslineMaintainedAccount is the account whose managed login, the
// login the automatic Claude job maintains, a callback of scope runs on: the
// label's account for a kae run -s child or a managed-login launch, and for an
// ordinary real-home session the account whose managed login the user
// settings name. "" for any other launch.
func claudeStatuslineMaintainedAccount(p paths.Paths, env adapter.Env, scope, label string) string {
	switch {
	case scope == constants.ClaudeLaunchScopeTemporaryShared, scope == constants.ClaudeLaunchScopeManagedLogin:
		return label
	case claudeRealHomeSharedSession(env, scope):
		ref, err := readClaudeUserSettingsRefAt(filepath.Join(env.Home, ".claude", claudeUserSettingsName))
		if err != nil || !ref.Present {
			return ""
		}
		if place := claudeManagedLinePlace(p, ref.Value); place != "" {
			// A rename leaves the login under the old name; the state says whose it is.
			return claudeLoginOwner(claudeLoginStateForDisplay(p), place)
		}
	}
	return ""
}

// claudeStatuslineLoginNote is the short note a Claude statusline of scope
// appends while the automatic Claude job is enabled (docs/CLI.md § Claude
// statusline input), for claudeStatuslineMaintainedAccount: the first of an
// approval waiting, a login no longer valid or possibly signed out, user
// settings naming the previous login, a login ending within reloginLeadTime,
// a job waiting for Claude, a stopped job, and checks or renewals that keep failing. account is the
// account the statusline names. It lstats the job's plist first, then reads the user
// settings and the job's check record: no Keychain, lock or child process. "" when nothing applies.
func claudeStatuslineLoginNote(ctx context.Context, p paths.Paths, env adapter.Env, scope, account string, now time.Time) string {
	if env.Home == "" {
		return ""
	}
	plist, err := os.Lstat(newAutomaticClaudeAgent(env.Home).path)
	if err != nil || !plist.Mode().IsRegular() {
		return ""
	}
	account = claudeStatuslineMaintainedAccount(p, env, scope, account)
	if account == "" {
		return ""
	}
	record := readAutomaticCheckRecord(ctx, p, constants.ToolClaude)
	relogin := claudeReloginCommand(account)
	latest := plist.ModTime()
	var row *automaticAccountCheck
	for i := range record.Accounts {
		check := &record.Accounts[i]
		if check.CheckedAt.After(latest) {
			latest = check.CheckedAt
		}
		if check.Account == account {
			row = check
		}
	}
	if row != nil {
		command := claudeAutomaticCheckCommand(account, row.Reason)
		switch {
		case row.Result == constants.ReloginWatchReloginNeeded:
			return l10n.Sprintf("%s re-login awaits your approval; run %s", account, relogin)
		case row.Reason == constants.ReloginAutomaticLoginRejected:
			return l10n.Sprintf("%s login is no longer valid; run %s", account, command)
		case row.Reason == constants.ReloginAutomaticSignedOutUnverified:
			return l10n.Sprintf("%s login may be signed out; run %s", account, command)
		case row.Reason == constants.ReloginAutomaticReferenceStale:
			return l10n.Sprintf("Claude settings name the previous login of %s; run %s", account, command)
		case !row.LoginExpiresAt.IsZero() && !row.LoginExpiresAt.After(now.Add(reloginLeadTime)):
			return l10n.Sprintf("%s login ends %s; run %s", account, row.LoginExpiresAt.Local().Format(time.DateOnly), command)
		}
	}
	if record.JobStoppedReason != "" {
		// The job looks again by itself. Only a bare kae gives it a Claude that a
		// terminal alone finds.
		return l10n.Sprintf("automatic re-login waits for Claude; if this lasts, run kae in a terminal")
	}
	if now.Sub(latest) >= claudeStatuslineStopAfter && claudeStatuslineAwakeFor(now, claudeStatuslineStopAfter) {
		return l10n.Sprintf("automatic re-login has stopped; run %s", relogin)
	}
	if run, ok := record.lastingClaudeFailure(account, now); ok {
		failure, _ := claudeCheckFailureOf(run.Reason)
		return l10n.Sprintf("checks or renewals of the %s login keep failing (%s); run kae doctor claude", account, failure.note)
	}
	return ""
}

// claudeStatuslineAwakeFor reports whether the machine has been up and awake
// for at least d, so a record left unchanged across a sleep is not taken for
// a stopped job. An unknown wake time reports false.
func claudeStatuslineAwakeFor(now time.Time, d time.Duration) bool {
	since := machineAwakeSince()
	return !since.IsZero() && !since.After(now) && now.Sub(since) >= d
}
