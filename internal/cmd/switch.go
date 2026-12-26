package cmd

import (
	"context"
	"flag"
	"fmt"
	"net"
	"slices"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/secret"
	"github.com/webkaz-labs/kagikae/internal/state"
)

type switchResult struct {
	Tool            string `json:"tool"`
	Account         string `json:"account"`
	Driver          string `json:"driver"`
	Applied         bool   `json:"applied"`
	SessionAdoption string `json:"session_adoption,omitempty"`
	// OpenSessions is an unverified Claude switch's count of sessions running
	// in the registry before it (docs/CLI.md § `kae use ... --json` (the
	// switch report)); nil when the registry was not readable.
	OpenSessions *int `json:"open_sessions,omitempty"`
	// AccountStore is what a claude switch found in the target account's own credential
	// store (checkTargetAccountStore); nil when there was nothing to report.
	AccountStore *accountStoreCheck `json:"account_store,omitempty"`
	// AccountChoice is the open conversations a claude switch may stop
	// (checkClaudeAccountChoice); nil when there was nothing to report.
	AccountChoice *claudeAccountChoice       `json:"account_choice,omitempty"`
	Actions       reportschema.List[action]  `json:"actions"`
	Warnings      reportschema.List[message] `json:"warnings"`
	// residentSlot carries `residents`: what the switch observed and did about
	// the tool's resident processes, [] for a tool without them.
	residentSlot
	// adoption is an applied switch's session adoption receipt, settled and
	// recorded by settleSessionAdoption; nil for a preview.
	adoption *switchAdoption
}

type switchReport struct {
	SchemaVersion int                             `json:"schema_version"`
	OK            bool                            `json:"ok"`
	DryRun        bool                            `json:"dry_run"`
	Profile       *string                         `json:"profile"`
	BackupID      string                          `json:"backup_id,omitempty"`
	Results       reportschema.List[switchResult] `json:"results"`
}

// cmdUse switches now, in global scope (alias: kae u):
//
//	kae use [-s|-i] [-P <profile>]      bare: resolve the profile, apply it
//	                                    idempotently (the folded `apply`)
//	kae use [-s|-i] <profile>           every enabled tool in the profile
//	kae use [-s|-i] <tool> <account>    one tool
//
// With an explicit positional it always applies, even when the recorded state
// already matches; bare use (no positional) resolves the profile and is
// idempotent (the folded `apply`, with --quiet for hooks). use is inherently
// global, so it always acts on the real home; inside a bound directory it
// warns that it is changing global state (pinnedGlobalScope). --shared/-s (the
// default) switches the real home in place; --isolated/-i points every terminal
// at a per-account private home via a kae-owned global mise fragment.
func cmdUse(ctx context.Context, args []string, newApp func(string) *App) int {
	flags, positionals := splitArgs(args, "--profile", "P")
	opts, uf, ok := parseUseFlags(flags)
	if !ok {
		return constants.ExitUsage
	}
	isolatedMode, ok := resolveScope(uf.shared, uf.isolated)
	if !ok {
		return constants.ExitUsage
	}
	if isolatedMode && opts.Force {
		return usageError("--force applies to a shared switch; -i leaves open Claude conversations on the real home")
	}
	if len(positionals) > 2 {
		return usageLine("use [-s|-i] [-P <profile>] | " + toolName + " use [-s|-i] <profile> | " + toolName + " use [-s|-i] <tool> <account>")
	}
	scopeExplicit := false
	uf.fs.Visit(func(f *flag.Flag) {
		if f.Name == "s" || f.Name == "shared" || f.Name == "i" || f.Name == "isolated" {
			scopeExplicit = true
		}
	})
	if uf.auto && (scopeExplicit || len(positionals) != 0) {
		return usageError("--auto accepts only a resolved profile (-P); do not combine it with positional arguments or -s/-i")
	}
	app := newApp(opts.ConfigPath)
	if uf.auto {
		return runUseAuto(ctx, app, opts, uf.profile, uf.quiet)
	}
	if len(positionals) == 0 {
		return runUseBare(ctx, app, opts, isolatedMode, uf.profile, uf.quiet)
	}
	if uf.profile != "" {
		return usageError("-P <profile> selects a profile for bare `kae use`; drop the positional or the flag")
	}
	target, name := "all", positionals[0]
	if len(positionals) == 2 {
		target, name = positionals[0], positionals[1]
	}
	if isolatedMode {
		return runUseIsolated(ctx, app, opts, target, name)
	}
	return runSwitch(ctx, app, opts, target, name)
}

