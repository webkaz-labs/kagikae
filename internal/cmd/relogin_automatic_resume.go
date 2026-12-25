package cmd

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/installation"
)

const automaticResumeMaxWait = time.Hour

// resumeStoppedAutomaticJob is resumeStoppedJob, which acts only for the real
// login home. A test replaces it to see who asks for a resume.
var resumeStoppedAutomaticJob = (*App).resumeStoppedJob

// resumeStoppedJob starts tool's background job again when its choice is on and
// launchd does not run it. Each job calls it for the other tool's, and a bare
// kae in a terminal for both; status, doctor and the listings only read. From a
// terminal it also gives a job that misses its tool the one the terminal finds.
func (app *App) resumeStoppedJob(ctx context.Context, tool string, terminal bool) {
	if !app.automaticReloginEnvironment(tool) {
		return
	}
	executable, _ := os.Executable()
	app.resumeAutomaticJob(ctx, tool, executable, terminal)
}

// resumeAutomaticJob is resumeStoppedJob in a supported environment, for the kae
// at executable. It registers what enable would, through enable's trust checks:
// the registered binding, one for a missing plist, or from a terminal the
// registered kae with the tool found there. It never changes the choice or
// another consent, moves a job to another kae, or touches a job it could not
// verify. Starts that no completed pass follows are spaced out up to an hour.
func (app *App) resumeAutomaticJob(ctx context.Context, tool, executable string, terminal bool) {
	job := app.automaticJob(tool)
	if !job.consented() || !app.automaticResumeDue(ctx, tool) {
		return
	}
	resume, needed := app.automaticJobResume(ctx, job, executable, terminal)
	if !needed {
		return
	}
	// The locks and their order are enable's; uninstall and disable hold one of
	// them while they remove the job. The choice and the job are read again
	// under them.
	release, err := installation.Acquire(resume.binding.kae)
	if err != nil {
		return
	}
	defer func() { _ = release() }()
	held, err := app.acquireConfigLock()
	if err != nil {
		return
	}
	defer held.Release()
	if !job.consented() || !app.automaticResumeDue(ctx, tool) {
		return
	}
	if again, needed := app.automaticJobResume(ctx, job, executable, terminal); !needed || again != resume {
		return
	}
	// Without the count on disk the starts would not be spaced out.
	if !app.changeAutomaticChecks(ctx, tool, func(record *automaticCheckRecord) bool {
		record.JobResumedAt = app.Now().UTC()
		record.JobResumeTries++
		record.JobResumeFailed = true // until the start succeeds
		return true
	}) {
		return
	}
	if job.agent.replaceBinding(ctx, app, resume.binding, resume.old, resume.registered) != nil {
		return
	}
	if !job.scheduled() {
		if job.agent.start(ctx, resume.binding) == nil {
			app.changeAutomaticChecks(ctx, tool, (*automaticCheckRecord).noteResumed)
		}
		return
	}
	// As enable does, a scheduled job counts once launchd confirms it.
	if _, _, err := job.agent.confirm(ctx, resume.binding, resume.loaded); err == nil {
		app.changeAutomaticChecks(ctx, tool, func(record *automaticCheckRecord) bool {
			record.clearStop()
			return record.noteResumed()
		})
	}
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
		_, on, _ := app.codexAutomaticConsent()
		return on
	}}
}

// scheduled reports whether launchd starts the job at an interval, so that it
// does its work without running now.
func (job automaticJob) scheduled() bool { return job.agent.interval > 0 }

// automaticResume is the registration that lets a job go on: binding, over old
// when registered says that the job has a plist. loaded: launchd has the
// scheduled job already, and only its plist is not confirmed.
type automaticResume struct {
	binding, old       automaticAgentBinding
	registered, loaded bool
}

// automaticJobResume reports whether job needs a resume, and which. A job needs
// one when launchd neither runs nor will start it, when its registration broke
// off before confirm, and from a terminal also when it misses the tool found
// there. A job it cannot read, or whose executables do
// not pass, gets none.
func (app *App) automaticJobResume(ctx context.Context, job automaticJob, executable string, terminal bool) (resume automaticResume, needed bool) {
	binding, verified, err := job.agent.readBinding()
	missing := errors.Is(err, os.ErrNotExist)
	if err != nil && !missing {
		return resume, false
	}
	out, err := job.agent.registration(ctx)
	launched := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) || launched && missing {
		return resume, false
	}
	if missing {
		binding = automaticAgentBinding{
			kae: resolveAutomaticExecutable(executable, false), toolPath: app.automaticToolExecutable(ctx, job.tool),
		}
		return automaticResume{binding: binding}, binding.kae != "" && binding.toolPath != ""
	}
	resume = automaticResume{binding: binding, old: binding, registered: true}
	if launched {
		running, err := job.agent.checkRegistration(out, binding, job.agent.interval)
		if err != nil {
			return resume, false
		}
		launched = running || job.scheduled() || strings.Contains(out, "\n\tstate = spawn scheduled\n")
	}
	if launched && !verified {
		// Its passes do nothing until then. Enable holds the config lock meanwhile.
		resume.loaded = true
		return resume, automaticKaeCurrent(binding)
	}
	if launched && !terminal {
		return resume, false
	}
	found, missed := app.automaticJobTool(ctx, job.tool, binding)
	if found != "" && (!launched || !missed) {
		return resume, !launched
	}
	if !terminal {
		return resume, false
	}
	resume.binding.toolPath = app.automaticToolElsewhere(ctx, job.tool, binding)
	return resume, resume.binding.toolPath != ""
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
