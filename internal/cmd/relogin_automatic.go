package cmd

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"os/user"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/installation"
	"github.com/webkaz-labs/kagikae/internal/paths"
)

const (
	automaticReloginServiceCommand = "__relogin-automatic-service"
	automaticReloginSystemPath     = "/usr/bin:/bin:/usr/sbin:/sbin"
	automaticPendingBrowserEnv     = "KAE_RELOGIN_PENDING_BROWSER_ACCOUNTS"
)

type automaticReloginReport struct {
	SchemaVersion          int      `json:"schema_version"`
	Status                 string   `json:"status"`
	Running                bool     `json:"running"`
	PendingBrowserAccounts []string `json:"pending_browser_accounts,omitempty"`
}

func (app *App) automaticReloginSupported() bool {
	return app.automaticReloginEnvironment(constants.ToolCodex)
}

func (app *App) automaticReloginEnvironment(tool string) bool {
	if app.Env.GOOS != "darwin" || os.Geteuid() == 0 {
		return false
	}
	current, err := user.Current()
	if err != nil || current.HomeDir != app.Env.Home || !automaticReloginPath(app.Env.Home) {
		return false
	}
	defaultPaths := paths.Resolve(func(string) string { return "" }, app.Env.Home)
	return app.ConfigPath == defaultPaths.ConfigFile() &&
		app.Paths.ConfigDir == defaultPaths.ConfigDir && app.Paths.DataDir == defaultPaths.DataDir &&
		app.Paths.StateDir == defaultPaths.StateDir && app.Paths.RuntimeDir == defaultPaths.RuntimeDir &&
		app.realToolHome(tool) == filepath.Join(app.Env.Home, "."+tool)
}

func automaticReloginPath(path string) bool {
	return filepath.IsAbs(path) && filepath.Clean(path) == path &&
		strings.TrimSpace(path) == path && strings.IndexFunc(path, unicode.IsControl) < 0
}

func (app *App) automaticReloginStatus(ctx context.Context) (automaticReloginReport, error) {
	report := automaticReloginReport{SchemaVersion: constants.SchemaVersion, Status: constants.ReloginAutomaticUnsupported}
	if !app.automaticReloginSupported() {
		return report, nil
	}
	if err := app.requireConfig(); err != nil {
		return report, err
	}
	if app.requireConfigFile() != nil {
		return report, nil
	}
	report.Status = constants.ReloginAutomaticPending
	switch enabled := app.Config.AutomaticLoginMaintenance; {
	case enabled == nil:
	case !*enabled:
		report.Status = constants.ReloginAutomaticDisabled
	default:
		report.Status = constants.ReloginAutomaticEnabled
		agent := newAutomaticReloginAgent(app.Env.Home)
		if binding, err := agent.read(); err == nil && binding.valid() {
			report.Running, _ = agent.loaded(ctx, binding)
		}
	}
	return report, nil
}

func runAutomaticRelogin(ctx context.Context, app *App, opts commonOpts, action string) int {
	if action != "status" && app.automaticReloginSupported() {
		if err := app.setAutomaticRelogin(ctx, action); err != nil {
			return finish(opts, err)
		}
	}
	report, err := app.automaticReloginStatus(ctx)
	if err != nil {
		return finish(opts, err)
	}
	if opts.Format == formatJSON {
		if action == "status" && report.Status != constants.ReloginAutomaticUnsupported &&
			app.Env.Getenv(automaticPendingBrowserEnv) == "1" {
			report.PendingBrowserAccounts = app.pendingBrowserAccounts(ctx, constants.ToolCodex, "")
		}
		return encodeJSON(report)
	}
	switch report.Status {
	case constants.ReloginAutomaticPending:
		reportf("Automatic login maintenance has not been set up.")
	case constants.ReloginAutomaticDisabled:
		reportf("Automatic login maintenance is off.")
	case constants.ReloginAutomaticUnsupported:
		reportf("Automatic login maintenance is unavailable in this environment.")
	case constants.ReloginAutomaticEnabled:
		if report.Running {
			reportf("Automatic login maintenance is on and running.")
		} else {
			reportf("Automatic login maintenance is on but the background job is not running.")
		}
	}
	return constants.ExitOK
}