// parseUseFlags parses `kae use`'s flags and carries into opts the two that
// steer the resident reconcile, --no-restart as NoRestart and --auto as the hook
// shape (ResidentHook), and --force.
func parseUseFlags(flags []string) (commonOpts, useFlagValues, bool) {
	var v useFlagValues
	opts, ok := parseCommon("use", flags, true, func(fs *flag.FlagSet) {
		v.fs = fs
		registerUseFlags(fs, &v)
	})
	opts.NoRestart, opts.ResidentHook, opts.Force = v.noRestart, v.auto, v.force
	return opts, v, ok
}

func runSwitch(ctx context.Context, app *App, opts commonOpts, target, name string) int {
	var handoffConn *net.UnixConn
	if opts.Format == formatJSON && !opts.DryRun && target == constants.ToolCodex && name != "" {
		var handoff quotaHandoff
		handoff, handoffConn = readQuotaHandoff()
		if handoffConn != nil {
			defer handoffConn.Close()
			app.quotaHandoff = handoff
			app.nextQuotaHandoff = make(quotaHandoff)
		}
	}
	opts.CheckConversations = true
	defer app.waitForLocks()()
	report, err := buildSwitch(ctx, app, opts, target, name)
	if err != nil {
		return finishSwitch(opts, err)
	}
	// kae use -s is the documented teardown of kae use -i: after switching the
	// real home in place, drop the switched tools from state.synced and
	// regenerate (or delete) the global mise fragment. A no-op when no switched
	// tool is globally isolated, so the plain shared switch is unaffected.
	if !report.DryRun {
		if err := app.teardownSynced(toolNames(report.Results)); err != nil {
			return finish(opts, err)
		}
		if handoffConn != nil {
			writeQuotaHandoff(handoffConn, app.nextQuotaHandoff)
		}
	}
	app.reconcileResidents(ctx, report.Results)
	if opts.Format == formatJSON {
		code := encodeJSON(report)
		printResidentsDone(report.Results)
		return code
	}
	printSwitchReport(report)
	if !report.DryRun && slices.ContainsFunc(report.Results, func(r switchResult) bool { return r.Tool == constants.ToolClaude }) {
		app.claudeLoginMismatchReport().warn()
	}
	return constants.ExitOK
}

func buildSwitch(ctx context.Context, app *App, opts commonOpts, target, name string) (*switchReport, error) {
	if err := app.requireConfig(); err != nil {
		return nil, err
	}
	app.pinnedGlobalScope()
	targets, profileName, err := app.resolveTargets(oneToolForm{verb: hintUse, dropRefused: true}, target, name)
	if err != nil {
		return nil, err
	}
	return buildSwitchResolved(ctx, app, opts, targets, profileName)
}

// buildSwitchResolved is buildSwitch for targets the caller already resolved, so a
// caller that needs them first (bare use) resolves, and warns about a dropped
// tool, once.
func buildSwitchResolved(ctx context.Context, app *App, opts commonOpts, targets []runTarget, profileName string) (*switchReport, error) {
	turns, choice, err := app.checkBeforeSwitch(ctx, opts, targets, profileName == "")
	if err != nil {
		return nil, err
	}
	return buildSwitchTargets(ctx, app, opts, targets, profileName, turns, choice)
}

