package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/installation"
	"github.com/webkaz-labs/kagikae/internal/l10n"
)

const (
	automaticClaudeServiceCommand = "__relogin-automatic-claude-pass"
	claudeAutomaticFirstEnable    = "enable-first-use"
	automaticClaudeWatchLock      = "relogin-watch-claude"
	ordinaryClaudeReloginEnv      = "KAE_CLAUDE_ORDINARY_RELOGIN_STATUS"
	automaticClaudePassBudget     = 45 * time.Second
)

// The pass must honor its context and call the guard immediately before each
// exchange. It has no interactive fallback.
type claudeAutomaticPass func(context.Context, *App, func() bool) error

var scheduledClaudeAutomaticPass claudeAutomaticPass = scheduledClaudeBrowserPass

type claudeAutomaticReport struct {
	automaticReloginReport
	OrdinaryReloginAccount string `json:"ordinary_relogin_account,omitempty"`
	// OrdinaryReloginCommand is the re-login ordinaryRelogin names, so that
	// readers copy it instead of composing one.
	OrdinaryReloginCommand    []string  `json:"ordinary_relogin_command,omitempty"`
	OrdinaryReloginGeneration time.Time `json:"ordinary_relogin_generation,omitzero"`
	OrdinaryObservation       string    `json:"ordinary_observation,omitempty"`
	ordinaryClaudeLoginEstimate
	OrdinaryStoreObservationAllowed bool `json:"ordinary_store_observation_allowed,omitempty"`
	binding                         automaticAgentBinding
	// toolPath is the Claude executable an active job uses now.
	toolPath string
	// ordinaryRelogin is the re-login the text names for OrdinaryReloginAccount.
	ordinaryRelogin message
}

func runClaudeAutomaticRelogin(ctx context.Context, app *App, opts commonOpts, action string) int {
	report := claudeAutomaticReport{automaticReloginReport: automaticReloginReport{
		SchemaVersion: constants.SchemaVersion, Status: constants.ReloginAutomaticUnsupported,
	}}
	code := constants.ExitOK
	if app.automaticReloginEnvironment(constants.ToolClaude) {
		executable, _ := os.Executable()
		report, code = app.claudeAutomaticAction(ctx, action, executable, scheduledClaudeAutomaticPass)
		if action == "status" && report.Status == constants.ReloginAutomaticUnconfigured && report.Reason == "" &&
			!app.claudeAutomaticExecutablesAvailable(ctx, executable) {
			report.Status = constants.ReloginAutomaticUnsupported
			report.Reason = constants.ReloginAutomaticExecutableUntrusted
		}
	} else {
		report.Reason = constants.ReloginAutomaticEnvironment
		if action != "status" {
			code = constants.ExitUnsupported
		}
	}
	if action == "status" {
		app.setOrdinaryClaudeReloginStatus(ctx, &report, opts)
		if report.Reason != constants.ReloginAutomaticEnvironment && app.requireConfigFile() == nil {
			report.setAutomaticChecks(app.readAutomaticChecks(ctx, constants.ToolClaude))
		}
	}
	if opts.Format == formatJSON {
		if action == "status" && code == constants.ExitOK && app.requireConfigFile() == nil &&
			app.Env.Getenv(automaticPendingBrowserEnv) == "1" {
			report.PendingBrowserAccounts = app.pendingBrowserAccounts(ctx, constants.ToolClaude, "")
		}
		if exit := encodeJSON(report); exit != constants.ExitOK {
			return exit
		}
		return code
	}
	if code == constants.ExitLockBusy && report.Reason != constants.ReloginAutomaticJobCleanupFailed {
		infof("Claude automatic login maintenance is busy. Retry after the current operation finishes.")
	} else if code != constants.ExitOK {
		fmt.Fprintln(os.Stderr, "kae:", l10n.Render(report.message()))
	} else {
		report.print()
	}
	return code
}

