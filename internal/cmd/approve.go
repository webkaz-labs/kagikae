package cmd

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"slices"

	"github.com/webkaz-labs/kagikae/internal/account"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/artifact"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
	"github.com/webkaz-labs/kagikae/internal/secret"
)

// kae approve claude writes Claude Code's persistent account-move approvals
// for the directed pairs of registered Claude accounts (docs/CLI.md § kae
// approve Semantics). Output names accounts by label only.

const approveSynopsis = "approve claude [--cross-organization] [--dry-run] [--yes] [--json]"

// approvePair is one directed pair of registered accounts, by label.
type approvePair struct {
	From              string `json:"from"`
	To                string `json:"to"`
	CrossOrganization bool   `json:"cross_organization"`
	move              claudeadapter.AccountMove
}

// approveReport is `kae approve claude --json`.
type approveReport struct {
	SchemaVersion int  `json:"schema_version"`
	OK            bool `json:"ok"`
	DryRun        bool `json:"dry_run"`
	// Pending are the pairs this run writes (or, under --dry-run, would write).
	Pending reportschema.List[approvePair] `json:"pending"`
	// Approved are pairs the configuration already approves.
	Approved reportschema.List[approvePair] `json:"approved"`
	// CrossOrganization are pairs across organizations left out without
	// --cross-organization.
	CrossOrganization reportschema.List[approvePair] `json:"cross_organization"`
	// WithoutOrganization are accounts whose saved login names no
	// organization, so no pair with them can be built.
	WithoutOrganization reportschema.List[string] `json:"without_organization"`
}

func cmdApprove(ctx context.Context, args []string, newApp func(string) *App) int {
	flags, positionals := splitArgs(args)
	var crossOrganization bool
	opts, ok := parseCommon("approve", flags, true, func(fs *flag.FlagSet) {
		registerApproveFlags(fs, &crossOrganization)
	})
	if !ok {
		return constants.ExitUsage
	}
	if len(positionals) != 1 || positionals[0] != constants.ToolClaude {
		return usageLine(approveSynopsis)
	}
	return runApproveClaude(ctx, newApp(opts.ConfigPath), opts, crossOrganization)
}

func registerApproveFlags(fs *flag.FlagSet, crossOrganization *bool) {
	fs.BoolVar(crossOrganization, "cross-organization", false, "also approve pairs whose accounts are in different organizations")
}

func runApproveClaude(ctx context.Context, app *App, opts commonOpts, crossOrganization bool) int {
	report, path, err := app.planClaudeApprovals(ctx, crossOrganization, nil)
	if err != nil {
		return finish(opts, err)
	}
	report.DryRun = opts.DryRun
	if opts.DryRun || len(report.Pending) == 0 {
		return printApproveReport(opts, report)
	}
	if !opts.Yes {
		if opts.Format == formatJSON || !app.canPrompt() {
			return finish(opts, errf(constants.ExitUsage, "kae approve claude requires --yes outside an interactive terminal; inspect with --dry-run first"))
		}
		printApprovePlan(report)
		if yes, asked := app.confirmApprovals(); !asked || !yes {
			return finish(opts, errf(constants.ExitUnsafeRefused, "the approvals were not confirmed; nothing was written"))
		}
	}
	if err := app.writeClaudeApprovals(path, report.Pending); err != nil {
		return finish(opts, err)
	}
	return printApproveReport(opts, report)
}

// planClaudeApprovals pairs every registered Claude account with every other
// one in both directions and sorts the pairs against the real home's
// approvals. only, when non-nil, keeps the pairs it accepts. path is the
// .claude.json the approvals belong to.
func (app *App) planClaudeApprovals(ctx context.Context, crossOrganization bool, only func(approvePair) bool) (*approveReport, string, error) {
	if err := app.requireConfig(); err != nil {
		return nil, "", err
	}
	path, err := app.claudeApprovalsPath(ctx)
	if err != nil {
		return nil, "", err
	}
	parties, missing, err := app.claudeAccountParties(ctx)
	if err != nil {
		return nil, "", err
	}
	approvals := claudeadapter.ReadAccountMoveApprovals(path)
	if !approvals.Known {
		return nil, "", errf(constants.ExitUnsafeRefused, "Claude's account-move approvals are not in a format kae knows; nothing was written")
	}
	report := &approveReport{SchemaVersion: constants.SchemaVersion, OK: true, WithoutOrganization: missing}
	for _, from := range parties {
		for _, to := range parties {
			if from.name == to.name || from.party == to.party {
				continue
			}
			move := claudeadapter.AccountMove{From: from.party, To: to.party}
			pair := approvePair{From: from.name, To: to.name, CrossOrganization: !move.SameOrganization(), move: move}
			switch {
			case only != nil && !only(pair):
			case approvals.Approved(move):
				report.Approved = append(report.Approved, pair)
			case pair.CrossOrganization && !crossOrganization:
				report.CrossOrganization = append(report.CrossOrganization, pair)
			default:
				report.Pending = append(report.Pending, pair)
			}
		}
	}
	return report, path, nil
}

// claudeApprovalsPath is the real home's .claude.json, where the approvals of
// global conversations live.
func (app *App) claudeApprovalsPath(ctx context.Context) (string, error) {
	spec, err := app.realHomeClaudeIdentitySpec(ctx)
	return spec.Target, err
}

func (app *App) realHomeClaudeIdentitySpec(ctx context.Context) (artifact.Spec, error) {
	specs, err := (claudeadapter.Claude{}).Artifacts(ctx, app.realHomeEnv())
	if err != nil {
		return artifact.Spec{}, err
	}
	spec, ok := specByName(specs, claudeadapter.OAuthIdentityArtifact)
	if !ok {
		return artifact.Spec{}, errf(constants.ExitUnsafeRefused, "cannot locate the shared Claude configuration")
	}
	return spec, nil
}

