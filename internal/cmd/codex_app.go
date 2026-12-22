package cmd

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/desktopapp"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
)

const (
	// codexAppNoRevokeURL is where the app sends the revocation of its logout:
	// a closed port of this Mac, so a logout deletes the app's copy and leaves
	// the saved login valid. It is https because the app uses the user's HTTP
	// proxy for it, which would get the token in plain text.
	codexAppNoRevokeURL = "https://127.0.0.1:9/kae-no-revoke"
	// codexAppExpiryNotice is how close to its end a login copy gets a warning.
	codexAppExpiryNotice = 24 * time.Hour
	codexAppStartWait    = 15 * time.Second
	codexAppStartPoll    = 100 * time.Millisecond
	codexSharedAppLock   = "codex-app"
)

const codexRevokeURLEnv = "CODEX_REVOKE_TOKEN_URL_OVERRIDE"

// codexAppUnsetEnv is the part of kae's environment that would change which
// home, conversation database or login an app started from it uses.
var codexAppUnsetEnv = []string{
	"CODEX_HOME", "CODEX_SQLITE_HOME", "CODEX_ELECTRON_USER_DATA_PATH", codexRevokeURLEnv,
	"OPENAI_API_KEY", "CODEX_API_KEY", "CODEX_ACCESS_TOKEN", "OPENAI_BASE_URL",
}

const appUsage = "app open codex [<account>] | list [--light] | rm codex <account> [flags]"

// cmdApp opens the ChatGPT app under a saved account beside the shared one
// (docs/CLI.md § kae app Semantics).
func cmdApp(ctx context.Context, args []string, newApp func(string) *App) int {
	if len(args) == 0 {
		return usageLine(appUsage)
	}
	action := args[0]
	flags, pos := splitArgs(args[1:])
	switch action {
	case "open":
		if len(pos) < 1 || len(pos) > 2 {
			return usageLine("app open codex [<account>] [flags]")
		}
	case "list":
		if len(pos) != 0 {
			return usageLine("app list [--light] [flags]")
		}
	case "rm":
		if len(pos) != 2 {
			return usageLine("app rm codex <account> [flags]")
		}
	default:
		return usageError("unknown app action %q", action)
	}
	light := false
	var extra func(*flag.FlagSet)
	if action == "list" {
		extra = func(fs *flag.FlagSet) { registerAppListFlags(fs, &light) }
	}
	opts, ok := parseCommon("app "+action, flags, action != "list", extra)
	if !ok {
		return constants.ExitUsage
	}
	app := newApp(opts.ConfigPath)
	if err := app.requireCodexApp(pos); err != nil {
		return finish(opts, err)
	}
	switch {
	case action == "list":
		return runAppList(ctx, app, opts, light)
	case action == "rm":
		return runAppRm(ctx, app, opts, pos[1])
	case len(pos) == 1:
		return runAppOpenShared(ctx, app, opts)
	}
	return runAppOpen(ctx, app, opts, pos[1])
}

// requireCodexApp checks the platform, the tool and the account name of pos.
func (app *App) requireCodexApp(pos []string) error {
	goos := app.Env.GOOS
	if app.desktopGOOS != "" {
		goos = app.desktopGOOS
	}
	if goos != "darwin" {
		return errf(constants.ExitUnsupported, "kae app works on macOS only")
	}
	if len(pos) == 0 {
		return nil
	}
	tool, err := resolveToolArg(pos[0])
	if err != nil {
		return err
	}
	if tool != constants.ToolCodex {
		return errf(constants.ExitUnsupported, "kae app opens the ChatGPT app for codex accounts only, not %s", tool)
	}
	if len(pos) == 2 {
		return validateToolAccount(tool, pos[1])
	}
	return nil
}

// chatGPTBundle is the bundle id of the ChatGPT app.
func (app *App) chatGPTBundle() (string, error) {
	ids := app.desktopAppIDs(codex.Codex{})
	if len(ids) == 0 {
		return "", errf(constants.ExitUnsupported, "kae app works on macOS only")
	}
	return ids[0], nil
}