// print writes the text form of a successful Claude report. Only a status
// read carries the check record.
func (report claudeAutomaticReport) print() {
	reportMessage(report.message())
	switch {
	case report.job == automaticJobWaiting:
	case report.job == automaticJobElsewhere:
		reportf("To do it now, run: %s", "kae relogin --automatic enable claude")
	case report.Reason == constants.ReloginAutomaticJobBindingStale:
		reportf("To resume, run: kae relogin --automatic disable claude")
		reportf("Then run: kae relogin --automatic enable claude")
	case report.Status != constants.ReloginAutomaticDisabled && report.Reason == constants.ReloginAutomaticJobNotRegistered:
		report.printResume("kae relogin --automatic enable claude")
	case report.Status != constants.ReloginAutomaticDisabled && report.Reason == constants.ReloginAutomaticJobUnverified:
		reportf("To resume, run: kae relogin --automatic enable claude")
	case report.Status == constants.ReloginAutomaticActive:
		reportf("kae signs each Claude account in again with its own Chrome profile from 7 days before its login ends. When approval is needed, it waits for you.")
		report.printResumed()
	}
	printAutomaticChecks(constants.ToolClaude, report.LastChecks)
	printOrdinaryClaudeStoreDeadline(report.OrdinaryStoreDeadline)
	if report.OrdinaryReloginAccount != "" {
		reportMessage(msgf("The ordinary Claude login for claude/%s needs attention; %s", report.OrdinaryReloginAccount, report.ordinaryRelogin))
	}
}

const localLoginDeadlineLayout = "2006-01-02 15:04"

func printOrdinaryClaudeStoreDeadline(deadline time.Time) {
	if !deadline.IsZero() {
		reportMessage(msgf("Ordinary Claude login deadline: %s", deadline.Local().Format(localLoginDeadlineLayout)))
	}
}

func (app *App) setOrdinaryClaudeReloginStatus(ctx context.Context, report *claudeAutomaticReport, opts commonOpts) {
	if report.Status != constants.ReloginAutomaticActive {
		return
	}
	mode := app.Env.Getenv(ordinaryClaudeReloginEnv)
	if opts.Format == formatJSON && mode == "2" {
		report.OrdinaryObservation = app.diagnoseOrdinaryClaudeDeadline(ctx)
	}
	if !app.claudeOrdinaryObservationConsented() {
		return
	}
	deadlineMode := app.Env.Getenv(constants.ClaudeOrdinaryStoreDeadlineEnv)
	if opts.Format != formatJSON || deadlineMode == "1" || deadlineMode == constants.ClaudeOrdinaryStoreDeadlineWithAccount {
		report.ordinaryClaudeLoginEstimate = app.ordinaryClaudeStoreDeadline(ctx, report.binding, report.toolPath).forOutput(opts, deadlineMode)
	} else if deadlineMode == constants.ClaudeOrdinaryStoreDeadlineEligibility {
		report.OrdinaryStoreObservationAllowed = true
	}
	withGeneration := opts.Format == formatJSON && mode == constants.ClaudeOrdinaryReloginWithGeneration
	if opts.Format == formatJSON && mode != "1" && mode != "2" && !withGeneration {
		return
	}
	if name, generation := app.ordinaryClaudeReloginDue(ctx); name != "" &&
		(!withGeneration || !generation.IsZero()) && app.claudeOrdinaryObservationConsented() {
		report.OrdinaryReloginAccount = name
		report.OrdinaryReloginCommand, report.ordinaryRelogin = app.ordinaryClaudeRelogin(name)
		if withGeneration {
			report.OrdinaryReloginGeneration = generation
		}
	}
	if report.OrdinaryStoreObservationAllowed && !app.claudeOrdinaryObservationConsented() {
		report.OrdinaryStoreObservationAllowed = false
	}
}

func (app *App) claudeAutomaticExecutablesAvailable(ctx context.Context, executable string) bool {
	return resolveAutomaticExecutable(executable, false) != "" && app.automaticToolExecutable(ctx, constants.ToolClaude) != ""
}