// offerClaudeMoveApproval runs before `kae use claude <name>` on a terminal:
// when the move from the live global account to name is in one organization
// and not approved, it shows the pair and asks whether to write the approval.
// Any answer, and any failure, lets the switch go on.
func (app *App) offerClaudeMoveApproval(ctx context.Context, name string) {
	if !app.canPrompt() || app.requireConfig() != nil {
		return
	}
	spec, err := app.realHomeClaudeIdentitySpec(ctx)
	if err != nil {
		return
	}
	live, ok := claudeadapter.AccountPartyFromIdentity(
		claudeadapter.ParseOAuthAccountIdentity(claudeadapter.ReadOAuthIdentityArtifact(spec).Data))
	if !ok {
		return
	}
	report, path, err := app.planClaudeApprovals(ctx, false, func(pair approvePair) bool {
		return pair.To == name && pair.move.From == live
	})
	if err != nil || len(report.Pending) == 0 {
		return
	}
	printApprovePlan(report)
	if yes, asked := app.confirmApprovals(); !asked || !yes {
		return
	}
	if err := app.writeClaudeApprovals(path, report.Pending); err != nil {
		warnf("the account-move approval was not written (%s); switching anyway", l10n.Render(err))
		return
	}
	reportf("Wrote %d account-move approvals.", len(report.Pending))
}

type claudeAccountParty struct {
	name  string
	party claudeadapter.AccountParty
}

// claudeAccountParties reads the account and organization of every
// registered Claude account from its saved identity record; missing names the
// accounts whose record has no organization.
func (app *App) claudeAccountParties(ctx context.Context) ([]claudeAccountParty, []string, error) {
	accounts, err := account.ListForTool(app.Paths.AccountsDir(), constants.ToolClaude)
	if err != nil {
		return nil, nil, err
	}
	var be secret.Backend
	if len(accounts) > 0 {
		if be, err = app.secretBackend(); err != nil {
			return nil, nil, err
		}
	}
	var parties []claudeAccountParty
	var missing []string
	for _, acc := range accounts {
		record, _ := storedPayload(ctx, be, acc, claudeadapter.OAuthIdentityArtifact)
		party, ok := claudeadapter.AccountPartyFromIdentity(claudeadapter.ParseOAuthAccountIdentity(record))
		if !ok {
			missing = append(missing, acc.Name)
			continue
		}
		parties = append(parties, claudeAccountParty{name: acc.Name, party: party})
	}
	slices.SortFunc(parties, func(a, b claudeAccountParty) int { return compareStrings(a.name, b.name) })
	slices.Sort(missing)
	return parties, missing, nil
}

func compareStrings(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// writeClaudeApprovals adds the pairs under the claude tool lock; the adapter
// reads the file again there.
func (app *App) writeClaudeApprovals(path string, pairs []approvePair) error {
	locks, err := app.acquireLocks([]string{constants.ToolClaude})
	if err != nil {
		return err
	}
	defer releaseLocks(locks)
	moves := make([]claudeadapter.AccountMove, 0, len(pairs))
	for _, pair := range pairs {
		moves = append(moves, pair.move)
	}
	if _, err := claudeadapter.AddAccountMoveApprovals(path, moves); err != nil {
		switch {
		case errors.Is(err, claudeadapter.ErrAccountMovesUnknown):
			return errf(constants.ExitUnsafeRefused, "Claude's account-move approvals are not in a format kae knows; nothing was written")
		case errors.Is(err, claudeadapter.ErrAccountMovesNoConfig):
			return errf(constants.ExitUnsafeRefused, "Claude has no configuration file to record approvals in; start Claude once first")
		case errors.Is(err, claudeadapter.ErrAccountMovesChanged):
			return errf(constants.ExitLockBusy, "Claude changed its configuration while kae was writing; nothing was written, retry shortly")
		default:
			return errf(constants.ExitUnsafeRefused, "the account-move approvals could not be written and verified")
		}
	}
	return nil
}

// confirmApprovals asks on the terminal, default No.
func (app *App) confirmApprovals() (yes, asked bool) {
	tty, ok := app.terminal()
	if !ok {
		return false, false
	}
	defer tty.Close()
	rw, ok := app.terminalIO(tty)
	if !ok {
		return false, false
	}
	fmt.Fprint(rw, l10n.Sprintf("Write these approvals to Claude's configuration? [y/N]: "))
	line, _ := bufio.NewReader(rw).ReadString('\n')
	return isYes(line), true
}

func printApprovePlan(report *approveReport) {
	reportf("Claude conversations may move between these accounts without asking:")
	for _, pair := range report.Pending {
		if pair.CrossOrganization {
			reportf("  %s -> %s (different organizations)", pair.From, pair.To)
		} else {
			reportf("  %s -> %s", pair.From, pair.To)
		}
	}
}

func printApproveReport(opts commonOpts, report *approveReport) int {
	if opts.Format == formatJSON {
		return encodeJSON(report)
	}
	switch {
	case len(report.Pending) == 0:
		reportf("No account-move approval to write.")
	case report.DryRun:
		printApprovePlan(report)
		reportf("Would write %d account-move approvals.", len(report.Pending))
	default:
		reportf("Wrote %d account-move approvals.", len(report.Pending))
	}
	if n := len(report.CrossOrganization); n > 0 {
		notef("%d pairs across organizations were left out; add --cross-organization to include them", n)
	}
	for _, name := range report.WithoutOrganization {
		notef("claude/%s has no organization in its saved login, so no pair with it can be written", name)
	}
	return constants.ExitOK
}
