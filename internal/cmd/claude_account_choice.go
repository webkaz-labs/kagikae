package cmd

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"

	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
	"github.com/webkaz-labs/kagikae/internal/secret"
)

// The check kae use makes before a shared Claude switch: which open
// conversations may stop at Claude's account choice under the new login
// (docs/CLI.md § kae use Semantics, **Open Claude conversations before a
// switch**). Output names accounts by label and conversations by count only.

// claudeAccountChoice is the report's `account_choice`; nil when the check
// found nothing to say.
type claudeAccountChoice struct {
	// Conversations may stop: their owner is known and no approval covers the
	// move to the target.
	Conversations int `json:"conversations"`
	// Unknown are open conversations kae could not judge; they never stop a switch.
	Unknown  int                                  `json:"unknown"`
	Registry claudeRegistryState                  `json:"registry"`
	Pairs    reportschema.List[accountChoicePair] `json:"pairs"`
	// ApproveCommand writes approvals for the pairs between registered
	// accounts; empty when there is none.
	ApproveCommand []string `json:"approve_command,omitempty"`
}

// accountChoicePair is one unapproved directed pair. From is "" for an owner
// that is no registered account.
type accountChoicePair struct {
	From              string `json:"from,omitempty"`
	To                string `json:"to"`
	CrossOrganization bool   `json:"cross_organization"`
	Conversations     int    `json:"conversations"`
	move              claudeadapter.AccountMove
}

// claudeChoiceInput is what one check read before judging approvals, so the
// terminal question can judge again after it wrote some.
type claudeChoiceInput struct {
	target   string
	to       claudeadapter.AccountParty
	owners   map[claudeadapter.AccountParty]int
	unknown  int
	registry claudeRegistryState
}

// checkClaudeAccountChoice runs before anything is locked or written. It
// returns an error when conversations may stop and nothing allows the switch
// to go on: --force and the hook shape only report, as a dry run does. offer
// is the kae use claude <account> form, which on a terminal first asks to write
// the approvals it lacks. A caller that does not set opts.CheckConversations
// (a re-login, which keeps the account) is never checked.
func (app *App) checkClaudeAccountChoice(ctx context.Context, opts commonOpts, targets []runTarget, offer bool) (*claudeAccountChoice, error) {
	i := slices.IndexFunc(targets, func(t runTarget) bool { return t.Tool == constants.ToolClaude })
	if i < 0 || !opts.CheckConversations {
		return nil, nil
	}
	reportOnly := opts.DryRun || opts.Force || opts.ResidentHook
	offer = offer && !reportOnly && opts.Format != formatJSON && app.canPrompt()
	registry, registryState := app.readSwitchClaudeRegistry()
	sessions := app.realHomeClaudeSessions(registry.Sessions)
	if len(sessions) == 0 && !offer && (registry.Missing || registry.Complete()) {
		return nil, nil
	}
	spec, err := app.realHomeClaudeIdentitySpec(ctx)
	if err != nil {
		// The switch itself resolves the same artifacts and reports the failure.
		return nil, nil
	}
	live := claudeadapter.ParseOAuthAccountIdentity(claudeadapter.ReadOAuthIdentityArtifact(spec).Data)
	be, err := app.secretBackend()
	if err != nil {
		// Also the switch's own to report.
		return nil, nil
	}
	target := app.claudeAccountIdentity(ctx, be, targets[i].Account)
	if sameClaudeLogin(live, target) {
		return nil, nil
	}
	in, known := newClaudeChoiceInput(targets[i].Account, target, app.claudeConversationOwners(sessions))
	in.registry = registryState
	// Both are read again after the question wrote approvals.
	approvals := func() claudeadapter.AccountMoveApprovals { return claudeadapter.ReadAccountMoveApprovals(spec.Target) }
	parties := func() []claudeAccountParty {
		parties, _, _ := app.claudeAccountParties(ctx)
		return parties
	}
	choice := judgeClaudeAccountChoice(in, approvals, parties)
	if offer && known && app.offerClaudeMoveApprovals(ctx, be, in, spec.Target, live, choice) {
		choice = judgeClaudeAccountChoice(in, approvals, parties)
	}
	if choice.Conversations > 0 && !reportOnly {
		return nil, accountChoiceError(choice)
	}
	if choice.Conversations == 0 && choice.Unknown == 0 && (registry.Missing || registry.Complete()) {
		return nil, nil
	}
	return choice, nil
}