func (report claudeAutomaticReport) message() message {
	if report.Status == constants.ReloginAutomaticDisabled {
		switch report.Reason {
		case constants.ReloginAutomaticJobBindingMissing:
			return msgf("Claude automatic login maintenance is off. Verify ownership before removing the scheduled job with a missing binding file.")
		case constants.ReloginAutomaticJobUnverified:
			return msgf("Claude automatic login maintenance is off. Could not verify the scheduled job in the macOS user session.")
		}
	}
	switch report.Reason {
	case constants.ReloginAutomaticEnvironment:
		return msgf("Claude automatic login maintenance requires a macOS user session and default configuration paths.")
	case constants.ReloginAutomaticRouteUnavailable:
		return msgf("Scheduled Claude renewal is unavailable in this build.")
	case constants.ReloginAutomaticConfigMissing:
		return msgf("Run kae init before configuring Claude automatic login maintenance.")
	case constants.ReloginAutomaticConfigUnreadable, constants.ReloginAutomaticConfigWriteFailed:
		return msgf("Could not read or save the Claude automatic login maintenance choice.")
	case constants.ReloginAutomaticChoiceRestoreFailed:
		return msgf("Could not restore the previous Claude choice. Run kae relogin --automatic disable claude to revoke consent.")
	case constants.ReloginAutomaticExecutableUntrusted:
		return msgf("Claude automatic login maintenance requires trusted kae and Claude executables.")
	case constants.ReloginAutomaticJobBindingStale:
		switch report.job {
		case automaticJobWaiting:
			return msgf("Claude automatic login maintenance is on and waits for Claude: its executable is missing or no longer trusted. kae goes on by itself once Claude is back.")
		case automaticJobElsewhere:
			return msgf("Claude automatic login maintenance is on and waits for Claude: its background job last did not find the Claude that this terminal finds. kae registers that one the next time it runs in a terminal without arguments.")
		}
		return msgf("Claude automatic login maintenance is on but stopped: the kae it was enabled with is missing or no longer trusted, for example because it moved.")
	case constants.ReloginAutomaticJobBindingChanged:
		return msgf("The Claude job uses a different installation. Disable it before enabling it again.")
	case constants.ReloginAutomaticJobNotRegistered, constants.ReloginAutomaticJobUnverified, constants.ReloginAutomaticJobStartFailed:
		return msgf("Could not verify a scheduled Claude job in the macOS user session.")
	case constants.ReloginAutomaticJobBindingMissing:
		return msgf("The scheduled Claude job is loaded and its binding file is missing. Verify ownership before removing the job.")
	case constants.ReloginAutomaticJobCleanupFailed:
		return msgf("Claude automatic login maintenance is off. Retry disable after any current pass finishes to remove the job.")
	}
	switch report.Status {
	case constants.ReloginAutomaticActive:
		return msgf("Claude automatic login maintenance is scheduled.")
	case constants.ReloginAutomaticDisabled:
		return msgf("Claude automatic login maintenance is off.")
	default:
		return msgf("Claude automatic login maintenance has not been set up.")
	}
}

// claudeJobProblem says why the scheduled Claude job does no work while its
// choice is on. The job starts for each pass, so a job between two passes is no
// problem.
func (app *App) claudeJobProblem(ctx context.Context) (message, bool) {
	if !app.claudeAutomaticConsented() {
		return message{}, false
	}
	const enable = "kae relogin --automatic enable claude"
	report := app.claudeAutomaticStatus(ctx, newAutomaticClaudeAgent(app.Env.Home), new(true), scheduledClaudeAutomaticPass)
	switch report.Reason {
	case constants.ReloginAutomaticJobBindingStale:
		switch report.job {
		case automaticJobWaiting:
			return automaticJobWaitingMessage(constants.ToolClaude), true
		case automaticJobElsewhere:
			return automaticJobElsewhereMessage(constants.ToolClaude, enable), true
		}
		return msgf("automatic login maintenance for claude is on but stopped: the kae it was enabled with is missing or no longer trusted; to resume, run: %s, then: %s",
			"kae relogin --automatic disable claude", enable), true
	case constants.ReloginAutomaticJobNotRegistered:
		return automaticJobNotRunningMessage(constants.ToolClaude, enable, app.readAutomaticChecks(ctx, constants.ToolClaude).JobResumeTries > 0), true
	case constants.ReloginAutomaticJobUnverified:
		return automaticJobUnverifiedMessage(constants.ToolClaude, enable), true
	case constants.ReloginAutomaticJobBindingMissing:
		return report.message(), true
	}
	return message{}, false
}

