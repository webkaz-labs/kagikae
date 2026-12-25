package cmd

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/installation"
)

const automaticResumeMaxWait = time.Hour

// resumeStoppedJob starts tool's background job again when its choice is on and
// launchd does not run it. Each job calls it for the other tool's, and a bare
// kae in a terminal for both; status, doctor and the listings only read.
func (app *App) resumeStoppedJob(ctx context.Context, tool string) {
	if !app.automaticReloginEnvironment(tool) {
		return
	}
	executable, _ := os.Executable()
	app.resumeAutomaticJob(ctx, tool, executable)
}

// resumeAutomaticJob is resumeStoppedJob in a supported environment, for the kae
// at executable. It starts the registered binding, or writes a missing plist as
// enable would, through enable's trust checks. It never changes the choice or
// another consent, replaces a registered binding, or starts a job it could not
// verify. Starts that no completed pass follows are spaced out up to an hour.
func (app *App) resumeAutomaticJob(ctx context.Context, tool, executable string) {
	job := app.automaticJob(tool)
	if !job.consented() {
		return
	}
	binding, _, stopped := app.stoppedAutomaticJob(ctx, job, executable)
	if !stopped || !app.automaticResumeDue(ctx, tool) {
		return
	}
	// The locks and their order are enable's; uninstall and disable hold one of
	// them while they remove the job. The choice and the job are read again
	// under them.
	release, err := installation.Acquire(binding.kae)
	if err != nil {
		return
	}
	defer func() { _ = release() }()
	held, err := app.acquireConfigLock()
	if err != nil {
		return
	}
	defer held.Release()
	if !job.consented() {
		return
	}
	again, verified, stopped := app.stoppedAutomaticJob(ctx, job, executable)
	if !stopped || again != binding || !app.automaticResumeDue(ctx, tool) {
		return
	}
	app.changeAutomaticChecks(ctx, tool, func(record *automaticCheckRecord) bool {
		record.JobResumedAt = app.Now().UTC()
		record.JobResumeTries++
		return true
	})
	if _, err := os.Lstat(job.agent.path); errors.Is(err, os.ErrNotExist) {
		if job.agent.ensurePlistDirectory() != nil || job.agent.writePlist(binding, false, job.scheduled()) != nil {
			return
		}
	}
	if job.agent.start(ctx, binding) != nil || !job.scheduled() {
		return
	}
	// As enable does, a scheduled job counts once launchd confirms it.
	if _, err := job.agent.loaded(ctx, binding); err != nil {
		return
	}
	if !verified && job.agent.writePlist(binding, true, false) != nil {
		return
	}
	app.changeAutomaticChecks(ctx, tool, (*automaticCheckRecord).clearStop)
}

type automaticJob struct {
	tool      string
	agent     automaticReloginAgent
	consented func() bool
}

func (app *App) automaticJob(tool string) automaticJob {
	if tool == constants.ToolClaude {
		return automaticJob{tool, newAutomaticClaudeAgent(app.Env.Home), app.claudeAutomaticConsented}
	}
	return automaticJob{tool, newAutomaticReloginAgent(app.Env.Home), func() bool {
		cfg, _, err := config.Load(app.ConfigPath)
		return err == nil && cfg.AutomaticLoginMaintenance != nil && *cfg.AutomaticLoginMaintenance
	}}
}

// scheduled reports whether launchd starts the job at an interval, so that it
// does its work without running now.
func (job automaticJob) scheduled() bool { return job.agent.interval > 0 }

// stoppedAutomaticJob reports whether launchd neither runs nor will start job,
// with the binding that starting it uses. verified is false for a plist that is
// missing or whose registration enable did not confirm. A job it cannot read, or
// whose executables do not pass, is not reported.
func (app *App) stoppedAutomaticJob(ctx context.Context, job automaticJob, executable string) (binding automaticAgentBinding, verified, stopped bool) {
	binding, verified, err := job.agent.readBinding()
	missing := errors.Is(err, os.ErrNotExist)
	if err != nil && !missing {
		return binding, false, false
	}
	out, err := job.agent.registration(ctx)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil || missing || job.scheduled() || strings.Contains(out, "\n\tstate = spawn scheduled\n"):
		return binding, verified, false
	default:
		if running, err := job.agent.checkRegistration(out, binding, job.agent.interval); running || err != nil {
			return binding, verified, false
		}
	}
	if missing {
		binding = automaticAgentBinding{kae: resolveAutomaticExecutable(executable, false)}
		if job.tool == constants.ToolClaude {
			binding.toolPath = app.claudeAutomaticToolExecutable(ctx)
		} else {
			binding.toolPath = app.automaticToolExecutable(job.tool)
		}
	}
	return binding, verified, binding.toolPath != "" &&
		automaticToolNow(ctx, app.Env.LookPath, app.Env.Home, job.tool, binding) != ""
}

// automaticResumeDue reports whether another start may follow the last one: at
// once after a completed pass, else after 2, 4, 8 minutes and so on.
func (app *App) automaticResumeDue(ctx context.Context, tool string) bool {
	record := app.readAutomaticChecks(ctx, tool)
	wait := automaticResumeMaxWait
	if record.JobResumeTries < 6 {
		wait = time.Minute << record.JobResumeTries
	}
	elapsed := app.Now().Sub(record.JobResumedAt)
	return record.JobResumeTries == 0 || elapsed < 0 || elapsed >= wait
}
