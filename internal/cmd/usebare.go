package cmd

import (
	"context"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
)

// bareUseReport is the JSON contract of bare `kae use` (the folded `apply`):
// the switch report plus a changed marker so hooks can tell a no-op from an
// applied switch.
type bareUseReport struct {
	DryRun        bool                                  `json:"-"`
	SchemaVersion int                                   `json:"schema_version"`
	OK            bool                                  `json:"ok"`
	Changed       bool                                  `json:"changed"`
	Profile       *string                               `json:"profile"`
	BackupID      string                                `json:"backup_id,omitempty"`
	Results       reportschema.List[switchResult]       `json:"results"`
	Preserved     reportschema.List[preservedSelection] `json:"preserved"`
}

// CmdApply is a removed-command pointer: `apply` folded into bare `kae use` in
// v0.8.0. Exit 64 names the replacement for one release.
func CmdApply(_ context.Context, _ []string) int {
	return usageError("kae %s was removed in %s; run: kae use [--quiet] (bare use resolves the profile)", "apply", "v0.8.0")
}

// runUseBare is bare `kae use`: resolve the profile (--profile/-P, then
// $KAE_PROFILE, then default_profile) and apply it. Shared (the default) is
// idempotent — a no-op (exit 0, no lock, no backup) when state.json `active`
// already matches — so it is safe as a mise enter hook. Isolated regenerates
// the global mise fragment for the resolved profile.
func runUseBare(ctx context.Context, app *App, opts commonOpts, isolated bool, profileName string, quiet bool) int {
	profileName, err := app.resolveBareUseProfile(profileName)
	if isolated {
		if err != nil {
			return finish(opts, err)
		}
		return runUseIsolated(ctx, app, opts, "all", profileName)
	}
	if err != nil {
		return finishSwitch(opts, err)
	}
	opts.CheckConversations = true
	defer app.waitForLocks()()
	report, err := buildUseBare(ctx, app, opts, profileName)
	if err != nil {
		return finishSwitch(opts, err)
	}
	// After teardownSynced (in buildUseBare) and the switch's lock release.
	app.reconcileResidents(ctx, report.Results)
	// --quiet suppresses the human success report (for enter hooks); the JSON
	// report still emits so a script can read `changed`.
	if opts.Format == formatJSON {
		code := encodeJSON(report)
		printResidentsDone(report.Results)
		return code
	}
	if quiet {
		// No result line to put a reconcile's success under, but --quiet keeps it.
		printResidentsDone(report.Results)
		return constants.ExitOK
	}
	printBareUseReport(report)
	return constants.ExitOK
}

func buildUseBare(ctx context.Context, app *App, opts commonOpts, profileName string) (*bareUseReport, error) {
	app.pinnedGlobalScope()
	targets, _, err := app.resolveTargets(oneToolForm{verb: hintUse, dropRefused: true}, "all", profileName)
	if err != nil {
		return nil, err
	}
	st, err := app.loadState()
	if err != nil {
		return nil, err
	}
	report := &bareUseReport{
		SchemaVersion: constants.SchemaVersion,
		DryRun:        opts.DryRun,
		OK:            true,
		Profile:       &profileName,
		Results:       []switchResult{},
		Preserved:     []preservedSelection{},
	}
	isolatedTarget := false
	for _, tgt := range targets {
		if _, ok := st.Synced[tgt.Tool]; ok {
			isolatedTarget = true
		}
	}
	if recordedMatch(st.Active, targets) && !isolatedTarget {
		return report, nil
	}
	sw, err := buildSwitchResolved(ctx, app, opts, targets, profileName)
	if err != nil {
		return nil, err
	}
	// Bare use is the documented teardown of kae use -i: after
	// switching the real home in place, drop the switched tools from
	// state.synced and regenerate/delete the global fragment, mirroring
	// runSwitch. A no-op when no switched tool is globally isolated.
	if !opts.DryRun {
		if err := app.teardownSynced(toolNames(sw.Results)); err != nil {
			return nil, leftAs(err, "") // the switch itself is done
		}
	}
	report.Changed = true
	report.Profile = sw.Profile
	report.BackupID = sw.BackupID
	report.Results = sw.Results
	return report, nil
}

// resolveBareUseProfile resolves the profile for bare `kae use`: explicit
// --profile/-P, then $KAE_PROFILE, then config default_profile. It needs a readable
// config.
func (app *App) resolveBareUseProfile(explicit string) (string, error) {
	if err := app.requireConfig(); err != nil {
		return "", err
	}
	if explicit != "" {
		return explicit, nil
	}
	if env := app.Env.Getenv(constants.EnvKaeProfile); env != "" {
		return env, nil
	}
	if app.Config.DefaultProfile != "" {
		return app.Config.DefaultProfile, nil
	}
	return "", errf(constants.ExitUsage,
		"no profile given: pass -P <name>, set %s, or set default_profile in config",
		constants.EnvKaeProfile)
}

// recordedMatch reports whether kae's recorded active accounts already cover
// every target (kae's belief, not upstream truth — docs/DATA-MODEL.md).
func recordedMatch(active map[string]string, targets []runTarget) bool {
	for _, tgt := range targets {
		if active[tgt.Tool] != tgt.Account {
			return false
		}
	}
	return true
}

func printBareUseReport(report *bareUseReport) {
	if !report.Changed {
		reportf("Profile %s already active in kae's recorded state (no changes); to apply it anyway, run: kae use %s", *report.Profile, *report.Profile)
		return
	}
	printSwitchReport(&switchReport{
		DryRun:   report.DryRun,
		Profile:  report.Profile,
		BackupID: report.BackupID,
		Results:  report.Results,
	})
}