func (app *App) claudeAutomaticAction(ctx context.Context, action, executable string, pass claudeAutomaticPass) (report claudeAutomaticReport, code int) {
	report.SchemaVersion = constants.SchemaVersion
	report.Status = constants.ReloginAutomaticUnsupported
	firstUse := action == claudeAutomaticFirstEnable
	if firstUse {
		action = "enable"
	}
	if action == "enable" && pass == nil {
		report.Reason = constants.ReloginAutomaticRouteUnavailable
		return report, constants.ExitUnsupported
	}
	var kae string
	var image os.FileInfo
	if action == "enable" {
		kae = resolveAutomaticExecutable(executable, false)
		info, err := os.Stat(kae)
		if err != nil {
			report.Reason = constants.ReloginAutomaticExecutableUntrusted
			return report, constants.ExitUnsupported
		}
		image = info
		// Uninstall holds this same lock during final discovery and unlink.
		// Registration takes installation, config, then Claude pass locks.
		release, err := installation.Acquire(kae)
		if err != nil {
			report.Reason = constants.ReloginAutomaticJobStartFailed
			return report, exitOf(err)
		}
		defer release()
	}
	if action != "status" {
		held, err := app.acquireConfigLock()
		if err != nil {
			report.Reason = constants.ReloginAutomaticConfigWriteFailed
			return report, exitOf(err)
		}
		defer held.Release()
	}
	cfg, _, err := config.Load(app.ConfigPath)
	if err != nil {
		report.Reason = constants.ReloginAutomaticConfigUnreadable
		if action != "status" {
			return report, constants.ExitInvalidConfig
		}
		return report, constants.ExitOK
	}
	if _, err := os.Stat(app.ConfigPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			report.Status = constants.ReloginAutomaticUnconfigured
			report.Reason = constants.ReloginAutomaticConfigMissing
		} else {
			report.Reason = constants.ReloginAutomaticConfigUnreadable
		}
		if action != "status" {
			return report, constants.ExitInvalidConfig
		}
		return report, constants.ExitOK
	}
	current := cfg.ClaudeAutomaticLoginMaintenance
	agent := newAutomaticClaudeAgent(app.Env.Home)
	if firstUse && current != nil {
		return app.claudeAutomaticStatus(ctx, agent, current, pass), constants.ExitOK
	}
	save := func(enabled bool) bool {
		if current != nil && *current == enabled && (enabled || !app.Config.ClaudeOrdinaryLoginObservation) {
			return true
		}
		err := app.editConfig(func(edit *config.Editor) {
			edit.SetClaudeAutomaticLoginMaintenance(new(enabled))
			if !enabled {
				edit.SetClaudeOrdinaryLoginObservation(false)
			}
		})
		if err != nil {
			report.Reason = constants.ReloginAutomaticConfigWriteFailed
			return false
		}
		current = app.Config.ClaudeAutomaticLoginMaintenance
		return true
	}
	enableOrdinaryObservation := func() bool {
		if cfg.ClaudeOrdinaryLoginObservation {
			return true
		}
		if err := app.editConfig(func(edit *config.Editor) { edit.SetClaudeOrdinaryLoginObservation(true) }); err != nil {
			report.Reason = constants.ReloginAutomaticConfigWriteFailed
			return false
		}
		return true
	}
	switch action {
	case "accept", "decline":
		if current == nil && !save(action == "accept") {
			return report, constants.ExitError
		}
	case "disable":
		if !save(false) {
			return report, constants.ExitError
		}
		report.Status = constants.ReloginAutomaticDisabled
		if err := agent.retire(ctx, app); err != nil {
			report.Reason = constants.ReloginAutomaticJobCleanupFailed
			if errors.Is(err, errAutomaticJobBindingMissing) {
				report.Reason = constants.ReloginAutomaticJobBindingMissing
			}
			return report, exitOf(err)
		}
	case "enable":
		binding := automaticAgentBinding{
			kae: kae, toolPath: app.automaticToolExecutable(ctx, constants.ToolClaude),
		}
		held, err := app.acquireNamedLock(agent.lockName, reloginWatchBusy)
		if err != nil {
			report.Reason = constants.ReloginAutomaticJobStartFailed
			return report, exitOf(err)
		}
		defer held.Release()
		old, verified, err := agent.readBinding()
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			report.Reason = constants.ReloginAutomaticJobUnverified
			return report, exitOf(err)
		}
		replacing := err == nil
		moved := false
		if replacing && old.kae == binding.kae {
			// Passes look for Claude again, so a registration of the same kae
			// stays valid when only the Claude path differs, unless they miss
			// the Claude found here.
			missed := app.readAutomaticChecks(ctx, constants.ToolClaude).JobStoppedReason != "" ||
				automaticJobToolNow(ctx, app.Env.Home, constants.ToolClaude, old) == ""
			moved = missed && binding.toolPath != "" && binding != old
			if !moved {
				binding = old
			}
		}
		if replacing && old != binding && !moved {
			report.Reason = constants.ReloginAutomaticJobBindingChanged
			return report, constants.ExitUnsafeRefused
		}
		var running bool
		registrationErr := os.ErrNotExist
		if replacing {
			running, registrationErr = agent.loaded(ctx, old)
			if registrationErr != nil && !errors.Is(registrationErr, os.ErrNotExist) {
				report.Reason = constants.ReloginAutomaticJobUnverified
				return report, exitOf(registrationErr)
			}
		} else if err := agent.requireAbsentRegistration(ctx); err != nil {
			report.Reason = constants.ReloginAutomaticJobUnverified
			if errors.Is(err, errAutomaticJobBindingMissing) {
				report.Reason = constants.ReloginAutomaticJobBindingMissing
			}
			return report, exitOf(err)
		}
		info, err := os.Stat(binding.kae)
		if err != nil || !os.SameFile(image, info) ||
			automaticToolNow(ctx, app.Env.LookPath, app.Env.Home, constants.ToolClaude, binding) == "" {
			report.Reason = constants.ReloginAutomaticExecutableUntrusted
			return report, constants.ExitUnsupported
		}
		if verified && !moved && registrationErr == nil && current != nil && *current {
			if !enableOrdinaryObservation() {
				return report, constants.ExitError
			}
			app.clearAutomaticStop(ctx, constants.ToolClaude)
			report.Status = constants.ReloginAutomaticActive
			report.Running = running
			return report, constants.ExitOK
		}
		if moved && registrationErr == nil {
			if err := agent.unload(ctx, old); err != nil {
				report.Reason = constants.ReloginAutomaticJobUnverified
				return report, exitOf(err)
			}
			registrationErr = os.ErrNotExist
		}
		// Retain a verified ownership record for disable, but make workers
		// refuse the binding until registration has been confirmed.
		if err := agent.writePlist(binding, replacing, true); err != nil {
			report.Reason = constants.ReloginAutomaticJobUnverified
			return report, exitOf(err)
		}
		previous := current
		if previous == nil || !*previous {
			defer func() {
				if code != constants.ExitOK {
					if err := app.editConfig(func(edit *config.Editor) {
						edit.SetClaudeAutomaticLoginMaintenance(previous)
					}); err != nil {
						report.Reason = constants.ReloginAutomaticChoiceRestoreFailed
						code = constants.ExitError
					}
				}
			}()
		}
		if !save(true) {
			return report, constants.ExitError
		}
		report.Running, report.Reason, err = agent.confirm(ctx, binding, registrationErr == nil)
		if err != nil {
			return report, exitOf(err)
		}
		app.clearAutomaticStop(ctx, constants.ToolClaude)
		if !enableOrdinaryObservation() {
			return report, constants.ExitError
		}
		report.Status = constants.ReloginAutomaticActive
		return report, constants.ExitOK
	}
	return app.claudeAutomaticStatus(ctx, agent, current, pass), constants.ExitOK
}

