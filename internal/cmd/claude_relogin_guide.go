package cmd

import (
	"strings"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
)

// claudeReloginArgv is the one Claude re-login kae names for an account: the
// named form, which renews the account's managed login, in a bound directory
// as well, that every Claude using the account reads (docs/CLI.md § Recovery
// guidance). JSON reports carry it as relogin_command so that readers run it
// instead of composing their own.
func claudeReloginArgv(account string) []string {
	return []string{"kae", "relogin", constants.ToolClaude, account}
}

// accountReloginCommand is the relogin_command of an account row: for a Claude
// account the re-login its messages name (accountLogin), and nothing for other
// tools.
func accountReloginCommand(tool, account string, route loginRoute) []string {
	if tool != constants.ToolClaude {
		return nil
	}
	argv, _ := accountLogin(tool, account, route)
	return argv
}

// refuseUnreadClaudeGlobalLogin refuses a login into the global Claude item
// (kae relogin claude outside a bound directory, its --scope global form and
// kae add --restore claude) while the real user settings name a managed login:
// the ordinary terminal reads that login, so the global one would renew
// nothing it uses (docs/CLI.md § Recovery guidance). A settings file kae
// cannot read refuses nothing here; the login's own checks still apply.
func (app *App) refuseUnreadClaudeGlobalLogin(account string) error {
	if !app.ordinaryClaudeReadsManagedLogin() {
		return nil
	}
	if account == "" {
		account = app.activeAccounts()[constants.ToolClaude]
	}
	if account == "" {
		return errf(constants.ExitUnsafeRefused, "ordinary Claude terminals use a managed login, not the global login this would update; to sign in again, run: kae relogin claude <account>").
			withReason(constants.ReloginReasonOrdinaryUsesManagedLogin)
	}
	return errf(constants.ExitUnsafeRefused, "ordinary Claude terminals use the managed login of each account, not the global login this would update; %s", claudeReloginGuide(account)).
		withReason(constants.ReloginReasonOrdinaryUsesManagedLogin).withClaudeRelogin(account)
}

// ordinaryClaudeRelogin is the re-login an ordinary sign-in reminder for
// account names, as an argument vector and as a remedy clause: the one Claude
// re-login while the ordinary terminal reads a managed login, otherwise the
// global re-login of the active account, which the ordinary terminal reads
// (docs/CLI.md § Recovery guidance, § Automatic login maintenance).
func (app *App) ordinaryClaudeRelogin(account string) ([]string, message) {
	if app.ordinaryClaudeReadsManagedLogin() {
		return claudeReloginArgv(account), claudeReloginGuide(account)
	}
	return []string{"kae", "relogin", constants.ToolClaude}, msgf("to sign in again outside a bound directory, run: kae relogin claude")
}

// claudeReloginCommand is claudeReloginArgv as the command line a message names.
func claudeReloginCommand(account string) string {
	return strings.Join(claudeReloginArgv(account), " ")
}

// claudeReloginGuide is the remedy clause every Claude re-login message ends
// with, so the wording and the command have one source.
func claudeReloginGuide(account string) message {
	return l10n.Bare(msgf("to sign in again, run: kae relogin claude %s", account))
}

// claudeRecapture is the report's `recapture`: the login that saves an account again
// with its identity.
type claudeRecapture struct {
	Command reportschema.List[string] `json:"command"`
	// SwitchFirst: the account is active and Command refuses it until a switch to
	// another account.
	SwitchFirst bool `json:"switch_first,omitempty"`
}

// claudeRecaptureRemedy is the login that saves claude/account again with its
// identity, for a capture that records none or a login whose credential and
// identity record name different accounts, as the report's fields and as the
// clause that names it. The managed relogin compares with that identity and would
// stop too, so unlike accountLoginRemedy it is never named. Under a managed login
// reference kae add captures and puts the previous login back, but refuses the
// active account (docs/CLI.md § kae add Semantics).
func (app *App) claudeRecaptureRemedy(account string) (claudeRecapture, message) {
	active := app.activeAccounts()[constants.ToolClaude] == account
	if !app.ordinaryClaudeReadsManagedLogin() {
		argv, clause := accountLogin(constants.ToolClaude, account, loginRoute{active: active})
		return claudeRecapture{Command: argv}, clause
	}
	recapture := claudeRecapture{Command: []string{"kae", "add", constants.ToolClaude, account}, SwitchFirst: active}
	if active {
		return recapture, msgf("switch to another account with kae use claude <account>, then run: kae add claude %s, and log in as claude/%s", account, account)
	}
	return recapture, msgf("to log in as that account, run: kae add claude %s (captures the new login and restores the previous live state)", account)
}

// claudeAutomaticCheckCommand is the command that resolves an automatic Claude
// check of account with reason: kae use claude when the user settings name an
// earlier generation, else the account's re-login.
func claudeAutomaticCheckCommand(account string, reason constants.ReloginAutomaticCheckReason) string {
	if reason == constants.ReloginAutomaticReferenceStale {
		return claudeManagedUseCommand(account)
	}
	return claudeReloginCommand(account)
}

// claudeManagedReloginGuide is claudeReloginGuide for the managed re-login of
// the active account. With moveOrdinary (loginRoute.moveOrdinary) it adds the
// switch that points ordinary terminals at the managed login it renews.
func claudeManagedReloginGuide(account string, moveOrdinary bool) message {
	if moveOrdinary {
		return msgf("to sign in again, run: %s, then, so ordinary terminals use that login, run: %s",
			claudeReloginCommand(account), claudeManagedUseCommand(account))
	}
	return claudeReloginGuide(account)
}
