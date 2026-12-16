package overview

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
)

// switchClaudeAccountChoice is the CLI's refusal of a Claude switch that open
// conversations may stop after.
const switchClaudeAccountChoice = "claude_account_choice"

// switchAccountChoice is the CLI's count of open Claude conversations that may
// stop at Claude's account choice after the switch.
type switchAccountChoice struct {
	Conversations  int      `json:"conversations"`
	Unknown        int      `json:"unknown"`
	ApproveCommand []string `json:"approve_command"`
}

// valid accepts only counts and the two commands the CLI can name.
func (choice *switchAccountChoice) valid() bool {
	return choice == nil || choice.Conversations >= 0 && choice.Unknown >= 0 && (len(choice.ApproveCommand) == 0 ||
		slices.Equal(choice.ApproveCommand, []string{"kae", "approve", "claude"}) ||
		slices.Equal(choice.ApproveCommand, []string{"kae", "approve", "claude", "--cross-organization"}))
}

// stopsConversations reports a plan whose Apply passes --force: the review has
// shown that open conversations may stop.
func (result *switchOutcome) stopsConversations() bool {
	return result != nil && result.AccountChoice != nil && result.AccountChoice.Conversations > 0
}

// switchConversationNotice is the attention line of a plan that may stop open
// conversations, "" for any other plan.
func (a *App) switchConversationNotice(plan *switchOutcome) string {
	switch {
	case !plan.stopsConversations():
		return ""
	case plan.AccountChoice.Conversations == 1:
		return a.text("switchConversationStop")
	}
	return fmt.Sprintf(a.text("switchConversationStops"), plan.AccountChoice.Conversations)
}

// switchConversationCommand shows the command that writes the missing
// approvals, with a copy action.
func (a *App) switchConversationCommand(c *ui.Context, plan *switchOutcome) {
	if !plan.stopsConversations() || len(plan.AccountChoice.ApproveCommand) == 0 {
		return
	}
	t := c.Theme()
	command := strings.Join(plan.AccountChoice.ApproveCommand, " ")
	section := ui.Column(c.Key("switch-approve")).FillWidth().Gap(t.Space(1)).Padding(t.Space(1.5)).Radius(t.Radius).Background(t.Surface)
	feedback := ui.Local(section, "copy", func() string { return "" })
	section.Children(func() {
		ui.Text(c, a.text("switchApproveHint")).FillWidth().FontSize(t.Rem(.8))
		ui.Text(c, command).FillWidth().Selectable().FontSize(t.Rem(.8)).Bold()
		actionButton(c.Key("switch-approve-copy"), "copy", a.text("reloginCommandCopy"), true).AlignSelf(ui.Start).
			OnClick(func() { copyReloginCommand(c, command, feedback) })
		if *feedback != "" {
			ui.Text(c, a.text(*feedback)).FillWidth().FontSize(t.Rem(.8)).Role(ui.RoleStatus)
		}
	})
}