// chatGPTInstances is the process ids of every running ChatGPT app.
func (app *App) chatGPTInstances(ctx context.Context, bundle string) ([]int, error) {
	ctx, cancel := context.WithTimeout(ctx, app.desktopQueryLimit())
	defer cancel()
	return app.desktopController().Instances(ctx, bundle)
}

type appOpenReport struct {
	SchemaVersion   int                        `json:"schema_version"`
	DryRun          bool                       `json:"dry_run"`
	Tool            constants.ToolName         `json:"tool"`
	Account         string                     `json:"account,omitempty"`
	AlreadyRunning  bool                       `json:"already_running"`
	Opened          bool                       `json:"opened"` // macOS was asked to open the app, or a dry run would ask
	LoginCopy       constants.AppLoginWrite    `json:"login_copy,omitempty"`
	AccessExpiresAt *time.Time                 `json:"access_expires_at,omitempty"`
	Config          constants.AppConfigWrite   `json:"config,omitempty"`
	Warnings        reportschema.List[message] `json:"warnings"`
}

// print writes the result line, then the warnings. A report has no result line, so
// one of an open that kae left out carries it as the first warning.
func (r appOpenReport) print(opts commonOpts, result message) int {
	if opts.Format == formatJSON {
		if !r.Opened {
			r.Warnings = slices.Insert(r.Warnings, 0, result)
		}
		return encodeJSON(r)
	}
	reportMessage(result)
	for _, warning := range r.Warnings {
		warnMessage(warning)
	}
	return constants.ExitOK
}

func anotherChatGPTMessage() message {
	return msgf("Another ChatGPT app is open. While an app update is waiting, quitting one app can quit the other too, so finish the work in both first. Computer Use may act through the other app and leave \"Stop Using\" in the menu bar (openai/codex#67064). Use Computer Use in one app at a time.")
}

// codexAppOpening is what kae app open has read and decided before it writes.
type codexAppOpening struct {
	source   codexAppSource
	settings codexAppSettings
	home     codexAppHome
	first    bool // no app home yet
	unshared bool // the app has conversations that every account is to have
	pid      int
	running  bool
}

func runAppOpen(ctx context.Context, app *App, opts commonOpts, name string) int {
	report, result, err := app.openCodexApp(ctx, opts, name)
	if err != nil {
		return finish(opts, err)
	}
	return report.print(opts, result)
}

func (app *App) openCodexApp(ctx context.Context, opts commonOpts, name string) (appOpenReport, message, error) {
	none := func(err error) (appOpenReport, message, error) { return appOpenReport{}, message{}, err }
	if err := app.requireConfig(); err != nil {
		return none(err)
	}
	bundle, err := app.chatGPTBundle()
	if err != nil {
		return none(err)
	}
	if !opts.DryRun {
		held, err := app.acquireCodexAppLock(name)
		if err != nil {
			return none(err)
		}
		defer held.Release()
	}
	opening, report, err := app.planCodexAppOpening(ctx, opts, bundle, name)
	if err != nil {
		return none(err)
	}
	if opts.DryRun {
		return report, msgf("Would open ChatGPT for codex/%s", name), nil
	}

	home := opening.home
	if opening.first {
		if home, err = app.createCodexAppHome(name); err != nil {
			return none(err)
		}
	}
	if report.LoginCopy, err = app.writeCodexAppLogin(ctx, name, home.home(), opening.source, true); err != nil {
		return none(err)
	}
	if !opening.running {
		var notes []message
		if report.Config, notes, err = app.prepareCodexAppHome(ctx, &home, opening.settings); err != nil {
			return none(err)
		}
		report.Warnings = append(report.Warnings, notes...)
	}
	err = app.desktopController().Open(ctx, bundle, desktopapp.Launch{
		New: true, Unset: codexAppUnsetEnv,
		Env: []string{
			"CODEX_HOME=" + home.home(),
			"CODEX_ELECTRON_USER_DATA_PATH=" + home.userData(),
			codexRevokeURLEnv + "=" + codexAppNoRevokeURL,
		},
		Args: []string{"--user-data-dir=" + home.userData()},
	})
	if err != nil {
		return none(errCodexAppNotOpened())
	}
	if !app.waitCodexAppStart(ctx, home) {
		return none(errf(constants.ExitError, "macOS accepted the request, but ChatGPT for codex/%s did not start within %d seconds. Look for a message from ChatGPT, then retry.", name, int(codexAppStartWait/time.Second)))
	}
	if opening.running {
		return report, msgf("ChatGPT for codex/%s was already open", name), nil
	}
	return report, msgf("Opened ChatGPT for codex/%s", name), nil
}

