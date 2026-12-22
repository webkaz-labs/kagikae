package cmd

import (
	"context"
	"errors"
	"flag"
	"slices"
	"strings"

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

const approveSynopsis = "approve claude [<from> <to>] [--cross-organization] [--dry-run] [--yes] [--json]"

// approveTarget is the one directed pair `kae approve claude <from> <to>`
// names, by label; zero for every pair.
type approveTarget struct{ from, to string }

func (t approveTarget) named() bool { return t.from != "" }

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
	// named is whether the run planned one named pair only.
	named bool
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
	if len(positionals) == 0 || positionals[0] != constants.ToolClaude {
		return usageLine(approveSynopsis)
	}
	var target approveTarget
	switch accounts := positionals[1:]; {
	case len(accounts) == 0:
	case len(accounts) != 2:
		return usageLine(approveSynopsis)
	case accounts[0] == accounts[1]:
		return finish(opts, errf(constants.ExitUsage, "kae approve claude takes two different accounts"))
	default:
		target = approveTarget{from: accounts[0], to: accounts[1]}
	}
	return runApproveClaude(ctx, newApp(opts.ConfigPath), opts, crossOrganization, target)
}

func registerApproveFlags(fs *flag.FlagSet, crossOrganization *bool) {
	fs.BoolVar(crossOrganization, "cross-organization", false, "also approve pairs whose accounts are in different organizations")
}

func runApproveClaude(ctx context.Context, app *App, opts commonOpts, crossOrganization bool, target approveTarget) int {
	report, path, err := app.planClaudeApprovals(ctx, crossOrganization, target)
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
		printApprovePairs(false, report.Pending)
		if yes, asked := app.confirmYesNo(l10n.Sprintf("Write these approvals to Claude's configuration? [y/N]: ")); !asked || !yes {
			return finish(opts, errf(constants.ExitUnsafeRefused, "the approvals were not confirmed; nothing was written"))
		}
	}
	written, err := app.writeClaudeApprovals(path, report.Pending)
	if err != nil {
		return finish(opts, err)
	}
	report.Pending = written
	return printApproveReport(opts, report)
}

// planClaudeApprovals pairs every registered Claude account with every other
// one in both directions, or only the target pair when it is named, and sorts
// the pairs against the real home's approvals. path is the .claude.json the
// approvals belong to; a file the write would refuse is refused here, so a dry
// run predicts the result.
func (app *App) planClaudeApprovals(ctx context.Context, crossOrganization bool, target approveTarget) (*approveReport, string, error) {
	if err := app.requireConfig(); err != nil {
		return nil, "", err
	}
	path, err := app.claudeApprovalsPath(ctx)
	if err != nil {
		return nil, "", err
	}
	approvals, err := claudeadapter.CheckAccountMoveApprovals(path)
	if err != nil {
		return nil, "", approvalWriteError(err)
	}
	parties, missing, err := app.claudeAccountParties(ctx)
	if err != nil {
		return nil, "", err
	}
	if target.named() {
		if parties, err = targetApproveParties(parties, missing, target); err != nil {
			return nil, "", err
		}
		missing = nil
	}
	report := &approveReport{SchemaVersion: constants.SchemaVersion, OK: true, WithoutOrganization: missing, named: target.named()}
	for _, from := range parties {
		for _, to := range parties {
			if from.name == to.name || from.party == to.party {
				continue
			}
			if target.named() && (from.name != target.from || to.name != target.to) {
				continue
			}
			move := claudeadapter.AccountMove{From: from.party, To: to.party}
			pair := approvePair{From: from.name, To: to.name, CrossOrganization: !move.SameOrganization(), move: move}
			switch {
			case approvals.Approved(move):
				report.Approved = append(report.Approved, pair)
			case pair.CrossOrganization && !crossOrganization:
				report.CrossOrganization = append(report.CrossOrganization, pair)
			default:
				report.Pending = append(report.Pending, pair)
			}
		}
	}
	if target.named() && len(report.CrossOrganization) > 0 {
		return nil, "", errf(constants.ExitUsage, "%s -> %s crosses organizations; nothing was written. To write it, add --cross-organization", target.from, target.to)
	}
	return report, path, nil
}