func (app *App) claudeAutomaticStatus(ctx context.Context, agent automaticReloginAgent, choice *bool, pass claudeAutomaticPass) (report claudeAutomaticReport) {
	report.SchemaVersion = constants.SchemaVersion
	report.Status = constants.ReloginAutomaticUnsupported
	switch {
	case choice != nil && !*choice:
		report.Status = constants.ReloginAutomaticDisabled
		report.Reason = claudeAutomaticCleanupReason(ctx, agent)
	case pass == nil:
		report.Reason = constants.ReloginAutomaticRouteUnavailable
	case choice == nil:
		report.Status = constants.ReloginAutomaticUnconfigured
	default:
		binding, err := agent.read()
		switch {
		case errors.Is(err, os.ErrNotExist):
			switch err := agent.requireAbsentRegistration(ctx); {
			case err == nil:
				report.Reason = constants.ReloginAutomaticJobNotRegistered
			case errors.Is(err, errAutomaticJobBindingMissing):
				report.Reason = constants.ReloginAutomaticJobBindingMissing
			default:
				report.Reason = constants.ReloginAutomaticJobUnverified
			}
		case err != nil:
			report.Reason = constants.ReloginAutomaticJobUnverified
		default:
			// Found once: through a mise shim each search runs mise which.
			toolPath := automaticJobToolNow(ctx, app.Env.Home, constants.ToolClaude, binding)
			if toolPath != "" {
				report.Running, report.Reason = claudeAutomaticRegistration(ctx, agent, binding)
			}
			switch {
			case report.Reason != "":
			case toolPath == "" || app.readAutomaticChecks(ctx, constants.ToolClaude).JobStoppedReason != "":
				report.Running, report.Reason = false, constants.ReloginAutomaticJobBindingStale
				report.job = app.automaticJobMissingTool(ctx, constants.ToolClaude, binding)
			default:
				report.Status = constants.ReloginAutomaticActive
				report.binding = binding
				report.toolPath = toolPath
			}
		}
	}
	return report
}