// planCodexAppOpening reads what an open of name's app depends on and says in the
// report what the open does. It writes nothing, so a dry run ends with it.
func (app *App) planCodexAppOpening(ctx context.Context, opts commonOpts, bundle, name string) (codexAppOpening, appOpenReport, error) {
	opening, err := app.readCodexAppOpening(ctx, name)
	if err != nil {
		return opening, appOpenReport{}, err
	}
	report := appOpenReport{
		SchemaVersion: constants.SchemaVersion, DryRun: opts.DryRun, Tool: constants.ToolCodex, Account: name,
		AlreadyRunning: opening.running, Opened: true, AccessExpiresAt: &opening.source.login.Expires,
		LoginCopy: constants.AppLoginCreated, Config: constants.AppConfigCopied,
	}
	if !opening.first {
		root, err := openCodexRoot(opening.home.home())
		if err != nil {
			return opening, appOpenReport{}, err
		}
		auth := readCodexAppAuth(ctx, root, opening.home.home(), &opening.source.login.Principal, app.Now())
		root.Close()
		if report.LoginCopy, err = auth.write(name, opening.source, true); err != nil {
			return opening, appOpenReport{}, err
		}
		if report.LoginCopy == constants.AppLoginKept {
			report.AccessExpiresAt = &auth.expires
		}
		report.Config = opening.home.configWrite(opening.settings)
		if opening.unshared, err = app.codexAppHasOwnConversations(opening.home); err != nil {
			return opening, appOpenReport{}, err
		}
		if opening.running {
			// The app has its settings open; it gets the new ones when it next starts.
			report.Config = constants.AppConfigKept
		}
	}
	report.Warnings = app.codexAppOpenWarnings(ctx, bundle, name, opening, *report.AccessExpiresAt)
	if report.Config == constants.AppConfigReplaced {
		report.Warnings = append(report.Warnings, msgf("Your Codex settings changed, so this app starts with a new copy of them. The settings it had are kept in its %s.", codexAppPreviousConfig))
	}
	return opening, report, nil
}

func errCodexAppNotOpened() *cmdError {
	return errf(constants.ExitError, "macOS could not open the ChatGPT app. Check that it is installed.")
}

// waitCodexAppStart waits until the app has taken its lock, under kae's, so the
// next kae command sees it running.
func (app *App) waitCodexAppStart(ctx context.Context, home codexAppHome) bool {
	for range codexAppStartWait / codexAppStartPoll {
		if _, running := codexAppProcess(home.dir); running {
			return true
		}
		if ctx.Err() != nil {
			return false
		}
		app.sleep(ctx, codexAppStartPoll)
	}
	return false
}

func (app *App) readCodexAppOpening(ctx context.Context, name string) (codexAppOpening, error) {
	capture, found, err := account.Load(app.Paths.AccountDir(constants.ToolCodex, name))
	if err != nil {
		return codexAppOpening{}, err
	}
	// A case-insensitive volume finds main under Main too.
	if !found || capture.Name != name {
		return codexAppOpening{}, app.errNoSnapshot(constants.ToolCodex, name)
	}
	var opening codexAppOpening
	if opening.source, err = app.codexAppLoginSource(ctx, name); err != nil {
		return codexAppOpening{}, err
	}
	if opening.settings, err = app.readCodexAppSettings(ctx); err != nil {
		return codexAppOpening{}, err
	}
	homes, err := app.codexAppHomesOf(ctx, name)
	if err != nil {
		return codexAppOpening{}, err
	}
	opening.first = len(homes) == 0 || homes[0].removing()
	if !opening.first {
		opening.home = homes[0]
		opening.pid, opening.running = codexAppProcess(opening.home.dir)
	}
	return opening, nil
}

