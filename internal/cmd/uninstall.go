package cmd

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/installation"
	"github.com/webkaz-labs/kagikae/internal/integration"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
	"github.com/webkaz-labs/kagikae/internal/state"
)

type uninstallItem struct {
	Kind    string `json:"kind"`
	Path    string `json:"path"`
	Action  string `json:"action"`
	Outcome string `json:"outcome"`
	Reason  string `json:"reason"`
}

type uninstallReport struct {
	SchemaVersion int                              `json:"schema_version"`
	OK            bool                             `json:"ok"`
	DryRun        bool                             `json:"dry_run"`
	Discovery     string                           `json:"discovery"`
	Integrations  string                           `json:"integrations"`
	Binary        string                           `json:"binary"`
	Items         reportschema.List[uninstallItem] `json:"items"`
	Retained      reportschema.List[string]        `json:"retained"`
	Manual        reportschema.List[message]       `json:"manual_actions"`
}

type uninstallOperation struct {
	item      uninstallItem
	file      integration.File
	remainder []byte
	directory string
	synced    map[string]string
}

type uninstallPlan struct {
	report     uninstallReport
	operations []uninstallOperation
	receipt    *installation.Receipt
	dirs       []string
}

func registerUninstallFlags(fs *flag.FlagSet, dirs *[]string) {
	fs.Func("dir", "additional project directory to inspect (repeatable)", func(value string) error {
		if value == "" || strings.ContainsAny(value, "\x00\r\n") {
			return l10n.Errorf("directory must be a nonempty single-line path")
		}
		*dirs = append(*dirs, value)
		return nil
	})
}

func cmdUninstall(ctx context.Context, args []string, newApp func(string) *App) int {
	flags, pos := splitArgs(args, "--dir")
	var dirs []string
	opts, ok := parseCommon("uninstall", flags, true, func(fs *flag.FlagSet) {
		registerUninstallFlags(fs, &dirs)
	})
	if !ok || len(pos) != 0 {
		return usageLine("uninstall [--dry-run] [--yes] [--json] [--dir <path> ...]")
	}
	executable, err := os.Executable()
	if err != nil {
		return finish(opts, err)
	}
	return runUninstall(ctx, newApp(opts.ConfigPath), opts, dirs, executable)
}