func (app *App) setAutomaticRelogin(ctx context.Context, action string) error {
	held, err := app.acquireConfigLock()
	if err != nil {
		return err
	}
	defer held.Release()
	cfg, _, err := config.Load(app.ConfigPath)
	if err != nil {
		return errInvalidConfig(app.ConfigPath, err)
	}
	app.Config = cfg
	app.ConfigErr = nil
	current := cfg.AutomaticLoginMaintenance
	if (action == "accept" || action == "decline") && current != nil {
		return nil
	}
	if err := app.requireConfigFile(); err != nil {
		return err
	}
	enabled := action == "enable" || action == "accept"
	agent := newAutomaticReloginAgent(app.Env.Home)
	var binding automaticAgentBinding
	if enabled {
		binding, err = agent.prepare(ctx, app)
		if err != nil {
			return err
		}
	}
	if current == nil || *current != enabled {
		if err := app.editConfig(func(edit *config.Editor) { edit.SetAutomaticLoginMaintenance(enabled) }); err != nil {
			return err
		}
	}
	if enabled {
		return agent.start(ctx, binding)
	}
	return agent.retire(ctx, app)
}

func runAutomaticReloginService(ctx context.Context, args []string, newApp func(string) *App) int {
	if len(args) != 1 || !automaticReloginPath(args[0]) {
		return constants.ExitUsage
	}
	if err := os.Setenv("PATH", automaticReloginSystemPath); err != nil {
		return constants.ExitError
	}
	app := newApp("")
	if !app.automaticReloginSupported() {
		return constants.ExitOK
	}
	consented := func() bool {
		cfg, _, err := config.Load(app.ConfigPath)
		if err != nil || cfg.AutomaticLoginMaintenance == nil || !*cfg.AutomaticLoginMaintenance {
			return false
		}
		app.Config = cfg
		return true
	}
	if !consented() {
		return constants.ExitOK
	}
	agent := newAutomaticReloginAgent(app.Env.Home)
	binding, err := agent.read()
	if errors.Is(err, os.ErrNotExist) {
		return constants.ExitOK
	}
	executable, exeErr := os.Executable()
	if err != nil || exeErr != nil || resolveAutomaticExecutable(executable, false) != binding.kae ||
		args[0] != binding.toolPath {
		return constants.ExitUnsafeRefused
	}
	if !binding.valid() {
		return constants.ExitOK
	}
	initialKae, err := os.Stat(binding.kae)
	if err != nil {
		return constants.ExitOK
	}
	if installation.VerifyRunningImage(initialKae) != nil {
		return constants.ExitError
	}
	app.Env.LookPath = func(name string) (string, error) {
		if name == constants.ToolCodex {
			if resolveAutomaticExecutable(binding.toolPath, true) != binding.toolPath {
				return "", os.ErrNotExist
			}
			return binding.toolPath, nil
		}
		path := resolveAutomaticExecutable(filepath.Join("/usr/bin", name), false)
		if path == "" {
			return "", os.ErrNotExist
		}
		return path, nil
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	ticker := time.NewTicker(reloginWatchInterval)
	defer ticker.Stop()
	imageCurrent := func() bool {
		currentKae, err := os.Stat(binding.kae)
		return err == nil && os.SameFile(initialKae, currentKae)
	}
	code := runReloginWatchWithConsent(ctx, app, commonOpts{}, ticker.C, func() bool {
		return imageCurrent() && binding.valid() && consented()
	})
	if code == constants.ExitOK && ctx.Err() == nil && binding.valid() && !imageCurrent() && consented() {
		// launchd starts the new image after the previous watch released its lease.
		return constants.ExitError
	}
	return code
}