// checkBeforeSwitch refuses a switch that open conversations or this directory do
// not allow and waits for running Codex turns. It writes nothing.
func (app *App) checkBeforeSwitch(ctx context.Context, opts commonOpts, targets []runTarget, single bool) (turns *codexTurnCheck, choice *claudeAccountChoice, err error) {
	if err := app.refuseInsideLoginCopy(runTargetTools(targets)...); err != nil {
		return nil, nil, err
	}
	// Before the wait for Codex turns, which can take minutes.
	if choice, err = app.checkClaudeAccountChoice(ctx, opts, targets, single); err != nil {
		return nil, nil, err
	}
	if protectedCodexSwitch(opts, targets) {
		holdNativeInterrupt(ctx)
		// A profile with an uncaptured target should fail before waiting on Codex.
		for _, target := range targets {
			_, found, err := account.Load(app.Paths.AccountDir(target.Tool, target.Account))
			if err != nil {
				return nil, nil, err
			}
			if !found {
				return nil, nil, app.errNoSnapshot(target.Tool, target.Account)
			}
		}
		turns, err = app.waitForCodexTurns(ctx, opts.Format != formatJSON)
		if err != nil {
			return nil, nil, err
		}
		reportOperationStage(ctx, codexTurnChecked)
		if turns.waited {
			// Conversations may have opened meanwhile. The wait asks nothing again.
			if choice, err = app.checkClaudeAccountChoice(ctx, opts, targets, false); err != nil {
				return nil, nil, err
			}
		}
	}
	return turns, choice, nil
}

func protectedCodexSwitch(opts commonOpts, targets []runTarget) bool {
	return residentModeOf(opts).stance() == stanceAct && slices.ContainsFunc(targets, func(target runTarget) bool {
		return target.Tool == constants.ToolCodex
	})
}