func runUninstall(ctx context.Context, app *App, opts commonOpts, dirs []string, executable string) int {
	plan := app.planUninstall(ctx, opts, dirs, executable)
	if opts.DryRun {
		return printUninstall(opts, plan.report, constants.ExitOK)
	}
	if !opts.Yes {
		if opts.Format == formatJSON || !stdinIsTTY() {
			return finish(opts, errf(constants.ExitUsage, "uninstall requires --yes outside an interactive terminal; inspect with --dry-run first"))
		}
		printUninstall(commonOpts{Format: formatText}, plan.report, constants.ExitOK)
		promptf("Apply this exact removal plan? Type uninstall to confirm: ")
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil || strings.TrimSpace(line) != "uninstall" {
			return finish(opts, errf(constants.ExitUnsafeRefused, "uninstall was not confirmed"))
		}
	}
	exit := constants.ExitOK
	for i, operation := range plan.operations {
		if operation.item.Outcome == constants.UninstallUnresolved {
			exit = constants.ExitUnsafeRefused
			continue
		}
		if err := app.applyUninstall(operation); err != nil {
			plan.report.Items[i].Outcome = constants.UninstallFailed
			plan.report.Items[i].Reason = constants.UninstallWriteFailed
			if errors.Is(err, integration.ErrChanged) {
				plan.report.Items[i].Reason = constants.UninstallChanged
			}
			exit = exitOf(err)
			if exit == constants.ExitOK {
				exit = constants.ExitError
			}
		} else {
			plan.report.Items[i].Outcome = constants.UninstallRemoved
		}
	}
	// Discovery is repeated before binary removal: a new observable registration
	// was not in the consented plan and must not be removed by this invocation.
	var remaining uninstallPlan
	incomplete := func() bool {
		return len(remaining.operations) != 0 || remaining.report.Discovery != constants.UninstallBounded
	}
	checkIntegrations := func() error {
		remaining = app.discoverUninstallIntegrations(ctx, opts, dirs)
		if incomplete() {
			return installation.ErrUnsafe
		}
		return nil
	}
	binaryItem := plan.report.Items[len(plan.report.Items)-1]
	if exit == constants.ExitOK && plan.receipt != nil {
		removed, err := app.removeUninstallExecutable(*plan.receipt, checkIntegrations)
		if removed {
			plan.report.Binary = constants.UninstallRemoved
			binaryItem.Outcome = constants.UninstallRemoved
		}
		if err != nil {
			exit = exitOf(err)
			if remaining.report.Discovery == "" || !incomplete() {
				binaryItem.Reason = constants.UninstallWriteFailed
			}
			if removed {
				plan.report.Manual = append(plan.report.Manual, msgf("Executable removed; inspect retained installation metadata to finalize removal history."))
			}
		}
	}
	if remaining.report.Discovery == "" {
		_ = checkIntegrations()
	}
	plan.report.Discovery = remaining.report.Discovery
	plan.report.Items = plan.report.Items[:len(plan.report.Items)-1]
	for _, op := range remaining.operations {
		alreadyReported := false
		for _, item := range plan.report.Items {
			if item.Path == op.item.Path && item.Outcome != constants.UninstallRemoved {
				alreadyReported = true
				break
			}
		}
		if !alreadyReported {
			item := op.item
			switch item.Reason {
			case constants.ReloginAutomaticJobBindingMissing, constants.ReloginAutomaticJobUnverified:
				plan.report.Manual = append(plan.report.Manual, (claudeAutomaticReport{Reason: constants.ReloginAutomaticReason(item.Reason)}).message())
			default:
				item.Reason = constants.UninstallChanged
			}
			plan.report.Items = append(plan.report.Items, item)
		}
	}
	plan.report.Items = append(plan.report.Items, binaryItem)
	if incomplete() {
		if exit == constants.ExitOK {
			exit = constants.ExitUnsafeRefused
		}
		plan.report.Integrations = constants.UninstallIncomplete
	} else {
		plan.report.Integrations = constants.UninstallComplete
	}
	if plan.report.Binary != constants.UninstallRemoved && exit == constants.ExitOK {
		exit = constants.ExitUnsafeRefused
	}
	plan.report.OK = exit == constants.ExitOK
	return printUninstall(opts, plan.report, exit)
}

func printUninstall(opts commonOpts, report uninstallReport, exit int) int {
	if opts.Format == formatJSON {
		if code := encodeJSON(report); code != constants.ExitOK {
			return code
		}
		return exit
	}
	// The status words and the item lines are JSON tokens and paths, printed verbatim.
	reportf("Uninstall: integrations %s; executable %s; discovery %s", report.Integrations, report.Binary, report.Discovery)
	for _, item := range report.Items {
		fmt.Printf("  %s %s: %s (%s)\n", item.Action, item.Path, item.Outcome, item.Reason)
	}
	reportf("Retained data:")
	for _, path := range report.Retained {
		fmt.Printf("  %s\n", path)
	}
	for _, note := range report.Manual {
		reportMessage(note)
	}
	return exit
}

