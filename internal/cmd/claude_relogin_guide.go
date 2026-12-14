package cmd

import (
	"strings"

	"github.com/webkaz-labs/kagikae/internal/constants"
)

// claudeReloginArgv is the one Claude re-login kae names for an account: the
// named form, which outside a bound directory renews the account's managed
// login that every Claude using the account reads (docs/CLI.md § Recovery
// guidance). JSON reports carry it as relogin_command so that readers run it
// instead of composing their own.
func claudeReloginArgv(account string) []string {
	return []string{"kae", "relogin", constants.ToolClaude, account}
}

// accountReloginCommand is the relogin_command of an account row: for a Claude
// account the re-login its messages name, chosen by route as
// accountLoginRemedy chooses it, and nothing for other tools.
func accountReloginCommand(tool, account string, route loginRoute) []string {
	switch {
	case tool != constants.ToolClaude:
		return nil
	case route.managedClaude:
		return claudeReloginArgv(account)
	case route.active:
		return []string{"kae", "relogin", constants.ToolClaude}
	}
	return []string{"kae", "add", "--restore", constants.ToolClaude, account}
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

// ordinaryClaudeReadsManagedLogin reports whether the real user settings name
// one of kae's managed logins, which the ordinary terminal then reads instead
// of the global login. Settings kae cannot read count as no.
func (app *App) ordinaryClaudeReadsManagedLogin() bool {
	ref, err := app.readClaudeUserSettingsRef()
	return err == nil && ref.Present && claudeManagedLinePlace(app.Paths, ref.Value) != ""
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
	return msgf("to sign in again, run: kae relogin claude %s", account)
}