func buildSwitchTargets(ctx context.Context, app *App, opts commonOpts, targets []runTarget, profileName string, turns *codexTurnCheck, choice *claudeAccountChoice) (_ *switchReport, err error) {
	writing := false // a current login may have been written
	defer func() {
		if writing {
			err = leftAs(err, "")
		}
	}()
	// Coalesce the `security` reads a single switch makes of each tool's
	// account-agnostic keychain service: Detect, the backup, and the switch-away
	// recapture all read it, so without a cache the recapture would multiply the
	// keychain invocations (and auth prompts). Writes below invalidate the
	// entry. Both caches start anew under the locks, and this one again after the
	// final Codex turn check: a daemon can refresh its login meanwhile.
	ctx = keychain.WithReadCache(ctx)
	// Coalesce kae's own secret-store reads too: each target snapshot payload is
	// read for the stale warning (accountFreshness), the transaction preflight,
	// and applySnapshot. secret.Cached + this cache collapse them to one backend
	// hit. Like the keychain cache, it never spans a child run.
	ctx = secret.WithReadCache(ctx)
	// Before anything is locked or written, so a target that cannot be applied fails
	// here; planned again under the locks.
	plans, applied, err := app.planSwitch(ctx, targets)
	if err != nil {
		return nil, err
	}

	report := &switchReport{
		SchemaVersion: constants.SchemaVersion,
		OK:            true,
		DryRun:        opts.DryRun,
		Results:       []switchResult{},
	}
	if profileName != "" {
		report.Profile = &profileName
	}
	// Resolve the secret backend up front so each target snapshot can be checked
	// for staleness. secret.Resolve does no IO, so this is cheap; a backend
	// error is fatal only on the real path — a dry-run still prints the plan.
	be, beErr := app.secretBackend()
	if beErr == nil {
		be = secret.Cached(be)
	}
	// snapFresh[i] is plans[i]'s snapshot freshness warning. It joins the result's
	// warnings only once the snapshot to apply is final (withFreshness): a real switch
	// computes it after the recaptures under the locks, which can rewrite a target's
	// snapshot; a dry-run, which runs neither, computes it here.
	snapFresh := make([]switchFreshness, len(plans))
	active := app.activeAccounts()
	for i, plan := range plans {
		// A reference plan does not apply its snapshot, so the snapshot's freshness
		// says nothing about what goes live.
		if opts.DryRun && beErr == nil && plan.Reference == "" {
			snapFresh[i] = app.switchFreshnessOf(ctx, be, plan.Meta, isActive(active, plan.Meta))
		}
		report.Results = append(report.Results, app.plannedSwitchResult(plan, applied[i], opts, choice))
	}
	if opts.DryRun {
		// A dry-run validates the snapshot whenever the backend is available: it
		// must not report an inapplicable plan as valid. Keep the existing degraded
		// preview when backend resolution itself fails; dry-run is the diagnostic
		// path for seeing that plan without requiring the live secret store. The
		// live login a real switch would replace needs no backend.
		var preflightBackend secret.Backend
		if beErr == nil {
			preflightBackend = be
		}
		if err := app.preflightOtherLogins(ctx, preflightBackend, applied); err != nil {
			return nil, err
		}
		if beErr == nil {
			// Read-only here: what a real switch would find, without its harvest.
			withAccountStore(report.Results, app.checkTargetAccountStores(ctx, be, plans, false))
		}
		withFreshness(report.Results, snapFresh)
	} else if beErr != nil {
		return nil, beErr
	}
	// Steps 1 and 2 of the resident reconcile: probe and notice, before the locks
	// and the first write, against what each plan leaves live. A dry-run, like
	// --no-restart and the hook shape, only checks that the daemon's socket exists
	// and owes no restart; the restarts a real run owes
	// ride in the results and run in the caller, once the transaction has
	// succeeded and the deferred releaseLocks below has run. Done again after a wait
	// for the locks: the process that held them can have changed the live account or
	// restarted the daemon.
	mode := residentModeOf(opts)
	mode.compareCodexUser = turns != nil
	planResidents := func(ctx context.Context) error {
		probeCtx, stop := interruptible(ctx)
		defer stop()
		for i, plan := range plans {
			app.residentsBeforeSwitch(probeCtx, plan.Tool, snapshotCredential(be, plan), &report.Results[i].residentSlot, mode)
		}
		if ctx.Err() == nil && probeCtx.Err() != nil {
			// The reason is the one Native knows for a wait it has canceled.
			return errf(constants.ExitUnsafeRefused, "Canceled the wait for the managed Codex daemon's account. %v.", codexNoRestartRemedy()).
				withReason(constants.CodexTurnWaitCanceled)
		}
		return nil
	}
	if err := planResidents(ctx); err != nil {
		return nil, err
	}
	if opts.DryRun {
		return report, nil
	}

	tools := make([]string, len(plans))
	for i, plan := range plans {
		tools[i] = plan.Tool
	}
	locks, waited, err := app.acquireLocksWaiting(ctx, tools)
	if err != nil {
		return nil, err
	}
	defer releaseLocks(locks)
	// Another process may have changed any of what was read before the locks.
	ctx = secret.WithReadCache(keychain.WithReadCache(ctx))
	if waited {
		// The account that is live too, so the conversations a switch may stop.
		if choice, err = app.checkClaudeAccountChoice(ctx, opts, targets, false); err != nil {
			return nil, err
		}
	}
	if plans, applied, err = app.planSwitch(ctx, targets); err != nil {
		return nil, err
	}
	if waited {
		if err := planResidents(ctx); err != nil {
			return nil, err
		}
		// A tool can have refreshed its login since that read.
		ctx = keychain.WithReadCache(ctx)
	}
	releaseLeases, err := app.adoptClaudeReferences(ctx, plans)
	if err != nil {
		return nil, err
	}
	defer releaseLeases()
	// Under the leases each reference was resolved again and its login's owner checked.
	for i, plan := range plans {
		applied[i] = referenceApplyPlan(plan)
		residents := report.Results[i].residentSlot
		report.Results[i] = app.plannedSwitchResult(plan, applied[i], opts, choice)
		report.Results[i].residentSlot = residents
	}

	// Validate every target before the transaction's first write. In particular,
	// recaptureActiveBeforeSwitch can rewrite the active account's snapshot; when
	// active is also the target, doing that before validating the already-loaded
	// plan would repair account.toml on disk while leaving plan.Meta stale, then
	// fail apply and needlessly rewrite the live keychain during restore.
	//
	// Do not retain these values for apply: a valid active==target recapture may
	// refresh the snapshot, and apply must read that refreshed copy. The cached
	// backend coalesces the ordinary no-recapture case and invalidates on a write.
	if err := app.preflightOtherLogins(ctx, be, applied); err != nil {
		return nil, err
	}

	st, err := app.loadStateBeforeWrites()
	if err != nil {
		return nil, err
	}
	if precondition, ok := ctx.Value(switchPreconditionKey{}).(func() error); ok {
		if err := precondition(); err != nil {
			return nil, err
		}
	}
	if turns != nil {
		// The restart a switch owes was planned against the daemon the wait ended on.
		replan := func(ctx context.Context) {
			for i, plan := range plans {
				if plan.Tool == constants.ToolCodex {
					app.replanResidentDaemon(ctx, plan.Tool, snapshotCredential(be, plan), &report.Results[i].residentSlot, mode)
				}
			}
		}
		if err := app.recheckCodexTurns(ctx, turns, replan); err != nil {
			return nil, err
		}
		// What was read before the check may since have been refreshed by the daemon.
		// The backup and the recapture must keep the login that the switch replaces.
		ctx = keychain.WithReadCache(ctx)
	}
	// Before the backup and the first live write.
	withAccountStore(report.Results, app.checkTargetAccountStores(ctx, be, plans, true))
	meta, err := app.createBackup(ctx, be, applied, st, constants.BackupReasonSwitch)
	if err != nil {
		return nil, err
	}
	report.BackupID = meta.ID

	// Before overwriting the real store, refresh the currently-active
	// account's snapshot from the live store (only when they diverge), so a
	// later switch back applies a live token. Must run before applySnapshot
	// overwrites the live credential. Best-effort; never aborts the switch.
	//
	// A live login that is the switch target's own and later than its snapshot
	// refreshes the target's snapshot instead, and the recapture leaves that tool
	// alone: the login is not the active account's, and kae has just kept it or
	// named the backup that does.
	handled := app.recaptureTargetBeforeSwitch(ctx, be, st, plans, meta.ID)
	app.recaptureActiveBeforeSwitch(ctx, be, st, plans, meta.ID, handled)
	// The warnings are printed here, after the lock and the backup but before the
	// first live-store write, so each describes the snapshot the switch now applies.
	for i, plan := range plans {
		if plan.Reference == "" {
			snapFresh[i] = app.switchFreshnessOf(ctx, be, plan.Meta, true)
		}
	}
	warnBeforeApply(report.Results, withFreshness(report.Results, snapFresh))
	app.recordSharedUsage(ctx, st, switchTargetsOf(plans))
	adoption := app.adoptionBeforeSwitch(ctx, be, plans, mode)
	// The adoption lower bound: before the first credential store write.
	writesBegin := app.Now()

	writing = true
	// Until the result is recorded or the backup is back, a signal must not end kae
	// between a login and its record.
	hold := runner.HoldSignals()
	defer hold.Release()
	ctx = runner.WithSignalHold(ctx, hold)
	appliedTools := map[string]bool{}
	for _, plan := range applied {
		if err := app.applyPlan(ctx, be, plan); err != nil {
			appliedTools[plan.Tool] = true // partially-applied tool needs restore too
			checked, restoreErr := app.restoreBackup(ctx, be, meta, appliedTools, false)
			if restoreErr != nil {
				return nil, doubleFailure(msgf("switch %s", plan.Tool), err, restoreErr, meta.ID)
			}
			return nil, leftRestored(errf(exitOf(err), "switch %s"+restoredFromBackup, plan.Tool, meta.ID, err), checked)
		}
		appliedTools[plan.Tool] = true
	}

	updates := map[string]string{}
	for _, plan := range plans {
		updates[plan.Tool] = plan.Account
	}
	if err := app.saveActiveWith(updates, profileName, adoptionReceipts(adoption, updates, writesBegin)); err != nil {
		// live state changed but the record failed: restore so state.json and
		// reality cannot diverge.
		checked, restoreErr := app.restoreBackup(ctx, be, meta, nil, false)
		if restoreErr != nil {
			return nil, doubleFailure(msgf("recording state"), err, restoreErr, meta.ID)
		}
		return nil, leftRestored(errf(exitOf(err), "recording state"+restoredFromBackup, meta.ID, err), checked)
	}
	for _, plan := range plans {
		if plan.Reference != "" {
			app.noteClaudeReferenceRevision(ctx, plan.Account, plan.Reference, constants.ClaudeRevisionObserverUse)
		}
	}
	hold.Release()
	adoptionAfterApply(report.Results, adoption)
	app.pruneBackups(ctx, be)
	return report, nil
}

