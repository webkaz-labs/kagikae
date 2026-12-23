package cmd

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"slices"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/secret"
)

// defaultResidentRestartTimeout bounds kae's wait for the restart command; one
// that has not finished by then is left running, restart_pending.
const defaultResidentRestartTimeout = 30 * time.Second

// residentEntry is one item of a switch result's `residents` array. It carries
// tokens only: no account, email or plan (docs/SECURITY.md § Resident processes).
type residentEntry struct {
	Kind     string `json:"kind"`
	Observed string `json:"observed"`
	Outcome  string `json:"outcome"`
	// Terminals is the session item's counts, when kae observed them.
	Terminals *codexTerminals `json:"terminals,omitempty"`
}

// residentSlot is what a report keeps per tool for the reconcile: the
// `residents` array it prints, and the restart owed once the transaction has
// succeeded. A report's result embeds it, so the owed restart travels with the
// result wherever the result is copied.
type residentSlot struct {
	Residents reportschema.List[residentEntry] `json:"residents"`
	restart   *pendingRestart
	quits     []pendingQuit
	// done is the success the reconcile settled (residentDone), held for the line
	// after the command's result line; nil when there is none or it was said.
	done *message
	// said is the notices printed so far. The residents are planned again after a wait,
	// and a notice that still holds is not repeated.
	said []residentLine
	// saidWait is whether a probe has said that it waits for the daemon's answer.
	saidWait bool
}

// say prints line, unless slot has said it before.
func (s *residentSlot) say(line residentLine) {
	if !slices.ContainsFunc(s.said, func(l residentLine) bool { return l.warn == line.warn && l.m.Error() == line.m.Error() }) {
		s.said = append(s.said, line)
		line.print()
	}
}

// printDone says the held success once: indented under the command's result line
// when underReport, or as a `kae: note:` line for a run that prints no result
// line (--json, --quiet). Both go to stderr.
func (s *residentSlot) printDone(underReportLine bool) {
	if s.done == nil {
		return
	}
	done := *s.done
	s.done = nil
	if underReportLine {
		printUnderReport(underReport(done))
		return
	}
	noteMessage(alone(done))
}

// printResidentsDone is printDone, alone, for each of results.
func printResidentsDone(results []switchResult) {
	for i := range results {
		results[i].printDone(false)
	}
}

// residentMode is what suppresses a restart: --dry-run, --no-restart and the
// hook shape (--auto). --yes and --quiet change none of it. yes and json steer
// only the ChatGPT app's confirmation: --yes answers it, and --json, like a run
// without a terminal, cannot show it. op is the command the notices name.
type residentMode struct {
	dryRun, noRestart, hook bool
	yes, json               bool
	op                      residentOp
	compareCodexUser        bool
	probeWait               probeWait
}

// residentStance is how a run treats the resident processes it finds: it acts on
// them, or, under --dry-run, --no-restart or the hook shape, it does not.
type residentStance int

const (
	stanceAct residentStance = iota
	stanceDryRun
	stanceOptedOut
	stanceHook
)

// stance is the one precedence the daemon's outcome, the app's plan and the
// notice share: --no-restart wins over the hook shape, and both over --dry-run,
// because `planned` says the run would restart and neither of them would.
func (m residentMode) stance() residentStance {
	switch {
	case m.noRestart:
		return stanceOptedOut
	case m.hook:
		return stanceHook
	case m.dryRun:
		return stanceDryRun
	}
	return stanceAct
}

func residentModeOf(opts commonOpts) residentMode {
	return residentMode{
		dryRun: opts.DryRun, noRestart: opts.NoRestart, hook: opts.ResidentHook,
		yes: opts.Yes, json: opts.Format == formatJSON,
	}
}

// pendingRestart is a daemon restart a switch owes. entry is the `daemon` item
// whose outcome the restart settles.
type pendingRestart struct {
	entry  *residentEntry
	op     residentOp
	holder adapter.ResidentHolder
	spec   adapter.DaemonSpec
}

// residentsBeforeSwitch is steps 1 and 2 of the reconcile for one tool, run
// before anything is written: without a lock, and once more under the locks when kae
// waited for one, which replaces the first plan. When the tool keeps resident
// processes, it looks at the daemon of the real home once — a run that may
// restart it probes it against target, the credential the switch will leave
// live; one under --dry-run, --no-restart or the hook shape only checks that its
// socket exists — decides whether this command changes the tool's account, fills
// slot's residents, gives the notice on stderr, and records in slot the restart
// owed after the transaction (none under those three). A tool without resident
// processes keeps an empty array.
func (app *App) residentsBeforeSwitch(ctx context.Context, tool string, target credentialReader,
	slot *residentSlot, mode residentMode,
) {
	app.planResidents(ctx, tool, target, nil, slot, mode)
}

