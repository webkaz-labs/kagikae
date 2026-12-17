package cmd

import (
	"context"

	"github.com/webkaz-labs/kagikae/internal/constants"
)

// replaceCodexAppLogins gives each ChatGPT app that is open its account's login
// when that one lasts longer than the app's copy, so the app never reaches the
// time at which it would try to renew a copy it cannot renew. It creates no
// login: an app without one was signed out, and a closed app gets its copy when
// kae opens it. An app that is in use by another kae command waits for the next
// pass. consented, when set, is the automatic job's standing consent.
func (app *App) replaceCodexAppLogins(ctx context.Context, consented func() bool) {
	homes, err := app.codexAppHomes(ctx)
	if err != nil {
		app.warnCodexAppOnce("", msgf("kae could not check the logins of the ChatGPT apps it opened: %v", err))
		return
	}
	for _, home := range homes {
		if ctx.Err() != nil || consented != nil && !consented() {
			return
		}
		if home.removing() {
			continue
		}
		if err := app.replaceCodexAppLogin(ctx, home); err != nil && ctx.Err() == nil {
			app.warnCodexAppOnce(home.record.Account, codexAppNotRenewedMessage(home.record.Account, err))
		}
	}
}

func codexAppNotRenewedMessage(name string, err error) message {
	return msgf("kae did not renew the login of the ChatGPT app of codex/%s: %v", name, err)
}

func (app *App) replaceCodexAppLogin(ctx context.Context, home codexAppHome) error {
	name := home.record.Account
	if _, running := codexAppProcess(home.dir); !running {
		return nil
	}
	held, err := app.acquireCodexAppLock(name)
	if err != nil {
		return exceptBusy(err)
	}
	defer held.Release()
	// A rename or a removal may have finished before the lock was taken.
	if record, err := readCodexAppRecord(ctx, home.dir); err != nil || record.Account != name {
		return nil //nolint:nilerr // the next pass reads the app homes again
	}
	source, err := app.codexAppLoginSource(ctx, name)
	if err != nil {
		return err
	}
	_, err = app.writeCodexAppLogin(ctx, name, home.home(), source, false)
	return exceptBusy(err)
}

// exceptBusy drops a refusal for a home in use by another kae command: the next
// pass of the watch comes back to it.
func exceptBusy(err error) error {
	if exitOf(err) == constants.ExitLockBusy {
		return nil
	}
	return err
}

// warnCodexAppOnce says a warning about one account's app once per process: the
// watch meets the same state every minute.
func (app *App) warnCodexAppOnce(account string, m message) {
	if app.codexAppWarned[account] {
		return
	}
	if app.codexAppWarned == nil {
		app.codexAppWarned = map[string]bool{}
	}
	app.codexAppWarned[account] = true
	warnMessage(m)
}
