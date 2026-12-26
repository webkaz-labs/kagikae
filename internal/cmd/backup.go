package cmd

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/webkaz-labs/kagikae/internal/backup"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/secret"
	"github.com/webkaz-labs/kagikae/internal/state"
)

type backupItem struct {
	ID        string                    `json:"id"`
	CreatedAt string                    `json:"created_at"`
	Reason    string                    `json:"reason"`
	Tools     reportschema.List[string] `json:"tools"`
}

type backupListReport struct {
	listDiagnostics
	SchemaVersion int                           `json:"schema_version"`
	Backups       reportschema.List[backupItem] `json:"backups"`
}

const backupListSynopsis = "backup list [--json]"

func cmdBackup(ctx context.Context, args []string, newApp func(string) *App) int {
	if len(args) == 0 || args[0] != "list" {
		return usageLine(backupListSynopsis)
	}
	flags, positionals := splitArgs(args[1:])
	opts, ok := parseCommon("backup list", flags, false, nil)
	if !ok {
		return constants.ExitUsage
	}
	if len(positionals) != 0 {
		return usageLine(backupListSynopsis)
	}
	app := newApp(opts.ConfigPath)
	return runBackupList(ctx, app, opts)
}

func runBackupList(_ context.Context, app *App, opts commonOpts) int {
	metas, issues := backup.Inspect(app.Paths.BackupsDir())
	report := backupListReport{listDiagnostics: newListDiagnostics(app), SchemaVersion: constants.SchemaVersion, Backups: []backupItem{}}
	for _, issue := range issues {
		report.add(issue.Entry, issue.Code)
	}
	for _, meta := range metas {
		tools := meta.Tools
		if tools == nil {
			tools = []string{}
		}
		report.Backups = append(report.Backups, backupItem{
			ID:        meta.ID,
			CreatedAt: meta.CreatedAt.UTC().Format(time.RFC3339),
			Reason:    meta.Reason,
			Tools:     tools,
		})
	}
	if opts.Format == formatJSON {
		if code := encodeJSON(report); code != constants.ExitOK {
			return code
		}
		return report.exitCode()
	}
	report.print()
	if len(report.Backups) == 0 && report.Complete {
		reportf("no backups yet (backups are created automatically before each switch)")
		return report.exitCode()
	}
	rows := [][]string{}
	for _, item := range report.Backups {
		rows = append(rows, []string{item.ID, item.CreatedAt, item.Reason, fmt.Sprint(item.Tools)})
	}
	printTable([]string{l10n.Sprintf("ID"), l10n.Sprintf("Created"), l10n.Sprintf("Reason"), l10n.Sprintf("Tools")}, rows, colorEnabled(opts.NoColor))
	return report.exitCode()
}

type restoredItem struct {
	Tool      string `json:"tool"`
	Artifacts int    `json:"artifacts"`
	residentSlot
}

type rollbackReport struct {
	SchemaVersion int                             `json:"schema_version"`
	OK            bool                            `json:"ok"`
	DryRun        bool                            `json:"dry_run"`
	BackupID      string                          `json:"backup_id"`
	Restored      reportschema.List[restoredItem] `json:"restored"`
}

func cmdRollback(ctx context.Context, args []string, newApp func(string) *App) int {
	flags, positionals := splitArgs(args, "--to")
	opts, toID, ok := parseRollbackFlags(flags)
	if !ok {
		return constants.ExitUsage
	}
	if len(positionals) != 0 {
		return usageLine("rollback [--to <backup-id>] [--dry-run] [--json]")
	}
	app := newApp(opts.ConfigPath)
	return runRollback(ctx, app, opts, toID)
}

// parseRollbackFlags parses `kae rollback`'s flags, carrying --no-restart in opts.
func parseRollbackFlags(flags []string) (opts commonOpts, toID string, ok bool) {
	var noRestart bool
	opts, ok = parseCommon("rollback", flags, true, func(fs *flag.FlagSet) {
		registerRollbackFlags(fs, &toID, &noRestart)
	})
	opts.NoRestart = noRestart
	return opts, toID, ok
}