// codexAppOpenWarnings is what the user should know about the app that opens.
// expires is the end of the login it has then.
func (app *App) codexAppOpenWarnings(ctx context.Context, bundle, name string, opening codexAppOpening, expires time.Time) []message {
	warnings := []message{}
	saved := opening.source.saved
	switch end := app.codexLoginCopyEnd(ctx, name, saved, expires); end.state {
	case codexCopyNeedsOneRelogin:
		warnings = append(warnings, msgf("This login works in the app until %s. Login maintenance cannot renew the login of codex/%s as it is now. To continue after that, %s, then run kae app open codex %s.", localMinute(expires), name, end.step, name))
	case codexCopyNeedsRelogin:
		warnings = append(warnings, msgf("This login works in the app until %s. kae cannot renew the logins of codex/%s automatically. Each time one expires, %s, then run kae app open codex %s.", localMinute(expires), name, end.step, name))
	case codexCopyNotMaintained:
		warnings = append(warnings, msgf("This login works in the app until %s. kae does not renew it, because login maintenance is off. To turn it on: kae relogin --automatic enable", localMinute(expires)))
	case codexCopyRenewedSoon:
		warnings = append(warnings, msgf("This login works in the app until %s, unless login maintenance renews it first.", localMinute(expires)))
	}
	if app.otherChatGPTRunning(ctx, bundle, opening.pid) {
		warnings = append(warnings, anotherChatGPTMessage())
	}
	switch shared := app.displayPath(opening.settings.sharedHome); {
	case opening.unshared && opening.running:
		warnings = append(warnings, msgf("This app still has conversations of its own. To have them in %s with those of every codex account, quit it, then run kae app open codex %s.", shared, name))
	case opening.unshared:
		warnings = append(warnings, msgf("The conversations of this app move to %s, where every codex account has them.", shared))
	}
	if opening.first {
		history := msgf("This app shows the conversations of every codex account on this Mac. One you continue here is sent with codex/%s. The settings are its own, and macOS and ChatGPT ask again for permissions such as controlling your Mac.", name)
		if app.codexConversationsApart() {
			history = msgf("This app keeps its own conversation history and settings. macOS and ChatGPT ask again for permissions such as controlling your Mac.")
		}
		warnings = append(warnings,
			history,
			msgf("After an app update, open this app again with kae app open codex %s.", name))
	}
	return warnings
}

type codexCopyEndState int

const (
	codexCopyRenewed         codexCopyEndState = iota // renewed in time, nothing to say
	codexCopyRenewedSoon                              // as above, but it ends within codexAppExpiryNotice
	codexCopyNotMaintained                            // renewable, but login maintenance is off
	codexCopyNeedsOneRelogin                          // renewable only after one re-login
	codexCopyNeedsRelogin                             // needs a re-login each time
)

// codexCopyEnd is what happens at the end of a login copy. step, for the last two
// states, is the re-login that goes on from there.
type codexCopyEnd struct {
	state codexCopyEndState
	step  message
}

func (app *App) codexLoginCopyEnd(ctx context.Context, name string, saved []byte, expires time.Time) codexCopyEnd {
	renewal := app.codexLoginRenewal(ctx, name, saved)
	switch {
	case !app.codexLoginRenewable(ctx, name, renewal):
		end := codexCopyEnd{codexCopyNeedsRelogin, app.codexAppReloginStep(name, renewal)}
		if renewal != managedCodexRenewalBlocked && app.codexApprovedLoginRenewable(ctx, name, saved) {
			end.state = codexCopyNeedsOneRelogin
		}
		return end
	case !app.codexLoginMaintained():
		return codexCopyEnd{state: codexCopyNotMaintained}
	case expires.Sub(app.Now()) < codexAppExpiryNotice:
		return codexCopyEnd{state: codexCopyRenewedSoon}
	}
	return codexCopyEnd{}
}