// residentsAfterLogin is the reconcile of `kae add`'s login flow (docs/CLI.md
// § kae add Semantics, codex resident processes): the flow decides the account,
// so it runs after the flow and after the lock is released, probes the daemon
// once against the credential finally left live (without --no-restart; with it
// it only checks the socket), and restarts it at once when it differs. before
// reads the credential live before the flow, for whether the command changed the
// tool's account. It returns the slot, whose held success follows add's result
// line.
func (app *App) residentsAfterLogin(ctx context.Context, tool string, before credentialReader, mode residentMode) *residentSlot {
	var slot residentSlot
	mode.op = residentOpLogin
	app.planResidents(ctx, tool, nil, before, &slot, mode)
	app.reconcileSlot(ctx, &slot, nil)
	return &slot
}

// daemonPlan is what a run found of the tool's daemon and does about it.
type daemonPlan struct {
	holder  adapter.ResidentHolder
	spec    adapter.DaemonSpec
	op      residentOp
	probe   daemonProbe
	changes bool // whether the command changes the tool's account
	entry   residentEntry
	owed    bool // whether a restart is owed
}

// planDaemon reads the daemon of the real home and plans for it; ok is false for a
// tool without resident processes. A nil target or previous reads the live
// credential.
func (app *App) planDaemon(ctx context.Context, tool string, target, previous credentialReader, mode residentMode) (plan daemonPlan, ok bool) {
	ad, err := adapter.ForTool(tool)
	if err != nil {
		return daemonPlan{}, false
	}
	holder, ok := ad.(adapter.ResidentHolder)
	if !ok {
		return daemonPlan{}, false
	}
	// One spec for the probe and the restart, so the two cannot resolve the home
	// differently. app.Env is already global-scoped (pinnedGlobalScope): a bound
	// directory's CODEX_HOME does not reach it.
	plan = daemonPlan{holder: holder, spec: holder.ResidentDaemon(app.Env), op: mode.op}
	// The probe and accountChanges share one read of each credential.
	liveReader := liveCredential(ad, app.Env)
	if target == nil {
		target = liveReader
	}
	if previous == nil {
		previous = liveReader
	}
	target = readOnce(target)
	// Only a run that may restart the daemon connects to it (docs/CLI.md § kae use
	// Semantics, step 1); the others read the socket alone.
	if mode.stance() == stanceAct {
		plan.probe = app.compareResidentDaemon(ctx, holder, plan.spec, target, mode.compareCodexUser, mode.probeWait)
	} else {
		plan.probe.observed = app.residentSocket(plan.spec)
	}
	plan.changes = accountChanges(ctx, holder, readOnce(previous), target, mode.compareCodexUser)
	outcome, owed := daemonOutcomeBefore(plan.probe.observed, plan.changes, mode)
	plan.entry, plan.owed = residentEntry{Kind: constants.ResidentKindDaemon, Observed: plan.probe.observed, Outcome: outcome}, owed
	return plan, true
}

// record puts the daemon's entry first in slot's residents, which must be complete
// because the restart owed points into them.
func (p daemonPlan) record(slot *residentSlot) {
	slot.Residents[0] = p.entry
	slot.restart = nil
	if p.owed {
		slot.restart = &pendingRestart{entry: &slot.Residents[0], op: p.op, holder: p.holder, spec: p.spec}
	}
}

// replanResidentDaemon reads the daemon again after another one took its place
// since residentsBeforeSwitch, and replaces the daemon entry and the restart owed.
// The apps and sessions do not depend on the daemon and keep their entries. A
// restart the first plan already announced is not announced twice. Its probe is
// brief: it runs within the deadline of the final turn check, and one that used it
// up would refuse the switch instead of warning.
func (app *App) replanResidentDaemon(ctx context.Context, tool string, target credentialReader, slot *residentSlot, mode residentMode) {
	mode.probeWait = probeBrief
	plan, ok := app.planDaemon(ctx, tool, target, nil, mode)
	if !ok {
		return
	}
	announced := slot.restart != nil
	plan.record(slot)
	manual := func() string { return app.residentRestartCommand(plan.holder, plan.spec) }
	if !announced || !plan.owed {
		slot.noticeResidents(mode, plan.probe.observed, daemonOffTarget(plan.probe.observed, plan.changes), nil, manual)
	}
	slot.warnProbeOriginator(plan.probe, manual)
}