func (app *App) planUninstall(ctx context.Context, opts commonOpts, dirs []string, executable string) uninstallPlan {
	p := app.discoverUninstallIntegrations(ctx, opts, dirs)
	binary := uninstallItem{
		Kind: constants.UninstallBinary, Path: executable,
		Action: constants.UninstallManual, Outcome: constants.UninstallPending, Reason: constants.UninstallNoReceipt,
	}
	if receipt, err := installation.InspectRemoval(app.Paths.InstallationsDir(), executable); err == nil {
		p.receipt = &receipt
		binary.Action, binary.Outcome, binary.Reason = constants.UninstallRemove, constants.UninstallPlanned, constants.UninstallReceipt
	} else {
		switch {
		case errors.Is(err, installation.ErrReceiptInvalid):
			binary.Reason = constants.UninstallInvalidReceipt
			p.report.Manual = append(p.report.Manual, msgf("Retain and inspect the installation receipt at %s. An unsupported schema requires a compatible installer; repair invalid metadata explicitly before retrying. Reinstalling with this version also refuses an invalid receipt.", installation.ReceiptPath(app.Paths.InstallationsDir(), executable)))
		case errors.Is(err, installation.ErrReceiptIncomplete):
			binary.Reason = constants.UninstallPendingReceipt
			p.report.Manual = append(p.report.Manual, msgf("The retained receipt records an incomplete or removed installation. Reinstall the same direct destination with the supported installer to establish a new active receipt, then preview again."))
		case errors.Is(err, installation.ErrImageMismatch):
			binary.Reason = constants.UninstallImageMismatch
			p.report.Manual = append(p.report.Manual, msgf("The executable or its directory differs from the retained receipt. Inspect the current file, links and owner before choosing its installation manager; automatic removal is refused."))
		case os.IsNotExist(err):
			p.report.Manual = append(p.report.Manual, app.managedUninstallGuidance(executable, p.dirs)...)
		default:
			binary.Reason = constants.UninstallUnreadable
			p.report.Manual = append(p.report.Manual, msgf("Installation ownership could not be inspected. Resolve access to the retained receipt and executable before retrying."))
		}
	}
	p.report.Items = append(p.report.Items, binary)
	return p
}