// otherChatGPTRunning reports whether a ChatGPT app other than pid runs. It is
// for a warning only: a query macOS does not answer falls back to the apps kae
// opened.
func (app *App) otherChatGPTRunning(ctx context.Context, bundle string, pid int) bool {
	running, err := app.chatGPTInstances(ctx, bundle)
	if err != nil {
		running = app.runningCodexApps()
	}
	return slices.ContainsFunc(running, func(other int) bool { return other != pid })
}

// codexLoginMaintained reports whether something renews the codex logins that can
// be renewed (codexLoginRenewable), and with them the app's copy: the automatic
// job, or a kae relogin --watch that runs now.
func (app *App) codexLoginMaintained() bool {
	if enabled := app.Config.AutomaticLoginMaintenance; enabled != nil && *enabled {
		return true
	}
	held, err := lock.Acquire(app.Paths.LocksDir(), reloginWatchReportLock)
	if err != nil {
		return errors.Is(err, lock.ErrBusy)
	}
	held.Release()
	return false
}

// runAppOpenShared opens the app on the user's own Codex home. While an app kae
// opened runs, macOS answers a plain open with that app, so kae starts another
// copy once it knows that no shared one runs, and brings the one that runs to the
// front by its process id.
func runAppOpenShared(ctx context.Context, app *App, opts commonOpts) int {
	report, result, err := app.openSharedChatGPT(ctx, opts)
	if err != nil {
		return finish(opts, err)
	}
	return report.print(opts, result)
}

func (app *App) openSharedChatGPT(ctx context.Context, opts commonOpts) (appOpenReport, message, error) {
	none := func(err error) (appOpenReport, message, error) { return appOpenReport{}, message{}, err }
	bundle, err := app.chatGPTBundle()
	if err != nil {
		return none(err)
	}
	if !opts.DryRun {
		held, err := app.acquireNamedLock(codexSharedAppLock, "another kae process is opening the ChatGPT app; retry shortly")
		if err != nil {
			return none(err)
		}
		defer held.Release()
	}
	report := appOpenReport{
		SchemaVersion: constants.SchemaVersion, DryRun: opts.DryRun, Tool: constants.ToolCodex, Opened: true, Warnings: []message{},
	}
	opened := msgf("Opened the shared ChatGPT app")
	if opts.DryRun {
		opened = msgf("Would open the shared ChatGPT app")
	}
	launch := desktopapp.Launch{Unset: codexAppUnsetEnv}
	if app.codexAppLockHeld() {
		return none(errf(constants.ExitLockBusy, "another kae process is using a ChatGPT app opened by kae; retry shortly"))
	}
	if len(app.runningCodexApps()) > 0 {
		shared, known := app.sharedChatGPTProcesses(ctx, bundle)
		if !known {
			return none(errf(constants.ExitUnsafeRefused, "A ChatGPT app opened by kae is running, and kae could not tell whether the shared app is open too, so it opened nothing. Quit the app kae opened, then open ChatGPT from the Dock."))
		}
		report.Warnings = append(report.Warnings, anotherChatGPTMessage())
		if len(shared) > 0 {
			report.AlreadyRunning = true
			if report.Opened = app.frontSharedChatGPT(ctx, bundle, shared, opts.DryRun); !report.Opened {
				return report, msgf("The shared ChatGPT app is already open. Switch to its window."), nil
			}
			if !opts.DryRun {
				opened = msgf("The shared ChatGPT app was already open")
			}
			return report, opened, nil
		}
		launch.New = true
	} else {
		report.AlreadyRunning = app.desktopAppState(ctx, bundle) == desktopapp.StateRunning
	}
	if opts.DryRun {
		return report, opened, nil
	}
	if app.desktopController().Open(ctx, bundle, launch) != nil {
		return none(errCodexAppNotOpened())
	}
	return report, opened, nil
}