// warnProbeOriginator says that the probe named the daemon's client. A daemon that
// differs is restarted into one no client has initialized, and a restart that
// fails or is left pending names the manual restart itself.
func (s *residentSlot) warnProbeOriginator(probe daemonProbe, manual func() string) {
	if probe.originated && (probe.observed == constants.ResidentObservedMatches ||
		probe.observed == constants.ResidentObservedUnknown) {
		s.say(warnLine(probeOriginatorMessage(manual())))
	}
}

// planResidents is residentsBeforeSwitch with the two credentials it compares
// open: target is what the command leaves live and previous what was live
// before it; nil reads the live credential.
func (app *App) planResidents(ctx context.Context, tool string, target, previous credentialReader,
	slot *residentSlot, mode residentMode,
) {
	slot.Residents = []residentEntry{}
	if slot.saidWait {
		mode.probeWait = probePatientSaid
	}
	plan, ok := app.planDaemon(ctx, tool, target, previous, mode)
	if !ok {
		return
	}
	slot.saidWait = slot.saidWait || plan.probe.saidWait
	holder, spec, observed := plan.holder, plan.spec, plan.probe.observed
	residents := []residentEntry{plan.entry}
	// The desktop apps matter only to a command that changes the account: one
	// that does not leaves them on the account they hold, so they are not asked
	// about and get no entry.
	var apps []desktopEntry
	appBase := 0
	var terminals codexTerminals
	counted := false
	if plan.changes {
		apps = app.planDesktopApps(ctx, holder, mode)
		appBase = len(residents)
		for _, a := range apps {
			residents = append(residents, a.entry)
		}
		session := residentEntry{
			Kind: constants.ResidentKindSession, Observed: constants.ResidentObservedUnknown,
			Outcome: constants.ResidentOutcomeWarned,
		}
		if _, isCodex := holder.(codex.Codex); isCodex && mode.op == residentOpSwitch && app.codexProcessFiles != nil {
			// The socket is <home>/app-server-control/<name> of the physical home.
			if terminals, counted = app.observeCodexTerminals(ctx, filepath.Dir(filepath.Dir(spec.Socket))); counted {
				session = terminals.entry()
			}
		}
		residents = append(residents, session)
	}
	manual := func() string { return app.residentRestartCommand(holder, spec) }
	slot.noticeResidents(mode, observed, daemonOffTarget(observed, plan.changes), apps, manual)
	slot.warnProbeOriginator(plan.probe, manual)
	// The session warning follows the notice, so the entries are built above it.
	if counted {
		terminals.notice(slot)
	} else if plan.changes {
		slot.say(warnLine(mode.op.session(mode.dryRun)))
		if routes, ok := mode.op.sessionRoutes(); ok {
			slot.say(warnLine(routes))
		}
	}
	// The array is complete before an entry points into it.
	slot.Residents = residents
	plan.record(slot)
	slot.quits = nil
	for i, a := range apps {
		if a.plan.owed() {
			slot.quits = append(slot.quits, pendingQuit{
				entry: &slot.Residents[appBase+i], bundleID: a.bundleID, plan: a.plan,
			})
		}
	}
}

// readOnce returns a reader that calls r once and replays its answer.
func readOnce(r credentialReader) credentialReader {
	var payload []byte
	var ok, read bool
	return func(ctx context.Context) ([]byte, bool) {
		if !read {
			payload, ok = r(ctx)
			read = true
		}
		return payload, ok
	}
}

// daemonOffTarget reports whether the notice treats the daemon as one that is
// not on the account the command leaves live: one that differs, or, read by a
// run that did not connect, one whose socket is present while the command
// changes the account (docs/CLI.md § kae use Semantics).
func daemonOffTarget(observed string, changes bool) bool {
	return observed == constants.ResidentObservedDiffers ||
		observed == constants.ResidentObservedPresent && changes
}

// daemonOutcomeBefore is the daemon entry's outcome as far as it is known before
// the transaction; changes is whether the command changes the tool's account.
// owed is true when a restart is owed; the outcome is then `planned` until the
// restart settles restarted, restart_unverified, restart_failed or
// restart_pending. Only a run that acts reads differs, and it never reads
// present, so a present daemon is never owed a restart.
func daemonOutcomeBefore(observed string, changes bool, mode residentMode) (outcome string, owed bool) {
	switch {
	case daemonOffTarget(observed, changes):
		switch mode.stance() {
		case stanceOptedOut:
			return constants.ResidentOutcomeOptedOut, false
		case stanceHook:
			return constants.ResidentOutcomeWarned, false
		case stanceDryRun:
			return constants.ResidentOutcomePlanned, false
		}
		return constants.ResidentOutcomePlanned, true
	case observed == constants.ResidentObservedUnknown:
		// Never restarted on a guess, whatever the flags.
		return constants.ResidentOutcomeWarned, false
	}
	return constants.ResidentOutcomeNone, false
}

