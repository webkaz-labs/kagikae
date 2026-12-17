package cmd

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

// codexAppChecks reports the app homes that need the user: a healthy one has no
// entry. It opens and changes nothing.
func (app *App) codexAppChecks(ctx context.Context) []adapter.Check {
	var checks []adapter.Check
	warn := func(m message) {
		checks = append(checks, adapter.Check{Tool: constants.ToolCodex, Code: constants.CheckChatGPTApp, Status: constants.StatusWarn, Message: m})
	}
	homes, err := app.codexAppHomes(ctx)
	if err != nil {
		warn(msgf("kae could not read the ChatGPT apps it opened: %v", err))
		return checks
	}
	for _, home := range homes {
		name := home.record.Account
		if home.removing() {
			warn(codexAppRemovalUnfinishedMessage(name))
			continue
		}
		if path := codexAppOpenToOthers(home); path != "" {
			warn(msgf("The ChatGPT app of codex/%s has a file that other users of this Mac can reach: %s. Remove their access with chmod go= on it.", name, app.displayPath(path)))
			continue
		}
		auth := app.codexAppAuthOf(ctx, home)
		if auth.state == constants.AppLoginOwn {
			warn(msgf("The ChatGPT app of codex/%s has its own login, which kae does not save or renew. To start over, quit that app, then run kae app rm codex %s.", name, name))
			continue
		}
		// A closed app gets the current login when it opens, and a signed-out one
		// stays so until then.
		if _, running := codexAppProcess(home.dir); !running || auth.state == constants.AppLoginMissing {
			continue
		}
		source, err := app.codexAppLoginSource(ctx, name)
		switch {
		case err == nil && source.login.Expires.After(auth.expires):
			warn(msgf("The ChatGPT app of codex/%s is open with an older login than the saved one. To replace it, run kae app open codex %s.", name, name))
		case err != nil && exitOf(err) == constants.ExitSecretStore:
			warn(codexAppNotRenewedMessage(name, err))
		case err != nil && auth.state == constants.AppLoginExpired:
			warn(msgf("The login of the ChatGPT app of codex/%s has expired. To renew it, %s, then run kae app open codex %s.", name, app.codexAppReloginStep(name, app.codexLoginRenewal(ctx, name, source.saved)), name))
		}
	}
	return checks
}

// codexAppOpenToOthers is the first of kae's own paths in an app home that group
// or others can reach, or "". What the app writes there is behind them.
func codexAppOpenToOthers(home codexAppHome) string {
	for _, path := range []string{
		home.dir, home.home(), home.userData(), filepath.Join(home.dir, codexAppRecordFile),
		filepath.Join(home.home(), codexSharedAuthFile), filepath.Join(home.home(), codexSharedConfigFile),
	} {
		if info, err := os.Lstat(path); err == nil && info.Mode()&fs.ModeSymlink == 0 && info.Mode().Perm()&0o077 != 0 {
			return path
		}
	}
	return ""
}