type appListItem struct {
	Tool    constants.ToolName `json:"tool"`
	Account string             `json:"account"`
	Running bool               `json:"running"`
	// The rest is absent with --light.
	Login           constants.AppLogin `json:"login,omitempty"`
	AccessExpiresAt *time.Time         `json:"access_expires_at,omitempty"`
	SizeBytes       *int64             `json:"size_bytes,omitempty"`
}

type appListReport struct {
	SchemaVersion int                            `json:"schema_version"`
	Apps          reportschema.List[appListItem] `json:"apps"`
	Shared        sharedChatGPT                  `json:"shared"`
}

func registerAppListFlags(fs *flag.FlagSet, light *bool) {
	fs.BoolVar(light, "light", false, "show what is open and the shared app's account only; read no saved login (list only)")
}

func runAppList(ctx context.Context, app *App, opts commonOpts, light bool) int {
	bundle, err := app.chatGPTBundle()
	if err != nil {
		return finish(opts, err)
	}
	homes, err := app.codexAppHomes(ctx)
	if err != nil {
		return finish(opts, err)
	}
	report := appListReport{SchemaVersion: constants.SchemaVersion, Apps: []appListItem{}, Shared: app.readSharedChatGPT(ctx, bundle, light)}
	for _, home := range homes {
		if home.removing() {
			if opts.Format != formatJSON {
				warnMessage(codexAppRemovalUnfinishedMessage(home.record.Account))
			}
			continue
		}
		_, running := codexAppProcess(home.dir)
		item := appListItem{Tool: constants.ToolCodex, Account: home.record.Account, Running: running}
		if !light {
			auth := app.codexAppAuthOf(ctx, home)
			item.Login, item.SizeBytes = auth.state, new(codexAppSize(home.dir))
			if !auth.expires.IsZero() {
				item.AccessExpiresAt = &auth.expires
			}
		}
		report.Apps = append(report.Apps, item)
	}
	slices.SortFunc(report.Apps, func(a, b appListItem) int { return strings.Compare(a.Account, b.Account) })
	if opts.Format == formatJSON {
		return encodeJSON(report)
	}
	headers := []string{l10n.Sprintf("Account"), l10n.Sprintf("App"), l10n.Sprintf("Login"), l10n.Sprintf("Login works until"), l10n.Sprintf("Size")}
	name, running := report.Shared.row()
	rows := [][]string{{name, running, "-", "-", "-"}}
	for _, item := range report.Apps {
		row := []string{constants.ToolCodex + "/" + item.Account, codexAppRunningLabel(item.Running), "", "-", ""}
		if !light {
			row[2], row[4] = codexAppLoginLabel(item.Login), formatMegabytes(*item.SizeBytes)
		}
		if item.AccessExpiresAt != nil {
			row[3] = localMinute(*item.AccessExpiresAt)
		}
		rows = append(rows, row)
	}
	if light {
		headers = headers[:2]
		for i := range rows {
			rows[i] = rows[i][:2]
		}
	}
	printTable(headers, rows, colorEnabled(opts.NoColor))
	if report.Shared.StartedBeforeSwitch {
		warnMessage(sharedChatGPTBeforeSwitchMessage())
	}
	return constants.ExitOK
}

func codexAppRemovalUnfinishedMessage(name string) message {
	return msgf("An earlier removal of the ChatGPT app of codex/%s did not finish. To finish it, run: kae app rm codex %s", name, name)
}

// codexAppAuthOf reads an app home's login and compares its owner with the saved
// login when that can be read.
func (app *App) codexAppAuthOf(ctx context.Context, home codexAppHome) codexAppAuth {
	root, err := openCodexRoot(home.home())
	if err != nil {
		return codexAppAuth{state: constants.AppLoginOwn}
	}
	defer root.Close()
	var owner *codex.OfficialQuotaPrincipal
	if saved, ok := (codex.Codex{}).ReadAppLogin(app.sharedCodexCapture(ctx, home.record.Account)); ok {
		owner = &saved.Principal
	}
	return readCodexAppAuth(ctx, root, home.home(), owner, app.Now())
}