// noticeResidents is step 2's stderr lines for the daemon and the running apps
// (docs/CLI.md § kae use Semantics, **How the lines read**): a daemon kae cannot
// read gets its own warning; then one line says what the run does to the daemon
// (when daemon, daemonOffTarget) and the apps together — a note, or under
// --no-restart and the hook shape a warning with the manual steps; then each app
// kae cannot ask about or cannot tell about gets its own warning. manual builds
// the manual restart (residentRestartCommand). absent, matches and a present
// daemon that is not off target print nothing.
func (s *residentSlot) noticeResidents(mode residentMode, observed string, daemon bool, apps []desktopEntry, manual func() string) {
	if observed == constants.ResidentObservedUnknown {
		s.say(warnLine(daemonUnknownMessage(manual())))
	}
	app := residentAppNone
	for _, a := range apps {
		if app == residentAppNone && a.entry.Observed == constants.ResidentObservedRunning {
			app = a.plan.announced()
		}
	}
	switch stance := mode.stance(); stance {
	case stanceOptedOut, stanceHook:
		if m, ok := suppressedMessage(suppressedReason(stance == stanceHook), daemon, app != residentAppNone, manual); ok {
			s.say(warnLine(m))
		}
	case stanceDryRun:
		if action, ok := residentAction(daemon, app); ok {
			s.say(noteLine(mode.op.planned(action)))
		}
	default:
		if action, ok := residentAction(daemon, app); ok {
			s.say(noteLine(mode.op.ahead(action)))
		}
	}
	for _, a := range apps {
		switch {
		case a.entry.Observed == constants.ResidentObservedUnknown:
			s.say(warnLine(desktopUnknownMessage()))
		case a.withheld:
			s.say(warnLine(desktopWithheldMessage()))
		case a.plan.consent == consentCannotAsk:
			s.say(warnLine(desktopCannotAskMessage()))
		}
	}
}

// accountChanges reports whether the switch changes the tool's account: whether
// the account of the live credential differs from the target's. Two credentials
// that both name an account are compared by it. When either names none (an
// API-key login, nothing live, a payload kae cannot read), byte-identical
// payloads are the same login and anything else counts as a change, so a switch
// kae cannot judge still gets the session warning rather than silence.
func accountChanges(ctx context.Context, h adapter.ResidentHolder, live, target credentialReader, compareCodexUser bool) bool {
	targetPayload, targetOK := target(ctx)
	livePayload, liveOK := live(ctx)
	if !targetOK || !liveOK {
		return true
	}
	if ad, ok := h.(codex.Codex); compareCodexUser && ok {
		targetPrincipal, targetKnown := ad.CapturedQuotaPrincipal(targetPayload)
		livePrincipal, liveKnown := ad.CapturedQuotaPrincipal(livePayload)
		if targetKnown && liveKnown {
			return !targetPrincipal.Same(livePrincipal)
		}
	}
	targetAccount, targetNamed := h.CredentialAccount(targetPayload)
	liveAccount, liveNamed := h.CredentialAccount(livePayload)
	if targetNamed && liveNamed {
		return !targetAccount.Same(liveAccount)
	}
	return !bytes.Equal(targetPayload, livePayload)
}

// snapshotCredential reads the credential payload plan will write: the target
// snapshot's, from the one artifact that is not identity-only. ok is false when
// be is nil, the snapshot cannot be read, or it holds no credential.
// backupCredential is its counterpart for what a backup puts back.
func snapshotCredential(be secret.Backend, plan toolPlan) credentialReader {
	return func(ctx context.Context) ([]byte, bool) {
		if be == nil {
			return nil, false
		}
		values, err := snapshotValues(ctx, be, plan)
		if err != nil {
			return nil, false
		}
		var payload []byte
		credentials := 0
		for i, sp := range plan.Specs {
			if sp.IdentityOnly {
				continue
			}
			credentials++
			if values[i].Present {
				payload = values[i].Data
			}
		}
		if credentials != 1 || payload == nil {
			return nil, false
		}
		return payload, true
	}
}

