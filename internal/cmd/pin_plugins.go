package cmd

import (
	"flag"
	"io"
	"os"
	"slices"
	"sort"
	"syscall"

	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
)

const pinPluginsSynopsis = "pin-plugins status [--json] | " + toolName + " pin-plugins set <off|ask|auto> [--expected N] [<plugin@marketplace>] | " + toolName + " pin-plugins apply"

type pinPluginsReport struct {
	Revision      int64                              `json:"revision"`
	SchemaVersion int                                `json:"schema_version"`
	Mode          constants.PinPluginMode            `json:"mode"`
	Plugin        string                             `json:"plugin"`
	Pins          reportschema.List[pinPluginStatus] `json:"pins"`
	Incomplete    bool                               `json:"incomplete"`
}

type pinPluginStatus struct {
	Directory string                   `json:"directory"`
	State     constants.PinPluginState `json:"state"`
}

func cmdPinPlugins(args []string, newApp func(string) *App) int {
	var literal []string
	if end := slices.Index(args, "--"); end >= 0 {
		literal, args = args[end+1:], args[:end]
	}
	flags, words := splitArgs(args, "expected")
	words = append(words, literal...)
	set := len(words) > 0 && words[0] == "set"
	withDryRun := set || len(words) > 0 && words[0] == "apply"
	expected := pinPluginExpectation{revision: -1}
	opts, ok := parseCommon("pin-plugins", flags, withDryRun, func(fs *flag.FlagSet) {
		if set {
			registerPinPluginFlags(fs, &expected)
		}
	})
	if !ok {
		return constants.ExitUsage
	}
	if len(words) == 0 {
		return finish(opts, errf(constants.ExitUsage, "usage: %s", toolName+" "+pinPluginsSynopsis))
	}
	app := newApp(opts.ConfigPath)
	if err := app.requireConfig(); err != nil {
		return finish(opts, err)
	}
	switch words[0] {
	case "status":
		if len(words) != 1 {
			break
		}
		report := app.pinPluginsStatus()
		if opts.Format == formatJSON {
			return encodeJSON(report)
		}
		reportf("Claude pin plugin policy: %s", report.Mode)
		reportf("Policy revision: %d", report.Revision)
		if report.Plugin != "" {
			reportf("Plugin: %s", report.Plugin)
		}
		for _, pin := range report.Pins {
			reportf("  %q  %s", app.displayPath(pin.Directory), pin.State)
		}
		if report.Incomplete {
			warnf("some directory bindings could not be inspected")
		}
		return constants.ExitOK
	case "set":
		if len(words) < 2 || len(words) > 3 || opts.Format == formatJSON {
			break
		}
		var plugin string
		if len(words) == 3 {
			plugin = words[2]
		}
		return finish(opts, app.setPinPluginPolicy(words[1], plugin, expected, opts.DryRun))
	case "apply":
		if len(words) == 1 && opts.Format != formatJSON {
			return finish(opts, app.applyCurrentPinPlugin(opts.DryRun))
		}
	}
	return finish(opts, errf(constants.ExitUsage, "usage: %s", toolName+" "+pinPluginsSynopsis))
}

func (app *App) setPinPluginPolicy(rawMode, plugin string, expected pinPluginExpectation, dryRun bool) error {
	mode, valid := constants.Parse[constants.PinPluginMode](rawMode)
	if !valid || (plugin == "" && mode != constants.PinPluginsOff) || (plugin != "" && !config.ValidPinPlugin(plugin)) {
		return errf(constants.ExitUsage, "choose off, ask, or auto and give a valid plugin@marketplace for ask or auto")
	}
	if mode == constants.PinPluginsOff {
		plugin = ""
	}
	if err := app.requireConfigFile(); err != nil {
		return err
	}
	var revision int64
	check := func(cfg *config.Config) error {
		current, selected := cfg.PinPlugins()
		if expected.revision >= 0 && cfg.PinPluginsRevision != expected.revision ||
			expected.mode != "" && (current != expected.mode || selected != expected.plugin) {
			return errf(constants.ExitConfigConflict, "Claude pin plugin policy changed; run kae pin-plugins status and try again")
		}
		if cfg.PinPluginsRevision == config.MaxPinPluginsRevision {
			return errf(constants.ExitUnsafeRefused, "Claude pin plugin policy revision is at its maximum")
		}
		revision = cfg.PinPluginsRevision + 1
		return nil
	}
	if dryRun {
		if err := check(app.Config); err != nil {
			return err
		}
		reportf("Would set Claude pin plugin policy to %s", mode)
		return nil
	}
	lock, err := app.acquireConfigLock()
	if err != nil {
		return err
	}
	defer lock.Release()
	update := func(e *config.Editor) { e.SetPinPlugins(mode, plugin, revision) }
	if err := app.editConfigChecked(update, check); err != nil {
		return err
	}
	reportf("Set Claude pin plugin policy to %s", mode)
	return nil
}