func codexAppRunningLabel(running bool) string {
	if running {
		return l10n.Sprintf("open")
	}
	return l10n.Sprintf("closed")
}

func codexAppLoginLabel(login constants.AppLogin) string {
	switch login {
	case constants.AppLoginCopy:
		return l10n.Sprintf("saved login")
	case constants.AppLoginExpired:
		return l10n.Sprintf("saved login (expired)")
	case constants.AppLoginMissing:
		return l10n.Sprintf("signed out")
	}
	return l10n.Sprintf("signed in separately")
}

// formatMegabytes renders a size as Finder does, in powers of ten.
func formatMegabytes(size int64) string { return fmt.Sprintf("%.1f MB", float64(size)/1e6) }

type appRmReport struct {
	SchemaVersion int                `json:"schema_version"`
	DryRun        bool               `json:"dry_run"`
	Tool          constants.ToolName `json:"tool"`
	Account       string             `json:"account"`
	Removed       bool               `json:"removed"`
	SizeBytes     int64              `json:"size_bytes"`
}

func runAppRm(ctx context.Context, app *App, opts commonOpts, name string) int {
	if !opts.DryRun {
		held, err := app.acquireCodexAppLock(name)
		if err != nil {
			return finish(opts, err)
		}
		defer held.Release()
	}
	homes, err := app.codexAppHomesOf(ctx, name)
	if err != nil {
		return finish(opts, err)
	}
	if len(homes) == 0 {
		return finish(opts, errf(constants.ExitNotFound, "codex/%s has no ChatGPT app", name))
	}
	report := appRmReport{SchemaVersion: constants.SchemaVersion, DryRun: opts.DryRun, Tool: constants.ToolCodex, Account: name}
	running := func() error {
		if slices.ContainsFunc(homes, func(home codexAppHome) bool { _, running := codexAppProcess(home.dir); return running }) {
			return errCodexAppOpen(name)
		}
		return nil
	}
	if err := running(); err != nil {
		return finish(opts, err)
	}
	for _, home := range homes {
		if err := app.codexAppKeepsConversations(home); err != nil {
			return finish(opts, err)
		}
		report.SizeBytes += codexAppSize(home.dir)
	}
	if opts.DryRun {
		if opts.Format == formatJSON {
			return encodeJSON(report)
		}
		reportf("Would remove the ChatGPT app of codex/%s (%s)", name, formatMegabytes(report.SizeBytes))
		return constants.ExitOK
	}
	if !opts.Yes {
		question := l10n.Sprintf("Remove the ChatGPT app of codex/%s (%s)? Its settings are deleted. Its conversations stay in the history that every codex account shares. [y/N]: ", name, formatMegabytes(report.SizeBytes))
		refusal := errf(constants.ExitUnsafeRefused, "kae app rm deletes the app's settings on this Mac and keeps the conversations; to confirm without a terminal, pass --yes")
		if slices.ContainsFunc(homes, app.codexAppLosesConversations) {
			question = l10n.Sprintf("Remove the ChatGPT app of codex/%s (%s)? Its conversations on this Mac and its settings are deleted. [y/N]: ", name, formatMegabytes(report.SizeBytes))
			refusal = errf(constants.ExitUnsafeRefused, "kae app rm deletes the app's conversations on this Mac; to confirm without a terminal, pass --yes")
		}
		agreed, asked := false, false
		if opts.Format != formatJSON {
			agreed, asked = app.confirmYesNo(question)
		}
		if !asked {
			return finish(opts, refusal)
		}
		if !agreed {
			return finish(opts, errf(constants.ExitUnsafeRefused, "kept the ChatGPT app of codex/%s", name))
		}
		// The answer can take a while, and the app may have been opened from its
		// own window since.
		if err := running(); err != nil {
			return finish(opts, err)
		}
	}
	for _, home := range homes {
		notes, err := app.keepCodexAppConversations(ctx, home)
		if err != nil {
			return finish(opts, err)
		}
		warnMessages(notes)
	}
	for _, home := range homes {
		if err := removeCodexAppHome(home); err != nil {
			return finish(opts, errCodexAppRemoval(app, name, err))
		}
	}
	report.Removed = true
	if opts.Format == formatJSON {
		return encodeJSON(report)
	}
	reportf("Removed the ChatGPT app of codex/%s (%s)", name, formatMegabytes(report.SizeBytes))
	return constants.ExitOK
}

