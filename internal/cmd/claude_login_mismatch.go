package cmd

import (
	"path/filepath"
	"slices"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/config"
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
	// moveOrdinary is loginRoute.moveOrdinary of the current account: the
	// text adds kae use claude after the re-login, which stays the command.
	moveOrdinary bool
}

// claudeCurrentLoginMismatch compares the account recorded in the real home's
// ~/.claude.json with the identity digest captured for kae's current Claude
// account. It reads local metadata only: no credential, no Keychain item and
// no secret backend. Anything it cannot read or compare is no finding, and so
// is a global isolated selection, under which ordinary terminals do not use
// the real home. st is the state the caller loaded.
func claudeCurrentLoginMismatch(p paths.Paths, home string, st *state.State) (claudeLoginMismatch, bool) {
	if st == nil || st.Synced[constants.ToolClaude] != "" {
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
	// A capture that recorded no organization matches the login of the same
	// account in any organization: it cannot tell them apart.
	live, withoutOrganization := claudeadapter.NativeConfigIdentityDigests(home)
	same := func(digest string) bool { return digest == live || digest == withoutOrganization }
	if live == "" || same(acc.ClaudeIdentityDigest) {
		return claudeLoginMismatch{}, false
	}
	mismatch := claudeLoginMismatch{Tool: constants.ToolClaude, Account: current, ReloginCommand: claudeReloginArgv(current)}
	if accounts, err := account.List(p.AccountsDir()); err == nil {
		var matches []string
		for _, other := range accounts {
			if other.Tool == constants.ToolClaude && other.Name != current && same(other.ClaudeIdentityDigest) {
				matches = append(matches, other.Name)
			}
		}
		if len(matches) == 1 {
			mismatch.SignedInAs = matches[0]
		}
	}
	return mismatch, true
}

// claudeStatuslineIdentity is what a Claude statusline names first and
// checks (docs/CLI.md § Claude statusline input). label is the launch's own
// account, or kae's current Claude account for an ordinary real-home session,
// so a /login is made as the right one; "" when neither is known. warning is
// that session's login of another account, read only where Claude is enabled.
// name and scope are claudeStatuslineScope's, computed once by the caller;
// account is the account label names.
func claudeStatuslineIdentity(p paths.Paths, env adapter.Env, name, scope string) (account, label, warning string) {
	if name == "" && claudeRealHomeSharedSession(env, scope) {
		if st, err := state.Load(p.StateFile()); err == nil && st.Synced[constants.ToolClaude] == "" {
			name = st.Active[constants.ToolClaude]
			if m, ok := claudeCurrentLoginMismatch(p, env.Home, st); ok && claudeStatuslineToolEnabled(p) {
				// Read only, as the rest of the callback: the user settings,
				// no Keychain. The platform stands in for the managed relogin
				// check (loginRoutes), which needs the launch environment.
				m.moveOrdinary = env.GOOS == "darwin" &&
					!claudeUserSettingsReferencedAt(filepath.Join(env.Home, ".claude", claudeUserSettingsName))
				warning = m.statusline()
			}
		}
	}
	if name != "" {
		label = "kae:" + name
	}
	return name, label, warning
}

// claudeStatuslineToolEnabled reports whether the configuration leaves Claude
// enabled, as the other surfaces of the finding check (enabledTools). A
// configuration it cannot read reports nothing.
func claudeStatuslineToolEnabled(p paths.Paths) bool {
	cfg, _, err := config.Load(p.ConfigFile())
	return err == nil && cfg.ToolEnabled(constants.ToolClaude)
}

// message is the situation and the one re-login, for text output.
func (m claudeLoginMismatch) message() message {
	guide := claudeManagedReloginGuide(m.Account, m.moveOrdinary)
	if m.SignedInAs != "" {
		return msgf("Claude is signed in as claude/%s, not kae's current account claude/%s; %s", m.SignedInAs, m.Account, guide)
	}
	return msgf("Claude is signed in as another account than kae's current account claude/%s; %s", m.Account, guide)
}

// statusline is the short form a Claude statusline appends.
func (m claudeLoginMismatch) statusline() string {
	if m.moveOrdinary {
		if m.SignedInAs != "" {
			return l10n.Sprintf("signed in as %s, not %s; run %s, then %s", m.SignedInAs, m.Account, claudeReloginCommand(m.Account), claudeManagedUseCommand(m.Account))
		}
		return l10n.Sprintf("signed in as another account, not %s; run %s, then %s", m.Account, claudeReloginCommand(m.Account), claudeManagedUseCommand(m.Account))
	}
	if m.SignedInAs != "" {
		return l10n.Sprintf("signed in as %s, not %s; run %s", m.SignedInAs, m.Account, claudeReloginCommand(m.Account))
	}
	return l10n.Sprintf("signed in as another account, not %s; run %s", m.Account, claudeReloginCommand(m.Account))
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
	st, err := app.loadState()
	if err != nil {
		return nil
	}
	m, ok := claudeCurrentLoginMismatch(app.Paths, app.Env.Home, st)
	if !ok {
		return nil
	}
	m.moveOrdinary = app.loginRoute(constants.ToolClaude, true).moveOrdinary
	return &m
}

// warn prints the finding, if any, as a warning, which changes no exit code.
func (m *claudeLoginMismatch) warn() {
	if m != nil {
		warnMessage(m.message())
	}
}
