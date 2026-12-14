package cmd

import (
	"slices"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/state"
)

// claudeLoginMismatch reports that the account the real home's Claude
// configuration records as signed in is not kae's current Claude account, as
// after a /login as another account (docs/CLI.md § Claude login of another
// account). kae only reports it: nothing is changed back.
type claudeLoginMismatch struct {
	Tool    string `json:"tool"`
	Account string `json:"account"`
	// SignedInAs names the registered account the login matches; it is
	// absent for an account kae has not registered, which is never named.
	SignedInAs     string   `json:"signed_in_as,omitempty"`
	ReloginCommand []string `json:"relogin_command,omitempty"`
}

// claudeCurrentLoginMismatch compares the account recorded in the real home's
// ~/.claude.json with the identity digest captured for kae's current Claude
// account. It reads local metadata only: no credential, no Keychain item and
// no secret backend. Anything it cannot read or compare is no finding, and so
// is a global isolated selection, under which ordinary terminals do not use
// the real home.
func claudeCurrentLoginMismatch(p paths.Paths, home string) (claudeLoginMismatch, bool) {
	st, err := state.Load(p.StateFile())
	if err != nil || st.Synced[constants.ToolClaude] != "" {
		return claudeLoginMismatch{}, false
	}
	current := st.Active[constants.ToolClaude]
	if current == "" {
		return claudeLoginMismatch{}, false
	}
	acc, found, err := account.Load(p.AccountDir(constants.ToolClaude, current))
	if err != nil || !found || acc.ClaudeIdentityDigest == "" {
		return claudeLoginMismatch{}, false
	}
	live := claudeadapter.NativeConfigWorkspaceDigest(home)
	if live == "" || live == acc.ClaudeIdentityDigest {
		return claudeLoginMismatch{}, false
	}
	mismatch := claudeLoginMismatch{Tool: constants.ToolClaude, Account: current, ReloginCommand: claudeReloginArgv(current)}
	if accounts, err := account.List(p.AccountsDir()); err == nil {
		var matches []string
		for _, other := range accounts {
			if other.Tool == constants.ToolClaude && other.Name != current && other.ClaudeIdentityDigest == live {
				matches = append(matches, other.Name)
			}
		}
		if len(matches) == 1 {
			mismatch.SignedInAs = matches[0]
		}
	}
	return mismatch, true
}

// claudeStatuslineAccountLabel is the account a Claude statusline names first
// (docs/CLI.md § Claude statusline input): the launch's own account, or kae's
// current Claude account for an ordinary real-home session, so a /login is
// made as the right one. "" when neither is known.
func claudeStatuslineAccountLabel(p paths.Paths, env adapter.Env) string {
	name, scope := claudeStatuslineScope(p, env)
	if name == "" && claudeRealHomeSharedSession(env, scope) {
		if st, err := state.Load(p.StateFile()); err == nil && st.Synced[constants.ToolClaude] == "" {
			name = st.Active[constants.ToolClaude]
		}
	}
	if name == "" {
		return ""
	}
	return "kae:" + name
}

// message is the situation and the one re-login, for text output.
func (m claudeLoginMismatch) message() message {
	if m.SignedInAs != "" {
		return msgf("Claude is signed in as claude/%s, not kae's current account claude/%s; %s", m.SignedInAs, m.Account, claudeReloginGuide(m.Account))
	}
	return msgf("Claude is signed in as another account than kae's current account claude/%s; %s", m.Account, claudeReloginGuide(m.Account))
}

// statusline is the short form a Claude statusline appends.
func (m claudeLoginMismatch) statusline() string {
	if m.SignedInAs != "" {
		return l10n.Sprintf("signed in as %s, not %s; run kae relogin claude %s", m.SignedInAs, m.Account, m.Account)
	}
	return l10n.Sprintf("signed in as another account, not %s; run kae relogin claude %s", m.Account, m.Account)
}

// check is doctor's current_login_other_account finding.
func (m claudeLoginMismatch) check() adapter.Check {
	return adapter.Check{
		Tool: constants.ToolClaude, Code: constants.CheckCurrentLoginOtherAccount, Status: constants.StatusWarn,
		Message: m.message(), ReloginCommand: m.ReloginCommand,
	}
}

// claudeLoginMismatchReport is the finding for a JSON report, or nil.
func (app *App) claudeLoginMismatchReport() *claudeLoginMismatch {
	if !slices.Contains(app.enabledTools(), constants.ToolClaude) {
		return nil
	}
	m, ok := claudeCurrentLoginMismatch(app.Paths, app.Env.Home)
	if !ok {
		return nil
	}
	return &m
}

// warnClaudeLoginMismatch prints the finding as a warning, which changes no
// exit code.
func (app *App) warnClaudeLoginMismatch() {
	if m, ok := claudeCurrentLoginMismatch(app.Paths, app.Env.Home); ok {
		warnMessage(m.message())
	}
}
