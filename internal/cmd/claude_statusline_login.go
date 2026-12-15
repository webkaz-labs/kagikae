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

// claudeStatuslineUsesManagedLogin reports whether a callback of scope runs on
// its account's managed login, the login the automatic Claude job maintains:
// a kae run -s child, a managed-login launch, or an ordinary real-home session
// whose user settings name a managed login.
func claudeStatuslineUsesManagedLogin(p paths.Paths, env adapter.Env, scope string) bool {
	switch {
	case scope == constants.ClaudeLaunchScopeTemporaryShared, scope == constants.ClaudeLaunchScopeManagedLogin:
		return true
	case claudeRealHomeSharedSession(env, scope):
		ref, err := readClaudeUserSettingsRefAt(filepath.Join(env.Home, ".claude", claudeUserSettingsName))
		return err == nil && ref.Present && claudeManagedLinePlace(p, ref.Value) != ""
	}
	return false
}

// claudeStatuslineLoginNote is the short note a Claude statusline appends for
// account's login while the automatic Claude job is enabled (docs/CLI.md
// § Claude statusline input): the first of an approval waiting, a login no
// longer valid or possibly signed out, user settings naming the previous
// login, a login ending within reloginLeadTime, and a stopped job. It reads
// the job's check record and lstats the job's plist under home: no Keychain,
// lock or child process. "" when nothing applies.
func claudeStatuslineLoginNote(ctx context.Context, p paths.Paths, home, account string, now time.Time) string {
	if account == "" || home == "" {
		return ""
	}
	plist, err := os.Lstat(newAutomaticClaudeAgent(home).path)
	if err != nil || !plist.Mode().IsRegular() {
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
		switch {
		case row.Result == constants.ReloginWatchReloginNeeded:
			return l10n.Sprintf("%s re-login awaits your approval; run %s", account, relogin)
		case row.Reason == constants.ReloginAutomaticLoginRejected:
			return l10n.Sprintf("%s login is no longer valid; run %s", account, relogin)
		case row.Reason == constants.ReloginAutomaticSignedOutUnverified:
			return l10n.Sprintf("%s login may be signed out; run %s", account, relogin)
		case row.Reason == constants.ReloginAutomaticReferenceStale:
			return l10n.Sprintf("Claude settings name the previous login of %s; run %s", account, claudeManagedUseCommand(account))
		case !row.LoginExpiresAt.IsZero() && !row.LoginExpiresAt.After(now.Add(reloginLeadTime)):
			return l10n.Sprintf("%s login ends %s; run %s", account, row.LoginExpiresAt.Local().Format(time.DateOnly), relogin)
		}
	}
	if record.JobStoppedReason != "" || now.Sub(latest) >= claudeStatuslineStopAfter && claudeStatuslineAwakeFor(now, claudeStatuslineStopAfter) {
		return l10n.Sprintf("automatic re-login has stopped; run %s", relogin)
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
