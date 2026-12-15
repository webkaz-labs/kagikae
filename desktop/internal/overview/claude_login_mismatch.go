package overview

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
)

// claudeLoginMismatch is a listing's claude_login_mismatch: the real home's
// Claude signs in as another account than kae's current one
// (docs/CLI.md § Claude login of another account). It holds account names
// and the CLI's re-login command only.
type claudeLoginMismatch struct {
	account    string
	signedInAs string // a registered account, or "" for another account
	command    string // the CLI's relogin_command, or "" unless it is exact
}

// decodeClaudeLoginMismatch reads the field or returns nil when it is absent
// or invalid; the rest of the listing is still used.
func decodeClaudeLoginMismatch(raw json.RawMessage) *claudeLoginMismatch {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var wire struct {
		Tool           string   `json:"tool"`
		Account        string   `json:"account"`
		SignedInAs     string   `json:"signed_in_as"`
		ReloginCommand []string `json:"relogin_command"`
	}
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	name := func(account string) bool {
		return (switchTarget{Tool: "claude", Account: account, Mode: switchIsolated}).eligible()
	}
	if decoder.Decode(&wire) != nil || wire.Tool != "claude" || !name(wire.Account) ||
		wire.SignedInAs != "" && (!name(wire.SignedInAs) || wire.SignedInAs == wire.Account) {
		return nil
	}
	finding := &claudeLoginMismatch{account: wire.Account, signedInAs: wire.SignedInAs}
	finding.command = claudeReloginCommandLine(wire.Account, wire.ReloginCommand)
	return finding
}

// setClaudeLoginMismatch replaces the finding with the latest listing's; the
// menu bar tooltip and menu follow it.
func (a *App) setClaudeLoginMismatch(finding *claudeLoginMismatch) {
	previous := a.claudeLoginMismatch
	a.claudeLoginMismatch = finding
	if (previous == nil) != (finding == nil) || previous != nil && *previous != *finding {
		a.notifyMenuBarQuotaChanged()
	}
}

// claudeLoginMismatchFor returns the finding for a listed Claude row.
func (a *App) claudeLoginMismatchFor(row Account) *claudeLoginMismatch {
	finding := a.claudeLoginMismatch
	if !a.live || finding == nil || row.Tool != "claude" || row.Name != finding.account {
		return nil
	}
	return finding
}

func (a *App) claudeLoginMismatchBadge(finding *claudeLoginMismatch) string {
	if finding.signedInAs != "" {
		return fmt.Sprintf(a.text("claudeSignedInAs"), finding.signedInAs)
	}
	return a.text("claudeSignedInAsAnother")
}

// claudeLoginMismatchNotice is the menu bar line for the finding, or "".
func (a *App) claudeLoginMismatchNotice() string {
	finding := a.shownClaudeLoginMismatch()
	if finding == nil {
		return ""
	}
	return a.withReloginCommand(a.claudeLoginMismatchLine(finding, "claude/"+finding.account), finding)
}

// claudeLoginMismatchLine names the account the finding is about, then says
// what it found.
func (a *App) claudeLoginMismatchLine(finding *claudeLoginMismatch, account string) string {
	return account + ": " + a.claudeLoginMismatchBadge(finding)
}

// withReloginCommand adds the finding's re-login command to a line when it has one.
func (a *App) withReloginCommand(line string, finding *claudeLoginMismatch) string {
	if finding.command == "" {
		return line
	}
	return a.joinParts(line, finding.command)
}

// shownClaudeLoginMismatch is the finding while its account is listed, or nil.
func (a *App) shownClaudeLoginMismatch() *claudeLoginMismatch {
	finding := a.claudeLoginMismatch
	if !a.live || finding == nil || !slices.ContainsFunc(a.Accounts, func(row Account) bool {
		return row.Tool == "claude" && row.Name == finding.account
	}) {
		return nil
	}
	return finding
}

// claudeLoginMismatchWarning is the warning line above the account list; its
// help is the menu bar line with the re-login command. The row keeps its badge.
func (a *App) claudeLoginMismatchWarning() (notice, bool) {
	finding := a.shownClaudeLoginMismatch()
	if finding == nil {
		return notice{}, false
	}
	account := "claude / " + finding.account
	return notice{
		text: a.claudeLoginMismatchLine(finding, account), level: noticeWarning,
		key: "claude-login-mismatch-notice", help: a.withReloginCommand(a.claudeLoginMismatchLine(finding, account), finding),
	}, true
}

// claudeLoginMismatchDetail repeats the row's badge in its details with the
// copy action for the CLI's re-login command.
func (a *App) claudeLoginMismatchDetail(c *ui.Context, row Account) {
	finding := a.claudeLoginMismatchFor(row)
	if finding == nil {
		return
	}
	t := c.Theme()
	section := ui.Column(c.Key("claude-login-mismatch")).FillWidth().Gap(t.Space(.5))
	feedback := ui.Local(section, "copy", func() string { return "" })
	section.Children(func() {
		ui.Text(c, a.claudeLoginMismatchBadge(finding)).FillWidth().FontSize(t.Rem(.85)).TextColor(t.Warning).Role(ui.RoleStatus)
		if finding.command == "" {
			return
		}
		command := finding.command
		label := fmt.Sprintf(a.text("claudeReloginAs"), finding.account)
		actionButton(c.Key("claude-login-mismatch-copy"), "copy", label, true).AlignSelf(ui.Start).
			Description(command).Tooltip(command).HandleInput(ignoreRepeatedActivation).OnClick(func() {
			if current := a.claudeLoginMismatchFor(row); current == nil || current.command != command {
				return
			}
			copyReloginCommand(c, command, feedback)
		})
		if *feedback != "" {
			ui.Text(c, a.text(*feedback)).FillWidth().FontSize(t.Rem(.8)).Role(ui.RoleStatus)
		}
	})
}
