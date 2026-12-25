package cmd

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
)

func (app *App) offerAutomaticRelogin(ctx context.Context, opts commonOpts) {
	if app.Env.GOOS != "darwin" || opts.Format != formatText || !term.IsTerminal(int(os.Stdout.Fd())) {
		return
	}
	tty, ok := app.terminal()
	if !ok {
		return
	}
	defer tty.Close()
	resumeStoppedAutomaticJob(app, ctx, constants.ToolCodex, true)
	resumeStoppedAutomaticJob(app, ctx, constants.ToolClaude, true)
	rw, ok := app.terminalIO(tty)
	if !ok {
		return
	}
	input := bufio.NewReader(rw)
	if status, err := app.automaticReloginStatus(ctx); err == nil && status.Status == constants.ReloginAutomaticPending {
		if accounts, err := app.reloginDueAccounts(ctx, true, constants.ToolCodex); err == nil && len(accounts) != 0 {
			action, err := readAutomaticReloginChoice(input, rw, l10n.Sprintf("Turn on automatic login maintenance for eligible Codex accounts while signed in to this Mac? [y/N]: "))
			if err != nil {
				return
			}
			if action != "" {
				runAutomaticRelogin(ctx, app, opts, action)
			}
		}
	}
	if scheduledClaudeAutomaticPass == nil || !app.automaticReloginEnvironment(constants.ToolClaude) ||
		app.requireConfig() != nil || app.requireConfigFile() != nil || !app.Config.ToolEnabled(constants.ToolClaude) || app.Config.ClaudeAutomaticLoginMaintenance != nil {
		return
	}
	accounts, err := app.reloginDueAccounts(ctx, true, constants.ToolClaude)
	if err != nil || len(accounts) == 0 {
		return
	}
	executable, err := os.Executable()
	if err != nil || !app.claudeAutomaticExecutablesAvailable(ctx, executable) {
		return
	}
	action, err := readAutomaticReloginChoice(input, rw, l10n.Sprintf("Turn on Claude automatic login maintenance and ordinary-login reminders on this Mac? [y/N]: "))
	if err != nil || action == "" {
		return
	}
	if action == "accept" {
		action = claudeAutomaticFirstEnable
	}
	runClaudeAutomaticRelogin(ctx, app, opts, action)
}

func readAutomaticReloginChoice(input *bufio.Reader, output io.Writer, prompt string) (string, error) {
	if _, err := fmt.Fprint(output, prompt); err != nil {
		return "", err
	}
	line, err := input.ReadString('\n')
	if err != nil {
		return "", err
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return "accept", nil
	case "", "n", "no":
		return "decline", nil
	default:
		return "", nil
	}
}