func claudeAutomaticCleanupReason(ctx context.Context, agent automaticReloginAgent) constants.ReloginAutomaticReason {
	_, err := os.Lstat(agent.path)
	switch {
	case err == nil:
		return constants.ReloginAutomaticJobCleanupFailed
	case !errors.Is(err, os.ErrNotExist):
		return constants.ReloginAutomaticJobUnverified
	}
	switch err := agent.requireAbsentRegistration(ctx); {
	case err == nil:
		return ""
	case errors.Is(err, errAutomaticJobBindingMissing):
		return constants.ReloginAutomaticJobBindingMissing
	default:
		return constants.ReloginAutomaticJobUnverified
	}
}

func claudeAutomaticRegistration(ctx context.Context, agent automaticReloginAgent, binding automaticAgentBinding) (bool, constants.ReloginAutomaticReason) {
	running, err := agent.loaded(ctx, binding)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return false, constants.ReloginAutomaticJobNotRegistered
	case err != nil:
		return false, constants.ReloginAutomaticJobUnverified
	default:
		return running, ""
	}
}

func (app *App) claudeAutomaticConsented() bool {
	return app.claudeConsent(false)
}

func (app *App) claudeOrdinaryObservationConsented() bool {
	return app.claudeConsent(true)
}

func (app *App) claudeConsent(ordinary bool) bool {
	cfg, _, err := config.Load(app.ConfigPath)
	return err == nil && cfg.ToolEnabled(constants.ToolClaude) && cfg.ClaudeAutomaticLoginMaintenance != nil &&
		*cfg.ClaudeAutomaticLoginMaintenance && (!ordinary || cfg.ClaudeOrdinaryLoginObservation)
}