func runRollback(ctx context.Context, app *App, opts commonOpts, toID string) int {
	defer app.waitForLocks()()
	report, err := buildRollback(ctx, app, opts, toID)
	if err != nil {
		return finish(opts, err)
	}
	// After buildRollback has returned, so its deferred releaseLocks has run, and
	// never after a failed restore, which returns above.
	for i := range report.Restored {
		app.reconcileSlot(ctx, &report.Restored[i].residentSlot, nil)
	}
	if opts.Format == formatJSON {
		code := encodeJSON(report)
		for i := range report.Restored {
			report.Restored[i].printDone(false)
		}
		return code
	}
	printRollback(report)
	return constants.ExitOK
}

func printRollback(report *rollbackReport) {
	if report.DryRun {
		reportf("Would roll back to backup %s", report.BackupID)
	} else {
		reportf("Rolled back to backup %s", report.BackupID)
	}
	for i := range report.Restored {
		item := &report.Restored[i]
		reportf("  %s: %d artifact(s)", item.Tool, item.Artifacts)
		// A resident reconcile's success, under the line of its tool.
		item.printDone(true)
	}
}

func buildRollback(ctx context.Context, app *App, opts commonOpts, toID string) (*rollbackReport, error) {
	if err := app.requireConfig(); err != nil {
		return nil, err
	}
	// Rollback restores global live state. Recorded artifacts carry absolute
	// targets, but the pre-rollback backup and the unrecorded-identity cleanup
	// resolve today's adapter specs through app.Env — inside a pinned shell those
	// would follow CLAUDE_CONFIG_DIR into the isolation tree and touch the wrong
	// copy. Hide the kae-managed isolation env first, as use/add already do.
	// applyGlobalScope, not pinnedGlobalScope: rollback keeps its output unchanged.
	app.applyGlobalScope()
	target, err := app.rollbackTarget(toID)
	if err != nil {
		return nil, err
	}
	meta, err := app.backupWithoutRefused(target)
	if err != nil {
		return nil, err
	}

	counts := map[string]int{}
	for _, rec := range meta.Artifacts {
		counts[rec.Tool]++
	}
	report := &rollbackReport{
		SchemaVersion: constants.SchemaVersion,
		OK:            true,
		DryRun:        opts.DryRun,
		BackupID:      meta.ID,
		Restored:      []restoredItem{},
	}
	for _, tool := range constants.Tools {
		if n, ok := counts[tool]; ok {
			report.Restored = append(report.Restored, restoredItem{Tool: tool, Artifacts: n})
		}
	}

	// The resident probe, the superseded-credential warning and the restore each read
	// the backup's payloads from kae's own secret store. A backup's payloads do not
	// change, so one read serves all three, and the pre-rollback backup's writes
	// invalidate what they touch — the same idiom as the switch.
	ctx = secret.WithReadCache(ctx)

	// A backend error is fatal only on the real path; a dry-run still prints its plan,
	// and its resident reconcile then reads the backup's credential as unreadable,
	// which counts as a change of codex's account.
	be, beErr := app.secretBackend()
	if beErr != nil {
		if !opts.DryRun {
			return nil, beErr
		}
	} else {
		be = secret.Cached(be)
	}
	// Steps 1 and 2 of the resident reconcile (docs/CLI.md § kae use Semantics): probe
	// and notice before the locks and the first write, against the credential this
	// backup puts back. The restart a real run owes rides in the report and runs in
	// runRollback, once the deferred releaseLocks below has run. Done again after a wait
	// for the locks, as in a switch.
	mode := residentModeOf(opts)
	mode.op = residentOpRollback
	planResidents := func(ctx context.Context) {
		for i := range report.Restored {
			app.residentsBeforeSwitch(ctx, report.Restored[i].Tool, backupCredential(be, meta, report.Restored[i].Tool),
				&report.Restored[i].residentSlot, mode)
		}
	}
	planResidents(ctx)
	if opts.DryRun {
		return report, nil
	}

	locks, waited, err := app.acquireLocksWaiting(ctx, meta.Tools)
	if err != nil {
		return nil, err
	}
	defer releaseLocks(locks)
	if waited {
		// The process that held the lock may have made a newer backup, which a bare
		// rollback would undo, or pruned this one.
		now, err := app.rollbackTarget(toID)
		if err != nil {
			return nil, err
		}
		if now.ID != target.ID {
			return nil, errf(constants.ExitLockBusy, "another kae process made backup %s while this rollback waited, so nothing was rolled back; to undo that newer change, run: kae rollback; to go back to the earlier state, run: kae rollback --to %s", now.ID, target.ID)
		}
	}

	if waited {
		planResidents(ctx)
	}

	// The pre-rollback backup and the superseded-credential warning read the same live
	// credential and identity, which on darwin is a `security` subprocess each. The cache
	// opens only under the locks and after the probes, so that the backup reads the login
	// that is live now. No child process runs during a rollback, so the cache cannot observe a
	// store something else moved, and the restore's own writes invalidate the entries
	// they touch — the same idiom as the switch (docs/ARCHITECTURE.md § Caching).
	ctx = keychain.WithReadCache(ctx)

	st, err := app.loadStateBeforeWrites()
	if err != nil {
		return nil, err
	}
	// Resolve today's specs once: the pre-rollback backup needs them to cover an
	// artifact this backup predates, and the identity cleanup below needs them to
	// know which artifact that is. One resolution means one warning per tool.
	current, unresolved := app.currentSpecs(ctx, meta)
	for _, u := range unresolved {
		warnf("could not resolve current %s artifacts (%v); the pre-rollback backup "+
			"covers only what this backup recorded, and a stale %s identity cache is left "+
			"unchanged — fix that, then %s", u.Tool, u.Err, u.Tool, app.reapplyHint(meta, u.Tool))
	}
	// rollback is itself a live mutation: back up the current state first so
	// it stays reversible.
	prePlans := plansFromBackupMeta(meta, current)
	preMeta, err := app.createBackup(ctx, be, prePlans, st, constants.BackupReasonRollback)
	if err != nil {
		return nil, err
	}

	// Said before the write, and never fatal: going back is what the user asked for,
	// and what kae can add is that the credential it is about to put back may already
	// be dead — claude's refresh token rotates single-use, so anything that refreshed
	// that account after this backup was taken left the recorded copy unable to
	// refresh. Placed after preMeta because one of the two remedies is preMeta itself.
	app.warnRestoringSupersededCredential(ctx, be, meta, preMeta.ID, current)

	// rollbackTo is one transaction (see its doc comment), so state.json below is
	// updated only after it returns success. The recovery path restores preMeta
	// with current=nil: it is a backup created moments ago from today's specs, so
	// nothing in it may degrade to absent — a lost payload there must fail loudly
	// rather than look restored.
	//
	// As in a switch, no signal ends kae from here until the result is recorded or the
	// backup is back.
	hold := runner.HoldSignals()
	defer hold.Release()
	ctx = runner.WithSignalHold(ctx, hold)
	if err := app.rollbackTo(ctx, be, meta, current); err != nil {
		if restoreErr := app.applyBackup(ctx, be, preMeta, nil, false); restoreErr != nil {
			return nil, errf(exitOf(err),
				"rollback failed (%v) and restore also failed (%v); inspect backups %s and %s",
				err, restoreErr, meta.ID, preMeta.ID)
		}
		return nil, errf(exitOf(err), "rollback"+restoredFromBackup, preMeta.ID, err)
	}
	// Decided once, for both the warning and the write, so the two cannot answer
	// differently about the same tool — and so `restorableActiveAccount`'s
	// `account.Load` is paid once per tool instead of twice.
	//
	// The recorded name is only written back when its snapshot still resolves.
	// `active_before` keeps the name it had at capture time, so rolling back across
	// an `account rm`/`rename` used to record an account that no longer exists —
	// state naming a snapshot nothing can load (doctor's active_orphan) and the next
	// `kae use <tool>` failing for want of that snapshot. Dropping the entry is the
	// established way to say "no active account for this tool", the same thing an
	// unrecorded tool here and `kae account rm` do. An *empty* recorded value lands in
	// the same branch, where the old code wrote `st.Active[tool] = ""`: a change in
	// representation only, and a better one — every consumer treats a blank entry as
	// no selection, while the deleted key stops `kae status --json` and
	// `kae profile save` from carrying an empty account name.
	restorable := make(map[string]string, len(meta.Tools))
	for _, tool := range meta.Tools {
		if acct, ok := app.restorableActiveAccount(meta, tool); ok {
			restorable[tool] = acct
		}
	}
	// Warned before the write it qualifies, and never fatal: the credentials are
	// already rolled back, and what cannot be restored is a label. Nothing is said
	// about a tool the backup recorded no account for — there is no pointer that
	// failed to come back.
	for _, tool := range meta.Tools {
		recorded := meta.ActiveBefore[tool]
		if recorded == "" || restorable[tool] != "" {
			continue
		}
		warnf("backup %s recorded %s/%s as the active account and that snapshot is no longer "+
			"captured, so kae is leaving %s with no active account rather than naming one that no longer exists; %s",
			meta.ID, tool, recorded, tool, app.reapplyHint(meta, tool))
	}
	if _, err := app.mutateState(func(st *state.State) {
		for _, tool := range meta.Tools {
			if before := restorable[tool]; before != "" {
				st.Active[tool] = before
			} else {
				delete(st.Active, tool)
			}
			if tool == constants.ToolClaude {
				app.recordClaudeSharedSelection(st, st.Active[tool])
			}
		}
		st.ActiveProfile = app.Config.MatchProfile(st.Active)
	}); err != nil {
		return nil, errf(exitOf(err),
			"live state was rolled back but recording it failed (%v); to verify, run: kae status; to undo, run: kae rollback --to %s",
			err, preMeta.ID)
	}
	hold.Release()
	app.pruneBackups(ctx, be)
	return report, nil
}

