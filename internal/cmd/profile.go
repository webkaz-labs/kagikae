package cmd

import (
	"context"
	"flag"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
)

// cmdProfile manages [profiles] entries without hand-editing TOML:
//
//	kae profile list                        list the profiles and the default
//	kae profile save <name>                 snapshot the active accounts
//	kae profile set <name> <tool> <account> set one tool mapping
//	kae profile unset <name> <tool>         drop one tool mapping
//	kae profile rm <name> [--force]         delete the whole profile
//	kae profile default [<name>|--clear]    show or set default_profile
func cmdProfile(ctx context.Context, args []string, newApp func(string) *App) int {
	if asksForUsage(args) {
		return usageLine("profile list|save|set|unset|rm|default ...")
	}
	switch args[0] {
	case "list", "ls":
		return cmdProfileList(ctx, args[1:], newApp)
	case "save":
		return cmdProfileSave(ctx, args[1:], newApp)
	case "set":
		return cmdProfileSet(ctx, args[1:], newApp)
	case "unset":
		return cmdProfileUnset(ctx, args[1:], newApp)
	case "rm", "remove":
		return cmdProfileRm(ctx, args[1:], newApp)
	case "default":
		return cmdProfileDefault(ctx, args[1:], newApp)
	case "add", "new", "create":
		return noSubcommand("profile", args[0], "list, save, set, unset, rm, default",
			msgf("to define a profile, run: kae profile set <name> <tool> <account> (or kae profile save <name> for the active accounts)"))
	default:
		return usageError("unknown profile subcommand %q (list, save, set, unset, rm, default)", args[0])
	}
}

type profileReport struct {
	SchemaVersion  int               `json:"schema_version"`
	OK             bool              `json:"ok"`
	DryRun         bool              `json:"dry_run"`
	Action         string            `json:"action"`
	Profile        string            `json:"profile,omitempty"`
	Accounts       map[string]string `json:"accounts,omitempty"`
	DefaultProfile string            `json:"default_profile,omitempty"`
	// ClearedDefault: this edit empties default_profile (rm --force of the
	// default, or unset of the default's last mapping).
	ClearedDefault bool `json:"cleared_default,omitempty"`
	// BoundDirectories are the bound directories whose fragment records this
	// profile, with the mode each was bound in. No edit here rewrites them
	// (docs/CLI.md § kae profile Semantics).
	BoundDirectories []profileBoundDirectory `json:"bound_directories,omitempty"`
	// BoundDirectoriesIncomplete: a breadcrumb or fragment could not be read,
	// so BoundDirectories may miss a directory.
	BoundDirectoriesIncomplete bool `json:"bound_directories_incomplete,omitempty"`
	// RemovedProfile: the edit deletes the profile (rm, or unset of its last
	// mapping), so the bound directories stay bound to a missing profile.
	RemovedProfile bool `json:"removed_profile,omitempty"`
	// RemovedCompanions are the companion bindings deleted with the profile.
	RemovedCompanions []string `json:"removed_companions,omitempty"`
}

// profileBoundDirectory is one bound directory that records the profile.
type profileBoundDirectory struct {
	Directory string            `json:"directory"`
	Mode      constants.PinMode `json:"mode,omitempty"`
}

// pinAgain is the kae pin that re-binds dir's directory to profile in the mode
// it was bound in; the plain command would bind it shared.
func (dir profileBoundDirectory) pinAgain(profile string) string {
	return strings.Join(slices.DeleteFunc([]string{"kae pin", pinModeFlag(string(dir.Mode)), profile},
		func(s string) bool { return s == "" }), " ")
}

// removedCompanions are profile's companion ids in name order.
func removedCompanions(profile config.Profile) []string {
	return slices.Sorted(maps.Keys(profile.Companions))
}

// recordBindings fills the report's bound directories for profile name. It
// reads the breadcrumbs and the fragments they name, takes no lock and writes
// nothing; an unreadable record marks the list incomplete instead of failing.
func (app *App) recordBindings(report *profileReport, name string) {
	index := app.boundDirectoryIndex()
	report.BoundDirectoriesIncomplete = index.err != nil || !index.complete
	for _, pin := range index.directories {
		info, exists, err := pin.readFragment()
		if err != nil {
			report.BoundDirectoriesIncomplete = true
			continue
		}
		if exists && info.Profile == name {
			report.BoundDirectories = append(report.BoundDirectories,
				profileBoundDirectory{Directory: pin.Dir, Mode: reportedPinMode(info.Mode)})
		}
	}
	slices.SortFunc(report.BoundDirectories, func(a, b profileBoundDirectory) int { return strings.Compare(a.Directory, b.Directory) })
}

