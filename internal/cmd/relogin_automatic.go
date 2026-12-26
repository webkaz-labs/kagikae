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

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/installation"
	"github.com/webkaz-labs/kagikae/internal/paths"
)

const (
	automaticReloginServiceCommand = "__relogin-automatic-service"
	automaticReloginSystemPath     = "/usr/bin:/bin:/usr/sbin:/sbin"
	automaticPendingBrowserEnv     = "KAE_RELOGIN_PENDING_BROWSER_ACCOUNTS"
	automaticToolSearchInterval    = reloginWatchInterval / 2
)

type automaticReloginReport struct {
	SchemaVersion          int                              `json:"schema_version"`
	Status                 string                           `json:"status"`
	Running                bool                             `json:"running"`
	PendingBrowserAccounts []string                         `json:"pending_browser_accounts,omitempty"`
	Reason                 constants.ReloginAutomaticReason `json:"reason,omitempty"`
	// LastChecks and JobStopped* come from the job's check record.
	LastChecks       []automaticAccountCheck        `json:"last_checks,omitempty"`
	JobStoppedReason constants.ReloginAutomaticStop `json:"job_stopped_reason,omitempty"`
	JobStoppedAt     time.Time                      `json:"job_stopped_at,omitzero"`
	// job tells the text and doctor why the job does no work.
	job automaticJobState
	// resumedAt and resumeTries come from the check record too
	// (automaticCheckRecord).
	resumedAt    time.Time
	resumeTries  int
	resumeFailed bool
}

// automaticJobState is the job of an enabled choice. Only the last two need a
// command; kae resumes the others by itself (resumeStoppedJob), Elsewhere from
// a bare kae in a terminal. A Claude report
// sets it for job_binding_stale only and names the rest by its reason.
type automaticJobState int

const (
	automaticJobStopped    automaticJobState = iota // or running, by Running
	automaticJobWaiting                             // no usable tool executable
	automaticJobElsewhere                           // only the caller finds the tool
	automaticJobKaeMissing                          // the registered kae is missing or untrusted
	automaticJobUnverified                          // the job could not be read
)

// automaticJobMissingTool is the state of a job that misses its tool.
func (app *App) automaticJobMissingTool(ctx context.Context, tool string, binding automaticAgentBinding) automaticJobState {
	switch {
	case !automaticKaeCurrent(binding):
		return automaticJobKaeMissing
	case app.automaticToolElsewhere(ctx, tool, binding) != "":
		return automaticJobElsewhere
	}
	return automaticJobWaiting
}

func (app *App) automaticReloginSupported() bool {
	return app.automaticReloginEnvironment(constants.ToolCodex)
}

// automaticReloginUser is the macOS login user. A test with its own home replaces it.
var automaticReloginUser = user.Current

func (app *App) automaticReloginEnvironment(tool string) bool {
	if app.Env.GOOS != "darwin" || os.Geteuid() == 0 {
		return false
	}
	current, err := automaticReloginUser()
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
	if !app.automaticReloginSupported() {
		return automaticReloginReport{SchemaVersion: constants.SchemaVersion, Status: constants.ReloginAutomaticUnsupported}, nil
	}
	return app.codexAutomaticStatus(ctx)
}

