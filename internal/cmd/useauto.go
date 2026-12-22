package cmd

import (
	"context"
	"os"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/state"
)

type preservedSelection struct {
	Tool    string `json:"tool"`
	Account string `json:"account"`
}

func runUseAuto(ctx context.Context, app *App, opts commonOpts, profile string, quiet bool) int {
	// The hook shape only warns about a resident daemon, whatever the caller set,
	// and nothing here runs the reconcile that a restart would need.
	opts.ResidentHook = true
	opts.CheckConversations = true
	if err := app.requireConfig(); err != nil {
		return finish(opts, err)
	}
	name, err := app.resolveBareUseProfile(profile)
	if err != nil {
		return finish(opts, err)
	}
	report, err := buildUseAuto(ctx, app, opts, name)
	if err != nil {
		return finish(opts, err)
	}
	// The hook shape connects to no daemon: the switch recorded the receipts
	// and Codex stays unverified.
	if opts.Format == formatJSON {
		return encodeJSON(report)
	}
	if !quiet {
		if len(report.Preserved) == 0 {
			printBareUseReport(report)
		} else {
			for _, p := range report.Preserved {
				reportf("Preserved global isolated %s -> %s (unchanged)", p.Tool, p.Account)
			}
			if len(report.Results) != 0 {
				printSwitchReport(&switchReport{DryRun: opts.DryRun, BackupID: report.BackupID, Results: report.Results})
			} else {
				reportf("No shared changes")
			}
		}
	}
	return constants.ExitOK
}

func buildUseAuto(ctx context.Context, app *App, opts commonOpts, profile string) (*bareUseReport, error) {
	app.pinnedGlobalScope()
	targets, _, err := app.resolveTargets(oneToolForm{verb: hintUse, dropRefused: true}, "all", profile)
	if err != nil {
		return nil, err
	}
	st, err := app.loadState()
	if err != nil {
		return nil, err
	}
	report := &bareUseReport{DryRun: opts.DryRun, SchemaVersion: constants.SchemaVersion, OK: true, Profile: &profile, Results: []switchResult{}, Preserved: []preservedSelection{}}
	// Preserve the ordinary shared no-op's lock-free behavior. It linearizes at
	// this state observation; no credential or binding is changed afterwards.
	consistent, fragmentErr := app.globalFragmentConsistent(st)
	if len(st.Synced) == 0 && consistent && fragmentErr == nil && recordedMatch(st.Active, targets) {
		return report, nil
	}
	if !opts.DryRun {
		locks, err := app.acquireIsolationLifecycleReaders(runTargetTools(targets))
		if err != nil {
			return nil, err
		}
		defer releaseLocks(locks)
	}
	selected := []runTarget{}
	inspect := func(current *state.State) error {
		st = current
		consistent, err := app.globalFragmentConsistent(st)
		if err != nil || !consistent {
			return errf(constants.ExitUnsafeRefused, "global isolation state and fragment disagree; inspect kae doctor, then explicitly select kae use -i or kae use -s")
		}
		for _, tgt := range targets {
			acct, ok := st.Synced[tgt.Tool]
			if !ok {
				selected = append(selected, tgt)
				continue
			}
			if !config.ValidFileName(acct) || isolationEnvVar(tgt.Tool) == "" {
				return errf(constants.ExitUnsafeRefused, "global isolated selection is invalid; inspect kae doctor and explicitly select an account")
			}
			if meta, found, err := account.Load(app.Paths.AccountDir(tgt.Tool, acct)); err != nil || !found || meta.Tool != tgt.Tool || meta.Name != acct {
				return errf(constants.ExitUnsafeRefused, "global isolated selection for %s is unavailable; inspect kae doctor and explicitly select an account", tgt.Tool)
			}
			dirs := []string{app.Paths.GlobalIsolatedHomeDir(tgt.Tool, acct)}
			if entry, ok := app.credentialEntry(tgt.Tool, acct); ok {
				dirs = append(dirs, entry.dir)
			}
			for _, dir := range dirs {
				info, err := os.Stat(dir)
				if err != nil || !info.IsDir() {
					return errf(constants.ExitUnsafeRefused, "global isolated store for %s is unavailable; inspect kae doctor and explicitly select an account", tgt.Tool)
				}
			}
			report.Preserved = append(report.Preserved, preservedSelection{Tool: tgt.Tool, Account: acct})
		}
		return nil
	}
	if opts.DryRun {
		err = inspect(st)
	} else {
		err = app.inspectState(inspect)
	}
	if err != nil {
		return nil, err
	}
	if recordedMatch(st.Active, selected) {
		return report, nil
	}
	if err := app.refuseInsideLoginCopy(runTargetTools(selected)...); err != nil {
		return nil, err
	}
	appliedProfile := profile
	if len(report.Preserved) != 0 {
		appliedProfile = ""
	}
	// The hook shape only reports.
	choice, err := app.checkClaudeAccountChoice(ctx, opts, selected, false)
	if err != nil {
		return nil, err
	}
	sw, err := buildSwitchTargets(withClaudeOwnerUnchecked(ctx), app, opts, selected, appliedProfile, nil, choice)
	if err != nil {
		return nil, err
	}
	report.Changed = true
	report.BackupID, report.Results = sw.BackupID, sw.Results
	return report, nil
}