// rollbackTarget is the backup toID names, or the one a bare rollback undoes.
func (app *App) rollbackTarget(toID string) (backup.Meta, error) {
	if toID == "" {
		latest, found, err := latestRestorable(app.Paths.BackupsDir())
		if err != nil {
			return backup.Meta{}, err
		}
		if !found {
			return backup.Meta{}, errf(constants.ExitNotFound,
				"no backup kae can roll back to (a %s backup is a preserved copy, not an undo target); "+
					"run: kae backup list, then kae rollback --to <id>", constants.BackupReasonRunUnattributable)
		}
		return latest, nil
	}
	loaded, err := backup.Get(app.Paths.BackupsDir(), toID)
	if os.IsNotExist(err) {
		return backup.Meta{}, errf(constants.ExitNotFound, "backup %q not found; run: kae backup list", toID)
	}
	return loaded, err
}

// latestRestorable is the newest backup a bare `kae rollback` may target: the newest one
// that records a state kae was **about to change**. Four reasons do; one does not.
//
// A `run-unattributable` backup records the post-child state `kae run -s` *declined to
// adopt*, or a login `kae add --restore` could not save (keepUnsavedLogin), kept only so that a refusal is not a deletion — a preserved artifact rather
// than an undo target. It is also the newest backup in existence at exactly the moment a
// user is most likely to type `kae rollback` meaning "undo that run", and targeting it
// installs a login kae explicitly refused to name into the real home while `state.json`
// names another account: the state `identity_drift` exists to report, reached through the
// command meant to reverse things. `--to <id>` still gets there, which is what the
// refusal's own message tells the user to type.
//
// Filtering here rather than inside backup.Latest keeps that package free of kae's reason
// vocabulary, and `kae backup list` deliberately still shows every backup.
func latestRestorable(dir string) (backup.Meta, bool, error) {
	metas, err := backup.List(dir)
	if err != nil {
		return backup.Meta{}, false, err
	}
	for _, meta := range metas { // List is newest-first
		if isUndoTarget(meta) {
			return meta, true, nil
		}
	}
	return backup.Meta{}, false, nil
}

// isUndoTarget reports whether a backup records a state kae was **about to change**, as
// opposed to one it declined to adopt. Two rules follow from it and they are coupled, so
// they read it from here rather than each spelling the reason out: a bare `kae rollback`
// targets only an undo target (latestRestorable), and `backup_keep` counts only undo
// targets (pruneBackups). Written twice, a sixth reason added to one site reintroduces
// whichever of those two the other site owns — the drift AGENTS.md describes for
// `supersedes`, one predicate over.
func isUndoTarget(meta backup.Meta) bool {
	return meta.Reason != constants.BackupReasonRunUnattributable
}
