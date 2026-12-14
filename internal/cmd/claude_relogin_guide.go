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

// accountReloginCommand is the relogin_command of an account row: the Claude
// re-login for a Claude account, and nothing for other tools.
func accountReloginCommand(tool, account string) []string {
	if tool != constants.ToolClaude {
		return nil
	}
	return claudeReloginArgv(account)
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