func (app *App) pinPluginsStatus() pinPluginsReport {
	mode, plugin := app.Config.PinPlugins()
	report := pinPluginsReport{SchemaVersion: constants.SchemaVersion, Mode: mode, Plugin: plugin, Revision: app.Config.PinPluginsRevision}
	var seed claudeadapter.PinPluginSeed
	if mode != constants.PinPluginsOff {
		seed = claudeadapter.NewPinPluginSeed(app.Env.Home, plugin)
	}
	index := app.boundDirectoryIndex()
	report.Incomplete = !index.complete || index.err != nil
	for _, pin := range index.directories {
		if !pin.directoryExists() {
			continue
		}
		info, err := readPinPluginBinding(pin.Dir)
		if err != nil {
			report.Incomplete = report.Incomplete || !os.IsNotExist(err)
			continue
		}
		if !privateClaudePin(info) {
			continue
		}
		state := constants.PinPluginOff
		if mode != constants.PinPluginsOff {
			state, _ = app.pinPluginForBinding(pin.Dir, info, seed, false)
		}
		report.Pins = append(report.Pins, pinPluginStatus{Directory: pin.Dir, State: state})
	}
	sort.Slice(report.Pins, func(i, j int) bool { return report.Pins[i].Directory < report.Pins[j].Directory })
	return report
}

func privateClaudePin(info fragmentInfo) bool {
	return (info.Mode == modeIsolated || info.Mode == modeTree) && info.Accounts[constants.ToolClaude] != ""
}

func (app *App) applyCurrentPinPlugin(dryRun bool) error {
	dir, err := cwdAbs()
	if err != nil {
		return err
	}
	if dryRun {
		return app.applyPinPluginPolicy(dir, true)
	}
	lock, err := app.acquirePinLock(dir)
	if err != nil {
		return err
	}
	defer lock.Release()
	return app.applyPinPluginPolicy(dir, false)
}

func (app *App) applyPinPluginPolicy(dir string, dryRun bool) error {
	if !dryRun {
		current, release, err := app.lockPinPluginPolicy()
		if err != nil {
			return err
		}
		defer release()
		if app.pinPluginPolicyChanged(current) {
			return errf(constants.ExitConfigConflict, "Claude pin plugin policy changed; run kae pin-plugins status and try again")
		}
	}
	mode, plugin := app.Config.PinPlugins()
	if mode == constants.PinPluginsOff {
		return errf(constants.ExitUnsafeRefused, "Claude pin plugin policy is off; run: kae pin-plugins set ask <plugin@marketplace>")
	}
	state, err := app.pinPluginAt(dir, claudeadapter.NewPinPluginSeed(app.Env.Home, plugin), !dryRun)
	if err != nil {
		return err
	}
	if dryRun {
		reportf("Claude pin plugin %s: %s", plugin, state)
		return nil
	}
	if state != constants.PinPluginReady {
		return errf(constants.ExitUnsafeRefused, "Claude pin plugin %s is %s; check the installed user plugin and the pin settings", plugin, state)
	}
	reportf("Claude pin plugin %s is ready", plugin)
	return nil
}