// reconcileResidents is step 4 for a switch's results: it runs once per
// command, after the whole transaction has succeeded and every lock is released
// (the caller's position is the contract: after buildSwitchTargets has returned
// and after teardownSynced), and never when the transaction failed or rolled a
// tool back — the caller returns before reaching it then.
func (app *App) reconcileResidents(ctx context.Context, results []switchResult) {
	for i := range results {
		res := &results[i]
		// The session adoption check follows the restart and comes before the
		// desktop app (docs/CLI.md § kae use Semantics, step 4).
		app.reconcileSlot(ctx, &res.residentSlot, func() { app.settleSessionAdoption(ctx, res) })
	}
}

// reconcileSlot runs the restart slot owes, if any, and settles its daemon
// entry's outcome; then, after the restart, it asks about and quits each desktop
// app slot owes (step 5) and settles that entry. A failed or unverified restart,
// and every app outcome but a relaunch and an app closed meanwhile, is a warning
// said here: the exit code is unchanged and nothing is rolled back. The success —
// a verified restart, the first relaunch, or both — is held in slot.done for the
// line after the command's result (printDone), so an interrupt before then says
// nothing of it. It owes nothing afterwards, so a second call does not act again.
// afterRestart, when not nil, runs once the restart step has settled and
// before the desktop apps.
func (app *App) reconcileSlot(ctx context.Context, slot *residentSlot, afterRestart func()) {
	restarted := false
	if p := slot.restart; p != nil {
		slot.restart = nil
		p.entry.Outcome = app.restartDaemon(ctx, *p)
		restarted = p.entry.Outcome == constants.ResidentOutcomeRestarted
	}
	if afterRestart != nil {
		afterRestart()
	}
	quits := slot.quits
	slot.quits = nil
	relaunched := false
	for _, q := range quits {
		line := app.quitDesktopApp(ctx, q)
		if !relaunched && q.entry.Outcome == constants.ResidentOutcomeRelaunched {
			relaunched = true
			continue
		}
		line.print()
	}
	if done, ok := residentDone(restarted, relaunched); ok {
		slot.done = &done
	}
}

// restartDaemon runs the daemon's restart command with the spec's environment,
// which sets CODEX_HOME to the real home after everything inherited, so a bound
// directory's value cannot select another daemon, and waits for it at most
// residentRestartLimit. It goes through runner.LaunchWithEnv, which takes the
// command's stdout in a file rather than a pipe, so a daemon the command leaves
// running cannot hold kae past the limit, and which never kills it (docs/CLI.md
// § kae use Semantics, step 4, says why): its ErrStillRunning is
// restart_pending. A command that exits 0 is judged by its own report alone —
// restarted when it reports a restart at the spec's socket, restart_unverified
// otherwise — and the restarted daemon is not probed, since a probe would make
// kae its first client.
func (app *App) restartDaemon(ctx context.Context, p pendingRestart) string {
	manual := func() string { return app.residentRestartCommand(p.holder, p.spec) }
	limit := app.residentRestartLimit()
	runCtx, cancel := context.WithTimeout(ctx, limit)
	stdout, code, err := runner.LaunchWithEnv(runCtx, runner.Request{Name: p.spec.Restart[0], Args: p.spec.Restart[1:], Dir: callerDir(), Env: runner.Environ(p.spec.Env...)})
	cancel()
	switch {
	case code == 0 && err == nil:
	case errors.Is(err, runner.ErrStillRunning):
		warnMessage(p.op.restartPending(manual()))
		return constants.ResidentOutcomeRestartPending
	case err != nil:
		warnMessage(p.op.restartNotRun(err, manual()))
		return constants.ResidentOutcomeRestartFailed
	default:
		warnMessage(p.op.restartExited(code, manual()))
		return constants.ResidentOutcomeRestartFailed
	}
	if socket, ok := p.holder.ParseDaemonRestart([]byte(stdout)); ok && sameSocket(socket, p.spec.Socket) {
		// reconcileSlot holds it for the line after the result.
		return constants.ResidentOutcomeRestarted
	}
	warnMessage(restartUnverifiedMessage(manual()))
	return constants.ResidentOutcomeRestartUnverified
}

// residentRestartLimit bounds the restart command: App.residentRestartTimeout,
// or the default.
func (app *App) residentRestartLimit() time.Duration {
	if app.residentRestartTimeout > 0 {
		return app.residentRestartTimeout
	}
	return defaultResidentRestartTimeout
}

// sleep waits d or until ctx ends: App.sleepForTest, or a timer.
func (app *App) sleep(ctx context.Context, d time.Duration) {
	if app.sleepForTest != nil {
		app.sleepForTest(d)
		return
	}
	pause(ctx, d)
}

// pause waits d; false means ctx ended first.
func pause(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