func (app *App) discoverUninstallIntegrations(ctx context.Context, opts commonOpts, dirs []string) uninstallPlan {
	p := uninstallPlan{report: uninstallReport{
		SchemaVersion: constants.SchemaVersion, OK: true, DryRun: opts.DryRun,
		Discovery: constants.UninstallBounded, Integrations: constants.UninstallPending,
		Binary: constants.UninstallPending, Items: []uninstallItem{},
		Retained: []string{app.ConfigPath, app.Paths.DataDir, app.Paths.StateDir},
		Manual: []message{
			msgf("Discovery covers known bound directories, supplied --dir paths and supported global completion locations; unregistered projects and custom shell code need manual inspection."),
			msgf("Exit existing tool processes and open a new shell after cleanup; current-shell exports, functions and completion caches are not changed."),
			msgf("Account snapshots, credentials, backups, preservation records, working stores, breadcrumbs and installation history are retained."),
		},
	}}
	if app.ConfigErr != nil {
		p.unresolved(constants.UninstallDiscovery, app.ConfigPath, constants.UninstallInvalidData)
	}
	if app.Env.GOOS == "darwin" {
		agent := newAutomaticReloginAgent(app.Env.Home)
		_, err := os.Lstat(agent.path)
		if !errors.Is(err, os.ErrNotExist) || app.Config.AutomaticLoginMaintenance != nil && *app.Config.AutomaticLoginMaintenance {
			p.unresolved(constants.UninstallDiscovery, agent.path, constants.UninstallManual)
			p.report.Manual = append(p.report.Manual, msgf("Disable automatic login maintenance with kae relogin --automatic disable before uninstalling. If a renewal is still running, retry after it finishes."))
		}
		claudeAgent := newAutomaticClaudeAgent(app.Env.Home)
		if _, err := os.Lstat(claudeAgent.path); !errors.Is(err, os.ErrNotExist) {
			p.unresolved(constants.UninstallDiscovery, claudeAgent.path, constants.UninstallManual)
			p.report.Manual = append(p.report.Manual, msgf("Disable Claude automatic login maintenance with kae relogin --automatic disable claude before uninstalling. If a pass is still running, retry after it finishes."))
		} else if err := claudeAgent.requireAbsentRegistration(ctx); err != nil {
			reason := constants.ReloginAutomaticJobUnverified
			if errors.Is(err, errAutomaticJobBindingMissing) {
				reason = constants.ReloginAutomaticJobBindingMissing
			}
			p.unresolved(constants.UninstallDiscovery, claudeAgent.path, reason)
			p.report.Manual = append(p.report.Manual, (claudeAutomaticReport{Reason: constants.ReloginAutomaticReason(reason)}).message())
		}
	}
	index := app.boundDirectoryIndex()
	if !index.complete || index.err != nil {
		p.report.Discovery = constants.UninstallIncomplete
		p.unresolved(constants.UninstallDiscovery, app.Paths.IsolationDir(), constants.UninstallUnreadable)
	}
	for _, observation := range index.directories {
		dirs = append(dirs, observation.Dir)
	}
	seen := map[string]bool{}
	for _, dir := range dirs {
		abs, err := filepath.Abs(dir)
		if err != nil {
			p.unresolved(constants.UninstallDiscovery, dir, constants.UninstallUnreadable)
			continue
		}
		if !seen[abs] {
			seen[abs] = true
			p.dirs = append(p.dirs, abs)
		}
	}
	sort.Strings(p.dirs)
	for _, dir := range p.dirs {
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			p.unresolved(constants.UninstallDiscovery, dir, constants.UninstallUnreadable)
			continue
		}
		p.inspectFile(constants.UninstallDirectory, filepath.Join(dir, fragmentRelPath), dir, func(data string) ([]byte, bool) {
			return nil, app.ownedUninstallFragment(dir, data)
		})
		p.inspectFile(constants.UninstallProject, filepath.Join(dir, ".mise.toml"), dir, app.uninstallProjectRemainder)
	}
	for shell, candidates := range uninstallCompletionPaths(app) {
		script, _ := completionScript(shell)
		for _, path := range candidates {
			p.inspectFile(constants.UninstallCompletion, path, "", func(data string) ([]byte, bool) { return nil, data == script })
		}
	}
	app.inspectUninstallGlobal(&p)
	app.inspectUninstallClaudeSettings(&p)
	app.inspectMiseSharedLogin(&p)
	// The installation recipe is user-owned: it must be removed deliberately so a
	// later package-manager install cannot silently recreate the integrations.
	recipe := filepath.Join(filepath.Dir(app.Paths.MiseGlobalFragmentFile()), "kagikae-install.toml")
	if _, err := os.Lstat(recipe); err == nil || !os.IsNotExist(err) {
		p.unresolved(constants.UninstallRecipe, recipe, constants.UninstallCustom)
	}
	sort.Slice(p.operations, func(i, j int) bool { return p.operations[i].item.Path < p.operations[j].item.Path })
	for _, operation := range p.operations {
		p.report.Items = append(p.report.Items, operation.item)
	}
	return p
}

func (p *uninstallPlan) unresolved(kind, path, reason string) {
	p.operations = append(p.operations, uninstallOperation{item: uninstallItem{
		Kind: kind, Path: path, Action: constants.UninstallManual,
		Outcome: constants.UninstallUnresolved, Reason: reason,
	}})
}

func (p *uninstallPlan) inspectFile(kind, path, directory string, recognize func(string) ([]byte, bool)) {
	f, err := integration.Read(path)
	if err != nil {
		p.unresolved(kind, path, constants.UninstallUnreadable)
		return
	}
	if !f.Exists {
		return
	}
	remainder, owned := recognize(string(f.Content))
	if owned && remainder != nil && bytes.Equal(f.Content, remainder) {
		return
	}
	if !owned {
		if kind == constants.UninstallLegacy && !strings.Contains(string(f.Content), miseBlockStart) && !strings.Contains(string(f.Content), "kae completion") {
			return
		}
		// A project file without any kae marker is outside our deletion set.
		if kind == constants.UninstallProject && !strings.Contains(string(f.Content), "kagikae") && !strings.Contains(string(f.Content), "kae ") {
			return
		}
		p.unresolved(kind, path, constants.UninstallCustom)
		return
	}
	action := constants.UninstallRemove
	if len(remainder) > 0 || (kind == constants.UninstallShellAliases && remainder != nil) {
		action = constants.UninstallEdit
	} else {
		remainder = nil
	}
	p.operations = append(p.operations, uninstallOperation{
		item: uninstallItem{Kind: kind, Path: path, Action: action, Outcome: constants.UninstallPlanned, Reason: constants.UninstallOwned},
		file: f, remainder: remainder, directory: directory,
	})
}

