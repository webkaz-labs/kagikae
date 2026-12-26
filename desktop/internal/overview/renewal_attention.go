package overview

import (
	"slices"
)

// renewalAttentionTokens maps each check result or reason that automatic
// renewal cannot fix without a person to its menu bar wording. A new token
// from the CLI adds a row here and its text.
var renewalAttentionTokens = map[string]string{
	"relogin_needed":            "renewalAttention:relogin_needed",
	automaticCheckLoginRejected: "renewalAttention:login_rejected",
	automaticCheckSignedOut:     "renewalAttention:signed_out_unverified",
	automaticCheckOwnership:     "renewalAttention:relogin_needed",
}

// MenuBarNotices is the menu bar tooltip's and tray menu's lines after the
// app line: a quota watch that stays stopped, the plaintext Claude login, a
// Claude login of another account and what automatic renewal could not fix
// (desktop/DESIGN.md). Lines name the provider and account only.
func (a *App) MenuBarNotices() []string {
	var lines []string
	for _, line := range []string{a.watchAttention(), a.ClaudePlaintextNotice(), a.claudeLoginMismatchNotice()} {
		if line != "" {
			lines = append(lines, line)
		}
	}
	return append(lines, a.renewalAttention()...)
}

// renewalAttentionKey is the wording key of the check's reason or result that
// needs a person; the reason is read first.
func renewalAttentionKey(check automaticRenewalCheck) (string, bool) {
	for _, token := range []string{check.Reason, check.Result} {
		if key, ok := renewalAttentionTokens[token]; ok {
			return key, true
		}
	}
	return "", false
}

func (a *App) renewalAttention() []string {
	if !a.live || a.localQuotaOnly() {
		return nil
	}
	var lines []string
	for _, tool := range []string{"codex", "claude"} {
		r := &a.automaticRenewal
		if tool == "claude" {
			r = &a.claudeRenewal
		}
		if r.failed {
			continue
		}
		if r.report.stopped {
			lines = append(lines, a.text("renewalAttentionStopped:"+tool))
		}
		accountLine := func(account, key string, relogin bool) {
			row := accountRegistration(a.Accounts, tool, account)
			if row.Name == "" {
				return
			}
			line := tool + "/" + account + ": " + a.text(key)
			if command := claudeReloginCommand(row); relogin && command != "" {
				line = a.joinParts(line, command)
			}
			lines = append(lines, line)
		}
		for _, account := range r.report.pendingBrowserAccounts {
			accountLine(account, "renewalAttentionApproval", true)
		}
		for _, check := range r.report.lastChecks {
			if slices.Contains(r.report.pendingBrowserAccounts, check.Account) {
				continue
			}
			if key, ok := renewalAttentionKey(check); ok {
				accountLine(check.Account, key, true)
			} else if !check.FailingSince.IsZero() {
				// The cause decides the command, and doctor names it.
				accountLine(check.Account, "renewalAttentionFailing", false)
			}
		}
	}
	return lines
}