// planSwitch plans targets with their captured snapshots: plans as the switch records
// and reports them, a claude plan with its reference, and applied as what each plan
// writes, backs up and needs from its snapshot, a reference plan only its identity
// artifacts.
func (app *App) planSwitch(ctx context.Context, targets []runTarget) (plans, applied []toolPlan, err error) {
	if plans, err = app.loadPlansWithSnapshots(ctx, targets); err != nil {
		return nil, nil, err
	}
	if err := app.planClaudeReferences(ctx, plans); err != nil {
		return nil, nil, err
	}
	applied = make([]toolPlan, len(plans))
	for i, plan := range plans {
		applied[i] = referenceApplyPlan(plan)
	}
	return plans, applied, nil
}

// plannedSwitchResult is the report's row of plan before the switch adds to it.
func (app *App) plannedSwitchResult(plan, applied toolPlan, opts commonOpts, choice *claudeAccountChoice) switchResult {
	res := switchResult{
		Tool: plan.Tool, Account: plan.Account, Driver: plan.Driver,
		Applied: !opts.DryRun, Warnings: plan.Warnings,
	}
	if !plan.KeepIdentity {
		res.Actions = app.actionsOf(applied.Specs)
	}
	if plan.Reference != "" {
		res.Actions = append(res.Actions, app.claudeReferenceAction())
	}
	res.Warnings = append(res.Warnings, app.claudePlaintextSwitchWarnings(plan.Tool, plan.Account)...)
	if plan.Tool == constants.ToolClaude {
		res.AccountChoice = choice
		res.Warnings = append(res.Warnings, choice.warnings()...)
	}
	return res
}