// targetApproveParties keeps the two accounts the target names, from first. A
// name no account has is not_found; an account whose saved login names no
// organization, or two names for one Claude login, form no pair to write.
func targetApproveParties(parties []claudeAccountParty, missing []string, target approveTarget) ([]claudeAccountParty, error) {
	names := []string{target.from, target.to}
	for _, name := range names {
		if !slices.ContainsFunc(parties, func(p claudeAccountParty) bool { return p.name == name }) && !slices.Contains(missing, name) {
			return nil, errAccountNotRegistered(constants.ToolClaude, name)
		}
	}
	selected := make([]claudeAccountParty, 0, len(names))
	for _, name := range names {
		i := slices.IndexFunc(parties, func(p claudeAccountParty) bool { return p.name == name })
		if i < 0 {
			return nil, errf(constants.ExitUnsafeRefused, "claude/%s has no organization in its saved login, so no pair with it can be written; nothing was written", name)
		}
		selected = append(selected, parties[i])
	}
	if selected[0].party == selected[1].party {
		return nil, errf(constants.ExitUnsafeRefused, "claude/%s and claude/%s have the same Claude login, so there is no move to approve; nothing was written", target.from, target.to)
	}
	return selected, nil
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

type claudeAccountParty struct {
	name  string
	party claudeadapter.AccountParty
}

// claudeAccountIdentity is one registered account's saved identity record; zero
// when it has none.
func (app *App) claudeAccountIdentity(ctx context.Context, be secret.Backend, name string) claudeadapter.OAuthAccountIdentity {
	acc, found, err := account.Load(app.Paths.AccountDir(constants.ToolClaude, name))
	if err != nil || !found {
		return claudeadapter.OAuthAccountIdentity{}
	}
	record, _ := storedPayload(ctx, be, acc, claudeadapter.OAuthIdentityArtifact)
	return claudeadapter.ParseOAuthAccountIdentity(record)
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
		be = secret.Cached(be)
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
	slices.SortFunc(parties, func(a, b claudeAccountParty) int { return strings.Compare(a.name, b.name) })
	slices.Sort(missing)
	return parties, missing, nil
}

// writeClaudeApprovals adds the pairs under the claude tool lock and returns
// the ones the adapter added; it reads the file again there, so a pair
// approved since the plan is not reported as written.
func (app *App) writeClaudeApprovals(path string, pairs []approvePair) ([]approvePair, error) {
	locks, err := app.acquireLocks([]string{constants.ToolClaude})
	if err != nil {
		return nil, err
	}
	defer releaseLocks(locks)
	moves := make([]claudeadapter.AccountMove, 0, len(pairs))
	for _, pair := range pairs {
		moves = append(moves, pair.move)
	}
	added, err := claudeadapter.AddAccountMoveApprovals(path, moves)
	if err != nil {
		return nil, approvalWriteError(err)
	}
	written := make([]approvePair, 0, len(added))
	for _, pair := range pairs {
		if slices.Contains(added, pair.move) {
			written = append(written, pair)
		}
	}
	return written, nil
}

// approvalWriteError says why the approvals file was refused or not written.
func approvalWriteError(err error) error {
	switch {
	case errors.Is(err, claudeadapter.ErrAccountMovesUnknown):
		return errf(constants.ExitUnsafeRefused, "Claude's account-move approvals are not in a format kae knows; nothing was written")
	case errors.Is(err, claudeadapter.ErrAccountMovesUnreadable):
		return errf(constants.ExitUnsafeRefused, "Claude's configuration file is a symbolic link, not a regular file, unreadable or too large; kae writes approvals only into a regular file, and nothing was written")
	case errors.Is(err, claudeadapter.ErrAccountMovesNoConfig):
		return errf(constants.ExitUnsafeRefused, "Claude has no configuration file to record approvals in; start Claude once first")
	case errors.Is(err, claudeadapter.ErrAccountMovesChanged):
		return errf(constants.ExitLockBusy, "Claude changed its configuration while kae was writing; nothing was written, retry shortly")
	case errors.Is(err, claudeadapter.ErrAccountMovesNotRecorded):
		return errf(constants.ExitUnsafeRefused, "the account-move approvals did not read back as written")
	default:
		return errf(constants.ExitError, "could not write Claude's configuration: %w", err)
	}
}

// printApprovePairs lists pairs by label under the plan's or the result's
// header.
func printApprovePairs(written bool, pairs []approvePair) {
	if written {
		reportf("Claude account-move approvals written:")
	} else {
		reportf("Claude account-move approvals to write:")
	}
	for _, pair := range pairs {
		if pair.CrossOrganization {
			reportf("  %s -> %s (different organizations)", pair.From, pair.To)
		} else {
			reportf("  %s -> %s", pair.From, pair.To)
		}
	}
}

func printWrittenApprovals(written []approvePair) {
	if len(written) == 0 {
		reportf("No account-move approval to write.")
		return
	}
	printApprovePairs(true, written)
	if len(written) == 1 {
		reportf("Wrote 1 account-move approval.")
	} else {
		reportf("Wrote %d account-move approvals.", len(written))
	}
}

func printApproveReport(opts commonOpts, report *approveReport) int {
	if opts.Format == formatJSON {
		return encodeJSON(report)
	}
	switch {
	case len(report.Pending) == 0 && report.named && len(report.Approved) == 1:
		reportf("The approval of %s -> %s is already written.", report.Approved[0].From, report.Approved[0].To)
	case len(report.Pending) == 0:
		reportf("No account-move approval to write.")
	case report.DryRun:
		printApprovePairs(false, report.Pending)
		if len(report.Pending) == 1 {
			reportf("Would write 1 account-move approval.")
		} else {
			reportf("Would write %d account-move approvals.", len(report.Pending))
		}
	default:
		printWrittenApprovals(report.Pending)
	}
	switch n := len(report.CrossOrganization); {
	case n == 1:
		notef("1 pair across organizations was left out; add --cross-organization to include it")
	case n > 1:
		notef("%d pairs across organizations were left out; add --cross-organization to include them", n)
	}
	for _, name := range report.WithoutOrganization {
		notef("claude/%s has no organization in its saved login, so no pair with it can be written", name)
	}
	return constants.ExitOK
}