// printProfileBindings follows a save, set, unset or rm report line with the
// bound directories the edit leaves as they are. After a real removal the
// stderr warnings of warnRemovedProfileBindings name them instead.
func printProfileBindings(r *profileReport) {
	for _, dir := range r.BoundDirectories {
		switch {
		case !r.RemovedProfile:
			reportf("  %s keeps the accounts it was bound with until you run there: %s", dir.Directory, dir.pinAgain(r.Profile))
		case r.DryRun:
			reportf("  %s would stay bound to the removed profile; to re-bind it, run there: %s", dir.Directory, dir.pinAgain("<profile>"))
		}
	}
	if len(r.RemovedCompanions) > 0 {
		if r.DryRun {
			reportf("  its companion settings would be removed too: %s", strings.Join(r.RemovedCompanions, ", "))
		} else {
			reportf("  its companion settings were removed too: %s", strings.Join(r.RemovedCompanions, ", "))
		}
	}
	if r.BoundDirectoriesIncomplete {
		reportf("  some bound directories could not be read, so this list may be incomplete")
	}
	if r.ClearedDefault {
		if r.DryRun {
			reportf("  default_profile would be cleared")
		} else {
			reportf("  default_profile cleared")
		}
	}
}

// profileListReport is kae profile list --json: every profile by name, with its
// accounts, and the configured default.
type profileListReport struct {
	SchemaVersion  int                                `json:"schema_version"`
	DefaultProfile string                             `json:"default_profile,omitempty"`
	Profiles       reportschema.List[profileListItem] `json:"profiles"`
}

type profileListItem struct {
	Name     string                           `json:"name"`
	Label    string                           `json:"label,omitempty"`
	Accounts reportschema.Map[string, string] `json:"accounts"`
	Default  bool                             `json:"default"`
}

func cmdProfileList(_ context.Context, args []string, newApp func(string) *App) int {
	flags, positionals := splitArgs(args)
	opts, ok := parseCommon("profile list", flags, false, nil)
	if !ok {
		return constants.ExitUsage
	}
	if len(positionals) != 0 {
		return usageLine("profile list")
	}
	app := newApp(opts.ConfigPath)
	if err := app.requireConfig(); err != nil {
		return finish(opts, err)
	}
	report := buildProfileList(app.Config)
	if opts.Format == formatJSON {
		return encodeJSON(report)
	}
	if len(report.Profiles) == 0 {
		reportf("no profiles; run: kae profile set <name> <tool> <account>")
		return constants.ExitOK
	}
	rows := make([][]string, 0, len(report.Profiles))
	for _, item := range report.Profiles {
		name := item.Name
		if item.Default {
			name = l10n.Sprintf("%s (default)", name)
		}
		parts := make([]string, 0, len(item.Accounts))
		for _, tool := range sortedKeys(item.Accounts) {
			parts = append(parts, tool+"="+item.Accounts[tool])
		}
		rows = append(rows, []string{name, strings.Join(parts, ", ")})
	}
	printTable([]string{l10n.Sprintf("Profile"), l10n.Sprintf("Accounts")}, rows, colorEnabled(opts.NoColor))
	return constants.ExitOK
}

func buildProfileList(cfg *config.Config) profileListReport {
	report := profileListReport{SchemaVersion: constants.SchemaVersion, Profiles: []profileListItem{}}
	if cfg == nil {
		return report
	}
	report.DefaultProfile = cfg.DefaultProfile
	for _, name := range sortedKeys(cfg.Profiles) {
		profile := cfg.Profiles[name]
		report.Profiles = append(report.Profiles, profileListItem{
			Name: name, Label: profile.Label, Accounts: maps.Clone(profile.Accounts), Default: name == cfg.DefaultProfile,
		})
	}
	return report
}

func finishProfile(opts commonOpts, report *profileReport, err error, printer func(*profileReport)) int {
	if err != nil {
		return finish(opts, err)
	}
	if opts.Format == formatJSON {
		return encodeJSON(report)
	}
	printer(report)
	return constants.ExitOK
}