// sameClaudeLogin reports whether a switch from live to target changes no
// account, so it reaches no conversation.
func sameClaudeLogin(live, target claudeadapter.OAuthAccountIdentity) bool {
	return live.User != "" && live.User == target.User && live.Organization == target.Organization
}

// claudeConversationOwners is the open conversations by the account they
// started as, whatever the target of a switch.
type claudeConversationOwners struct {
	known map[claudeadapter.AccountParty]int
	// unreadable are conversations whose transcript or owner kae cannot read.
	unreadable int
}

func (app *App) claudeConversationOwners(sessions []claudeadapter.RegistrySession) claudeConversationOwners {
	owners := claudeConversationOwners{known: map[claudeadapter.AccountParty]int{}}
	for _, s := range sessions {
		if owner, ok := app.claudeSessionOwner(s); ok {
			owners.known[owner]++
		} else {
			owners.unreadable++
		}
	}
	return owners
}

// newClaudeChoiceInput sorts the owners for a switch to the account named
// target; false when its saved login names no organization, which leaves every
// conversation unknown.
func newClaudeChoiceInput(target string, identity claudeadapter.OAuthAccountIdentity, owners claudeConversationOwners) (claudeChoiceInput, bool) {
	to, known := claudeadapter.AccountPartyFromIdentity(identity)
	in := claudeChoiceInput{target: target, to: to, owners: map[claudeadapter.AccountParty]int{}, unknown: owners.unreadable}
	for owner, n := range owners.known {
		switch {
		case !known:
			in.unknown += n
		case owner != to:
			in.owners[owner] = n
		}
	}
	return in, known
}

// realHomeClaudeSessions keeps the running sessions a switch of the real home
// may reach. It leaves out a session in a directory bound for claude and one
// the process list shows on a login of kae run (runsOnKaeLogin). What kae
// cannot tell apart stays in (docs/CLI.md lists it).
func (app *App) realHomeClaudeSessions(running []claudeadapter.RegistrySession) []claudeadapter.RegistrySession {
	if len(running) == 0 {
		return nil
	}
	bound := app.boundDirectories(constants.ToolClaude)
	processes, _ := app.processes()
	var reached []claudeadapter.RegistrySession
	for _, s := range running {
		if !withinAny(s.CWD, bound) && !processes.runsOnKaeLogin(s.PID) {
			reached = append(reached, s)
		}
	}
	return reached
}

// boundDirectories are the directories bound for tool, each also by its
// physical path, which a process's working directory is.
func (app *App) boundDirectories(tool string) []string {
	var bound []string
	for _, pin := range app.boundDirectoryIndex().directories {
		info, exists, err := pin.readFragment()
		if err != nil || !exists || info.Accounts[tool] == "" {
			continue
		}
		bound = append(bound, pin.Dir)
		if physical, err := filepath.EvalSymlinks(pin.Dir); err == nil && physical != pin.Dir {
			bound = append(bound, physical)
		}
	}
	return bound
}

func withinAny(dir string, roots []string) bool {
	return dir != "" && slices.ContainsFunc(roots, func(root string) bool { return pathWithin(dir, root) })
}

// claudeSessionOwner is the account sign-in the conversation of s started as;
// false when its transcript or owner cannot be read.
func (app *App) claudeSessionOwner(s claudeadapter.RegistrySession) (claudeadapter.AccountParty, bool) {
	path, ok := claudeadapter.FindTranscript(filepath.Join(app.Env.Home, ".claude"), s.CWD, s.SessionID)
	if !ok {
		return claudeadapter.AccountParty{}, false
	}
	return claudeTranscriptOwner(path)
}

func claudeTranscriptOwner(path string) (claudeadapter.AccountParty, bool) {
	owner, ok := claudeadapter.ReadSessionOwner(path)
	return owner.Party, ok && owner.Via == "login"
}

