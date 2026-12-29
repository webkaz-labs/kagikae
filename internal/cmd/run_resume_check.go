package cmd

import (
	"context"

	"github.com/webkaz-labs/kagikae/internal/constants"
)

// checkResumeAccountChoice is the check the short form kae run --resume <uuid>
// claude <account> makes before it launches (docs/CLI.md § Resume a
// conversation under another account, **The check before a Claude resume**):
// the preview's judgement, a stop unless forced, and on a terminal one offer
// to write the approval of a pair in one organization.
func (app *App) checkResumeAccountChoice(ctx context.Context, opts commonOpts, account, id string) error {
	choice := app.resumeChoiceNow(ctx, account, id)
	if choice.Stop == constants.RunAccountChoicePossible && !opts.Force && app.offerResumeApproval(ctx, opts, choice) {
		choice = app.resumeChoiceNow(ctx, account, id)
	}
	switch {
	case choice.Stop == constants.RunAccountChoiceNone:
		return nil
	case choice.Stop == constants.RunAccountChoiceUnknown:
		if opts.switchRecord != "" {
			return switchHistoryError()
		}
		warnf("could not check whether this conversation stops at Claude's account choice; launching it")
		return nil
	case opts.Force:
		warnf("this conversation may stop at Claude's account choice under claude/%s", account)
		return nil
	}
	if opts.switchRecord != "" {
		return switchHistoryError().withReason(constants.SwitchReasonClaudeAccountChoice)
	}
	err := errf(constants.ExitUnsafeRefused, "this conversation may stop at Claude's account choice under claude/%s; nothing was launched. To resume anyway, add --force", account)
	err.resumeChoice = &choice
	return err.withReason(constants.SwitchReasonClaudeAccountChoice)
}

// resumeChoiceNow is the preview's account_choice for the conversation id.
func (app *App) resumeChoiceNow(ctx context.Context, account, id string) claudeResumeChoice {
	_, _, transcript := app.resumeRecord(constants.ToolClaude, account, id)
	return app.resumeAccountChoice(ctx, account, transcript)
}

// offerResumeApproval shows the one pair the resume lacks and asks once whether
// to write it, with the write of kae approve claude; it reports whether it
// wrote. It asks only for a pair of registered accounts in one organization
// whose approval helps, on a terminal, and never under --no-prompt, --exec or
// --json.
func (app *App) offerResumeApproval(ctx context.Context, opts commonOpts, choice claudeResumeChoice) bool {
	if opts.RunNoPrompt || opts.RunExec || opts.Format == formatJSON || len(choice.ApproveCommand) == 0 || len(choice.Pairs) != 1 {
		return false
	}
	pair := choice.Pairs[0]
	if pair.CrossOrganization || pair.From == "" || !app.canPrompt() {
		return false
	}
	path, err := app.claudeApprovalsPath(ctx)
	if err != nil {
		return false
	}
	reportf("This conversation may stop at Claude's account choice under claude/%s.", pair.To)
	return app.confirmAndWriteClaudeApprovals(path, []approvePair{{From: pair.From, To: pair.To, move: pair.move}})
}