func cmdProfileSave(ctx context.Context, args []string, newApp func(string) *App) int {
	flags, positionals := splitArgs(args)
	opts, ok := parseCommon("profile save", flags, true, nil)
	if !ok {
		return constants.ExitUsage
	}
	if len(positionals) != 1 {
		return usageLine("profile save <name>")
	}
	app := newApp(opts.ConfigPath)
	report, err := buildProfileSave(ctx, app, opts, positionals[0])
	return finishProfile(opts, report, err, printProfileSave)
}

func buildProfileSave(_ context.Context, app *App, opts commonOpts, name string) (*profileReport, error) {
	if !config.ValidName(name) {
		return nil, errf(constants.ExitUsage, "invalid profile name %q", name)
	}
	if err := app.requireConfigFile(); err != nil {
		return nil, err
	}
	st, err := app.loadState()
	if err != nil {
		return nil, err
	}
	accounts := map[string]string{}
	for tool, acc := range st.Active {
		accounts[tool] = acc
	}
	if len(accounts) == 0 {
		return nil, errf(constants.ExitNotFound, "no active accounts to save; switch first (kae use <tool> <account>), then rerun: kae profile save <name>")
	}
	report := &profileReport{
		SchemaVersion: constants.SchemaVersion, OK: true, DryRun: opts.DryRun,
		Action: "save", Profile: name, Accounts: accounts,
	}
	app.recordBindings(report, name)
	if opts.DryRun {
		return report, nil
	}
	cfgLock, err := app.acquireConfigLock()
	if err != nil {
		return nil, err
	}
	defer cfgLock.Release()
	if err := app.editConfig(func(e *config.Editor) {
		e.ClearProfileAccounts(name)
		for tool, acc := range accounts {
			e.SetProfileAccount(name, tool, acc)
		}
	}); err != nil {
		return nil, err
	}
	return report, nil
}

func printProfileSave(r *profileReport) {
	if r.DryRun {
		reportf("Would save profile %s from the active accounts:", r.Profile)
	} else {
		reportf("Saved profile %s from the active accounts:", r.Profile)
	}
	tools := make([]string, 0, len(r.Accounts))
	for tool := range r.Accounts {
		tools = append(tools, tool)
	}
	sort.Strings(tools)
	for _, tool := range tools {
		fmt.Printf("  %s = %s\n", tool, r.Accounts[tool])
	}
	printProfileBindings(r)
}

func cmdProfileSet(ctx context.Context, args []string, newApp func(string) *App) int {
	flags, positionals := splitArgs(args)
	opts, ok := parseCommon("profile set", flags, true, nil)
	if !ok {
		return constants.ExitUsage
	}
	if len(positionals) != 3 {
		return usageLine("profile set <name> <tool> <account>")
	}
	app := newApp(opts.ConfigPath)
	report, err := buildProfileSet(ctx, app, opts, positionals[0], positionals[1], positionals[2])
	return finishProfile(opts, report, err, printProfileSet)
}

func buildProfileSet(_ context.Context, app *App, opts commonOpts, name, tool, accountName string) (*profileReport, error) {
	if !config.ValidName(name) {
		return nil, errf(constants.ExitUsage, "invalid profile name %q", name)
	}
	if err := validateToolAccount(tool, accountName); err != nil {
		return nil, err
	}
	if err := app.requireConfigFile(); err != nil {
		return nil, err
	}
	if !opts.DryRun {
		cfgLock, err := app.acquireConfigLock()
		if err != nil {
			return nil, err
		}
		defer cfgLock.Release()
	}
	if _, found, err := account.Load(app.Paths.AccountDir(tool, accountName)); err != nil {
		return nil, err
	} else if !found {
		return nil, errf(constants.ExitNotFound,
			"account %s/%s is not captured; run: kae add %s %s", tool, accountName, tool, accountName)
	}
	report := &profileReport{
		SchemaVersion: constants.SchemaVersion, OK: true, DryRun: opts.DryRun,
		Action: "set", Profile: name, Accounts: map[string]string{tool: accountName},
	}
	app.recordBindings(report, name)
	if opts.DryRun {
		return report, nil
	}
	if err := app.editConfig(func(e *config.Editor) {
		e.SetProfileAccount(name, tool, accountName)
	}); err != nil {
		return nil, err
	}
	return report, nil
}