// pinPluginAt checks the fragment's configuration export against the pin's
// derived store before the adapter can mutate it. Apply callers hold the pin lock.
func (app *App) pinPluginAt(dir string, seed claudeadapter.PinPluginSeed, apply bool) (constants.PinPluginState, error) {
	binding, err := readPinPluginBinding(dir)
	if os.IsNotExist(err) || err == nil && !privateClaudePin(binding) {
		return constants.PinPluginMissing, errf(constants.ExitNotFound, "this directory has no private Claude pin")
	}
	if err != nil {
		return constants.PinPluginUnsafe, errf(constants.ExitUnsafeRefused, "could not verify the private Claude pin")
	}
	return app.pinPluginForBinding(dir, binding, seed, apply)
}

func readPinPluginBinding(dir string) (fragmentInfo, error) {
	const limit = 1 << 20
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fragmentInfo{}, err
	}
	defer root.Close()
	listed, err := root.Lstat(fragmentRelPath)
	if err != nil {
		return fragmentInfo{}, err
	}
	if !listed.Mode().IsRegular() || listed.Size() > limit {
		return fragmentInfo{}, os.ErrInvalid
	}
	file, err := root.OpenFile(fragmentRelPath, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return fragmentInfo{}, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(listed, opened) || opened.Size() > limit {
		return fragmentInfo{}, os.ErrInvalid
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || len(data) > limit {
		return fragmentInfo{}, os.ErrInvalid
	}
	return parseRebindPreviewBinding(string(data))
}

func (app *App) pinPluginForBinding(dir string, binding fragmentInfo, seed claudeadapter.PinPluginSeed, apply bool) (constants.PinPluginState, error) {
	store, ok := app.boundStoreDir(paths.PinID(dir), constants.ToolClaude, binding)
	if !ok || store != binding.HomeDirs[constants.ToolClaude] {
		return constants.PinPluginUnsafe, errf(constants.ExitUnsafeRefused, "private Claude pin points outside its expected store")
	}
	state, err := seed.Apply(app.Paths.DataDir, store, apply)
	if err != nil {
		return state, errf(constants.ExitUnsafeRefused, "could not verify or update Claude plugin files")
	}
	return state, nil
}

func (app *App) pinPluginPolicyChanged(current *config.Config) bool {
	mode, plugin := app.Config.PinPlugins()
	now, selected := current.PinPlugins()
	return now != mode || selected != plugin || current.PinPluginsRevision != app.Config.PinPluginsRevision
}

// lockPinPluginPolicy keeps a consenting policy stable across a plugin write.
func (app *App) lockPinPluginPolicy() (*config.Config, func(), error) {
	lock, err := app.acquireConfigLock()
	if err != nil {
		return nil, nil, err
	}
	cfg, _, err := config.Load(app.ConfigPath)
	if err != nil {
		lock.Release()
		return nil, nil, errInvalidConfig(app.ConfigPath, err)
	}
	return cfg, lock.Release, nil
}

// afterPinPlugins runs once the ordinary binding and credential leases have
// finished, while the caller still holds the pin lock.
func (app *App) afterPinPlugins(opts commonOpts, dir string, eligible bool) {
	mode, plugin := app.Config.PinPlugins()
	if !eligible || opts.Format == formatJSON || opts.ConfigPath != "" || mode == constants.PinPluginsOff {
		return
	}
	auto := mode == constants.PinPluginsAuto
	if auto {
		cfg, release, err := app.lockPinPluginPolicy()
		if err != nil {
			warnf("could not verify or update Claude plugin files; run: kae pin-plugins status")
			return
		}
		defer release()
		if app.pinPluginPolicyChanged(cfg) {
			warnf("Claude pin plugin policy changed; run kae pin-plugins status and try again")
			return
		}
	}
	state, err := app.pinPluginAt(dir, claudeadapter.NewPinPluginSeed(app.Env.Home, plugin), auto)
	if err != nil || state == constants.PinPluginUnsafe {
		warnf("could not verify or update Claude plugin files; run: kae pin-plugins status")
		return
	}
	if state != constants.PinPluginReady {
		warnf("Claude pin plugin %s is %s; check with kae pin-plugins status and run kae pin-plugins apply in this directory", plugin, state)
	}
}