// judgeClaudeAccountChoice compares the owners with the approvals. Approvals in
// an unknown format leave every other owner unknown. It calls readApprovals only
// when another account owns a conversation, and readParties, the registered
// accounts that give owners their labels, only when one may stop: the labels
// cost one saved-login read per account.
func judgeClaudeAccountChoice(in claudeChoiceInput, readApprovals func() claudeadapter.AccountMoveApprovals, readParties func() []claudeAccountParty) *claudeAccountChoice {
	choice := &claudeAccountChoice{Unknown: in.unknown, Registry: in.registry, Pairs: []accountChoicePair{}}
	if len(in.owners) == 0 {
		return choice
	}
	approvals := readApprovals()
	for owner, n := range in.owners {
		move := claudeadapter.AccountMove{From: owner, To: in.to}
		switch {
		case !approvals.Known:
			choice.Unknown += n
		case !approvals.Approved(move):
			choice.Conversations += n
			choice.Pairs = append(choice.Pairs, accountChoicePair{To: in.target, CrossOrganization: !move.SameOrganization(), Conversations: n, move: move})
		}
	}
	if len(choice.Pairs) == 0 {
		return choice
	}
	parties := readParties()
	approvable, cross := false, false
	for i := range choice.Pairs {
		pair := &choice.Pairs[i]
		if j := slices.IndexFunc(parties, func(p claudeAccountParty) bool { return p.party == pair.move.From }); j >= 0 {
			pair.From = parties[j].name
			approvable, cross = true, cross || pair.CrossOrganization
		}
	}
	slices.SortFunc(choice.Pairs, func(a, b accountChoicePair) int {
		return cmp.Or(cmp.Compare(a.From, b.From), cmp.Compare(b.Conversations, a.Conversations))
	})
	if approvable {
		choice.ApproveCommand = []string{toolName, "approve", constants.ToolClaude}
		if cross {
			choice.ApproveCommand = append(choice.ApproveCommand, "--cross-organization")
		}
	}
	return choice
}

// offerClaudeMoveApprovals shows the approvals this switch lacks and asks once
// whether to write them; it reports whether it wrote. They are the move from
// the live account and one per owner of a conversation that may stop, inside
// one organization. When a pair the question cannot cover would stop the switch
// anyway, it asks nothing.
func (app *App) offerClaudeMoveApprovals(ctx context.Context, be secret.Backend, in claudeChoiceInput, config string,
	liveIdentity claudeadapter.OAuthAccountIdentity, choice *claudeAccountChoice,
) bool {
	approvals, err := claudeadapter.CheckAccountMoveApprovals(config)
	if err != nil {
		return false
	}
	var pending []approvePair
	if live, ok := claudeadapter.AccountPartyFromIdentity(liveIdentity); ok {
		move := claudeadapter.AccountMove{From: live, To: in.to}
		if move.SameOrganization() && !approvals.Approved(move) {
			pending = append(pending, approvePair{From: app.liveClaudeLabel(ctx, be, live, in.target), To: in.target, move: move})
		}
	}
	for _, pair := range choice.Pairs {
		if slices.ContainsFunc(pending, func(p approvePair) bool { return p.move == pair.move }) {
			continue
		}
		if pair.CrossOrganization || pair.From == "" {
			return false
		}
		pending = append(pending, approvePair{From: pair.From, To: pair.To, move: pair.move})
	}
	if len(pending) == 0 {
		return false
	}
	if n := choice.Conversations; n == 1 {
		reportf("1 open Claude conversation may stop at Claude's account choice after this switch.")
	} else if n > 1 {
		reportf("%d open Claude conversations may stop at Claude's account choice after this switch.", n)
	}
	return app.confirmAndWriteClaudeApprovals(config, pending)
}

// confirmAndWriteClaudeApprovals shows the pending approvals, asks once
// whether to write them to the .claude.json at path, and writes them with the
// write of kae approve claude; it reports whether it wrote. A failed write is
// a warning, so the caller's refusal stands.
func (app *App) confirmAndWriteClaudeApprovals(path string, pending []approvePair) bool {
	printApprovePairs(false, pending)
	if yes, asked := app.confirmYesNo(l10n.Sprintf("Write these approvals to Claude's configuration? [y/N]: ")); !asked || !yes {
		return false
	}
	written, err := app.writeClaudeApprovals(path, pending)
	if err != nil {
		warnf("the account-move approval was not written (%s).", l10n.Render(err))
		return false
	}
	printWrittenApprovals(written)
	return true
}