// switchPreconditionKey carries a check a caller of buildSwitch needs to hold
// under the switch's locks, before its backup and first write
// (withSwitchPrecondition).
type switchPreconditionKey struct{}

// switchPreconditionChanged is what a switch precondition returns when what
// its caller checked before the locks no longer holds; the switch writes
// nothing, and the caller says nothing either.
type switchPreconditionChanged struct{}

func (switchPreconditionChanged) Error() string { return "the switch precondition no longer holds" }

var errSwitchPreconditionChanged error = switchPreconditionChanged{}

// withSwitchPrecondition makes buildSwitchTargets run check once it holds the
// tool locks and the reference leases, and stop before the backup with check's
// error: a re-login points the user settings only while they still have no
// entry (pointAbsentClaudeUserSettings).
func withSwitchPrecondition(ctx context.Context, check func() error) context.Context {
	return context.WithValue(ctx, switchPreconditionKey{}, check)
}

// switchTargetsOf maps each planned tool to the account it switches to.
func switchTargetsOf(plans []toolPlan) map[string]string {
	targets := make(map[string]string, len(plans))
	for _, plan := range plans {
		targets[plan.Tool] = plan.Account
	}
	return targets
}

// switchFreshness is a switch target's snapshot freshness warning, and whether it
// says the credential is stale rather than only expiring.
type switchFreshness struct {
	warning message
	stale   bool
}

func (app *App) switchFreshnessOf(ctx context.Context, be secret.Backend, acc account.Account, active bool) switchFreshness {
	w, state, err := app.snapshotFreshnessWarning(ctx, be, acc, active)
	if err != nil {
		return switchFreshness{}
	}
	if w.Empty() && acc.Tool == constants.ToolCodex {
		w = app.codexRunLoginNewer(ctx, be, acc, active)
	}
	return switchFreshness{warning: w, stale: !w.Empty() && state == constants.CredentialStale}
}

// codexRunLoginNewer warns that the account's shared-config runs hold a later login than
// the snapshot, once the snapshot's access token has expired or is due for renewal.
func (app *App) codexRunLoginNewer(ctx context.Context, be secret.Backend, acc account.Account, active bool) message {
	saved, ok := storedPayload(ctx, be, acc, credentialArtifactName(acc.Tool))
	if !ok {
		return message{}
	}
	due := codex.Codex{}.ManagedLoginRefreshStart(saved)
	if due.IsZero() || app.Now().Before(due) || !laterLogin(acc.Tool, app.readCodexSharedRunLogin(ctx, acc.Name), saved) {
		return message{}
	}
	return msgf("the saved login has expired or expires soon, and kae run codex %s has a newer login of its own, so codex may ask you to sign in; %s",
		acc.Name, accountLoginRemedy(acc.Tool, acc.Name, app.loginRoute(acc.Tool, active)))
}

// withFreshness appends each result's freshness warning to its warnings and returns
// the tools whose credential is stale. Only a credential that cannot log in at all
// belongs in warnBeforeApply's roll-up line: it says "these tools need a re-login
// before use", and a credential with days left does not.
func withFreshness(results []switchResult, freshness []switchFreshness) []string {
	staleTools := []string{}
	for i, f := range freshness {
		if f.warning.Empty() {
			continue
		}
		results[i].Warnings = append(results[i].Warnings, f.warning)
		if f.stale {
			staleTools = append(staleTools, results[i].Tool)
		}
	}
	return staleTools
}

