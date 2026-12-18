package cmd

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"

	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
	"github.com/webkaz-labs/kagikae/internal/secret"
)

// The count kae use makes before a shared Claude switch, shown beside each
// account a command offers as a switch candidate (docs/CLI.md § kae use
// Semantics, **Stop counts beside switch candidates**). It decides nothing: no
// order, recommendation or exit code depends on it.

// claudeCandidateChoice is one candidate's `account_choice`: what
// claudeAccountChoice reports for a switch to it, with a count that is absent
// rather than 0 when kae could not check every open conversation.
type claudeCandidateChoice struct {
	// Conversations may stop. It is 0 when every open conversation was checked,
	// when Claude has no registry directory and for the live account, which a
	// switch does not change; nil when none was found to stop but some could not
	// be checked.
	Conversations  *int                                 `json:"conversations,omitempty"`
	Unknown        int                                  `json:"unknown"`
	Registry       claudeRegistryState                  `json:"registry"`
	Pairs          reportschema.List[accountChoicePair] `json:"pairs"`
	ApproveCommand []string                             `json:"approve_command,omitempty"`
	// unchecked is whether conversations beside the counted ones may exist.
	unchecked bool
}

func newClaudeCandidateChoice(choice *claudeAccountChoice, registryRead bool) *claudeCandidateChoice {
	out := &claudeCandidateChoice{
		Unknown: choice.Unknown, Registry: choice.Registry, Pairs: choice.Pairs, ApproveCommand: choice.ApproveCommand,
		unchecked: !registryRead || choice.Unknown > 0,
	}
	if choice.Conversations > 0 || !out.unchecked {
		out.Conversations = &choice.Conversations
	}
	return out
}

// claudeCandidateChoices is the count for a shared switch to each named
// registered account, from one reading of the open conversations. With none
// open, or off macOS, it reads no login.
func (app *App) claudeCandidateChoices(ctx context.Context, names []string) map[string]*claudeCandidateChoice {
	if len(names) == 0 {
		return nil
	}
	registry, registryState := app.readSwitchClaudeRegistry()
	registryRead := registry.Missing || registry.Complete()
	sessions := app.realHomeClaudeSessions(registry.Sessions)
	out := make(map[string]*claudeCandidateChoice, len(names))
	withoutOwners := func(name string, unknown int, registryRead bool) {
		out[name] = newClaudeCandidateChoice(&claudeAccountChoice{
			Unknown: unknown, Registry: registryState, Pairs: []accountChoicePair{},
		}, registryRead)
	}
	if len(sessions) == 0 && (registryRead || registry.State == constants.SessionUnsupported) {
		for _, name := range names {
			withoutOwners(name, 0, registryRead)
		}
		return out
	}
	spec, err := app.realHomeClaudeIdentitySpec(ctx)
	be, beErr := app.secretBackend()
	if err != nil || beErr != nil {
		for _, name := range names {
			withoutOwners(name, len(sessions), registryRead)
		}
		return out
	}
	// A listing and the labels of the owners read the same records.
	ctx = secret.EnsureReadCache(ctx)
	be = secret.Cached(be)
	identities := make([]claudeadapter.OAuthAccountIdentity, len(names))
	var wg sync.WaitGroup
	for i, name := range names {
		wg.Go(func() { identities[i] = app.claudeAccountIdentity(ctx, be, name) })
	}
	wg.Wait()
	live := claudeadapter.ParseOAuthAccountIdentity(claudeadapter.ReadOAuthIdentityArtifact(spec).Data)
	owners := app.claudeConversationOwners(sessions)
	approvals := sync.OnceValue(func() claudeadapter.AccountMoveApprovals {
		return claudeadapter.ReadAccountMoveApprovals(spec.Target)
	})
	parties := sync.OnceValue(func() []claudeAccountParty {
		parties, _, _ := app.claudeAccountParties(ctx)
		return parties
	})
	for i, name := range names {
		if sameClaudeLogin(live, identities[i]) {
			// The switch changes no account, whatever is open.
			withoutOwners(name, 0, true)
			continue
		}
		in, _ := newClaudeChoiceInput(name, identities[i], owners)
		in.registry = registryState
		out[name] = newClaudeCandidateChoice(judgeClaudeAccountChoice(in, approvals, parties), registryRead)
	}
	return out
}