// liveClaudeLabel is the account kae recorded as active when its saved login
// is the live one.
func (app *App) liveClaudeLabel(ctx context.Context, be secret.Backend, live claudeadapter.AccountParty, target string) string {
	if st, err := app.loadState(); err == nil {
		if active := st.Active[constants.ToolClaude]; active != "" && active != target {
			if party, ok := claudeadapter.AccountPartyFromIdentity(app.claudeAccountIdentity(ctx, be, active)); ok && party == live {
				return active
			}
		}
	}
	return l10n.Sprintf("the current account")
}

// accountChoiceError refuses the switch; finish adds the pairs and the command.
func accountChoiceError(choice *claudeAccountChoice) error {
	err := errf(constants.ExitUnsafeRefused, "%d open Claude conversations may stop at Claude's account choice after this switch; nothing was switched. To switch anyway, add --force", choice.Conversations)
	if choice.Conversations == 1 {
		err = errf(constants.ExitUnsafeRefused, "1 open Claude conversation may stop at Claude's account choice after this switch; nothing was switched. To switch anyway, add --force")
	}
	err.accountChoice = choice
	return err.withReason(constants.SwitchReasonClaudeAccountChoice)
}

// printAccountChoiceHints follows the refusal with the pairs and the command
// that writes their approvals.
func printAccountChoiceHints(w io.Writer, choice *claudeAccountChoice) {
	if choice == nil {
		return
	}
	for _, pair := range choice.Pairs {
		from := pair.From
		if from == "" {
			from = l10n.Sprintf("an unregistered account")
		}
		if pair.CrossOrganization {
			fmt.Fprintln(w, l10n.Sprintf("  %s -> %s (different organizations): %d", from, pair.To, pair.Conversations))
		} else {
			fmt.Fprintln(w, l10n.Sprintf("  %s -> %s: %d", from, pair.To, pair.Conversations))
		}
	}
	if command := strings.Join(choice.ApproveCommand, " "); command != "" {
		fmt.Fprintln(w, l10n.Sprintf("To write the approvals, with those of every other pair of registered accounts, run: %s", command))
	}
}

// warnings are the result's warnings of a switch that goes on.
func (choice *claudeAccountChoice) warnings() []message {
	if choice == nil {
		return nil
	}
	var out []message
	command := strings.Join(choice.ApproveCommand, " ")
	switch n := choice.Conversations; {
	case n == 1 && command != "":
		out = append(out, msgf("1 open Claude conversation may stop at Claude's account choice after this switch; to write its approvals with those of every other registered pair, run: %s", command))
	case n == 1:
		out = append(out, msgf("1 open Claude conversation may stop at Claude's account choice after this switch"))
	case n > 1 && command != "":
		out = append(out, msgf("%d open Claude conversations may stop at Claude's account choice after this switch; to write their approvals with those of every other registered pair, run: %s", n, command))
	case n > 1:
		out = append(out, msgf("%d open Claude conversations may stop at Claude's account choice after this switch", n))
	}
	switch n := choice.Unknown; {
	case n == 1:
		out = append(out, msgf("could not tell whether 1 open Claude conversation would stop at Claude's account choice after this switch"))
	case n > 1:
		out = append(out, msgf("could not tell whether %d open Claude conversations would stop at Claude's account choice after this switch", n))
	}
	if choice.Registry.UnreadableRecords {
		out = append(out, msgf("could not read the registry record of a running Claude session, so its conversation was not checked"))
	}
	if choice.Registry.ownConfigDir {
		out = append(out, msgf("open Claude conversations that use your own CLAUDE_CONFIG_DIR were not checked; kae can check only those under ~/.claude"))
	} else if choice.Registry.State == constants.SessionUnavailable {
		out = append(out, msgf("could not read Claude's session registry, so open Claude conversations were not checked"))
	} else if choice.Registry.Truncated {
		out = append(out, msgf("more Claude sessions are running than kae reads, so some open conversations were not checked"))
	}
	return out
}
