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
	Conversations  int                `json:"conversations"`
	Unknown        int                `json:"unknown"`
	Pairs          []switchChoicePair `json:"pairs"`
	ApproveCommand []string           `json:"approve_command"`
}

// switchChoicePair counts the conversations of one owner; From is "" for an
// owner that is not a registered account.
type switchChoicePair struct {
	From          string `json:"from"`
	Cross         bool   `json:"cross_organization"`
	Conversations int    `json:"conversations"`
}

// candidateChoice is a listed Claude account's account_choice: how many open
// conversations a global switch to it may stop. Conversations is absent when
// none was found to stop and some could not be checked.
type candidateChoice struct {
	Conversations *int `json:"conversations"`
	Unknown       int  `json:"unknown"`
	Registry      struct {
		Truncated         bool `json:"truncated"`
		UnreadableRecords bool `json:"unreadable_records"`
	} `json:"registry"`
}

// switchCandidateNote is what a Claude row that offers a global switch says
// about the conversations that switch may stop; warn is a count above zero,
// which the Overview row also shows as a line. It is "" when there is nothing
// to say.
func (a *App) switchCandidateNote(row Account) (note string, warn bool) {
	choice := row.AccountChoice
	if row.Tool != "claude" || choice == nil {
		return "", false
	}
	more := choice.Unknown > 0 || choice.Registry.Truncated || choice.Registry.UnreadableRecords
	switch n := choice.Conversations; {
	case n == nil && choice.Unknown > 0:
		return a.text("switchCandidateUnknown"), false
	case n == nil || *n <= 0:
		return "", false
	case more:
		return fmt.Sprintf(a.text("switchCandidateStopsOrMore"), *n), true
	case *n == 1:
		return a.text("switchCandidateStop"), true
	default:
		return fmt.Sprintf(a.text("switchCandidateStops"), *n), true
	}
}

// grewSince reports whether choice counts a conversation shown did not: more in
// all, or more of one owner.
func (choice *switchAccountChoice) grewSince(shown *switchAccountChoice) bool {
	count := func(c *switchAccountChoice) (total int, owners map[switchChoicePair]int) {
		owners = map[switchChoicePair]int{}
		if c == nil {
			return 0, owners
		}
		for _, p := range c.Pairs {
			owners[switchChoicePair{From: p.From, Cross: p.Cross}] += p.Conversations
		}
		return c.Conversations, owners
	}
	before, owners := count(shown)
	now, current := count(choice)
	if now > before {
		return true
	}
	for owner, n := range current {
		if n > owners[owner] {
			return true
		}
	}
	return false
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

// switchConversationNotices are the attention lines of a plan's open Claude
// conversations: those that may stop, with whether their count grew since the
// review, and those the CLI could not judge.
func (a *App) switchConversationNotices(plan *switchOutcome) []notice {
	if plan == nil || plan.AccountChoice == nil {
		return nil
	}
	var notices []notice
	add := func(n int, one, many string, level noticeLevel) {
		switch {
		case n == 1:
			notices = append(notices, notice{text: a.text(one), level: level})
		case n > 1:
			notices = append(notices, notice{text: fmt.Sprintf(a.text(many), n), level: level})
		}
	}
	add(plan.AccountChoice.Conversations, "switchConversationStop", "switchConversationStops", noticeWarning)
	if a.switchConversationsGrew && len(notices) > 0 {
		notices[0].text = a.joinParts(a.text("switchConversationsGrew"), notices[0].text)
	}
	add(plan.AccountChoice.Unknown, "switchConversationUnknown", "switchConversationsUnknown", noticeInfo)
	return notices
}

// applyReviewedSwitch applies the plan on screen. One that may stop open
// conversations is read once more first: --force covers every conversation
// open when the CLI runs, so when more may stop than the review showed, the
// review takes the new count and waits for another confirmation.
func (a *App) applyReviewedSwitch() {
	if a.switchPlan.stopsConversations() {
		a.startSwitchPreviewAfter(false, a.switchPlan)
		return
	}
	a.applySwitchPlan(false)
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
		ui.Text(c, command).FillWidth().Font(commandFont).FontSize(t.Rem(.85))
		actionButton(c.Key("switch-approve-copy"), "copy", a.text("reloginCommandCopy"), true).AlignSelf(ui.Start).
			HandleInput(ignoreRepeatedActivation).OnClick(func() { copyCommand(c, command, feedback, "commandCopied", "commandCopyFailed") })
		if *feedback != "" {
			ui.Text(c, a.text(*feedback)).FillWidth().FontSize(t.Rem(.8)).Role(ui.RoleStatus)
		}
	})
}