// addClaudeCandidateChoices sets account_choice on the Claude rows of a kae ls
// report.
func (app *App) addClaudeCandidateChoices(ctx context.Context, items []accountItem) {
	var names []string
	for _, item := range items {
		if item.Tool == constants.ToolClaude {
			names = append(names, item.Account)
		}
	}
	choices := app.claudeCandidateChoices(ctx, names)
	for i := range items {
		if items[i].Tool == constants.ToolClaude {
			items[i].AccountChoice = choices[items[i].Account]
		}
	}
}

// addClaudeCandidateChoices sets account_choice on the selected row and the
// explanations of a Claude pick.
func (pick *quotaAccountPick) addClaudeCandidateChoices(ctx context.Context, app *App) {
	if pick.Tool != constants.ToolClaude {
		return
	}
	var names []string
	if pick.Explanations == nil && pick.Selected != nil {
		names = append(names, pick.Selected.Account)
	}
	for _, row := range pick.Explanations {
		names = append(names, row.Account)
	}
	choices := app.claudeCandidateChoices(ctx, names)
	if pick.Selected != nil {
		pick.Selected.AccountChoice = choices[pick.Selected.Account]
	}
	for i := range pick.Explanations {
		pick.Explanations[i].AccountChoice = choices[pick.Explanations[i].Account]
	}
}

// addClaudeCandidateChoices sets account_choice on the Claude launch candidates.
func (launch *quotaLaunchCandidates) addClaudeCandidateChoices(ctx context.Context, app *App) {
	if launch == nil {
		return
	}
	for _, tool := range launch.Tools {
		if tool.Tool != constants.ToolClaude {
			continue
		}
		var names []string
		for _, row := range tool.Accounts {
			names = append(names, row.Account)
		}
		choices := app.claudeCandidateChoices(ctx, names)
		for i := range tool.Accounts {
			tool.Accounts[i].AccountChoice = choices[tool.Accounts[i].Account]
		}
	}
}

// countText is the candidate's count for a person.
func (choice *claudeCandidateChoice) countText() string {
	switch {
	case choice.Conversations == nil:
		return l10n.Sprintf("not known")
	case choice.unchecked:
		return l10n.Sprintf("%d or more", *choice.Conversations)
	}
	return strconv.Itoa(*choice.Conversations)
}

// printClaudeCandidateChoices follows an account table with the counts when a
// switch to a listed account may stop a conversation or kae cannot tell. Off
// macOS, where kae cannot match the registry, only JSON says so. With the user's
// own CLAUDE_CONFIG_DIR no count is known, so one line gives the reason.
func printClaudeCandidateChoices(items []accountItem) {
	var rows []string
	report, approve, ownConfigDir := false, false, false
	for _, item := range items {
		choice := item.AccountChoice
		if choice == nil || choice.Registry.State == constants.SessionUnsupported {
			continue
		}
		report = report || choice.unchecked || *choice.Conversations > 0
		ownConfigDir = ownConfigDir || choice.Registry.ownConfigDir
		command := strings.Join(choice.ApproveCommand, " ")
		approve = approve || command != ""
		cross := slices.ContainsFunc(choice.Pairs, func(p accountChoicePair) bool { return p.CrossOrganization })
		switch {
		case cross && command != "":
			rows = append(rows, l10n.Sprintf("  %s: %s (different organizations; approvals: %s)", item.Account, choice.countText(), command))
		case cross:
			rows = append(rows, l10n.Sprintf("  %s: %s (different organizations)", item.Account, choice.countText()))
		case command != "":
			rows = append(rows, l10n.Sprintf("  %s: %s (approvals: %s)", item.Account, choice.countText(), command))
		default:
			rows = append(rows, fmt.Sprintf("  %s: %s", item.Account, choice.countText()))
		}
	}
	if !report {
		return
	}
	fmt.Println()
	if ownConfigDir {
		reportf("Open Claude conversations that use your own CLAUDE_CONFIG_DIR cannot be checked, so kae does not know how many may stop at Claude's account choice after kae use claude <account>.")
		return
	}
	reportf("Open Claude conversations that may stop at Claude's account choice after kae use claude <account>:")
	for _, row := range rows {
		fmt.Println(row)
	}
	if approve {
		reportf("The approvals command covers every other pair of registered accounts too. To write one pair only, run: kae approve claude <from> <to>")
	}
}