// warnBeforeApply emits every switch warning on stderr, before the first
// credential is written.
//
// Where they used to go was the stdout success report, printed only after apply,
// state save and backup prune had all run: a "this snapshot cannot log you in"
// notice arrived after the switch it was about, disappeared through a pipe, sat
// among up to six "Switched ..." lines, and under bare `kae use --quiet` — the
// form the generated mise enter hook runs — was never printed at all. stderr and
// pre-apply fix all four. --quiet suppresses the success report, never a warning.
//
// The exit code stays 0: the switch itself succeeds, and failing here would break
// every enter hook.
func warnBeforeApply(results []switchResult, staleTools []string) {
	for _, res := range results {
		for _, w := range res.Warnings {
			warnf("%s: %s", res.Tool, w)
		}
	}
	// A profile switch fans out over several tools, so close with one roll-up line
	// naming them; a single-tool switch already said it once.
	if len(staleTools) > 1 {
		warnf("%d tools need a re-login before use: %s",
			len(staleTools), l10n.List(staleTools))
	}
}

// toolNames extracts the tool ids from switch results, preserving order. Shared
// by runSwitch and buildUseBare to feed teardownSynced.
func toolNames(results []switchResult) []string {
	tools := make([]string, 0, len(results))
	for _, r := range results {
		tools = append(tools, r.Tool)
	}
	return tools
}

func printSwitchReport(report *switchReport) {
	if report.DryRun {
		if report.Profile != nil {
			reportf("Would switch profile to %s", *report.Profile)
		}
		for _, result := range report.Results {
			fmt.Println()
			reportf("%s -> %s (driver: %s)", result.Tool, result.Account, result.Driver)
			for _, act := range result.Actions {
				if act.Pointer != "" {
					reportf("  patch %s %s", act.Target, act.Pointer)
				} else {
					reportf("  replace %s", act.Target)
				}
			}
			reportf("  preserve all other keys, settings, skills, hooks, history")
			printResultWarnings(result.Warnings)
		}
		return
	}
	// Warnings are not repeated here: warnBeforeApply already put them on stderr,
	// before the apply and independent of --quiet. The dry-run branch above still
	// prints them, since nothing is applied there and no stderr line is emitted.
	for i := range report.Results {
		result := &report.Results[i]
		reportf("Switched %s -> %s", result.Tool, result.Account)
		// A resident reconcile's success, under the line of its tool.
		result.printDone(true)
		switch result.SessionAdoption {
		case constants.SwitchSessionAdoptionUnverified:
			reportf("  New login in open sessions unverified")
			if n := result.OpenSessions; n != nil && *n == 0 {
				reportf("  Claude sessions running before the switch: %d", *n)
			} else if n != nil {
				reportf("  Claude sessions running before the switch: %d; whether they use the new login is not observed", *n)
			}
		case constants.SwitchSessionAdoptionPending:
			reportf("  New login in open sessions waits for each session's next request; check with: kae sessions %s", result.Tool)
		case constants.SwitchSessionAdoptionUnknown:
			reportf("  Could not check the new login in open sessions; check the account each open session uses")
		}
	}
	if report.Profile != nil {
		reportf("Active profile: %s", *report.Profile)
	}
	if report.BackupID != "" {
		reportf("Backup: %s; to undo, run: kae rollback", report.BackupID)
	}
}

// globalIsolateResult is one tool's row of the kae use -i report.
type globalIsolateResult struct {
	Tool    string `json:"tool"`
	Account string `json:"account"`
	Home    string `json:"home"`
}

// globalIsolateReport is the JSON contract of kae use --isolated.
type globalIsolateReport struct {
	SchemaVersion int                                    `json:"schema_version"`
	OK            bool                                   `json:"ok"`
	DryRun        bool                                   `json:"dry_run"`
	Fragment      string                                 `json:"fragment"`
	Results       reportschema.List[globalIsolateResult] `json:"results"`
}