func cmdProfileUnset(ctx context.Context, args []string, newApp func(string) *App) int {
	flags, positionals := splitArgs(args)
	opts, ok := parseCommon("profile unset", flags, true, nil)
	if !ok {
		return constants.ExitUsage
	}
	if len(positionals) != 2 {
		return usageLine("profile unset <name> <tool>")
	}
	app := newApp(opts.ConfigPath)
	report, err := buildProfileUnset(ctx, app, opts, positionals[0], positionals[1])
	return finishProfile(opts, report, err, printProfileUnset)
}

func buildProfileUnset(_ context.Context, app *App, opts commonOpts, name, tool string) (*profileReport, error) {
	if !constants.IsTool(tool) {
		return nil, errf(constants.ExitUsage, "unknown tool %q", tool)
	}
	if err := app.requireConfigFile(); err != nil {
		return nil, err
	}
	if !opts.DryRun {
		cfgLock, err := app.acquireConfigLock()
		if err != nil {
			return nil, err
		}
		defer cfgLock.Release()
	}
	cfg, _, err := config.Load(app.ConfigPath)
	if err != nil {
		return nil, err
	}
	profile, ok := cfg.Profiles[name]
	if !ok {
		return nil, errf(constants.ExitNotFound, "profile %q is not defined", name)
	}
	if _, ok := profile.Accounts[tool]; !ok {
		return nil, errf(constants.ExitNotFound, "profile %q does not map %s", name, tool)
	}
	// Unsetting the last mapping leaves an empty profile, so remove it whole.
	// If that profile is the default, clear default_profile in the same edit;
	// otherwise the reload validation rejects the dangling reference and the
	// file is left invalid.
	lastMapping := len(profile.Accounts) == 1
	clearsDefault := lastMapping && cfg.DefaultProfile == name
	report := &profileReport{
		SchemaVersion: constants.SchemaVersion, OK: true, DryRun: opts.DryRun,
		Action: "unset", Profile: name, Accounts: map[string]string{tool: profile.Accounts[tool]},
		ClearedDefault: clearsDefault, RemovedProfile: lastMapping,
	}
	if lastMapping {
		report.RemovedCompanions = removedCompanions(profile)
	}
	app.recordBindings(report, name)
	if opts.DryRun {
		return report, nil
	}
	if err := app.editConfig(func(e *config.Editor) {
		if lastMapping {
			e.RemoveProfile(name)
			if clearsDefault {
				e.SetDefaultProfile("")
			}
		} else {
			e.RemoveProfileAccount(name, tool)
		}
	}); err != nil {
		return nil, err
	}
	warnRemovedProfileBindings(report)
	return report, nil
}

// warnRemovedProfileBindings warns once per bound directory a real removal of
// the report's profile left bound to it.
func warnRemovedProfileBindings(r *profileReport) {
	if !r.RemovedProfile || r.DryRun {
		return
	}
	for _, dir := range r.BoundDirectories {
		warnMessage(staleProfileBindingMessage(dir.Directory, r.Profile, dir.pinAgain("<profile>")))
	}
}

func printProfileSet(r *profileReport) {
	for tool, acc := range r.Accounts {
		if r.DryRun {
			reportf("Would set %s = %s in profile %s", tool, acc, r.Profile)
		} else {
			reportf("Set %s = %s in profile %s", tool, acc, r.Profile)
		}
	}
	printProfileBindings(r)
}

func printProfileUnset(r *profileReport) {
	for tool := range r.Accounts {
		if r.DryRun {
			reportf("Would unset %s from profile %s", tool, r.Profile)
		} else {
			reportf("Unset %s from profile %s", tool, r.Profile)
		}
	}
	printProfileBindings(r)
}

func cmdProfileRm(ctx context.Context, args []string, newApp func(string) *App) int {
	flags, positionals := splitArgs(args)
	force := false
	opts, ok := parseCommon("profile rm", flags, true, func(fs *flag.FlagSet) {
		registerProfileRmFlags(fs, &force)
	})
	if !ok {
		return constants.ExitUsage
	}
	if len(positionals) != 1 {
		return usageLine("profile rm <name> [--force]")
	}
	app := newApp(opts.ConfigPath)
	report, err := buildProfileRm(ctx, app, opts, positionals[0], force)
	return finishProfile(opts, report, err, printProfileRm)
}