func (app *App) applyUninstall(op uninstallOperation) error {
	if op.item.Kind == constants.UninstallShellAliases {
		lock, err := app.acquireMiseSharedLogin()
		if err != nil {
			return err
		}
		defer lock.Release()
		return op.file.Apply(op.remainder)
	}
	if op.item.Kind == constants.UninstallGlobal {
		return app.applyUninstallGlobal(op)
	}
	if op.directory != "" {
		l, err := app.acquirePinLock(op.directory)
		if err != nil {
			return err
		}
		defer l.Release()
		return op.file.Apply(op.remainder)
	}
	name := "completion"
	switch op.item.Kind {
	case constants.UninstallLegacy:
		name = lockNameState
	case constants.UninstallClaudeSettings:
		name = lockNameClaudeUserSettings
	}
	l, err := app.acquireNamedLock(name, "another kae process is updating this integration; retry shortly")
	if err != nil {
		return err
	}
	defer l.Release()
	return op.file.Apply(op.remainder)
}

func (app *App) removeUninstallExecutable(receipt installation.Receipt, checkIntegrations func() error) (bool, error) {
	lock, err := app.acquireMiseSharedLogin()
	if err != nil {
		return false, err
	}
	defer lock.Release()
	return installation.Remove(app.Paths.InstallationsDir(), receipt, checkIntegrations)
}

// inspectUninstallClaudeSettings plans the removal of the user settings
// reference kae wrote into the real Claude home (docs/ADAPTERS.md § User
// settings reference): only the entry, and only while it holds a value kae
// wrote. A settings file that is a link or names no credential directory holds
// nothing of kae's and is not reported.
func (app *App) inspectUninstallClaudeSettings(p *uninstallPlan) {
	path := app.claudeUserSettingsPath()
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return
	}
	st, err := app.loadState()
	if err != nil {
		st = &state.State{}
	}
	p.inspectFile(constants.UninstallClaudeSettings, path, "", func(content string) ([]byte, bool) {
		data := []byte(content)
		ref, err := claudeUserSettingsRefOf(path, data)
		if err != nil || !ref.Present || !claudeUserSettingsRefOwned(app.Paths, st, ref) {
			return data, true
		}
		remainder, err := patch.DeletePointerJSONC(data, claudeUserSettingsCredentialPointer)
		if err != nil {
			return nil, false
		}
		return remainder, true
	})
}

func (app *App) applyUninstallGlobal(op uninstallOperation) error {
	lifecycle, err := app.acquireIsolationLifecycleWriters(constants.Tools)
	if err != nil {
		return err
	}
	defer releaseLocks(lifecycle)
	tools, err := app.acquireLocks(constants.Tools)
	if err != nil {
		return err
	}
	defer releaseLocks(tools)
	prepare := func() error {
		if err := op.file.Recheck(); err != nil {
			return err
		}
		st, err := app.loadState()
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(st.Synced, op.synced) {
			return integration.ErrChanged
		}
		journal := filepath.Join(app.Paths.StateDir, "mise-completion-migration.json")
		if _, err := os.Lstat(journal); !os.IsNotExist(err) {
			return integration.ErrChanged
		}
		return nil
	}
	_, err = app.mutateSyncedWithRegenerator(prepare, func(st *state.State) bool {
		st.Synced = map[string]string{}
		return true
	}, func(*state.State) error { return op.file.Apply(nil) })
	return err
}