// codexAppHasOwnConversations reports whether an app home holds conversations that
// it is to share.
func (app *App) codexAppHasOwnConversations(home codexAppHome) (bool, error) {
	if app.codexConversationsApart() {
		return false, nil
	}
	root, err := openCodexRoot(home.home())
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil // an earlier removal got past it
	}
	if err != nil {
		return false, err
	}
	defer root.Close()
	return hasOwnCodexConversations(root)
}

// codexAppLosesConversations reports whether a removal deletes conversations with the
// app home.
func (app *App) codexAppLosesConversations(home codexAppHome) bool {
	return app.codexConversationsDenied() && codexHasConversationDir(home.home())
}

// codexAppKeepsConversations refuses to remove an app home with conversations of its own
// that kae cannot share. Only a user who keeps them apart agreed to lose them.
func (app *App) codexAppKeepsConversations(home codexAppHome) error {
	path := app.unsafeCodexConversations()
	if path == "" || app.codexConversationsDenied() {
		return nil
	}
	root, err := openCodexRoot(home.home())
	if errors.Is(err, fs.ErrNotExist) {
		return nil // an earlier removal got past it
	}
	if err != nil {
		return err
	}
	defer root.Close()
	if own, err := hasOwnCodexConversations(root); err != nil || !own {
		return err
	}
	return errf(constants.ExitUnsafeRefused, "kae removed nothing, because the ChatGPT app of codex/%s has conversations of its own and kae does not share %s: it is a link or another user can change it. Make it a directory that only you can change, then retry.", home.record.Account, app.displayPath(path))
}

// keepCodexAppConversations shares what an app home that is going away has not shared
// yet, so that the removal deletes no conversation. The caller found the app closed.
func (app *App) keepCodexAppConversations(ctx context.Context, home codexAppHome) ([]message, error) {
	parent, err := openCodexRoot(filepath.Dir(home.dir))
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	if _, err := home.linkMovedPaths(parent); err != nil {
		return nil, err
	}
	if err := app.codexAppKeepsConversations(home); err != nil {
		return nil, err
	}
	own, err := app.codexAppHasOwnConversations(home)
	if err != nil || !own {
		return nil, err
	}
	shared, err := app.codexSharedSourceHome()
	if err != nil {
		return nil, err
	}
	sharedRoot, err := openCodexRoot(shared)
	if err != nil {
		return nil, err
	}
	defer sharedRoot.Close()
	root, err := openCodexRoot(home.home())
	if err != nil {
		return nil, err
	}
	defer root.Close()
	_, _, notes, err := app.shareCodexConversations(ctx, root, home.home(), sharedRoot, shared, codexConversationItems, app.codexAppIndexers())
	if err != nil {
		return nil, err
	}
	if own, err = hasOwnCodexConversations(root); err != nil {
		return nil, err
	} else if own {
		warnMessages(notes)
		return nil, errf(constants.ExitUnsafeRefused, "kae removed nothing, because the ChatGPT app of codex/%s has conversations that kae could not move to the shared history", home.record.Account)
	}
	return notes, nil
}

// errCodexAppRemoval names the first path that stayed. The rest of the app home
// is no longer an app, and the same command goes on with it.
func errCodexAppRemoval(app *App, name string, err error) error {
	var path *os.PathError
	if !errors.As(err, &path) {
		return err
	}
	return errf(constants.ExitError, "could not remove all of the ChatGPT app of codex/%s: %s (%v). Close the programs that use it, then run kae app rm codex %s again.", name, app.displayPath(path.Path), path.Err, name)
}