// runUseIsolated performs the global isolated switch (kae use -i): for each
// target it prepares a full per-account private home under
// isolation/global/<tool>/<account>/ (materializing the captured credential),
// records the binding in state.synced, and regenerates the kae-owned global
// mise fragment so every globally activated terminal points the tool there on
// its next prompt. The real ~/.<tool> is never touched. claude and codex only:
// a profile that also maps a tool with no home-isolation env var (agy,
// opencode, cursor, copilot) skips it with a warning and isolates claude/codex;
// a single explicit unsupported tool exits 5. When mise activation is not
// detected it prints the export fallback for the current shell.
//
// Unlike the shared switch it takes no live-store tool locks and writes no backup:
// it mutates no live credential store, only kae's own data dirs and state.json. Its
// exclusive isolation-lifecycle lock serializes those account-keyed paths with
// rename and isolated children without blocking an unrelated shared switch.
func runUseIsolated(ctx context.Context, app *App, opts commonOpts, target, name string) int {
	if err := app.requireConfig(); err != nil {
		return finish(opts, err)
	}
	// Inside a per-directory pin this warns that global state is changing; in a
	// globally-isolated terminal it stays silent (use -i is the global path).
	app.pinnedGlobalScope()
	targets, profileName, err := app.resolveTargets(oneToolForm{verb: hintUse, flags: "-i"}, target, name)
	if err != nil {
		return finish(opts, err)
	}

	if err := app.refuseInsideLoginCopy(runTargetTools(targets)...); err != nil {
		return finish(opts, err)
	}

	supported, err := isolatableTargets(targets, profileName != "",
		msgf("global isolated mode (kae use -i)"), "use -i")
	if err != nil {
		return finish(opts, err)
	}

	report := globalIsolateReport{
		SchemaVersion: constants.SchemaVersion,
		OK:            true,
		DryRun:        opts.DryRun,
		Fragment:      app.Paths.MiseGlobalFragmentFile(),
		Results:       []globalIsolateResult{},
	}

	for _, tgt := range supported {
		report.Results = append(report.Results, globalIsolateResult{
			Tool: tgt.Tool, Account: tgt.Account,
			Home: app.Paths.GlobalIsolatedHomeDir(tgt.Tool, tgt.Account),
		})
	}

	if opts.DryRun {
		if opts.Format == formatJSON {
			return encodeJSON(report)
		}
		for _, r := range report.Results {
			reportf("Would globally isolate %s -> %s", r.Tool, r.Account)
			reportf("  home: %s", r.Home)
		}
		reportf("Would write %s", report.Fragment)
		return constants.ExitOK
	}
	lifecycleLocks, err := app.acquireIsolationLifecycleWriters(runTargetTools(supported))
	if err != nil {
		return finish(opts, err)
	}
	defer releaseLocks(lifecycleLocks)
	managed, release, err := app.claudeGlobalStaysManaged(ctx, supported)
	if err != nil {
		return finish(opts, err)
	}
	defer release()

	st, err := app.mutateSyncedAndFragment(func() error {
		be, err := app.secretBackend()
		if err != nil {
			return err
		}
		for _, r := range report.Results {
			if _, err := app.prepareGlobalIsolatedHome(ctx, be, r.Tool, r.Account, profileName != "", dirCredentialBind); err != nil {
				return l10n.Errorf("materialize credential for %s/%s: %w", r.Tool, r.Account, err)
			}
		}
		return nil
	}, func(st *state.State) bool {
		if st.Synced == nil {
			st.Synced = map[string]string{}
		}
		for _, r := range report.Results {
			st.Synced[r.Tool] = r.Account
		}
		if record, ok := st.ClaudeManagedBindings[constants.ClaudeManagedBindingGlobal]; ok && managed.Account == record.Account {
			setClaudeManagedBinding(st, constants.ClaudeManagedBindingGlobal, managed)
		}
		return true
	})
	if err != nil {
		return finish(opts, err)
	}
	if opts.Format == formatJSON {
		return encodeJSON(report)
	}
	for _, r := range report.Results {
		reportf("Globally isolated %s -> %s (private home; real ~/.%s left unchanged)", r.Tool, r.Account, r.Tool)
	}
	reportf("Wrote %s (regenerated from kae state).", report.Fragment)
	app.reportMiseHandoff(func() string { return app.globalExportFallback(st) })
	return constants.ExitOK
}