func runClaudeAutomaticService(ctx context.Context, args []string, newApp func(string) *App) int {
	if len(args) != 1 || !automaticReloginPath(args[0]) {
		return constants.ExitUsage
	}
	pass := scheduledClaudeAutomaticPass
	if pass == nil {
		return constants.ExitUnsupported
	}
	if err := os.Setenv("PATH", automaticReloginSystemPath); err != nil {
		return constants.ExitError
	}
	app := newApp("")
	if !app.automaticReloginEnvironment(constants.ToolClaude) || !app.claudeAutomaticConsented() {
		return constants.ExitOK
	}
	binding, verified, err := newAutomaticClaudeAgent(app.Env.Home).readBinding()
	if errors.Is(err, os.ErrNotExist) || err == nil && !verified {
		return constants.ExitOK
	}
	executable, exeErr := os.Executable()
	if err != nil || exeErr != nil || resolveAutomaticExecutable(executable, false) != binding.kae || args[0] != binding.toolPath {
		return constants.ExitUnsafeRefused
	}
	info, err := os.Stat(binding.kae)
	if err != nil || installation.VerifyRunningImage(info) != nil {
		return constants.ExitUnsafeRefused
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	return app.runClaudeAutomaticPass(ctx, binding, info, pass)
}

func (app *App) runClaudeAutomaticPass(ctx context.Context, binding automaticAgentBinding, image os.FileInfo, pass claudeAutomaticPass) int {
	if pass == nil {
		return constants.ExitUnsupported
	}
	if !app.claudeAutomaticConsented() {
		return constants.ExitOK
	}
	// Before the pass lock, which comes after the locks a resume takes.
	resumeStoppedAutomaticJob(app, ctx, constants.ToolCodex, false)
	agent := newAutomaticClaudeAgent(app.Env.Home)
	held, err := app.acquireNamedLock(agent.lockName, reloginWatchBusy)
	if exitOf(err) == constants.ExitLockBusy {
		return constants.ExitOK
	}
	if err != nil {
		return exitOf(err)
	}
	defer held.Release()
	// Each pass looks for Claude again instead of keeping the versioned path
	// it was enabled with.
	claudeNow := automaticToolNow(ctx, app.Env.LookPath, app.Env.Home, constants.ToolClaude, binding)
	if saved, err := agent.read(); err == nil && saved == binding && claudeNow == "" {
		// The job runs on a fixed interval, so a failed exit starts no
		// extra runs; it shows in launchd's last exit status.
		app.noteAutomaticToolMissing(ctx, constants.ToolClaude)
		return constants.ExitUnsupported
	}

	ctx, cancel := context.WithTimeout(ctx, automaticClaudePassBudget)
	defer cancel()
	app.openTerminal = nil
	app.Env.LookPath = func(name string) (string, error) {
		if name == "security" {
			return "/usr/bin/security", nil
		}
		if name == constants.ToolClaude && automaticToolCurrent(claudeNow) {
			return claudeNow, nil
		}
		return "", os.ErrNotExist
	}
	allowed := func() bool {
		saved, err := agent.read()
		if err != nil || saved != binding {
			return false
		}
		info, err := os.Stat(binding.kae)
		return err == nil && os.SameFile(image, info) && resolveAutomaticExecutable(binding.kae, false) == binding.kae &&
			automaticToolCurrent(claudeNow) && app.claudeAutomaticConsented() && ctx.Err() == nil
	}
	if !allowed() {
		return constants.ExitOK
	}
	app.noteAutomaticToolFound(ctx, constants.ToolClaude)
	return exitOf(pass(ctx, app, allowed))
}
