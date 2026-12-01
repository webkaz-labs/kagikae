package cmd

import (
	"bufio"
	"context"
	"fmt"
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
	rw, ok := app.terminalIO(tty)
	if !ok {
		return
	}
	status, err := app.automaticReloginStatus(ctx)
	if err != nil || status.Status != constants.ReloginAutomaticPending {
		return
	}
	accounts, err := app.reloginDueAccounts(ctx, true)
	if err != nil {
		return
	}
	for _, account := range accounts {
		if account.Tool != constants.ToolCodex {
			continue
		}
		fmt.Fprint(rw, l10n.Sprintf("Turn on automatic login maintenance for eligible Codex accounts while signed in to this Mac? [y/N]: "))
		line, err := bufio.NewReader(rw).ReadString('\n')
		if err != nil {
			return
		}
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "y", "yes":
			runAutomaticRelogin(ctx, app, opts, "accept")
		case "", "n", "no":
			runAutomaticRelogin(ctx, app, opts, "decline")
		}
		return
	}
}