// codexAutomaticStatus reads the Codex choice, job and check record in a
// supported environment.
func (app *App) codexAutomaticStatus(ctx context.Context) (automaticReloginReport, error) {
	report := automaticReloginReport{SchemaVersion: constants.SchemaVersion, Status: constants.ReloginAutomaticUnsupported}
	if err := app.requireConfig(); err != nil {
		return report, err
	}
	if app.requireConfigFile() != nil {
		return report, nil
	}
	report.Status = constants.ReloginAutomaticPending
	record := app.readAutomaticChecks(ctx, constants.ToolCodex)
	switch enabled := app.Config.AutomaticLoginMaintenance; {
	case enabled == nil:
	case !*enabled:
		report.Status = constants.ReloginAutomaticDisabled
	default:
		report.Status = constants.ReloginAutomaticEnabled
		agent := newAutomaticReloginAgent(app.Env.Home)
		switch binding, err := agent.read(); {
		case errors.Is(err, os.ErrNotExist):
			if agent.requireAbsentRegistration(ctx) != nil {
				report.job = automaticJobUnverified
			}
		case err != nil:
			report.job = automaticJobUnverified
		default:
			found, missed := app.automaticJobTool(ctx, constants.ToolCodex, binding)
			if found != "" {
				report.Running, err = agent.loaded(ctx, binding)
				if err != nil && !errors.Is(err, os.ErrNotExist) {
					report.job = automaticJobUnverified
				}
				// A running worker clears its stop when it finds Codex.
				missed = missed && report.Running
			}
			if missed {
				report.Running, report.Reason = false, constants.ReloginAutomaticJobBindingStale
				report.job = app.automaticJobMissingTool(ctx, constants.ToolCodex, binding)
			}
		}
	}
	report.setAutomaticChecks(record, app.Now())
	// A recorded stop outlasts its cause until the job finds its tool or an
	// enable clears it, so a job that does not run keeps its reason.
	if report.Status == constants.ReloginAutomaticEnabled && !report.Running && report.Reason == "" &&
		report.JobStoppedReason != "" {
		report.Reason = constants.ReloginAutomaticJobBindingStale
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
	report.printCodex()
	app.printCodexRenewalBlocked(ctx, report)
	return constants.ExitOK
}

// printCodex writes the text form of a Codex status report.
func (report automaticReloginReport) printCodex() {
	switch report.Status {
	case constants.ReloginAutomaticPending:
		reportf("Automatic login maintenance has not been set up.")
	case constants.ReloginAutomaticDisabled:
		reportf("Automatic login maintenance is off.")
	case constants.ReloginAutomaticUnsupported:
		reportf("Automatic login maintenance is unavailable in this environment.")
	case constants.ReloginAutomaticEnabled:
		switch {
		case report.job == automaticJobWaiting:
			reportf("Automatic login maintenance is on and waits for Codex: its executable is missing or no longer trusted. kae goes on by itself once Codex is back.")
			return
		case report.job == automaticJobElsewhere:
			reportf("Automatic login maintenance is on and waits for Codex: its background job last did not find the Codex that this terminal finds. kae registers that one the next time it runs in a terminal without arguments.")
			reportf("To do it now, run: %s", "kae relogin --automatic enable")
			return
		case report.job == automaticJobKaeMissing:
			reportf("Automatic login maintenance is on but stopped: the kae it was enabled with is missing or no longer trusted, for example because it moved.")
			reportf("To resume, run: kae relogin --automatic enable")
			return
		case report.Running:
			reportf("Automatic login maintenance is on and running.")
		case report.job == automaticJobUnverified:
			reportf("Automatic login maintenance is on, but the background job could not be verified in the macOS user session.")
			reportf("To check it and start it if it is stopped, run: kae relogin --automatic enable")
		default:
			reportf("Automatic login maintenance is on but the background job is not running.")
			report.printResume("kae relogin --automatic enable")
		}
		if report.Running {
			report.printResumed()
		}
		reportf("kae renews a Codex login up to 30 minutes before its access token expires, using the account's own Chrome profile when the browser is needed. When approval is needed, it waits for you.")
		printAutomaticChecks(constants.ToolCodex, report.LastChecks)
	}
}

// printResume says how a stopped job comes back: by itself, and once a start
// failed also with the enable command.
func (report automaticReloginReport) printResume(enable string) {
	if report.resumeTries == 0 {
		reportf("kae starts it again by itself, from its other background job or the next time kae runs in a terminal without arguments.")
		return
	}
	reportf("kae tried to start it again at %s and will try again. To start it now, run: %s", report.resumedAt.Local().Format(localLoginDeadlineLayout), enable)
}

func (report automaticReloginReport) printResumed() {
	if !report.resumedAt.IsZero() && !report.resumeFailed {
		reportf("kae started the stopped background job again at %s.", report.resumedAt.Local().Format(localLoginDeadlineLayout))
	}
}

// automaticJobChecks is doctor's login_maintenance_stopped finding: a tool whose
// automatic login maintenance is on while its background job does no work. It
// judges each job as `kae relogin --automatic status` does and changes nothing.
func (app *App) automaticJobChecks(ctx context.Context, toolFilter string) []adapter.Check {
	var checks []adapter.Check
	for _, job := range []struct {
		tool  string
		check func(context.Context) (message, bool)
	}{
		{constants.ToolCodex, app.codexJobProblem},
		{constants.ToolClaude, app.claudeJobProblem},
	} {
		if toolFilter != "" && toolFilter != job.tool || !app.automaticReloginEnvironment(job.tool) {
			continue
		}
		if problem, found := job.check(ctx); found {
			checks = append(checks, adapter.Check{
				Tool: job.tool, Code: constants.CheckLoginMaintenanceStopped, Status: constants.StatusWarn, Message: problem,
			})
		}
	}
	return checks
}

func (app *App) codexJobProblem(ctx context.Context) (message, bool) {
	report, err := app.codexAutomaticStatus(ctx)
	if err != nil || report.Status != constants.ReloginAutomaticEnabled || report.Running {
		return message{}, false
	}
	const enable = "kae relogin --automatic enable"
	switch report.job {
	case automaticJobUnverified:
		return automaticJobUnverifiedMessage(constants.ToolCodex, enable), true
	case automaticJobWaiting:
		return automaticJobWaitingMessage(constants.ToolCodex), true
	case automaticJobElsewhere:
		return automaticJobElsewhereMessage(constants.ToolCodex, enable), true
	case automaticJobKaeMissing:
		return automaticJobNotRunningMessage(constants.ToolCodex, enable, true), true
	}
	return automaticJobNotRunningMessage(constants.ToolCodex, enable, report.resumeTries > 0), true
}

func automaticJobWaitingMessage(tool string) message {
	return msgf("automatic login maintenance for %s is on but waits: the %s executable is missing or no longer trusted, so no login is renewed; kae goes on by itself once it is back", tool, tool)
}

func automaticJobElsewhereMessage(tool, enable string) message {
	return msgf("automatic login maintenance for %s is on but waits: its background job last did not find the %s that this terminal finds, so no login is renewed; kae registers that one the next time it runs in a terminal without arguments; to do it now, run: %s", tool, tool, enable)
}

// automaticJobNotRunningMessage names enable only when kae cannot start the
// job again by itself, or tried and failed.
func automaticJobNotRunningMessage(tool, enable string, byHand bool) message {
	if !byHand {
		return msgf("automatic login maintenance for %s is on but its background job is not running, so no login is renewed; kae starts it again by itself, from its other background job or the next time kae runs in a terminal without arguments", tool)
	}
	return msgf("automatic login maintenance for %s is on but its background job is not running, so no login is renewed; to resume, run: %s", tool, enable)
}

func automaticJobUnverifiedMessage(tool, enable string) message {
	return msgf("automatic login maintenance for %s is on but its background job could not be verified; to check it and start it if it is stopped, run: %s", tool, enable)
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
		if err := agent.start(ctx, binding); err != nil {
			return err
		}
		// The started job runs again, so a stop it recorded no longer applies
		// (codexAutomaticStatus).
		app.clearAutomaticStop(ctx, constants.ToolCodex)
		return nil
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
	executable, _ := os.Executable()
	return app.runCodexAutomaticService(ctx, args[0], executable)
}

// codexAutomaticConsent reads whether the Codex choice is on now, with the
// config that says so.
func (app *App) codexAutomaticConsent() (cfg *config.Config, on bool, err error) {
	cfg, _, err = config.Load(app.ConfigPath)
	return cfg, err == nil && cfg.AutomaticLoginMaintenance != nil && *cfg.AutomaticLoginMaintenance, err
}

// codexWorkerEnabled is codexAutomaticConsent for the worker, which goes on
// with the config it read.
func (app *App) codexWorkerEnabled() (bool, error) {
	cfg, on, err := app.codexAutomaticConsent()
	if on {
		app.Config, app.ConfigErr = cfg, nil
	}
	return on, err
}

// codexWorkerSearch returns the worker's search for Codex. It keeps what it
// found for automaticToolSearchInterval while that still passes the trust check,
// because each use asks and a mise shim starts mise.
func (app *App) codexWorkerSearch(ctx context.Context, binding automaticAgentBinding) func() string {
	lookPath, home := app.Env.LookPath, app.Env.Home
	var found string
	var at time.Time
	return func() string {
		now := app.Now()
		if age := now.Sub(at); age >= 0 && age < automaticToolSearchInterval && automaticKaeCurrent(binding) && automaticToolCurrent(found) {
			return found
		}
		found, at = automaticToolNow(ctx, lookPath, home, constants.ToolCodex, binding), now
		return found
	}
}

// runCodexAutomaticService runs the Codex worker bound to toolPath from the
// kae image at executable.
func (app *App) runCodexAutomaticService(ctx context.Context, toolPath, executable string) int {
	if on, err := app.codexWorkerEnabled(); err == nil && !on {
		return constants.ExitOK
	}
	agent := newAutomaticReloginAgent(app.Env.Home)
	binding, err := agent.read()
	if errors.Is(err, os.ErrNotExist) {
		return constants.ExitOK
	}
	if err != nil || resolveAutomaticExecutable(executable, false) != binding.kae || toolPath != binding.toolPath {
		return constants.ExitUnsafeRefused
	}
	// The worker looks for Codex again before each use instead of keeping
	// the versioned path it was enabled with.
	codexNow := app.codexWorkerSearch(ctx, binding)
	initialKae, err := os.Stat(binding.kae)
	if err != nil || installation.VerifyRunningImage(initialKae) != nil {
		return constants.ExitError
	}
	app.Env.LookPath = func(name string) (string, error) {
		if name == constants.ToolCodex {
			if path := codexNow(); path != "" {
				return path, nil
			}
			return "", os.ErrNotExist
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
	return app.runCodexAutomaticWatch(ctx, binding.kae, initialKae, ticker.C, codexNow, app.codexWorkerEnabled)
}

// runCodexAutomaticWatch runs passes with the kae image at kae, and returns the
// job's exit code. launchd starts the job again only after a failed exit, so 0
// is left to a choice that is off. While something else is in the way (Codex or
// kae missing, a config it cannot read, another watcher, a pass that failed)
// the worker keeps its process and looks again at each tick, which runs
// nothing until the cause is gone. A replaced kae image and a signal end it with
// a failure, and launchd starts the image installed then.
func (app *App) runCodexAutomaticWatch(ctx context.Context, kae string, image os.FileInfo, ticks <-chan time.Time,
	codexNow func() string, enabled func() (bool, error),
) int {
	const (
		watch = iota
		wait
		end
	)
	next := func() (step, code int) {
		if ctx.Err() != nil {
			return end, constants.ExitError
		}
		on, err := enabled()
		if err == nil && !on {
			return end, constants.ExitOK
		}
		if current, err := os.Stat(kae); err == nil && !os.SameFile(image, current) && resolveAutomaticExecutable(kae, false) == kae {
			return end, constants.ExitError
		}
		if err != nil {
			return wait, 0
		}
		if codexNow() == "" {
			app.noteAutomaticToolMissing(ctx, constants.ToolCodex)
			return wait, 0
		}
		return watch, 0
	}
	for {
		step, code := next()
		if step == watch {
			app.noteAutomaticToolFound(ctx, constants.ToolCodex)
			runReloginWatchWithConsent(ctx, app, commonOpts{}, ticks, func() bool {
				step, _ := next()
				return step == watch
			})
			step, code = next()
		}
		if step == end {
			return code
		}
		// No completed pass asks for it meanwhile.
		resumeStoppedAutomaticJob(app, ctx, constants.ToolClaude, false)
		select {
		case <-ctx.Done():
		case _, open := <-ticks:
			if !open {
				return constants.ExitError
			}
		}
	}
}