func buildProfileRm(_ context.Context, app *App, opts commonOpts, name string, force bool) (*profileReport, error) {
	if err := app.requireConfigFile(); err != nil {
		return nil, err
	}
	if !opts.DryRun {
		cfgLock, err := app.acquireConfigLock()
		if err != nil {
			return nil, err
		}
		defer cfgLock.Release()
	}
	cfg, _, err := config.Load(app.ConfigPath)
	if err != nil {
		return nil, err
	}
	profile, ok := cfg.Profiles[name]
	if !ok {
		return nil, errf(constants.ExitNotFound, "profile %q is not defined", name)
	}
	clearsDefault := cfg.DefaultProfile == name
	if clearsDefault && !force {
		return nil, errf(constants.ExitUnsafeRefused,
			"profile %q is the default_profile; rerun with --force to remove it and clear the default", name)
	}
	report := &profileReport{
		SchemaVersion: constants.SchemaVersion, OK: true, DryRun: opts.DryRun,
		Action: "rm", Profile: name, ClearedDefault: clearsDefault,
		RemovedProfile: true, RemovedCompanions: removedCompanions(profile),
	}
	app.recordBindings(report, name)
	if opts.DryRun {
		return report, nil
	}
	if err := app.editConfig(func(e *config.Editor) {
		e.RemoveProfile(name)
		if clearsDefault {
			e.SetDefaultProfile("")
		}
	}); err != nil {
		return nil, err
	}
	warnRemovedProfileBindings(report)
	return report, nil
}

func printProfileRm(r *profileReport) {
	if r.DryRun {
		reportf("Would remove profile %s", r.Profile)
	} else {
		reportf("Removed profile %s", r.Profile)
	}
	printProfileBindings(r)
}

func cmdProfileDefault(ctx context.Context, args []string, newApp func(string) *App) int {
	flags, positionals := splitArgs(args)
	clear := false
	opts, ok := parseCommon("profile default", flags, true, func(fs *flag.FlagSet) {
		registerProfileDefaultFlags(fs, &clear)
	})
	if !ok {
		return constants.ExitUsage
	}
	if len(positionals) > 1 || (clear && len(positionals) == 1) {
		return usageLine("profile default [<name>|--clear]")
	}
	app := newApp(opts.ConfigPath)
	name := ""
	if len(positionals) == 1 {
		name = positionals[0]
	}
	report, err := buildProfileDefault(ctx, app, opts, name, clear)
	return finishProfile(opts, report, err, printProfileDefault)
}

func buildProfileDefault(_ context.Context, app *App, opts commonOpts, name string, clear bool) (*profileReport, error) {
	if err := app.requireConfigFile(); err != nil {
		return nil, err
	}
	// Bare "kae profile default" is a read: report the current default.
	if name == "" && !clear {
		return &profileReport{
			SchemaVersion: constants.SchemaVersion, OK: true,
			Action: "default", DefaultProfile: app.Config.DefaultProfile,
		}, nil
	}
	if !opts.DryRun {
		cfgLock, err := app.acquireConfigLock()
		if err != nil {
			return nil, err
		}
		defer cfgLock.Release()
	}
	cfg, _, err := config.Load(app.ConfigPath)
	if err != nil {
		return nil, err
	}
	if !clear {
		if _, ok := cfg.Profiles[name]; !ok {
			return nil, errf(constants.ExitNotFound, "profile %q is not defined", name)
		}
	}
	report := &profileReport{
		SchemaVersion: constants.SchemaVersion, OK: true, DryRun: opts.DryRun,
		Action: "default", DefaultProfile: name,
	}
	if opts.DryRun {
		return report, nil
	}
	if err := app.editConfig(func(e *config.Editor) {
		e.SetDefaultProfile(name)
	}); err != nil {
		return nil, err
	}
	return report, nil
}

func printProfileDefault(r *profileReport) {
	if r.DryRun {
		if r.DefaultProfile == "" {
			reportf("Would clear default_profile")
		} else {
			reportf("Would set default_profile to %s", r.DefaultProfile)
		}
		return
	}
	if r.DefaultProfile == "" {
		reportf("default_profile: (none)")
		return
	}
	reportf("default_profile: %s", r.DefaultProfile)
}
