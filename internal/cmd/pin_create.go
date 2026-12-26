package cmd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/companion"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/paths"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
)

// pinCreatePreview is the report of kae pin --dry-run --json [-s|-i] <profile>
// (docs/CLI.md § kae pin and mise init Semantics, **A first binding with a preview**).
type pinCreatePreview struct {
	SchemaVersion    int                              `json:"schema_version"`
	OK               bool                             `json:"ok"`
	DryRun           bool                             `json:"dry_run"`
	Directory        string                           `json:"directory"`
	Profile          string                           `json:"profile"`
	Mode             constants.PinMode                `json:"mode"`
	Tools            reportschema.List[pinCreateTool] `json:"tools"`
	GoverningBinding *pinGoverningBinding             `json:"governing_binding,omitempty"`
	CompanionEnv     reportschema.List[string]        `json:"companion_env"`
	CompanionKept    reportschema.List[pinKeptEnv]    `json:"companion_env_kept"`
	Writes           reportschema.List[pinWrite]      `json:"writes"`
	GitExclude       pinGitExclude                    `json:"git_exclude"`
	ReviewDigest     string                           `json:"review_digest"`
}

// pinCreateTool is one tool's row: what the binding does for it, and what applies
// to it in the directory now and after the binding.
type pinCreateTool struct {
	Tool    constants.ToolName      `json:"tool"`
	Account string                  `json:"account,omitempty"`
	Result  constants.PinToolResult `json:"result"`
	Store   constants.PinStoreState `json:"store,omitempty"`
	Now     pinToolPlace            `json:"now"`
	After   pinToolPlace            `json:"after"`
}

// pinToolPlace is what applies to a tool in a directory: the account of the
// nearest bound directory that binds it, or its usual home.
type pinToolPlace struct {
	Source    constants.PinToolSource `json:"source"`
	Directory string                  `json:"directory,omitempty"`
	Account   string                  `json:"account,omitempty"`
}

// pinKeptEnv is a companion variable a bound directory above keeps setting here.
type pinKeptEnv struct {
	Name      string `json:"name"`
	Directory string `json:"directory"`
}

type pinWrite struct {
	Path string                 `json:"path"`
	Kind constants.PinWriteKind `json:"kind"`
}

type pinGoverningBinding struct {
	Directory string                           `json:"directory"`
	Profile   string                           `json:"profile"`
	Mode      constants.PinMode                `json:"mode,omitempty"`
	Accounts  reportschema.Map[string, string] `json:"accounts"`
}

type pinGitExclude struct {
	State constants.PinGitExcludePlan `json:"state"`
	File  string                      `json:"file,omitempty"`
}

// pinCreateApplyReport is the report of kae pin --json --expect-plan <digest>
// [-s|-i] <profile>.
type pinCreateApplyReport struct {
	SchemaVersion int                           `json:"schema_version"`
	OK            bool                          `json:"ok"`
	Outcome       constants.PinCreateOutcome    `json:"outcome"`
	Directory     string                        `json:"directory,omitempty"`
	Profile       string                        `json:"profile,omitempty"`
	Mode          constants.PinMode             `json:"mode,omitempty"`
	ErrorCode     constants.ReportErrorCode     `json:"error_code,omitempty"`
	Message       string                        `json:"message,omitempty"`
	Binding       *bindingResult                `json:"binding,omitempty"`
	GitExclude    constants.PinGitExcludeResult `json:"git_exclude,omitempty"`
}

// pinCreatePlan is a planned first binding: the report, and what the apply
// checks against before it writes.
type pinCreatePlan struct {
	Report   pinCreatePreview
	Fragment string
	Device   int64
	Inode    uint64
	// Exclude is where the apply records the directory's ignore rules: the answer
	// git gave this plan, so the apply does not ask again.
	Exclude gitExcludeLocation
}

// pinCreateReviewInput is what the review digest covers. It holds metadata and
// policy only: no credential payload, identity cache or companion secret.
type pinCreateReviewInput struct {
	Report       pinCreatePreview
	Fragment     [sha256.Size]byte
	Device       int64
	Inode        uint64
	Paths        paths.Paths
	ConfigPath   string
	Home         string
	Profile      config.Profile
	EnabledTools []string
	ToolConfig   map[string]config.Tool
	Backend      string
	ClaudeDriver string
	CompanionEnv []companionEnvEntry
	Redactions   []string
	Stores       map[string]string
	Captures     map[string]pinCreateCapture
	Governing    []pinCreateGoverning
}

type pinCreateCapture struct {
	CapturedAt time.Time
	Artifacts  map[string]rebindReviewArtifact
}

type pinCreateGoverning struct {
	Directory string
	PinID     string
	Info      fragmentInfo
}

// errPinPlanChanged is the refusal of a guarded first binding whose plan no longer
// matches the reviewed one.
func errPinPlanChanged() error {
	return errf(constants.ExitUnsafeRefused, "directory binding plan changed; preview again")
}

// pinCreateMode is the mode of the profile form of a preview or guarded apply:
// shared (the default) or isolated. -t and --no-link are usage errors there.
func pinCreateMode(parsed *flag.FlagSet) (string, error) {
	var unsupported bool
	parsed.Visit(func(f *flag.Flag) {
		unsupported = unsupported || slices.Contains([]string{"tree", "t", "no-link"}, f.Name)
	})
	if unsupported {
		return "", errf(constants.ExitUsage, "a previewed first binding takes -s or -i only; --tree and --no-link are not supported")
	}
	isSet := func(name string) bool { return parsed.Lookup(name).Value.String() == "true" }
	return pinModeFor(isSet("shared"), isSet("isolated"), false)
}

func previewPinCreate(ctx context.Context, opts commonOpts, parsed *flag.FlagSet, profileName string, newApp func(string) *App) int {
	mode, err := pinCreateMode(parsed)
	if err != nil {
		return finish(opts, err)
	}
	app := newApp(opts.ConfigPath)
	plan, err := app.planPinCreate(ctx, profileName, mode)
	if err != nil {
		return finish(opts, err)
	}
	report := plan.Report
	if opts.Format == formatJSON {
		return encodeJSON(report)
	}
	reportf("Would bind %s to profile %s (%s)", app.displayPath(report.Directory), report.Profile, report.Mode)
	for _, tool := range report.Tools {
		above := tool.Now.Source == constants.PinToolSourceBinding
		switch {
		case tool.Result == constants.PinToolKeptAbove:
			reportf("%s: stays on account %s from the binding of %s", tool.Tool, tool.Now.Account, app.displayPath(tool.Now.Directory))
		case tool.Result == constants.PinToolNotSupported:
			reportf("%s: keeps its usual home", tool.Tool)
		case tool.Result == constants.PinToolBind && above:
			reportf("%s: account %s, replacing account %s from the binding of %s", tool.Tool, tool.Account, tool.Now.Account, app.displayPath(tool.Now.Directory))
		case tool.Result == constants.PinToolBind:
			reportf("%s: account %s", tool.Tool, tool.Account)
		case above:
			reportf("%s: account %s with no saved login, replacing account %s from the binding of %s", tool.Tool, tool.Account, tool.Now.Account, app.displayPath(tool.Now.Directory))
		default:
			reportf("%s: account %s, with no saved login", tool.Tool, tool.Account)
		}
	}
	for _, kept := range report.CompanionKept {
		reportf("%s stays as the binding of %s sets it", kept.Name, app.displayPath(kept.Directory))
	}
	return constants.ExitOK
}

// planPinCreate plans binding the current directory, which has no binding of its
// own, to profileName in mode. It writes nothing, takes no lock and opens no
// secret backend; the guarded apply runs it again before and under the pin lock.
func (app *App) planPinCreate(ctx context.Context, profileName, mode string) (pinCreatePlan, error) {
	if err := app.requireConfig(); err != nil {
		return pinCreatePlan{}, err
	}
	bind, known := bindModeFor(mode)
	if !known {
		return pinCreatePlan{}, errf(constants.ExitError, "unknown per-directory bind kind %q", mode)
	}
	dir, err := cwdAbs()
	if err != nil {
		return pinCreatePlan{}, err
	}
	if samePath(dir, app.Env.Home) || samePath(filepath.Join(dir, fragmentRelPath), app.Paths.MiseGlobalFragmentFile()) {
		return pinCreatePlan{}, errf(constants.ExitUnsafeRefused,
			"kae does not bind the home directory: its fragment path is kae's global mise fragment")
	}
	if err := checkFirstBindingLayout(); err != nil {
		return pinCreatePlan{}, err
	}
	targets, _, err := app.resolveTargets(oneToolForm{verb: hintPin, flags: pinModeFlag(mode)}, "all", profileName)
	if err != nil {
		return pinCreatePlan{}, err
	}
	pinID := paths.PinID(dir)
	entries := app.modeIsolationEntries(bind, targets, pinID)
	managedDir := ""
	for i, e := range entries {
		if e.Warning != "" {
			continue
		}
		managed, err := app.claudePinUsesManaged(ctx, dir, e.Tool, e.Account, fragmentInfo{})
		if err != nil {
			return pinCreatePlan{}, err
		}
		if managed {
			// Read without a lease or the secret backend, as planRebind does.
			entry, err := app.resolveClaudeAdoption(ctx, e.Account, claudeIdentityRecorded)
			if err != nil {
				return pinCreatePlan{}, err
			}
			entries[i].CredDir, managedDir = entry.dir, entry.dir
		}
	}
	companions, redactions, _, err := app.companionPlan(profileName)
	if err != nil {
		return pinCreatePlan{}, err
	}
	fragment := renderDirFragment(profileName, mode, entries, companionFragmentLines(companions), redactions)

	bindings := app.bindingsAt(dir)
	now := func(tool string) pinToolPlace {
		for _, b := range bindings {
			if account := b.info.Accounts[tool]; account != "" {
				return pinToolPlace{Source: constants.PinToolSourceBinding, Directory: b.dir, Account: account}
			}
		}
		return pinToolPlace{Source: constants.PinToolSourceHome}
	}

	tools := make([]pinCreateTool, 0, len(entries))
	writes := []pinWrite{{Path: app.Paths.PinRecordFile(pinID), Kind: constants.PinWriteRecord}}
	var links []pinWrite
	stores := map[string]string{}
	captures := map[string]pinCreateCapture{}
	bindable := false
	toolConfig := map[string]config.Tool{}
	for _, entry := range entries {
		toolConfig[entry.Tool] = app.Config.Tools[entry.Tool]
		row := pinCreateTool{
			Tool: constants.Must[constants.ToolName](entry.Tool), Account: entry.Account, Now: now(entry.Tool),
		}
		if entry.Warning != "" {
			row.Result, row.After = constants.PinToolNotSupported, row.Now
			tools = append(tools, row)
			continue
		}
		row.After = pinToolPlace{Source: constants.PinToolSourceBinding, Directory: dir, Account: entry.Account}
		stores[entry.Tool] = entry.Dir
		writes = append(writes, pinWrite{Path: entry.Dir, Kind: constants.PinWriteStore})
		links = append(links, pinWrite{Path: filepath.Join(dir, storeLinkRelPath(entry.Tool)), Kind: constants.PinWriteStoreLink})
		row.Store = constants.PinStoreNew
		if dirExists(entry.Dir) {
			row.Store = constants.PinStoreExisting
		}
		row.Result = constants.PinToolNoSavedLogin
		acc, found, err := account.Load(app.Paths.AccountDir(entry.Tool, entry.Account))
		if err != nil {
			return pinCreatePlan{}, err
		}
		if found {
			if err := validateRebindCapture(acc, entry.Tool, entry.Account); err != nil {
				return pinCreatePlan{}, err
			}
			artifacts := make(map[string]rebindReviewArtifact, len(acc.Artifacts))
			for name, artifact := range acc.Artifacts {
				artifacts[name] = rebindReviewArtifact{Kind: artifact.Kind, Present: artifact.Present}
			}
			captures[entry.Tool] = pinCreateCapture{CapturedAt: acc.CapturedAt, Artifacts: artifacts}
			if name := credentialArtifactName(entry.Tool); name == "" || acc.Artifacts[name].Present {
				row.Result = constants.PinToolBind
				bindable = true
				// A managed login is only read.
				if entry.CredDir != "" && entry.CredDir != managedDir {
					writes = append(writes, pinWrite{Path: entry.CredDir, Kind: constants.PinWriteCredentialStore})
				}
			}
		}
		tools = append(tools, row)
	}
	if !bindable {
		return pinCreatePlan{}, errf(constants.ExitUnsafeRefused,
			"profile %s has no saved login for a tool kae can bind here; save one with kae add first", profileName)
	}
	// A tool this binding does not set stays on the nearest binding above that
	// binds it: mise merges nested fragments one variable at a time.
	for _, tool := range constants.Tools {
		if slices.ContainsFunc(entries, func(e isolationEntry) bool { return e.Tool == tool }) {
			continue
		}
		if place := now(tool); place.Source == constants.PinToolSourceBinding {
			tools = append(tools, pinCreateTool{
				Tool: constants.Must[constants.ToolName](tool), Result: constants.PinToolKeptAbove, Now: place, After: place,
			})
		}
	}

	companionEnv := make([]string, 0, len(companions))
	for _, entry := range companions {
		companionEnv = append(companionEnv, entry.EnvVar)
		if companionConfigVar(entry.EnvVar) && entry.Lookup == nil {
			writes = append(writes, pinWrite{Path: entry.Value, Kind: constants.PinWriteCompanionConfig})
		}
	}
	writes = append(writes, pinWrite{Path: filepath.Join(dir, fragmentRelPath), Kind: constants.PinWriteFragment})
	writes = append(writes, links...)
	exclude := locateGitExclude(ctx, dir)
	report := pinCreatePreview{
		SchemaVersion: constants.SchemaVersion, OK: true, DryRun: true,
		Directory: dir, Profile: profileName, Mode: reportedPinMode(mode),
		Tools: tools, CompanionEnv: companionEnv, CompanionKept: keptCompanionEnv(bindings, companionEnv),
		Writes: writes, GitExclude: plannedGitExclude(exclude),
	}
	governing := make([]pinCreateGoverning, 0, len(bindings))
	for _, b := range bindings {
		governing = append(governing, pinCreateGoverning{Directory: b.dir, PinID: b.pinID, Info: b.info})
	}
	if len(bindings) > 0 {
		above := bindings[0]
		report.GoverningBinding = &pinGoverningBinding{
			Directory: above.dir, Profile: above.info.Profile, Mode: reportedPinMode(above.info.Mode),
			Accounts: maps.Clone(above.info.Accounts),
		}
	}
	device, inode, err := directoryIdentity(dir)
	if err != nil {
		return pinCreatePlan{}, err
	}
	input := pinCreateReviewInput{
		Report: report, Fragment: sha256.Sum256([]byte(fragment)), Device: device, Inode: inode,
		Paths: app.Paths, ConfigPath: app.ConfigPath, Home: app.Env.Home,
		Profile: app.Config.Profiles[profileName], EnabledTools: app.enabledTools(), ToolConfig: toolConfig,
		Backend: app.Config.Security.SecretBackend, ClaudeDriver: app.Env.Getenv(constants.EnvKaeClaudeDriver),
		CompanionEnv: companions, Redactions: redactions, Stores: stores, Captures: captures, Governing: governing,
	}
	data, err := json.Marshal(input)
	if err != nil {
		return pinCreatePlan{}, err
	}
	digest := sha256.Sum256(data)
	report.ReviewDigest = hex.EncodeToString(digest[:])
	return pinCreatePlan{Report: report, Fragment: fragment, Device: device, Inode: inode, Exclude: exclude}, nil
}

// companionConfigVar reports whether name is the variable of a companion whose
// configuration file kae writes (the git-config kind).
func companionConfigVar(name string) bool {
	for _, spec := range companion.All() {
		if spec.Kind == companion.KindGitConfig && spec.FileEnvVar == name {
			return true
		}
	}
	return false
}

// keptCompanionEnv is each companion variable a bound directory above sets and
// setting does not: the nearest such directory keeps setting it here.
func keptCompanionEnv(bindings []*governingBinding, setting []string) []pinKeptEnv {
	known := map[string]bool{}
	for _, spec := range companion.All() {
		if spec.FileEnvVar != "" {
			known[spec.FileEnvVar] = true
		}
		for _, knob := range spec.Knobs {
			if knob.EnvVar != "" {
				known[knob.EnvVar] = true
			}
		}
	}
	seen := map[string]bool{}
	for _, name := range setting {
		seen[name] = true
	}
	var kept []pinKeptEnv
	for _, b := range bindings {
		var doc struct {
			Env map[string]any `toml:"env"`
		}
		// An unreadable fragment above was already warned about by bindingsAt and
		// applies nothing kae can name.
		if _, err := toml.DecodeFile(filepath.Join(b.dir, fragmentRelPath), &doc); err != nil {
			continue
		}
		names := slices.Sorted(maps.Keys(doc.Env))
		for _, name := range names {
			if known[name] && !seen[name] {
				seen[name] = true
				kept = append(kept, pinKeptEnv{Name: name, Directory: b.dir})
			}
		}
	}
	return kept
}

// checkFirstBindingLayout refuses a directory a first binding must not write in:
// one with a fragment of any content (readable or not), a pre-v0.7.2 block in
// .mise.toml, or a fragment parent that is not a real directory, through which
// the fragment would land outside the directory.
func checkFirstBindingLayout() error {
	for _, parent := range []string{".config", filepath.Join(".config", "mise"), filepath.Dir(fragmentRelPath)} {
		info, err := os.Lstat(parent)
		if errors.Is(err, os.ErrNotExist) {
			break
		}
		if err != nil || !info.IsDir() {
			return errf(constants.ExitUnsafeRefused,
				"%s is not a plain directory, so kae will not write this directory's binding through it", parent)
		}
	}
	if _, err := os.Lstat(fragmentRelPath); !errors.Is(err, os.ErrNotExist) {
		return errf(constants.ExitUnsafeRefused,
			"this directory already has a binding; preview a change to one tool with: kae pin --dry-run <tool> <account>")
	}
	data, err := os.ReadFile(".mise.toml")
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return errf(constants.ExitUnsafeRefused, "could not read .mise.toml to check for an older kagikae block")
	}
	if _, _, found := cutMiseBlock(string(data)); found {
		return errf(constants.ExitUnsafeRefused,
			".mise.toml has an older kagikae block; remove it with kae unpin before binding this directory")
	}
	return nil
}

// directoryIdentity is the device and inode of dir, which tell a directory that
// was removed and created again at the same path from the reviewed one. The
// working directory must be dir too: the fragment is written relative to it, so a
// path re-created under a process still inside the old directory is refused.
func directoryIdentity(dir string) (int64, uint64, error) {
	cwd, err := os.Stat(".")
	if err != nil {
		return 0, 0, err
	}
	named, err := os.Stat(dir)
	if err != nil {
		return 0, 0, err
	}
	if !os.SameFile(cwd, named) {
		return 0, 0, errPinPlanChanged()
	}
	stat, ok := named.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, errf(constants.ExitUnsupported, "this platform does not report a directory's identity")
	}
	return int64(stat.Dev), stat.Ino, nil
}

// checkDirectory is the last check before a guarded first binding writes its
// fragment: still no fragment, the same layout, and the reviewed directory both at
// its path and as the working directory.
func (plan *pinCreatePlan) checkDirectory() error {
	if err := checkFirstBindingLayout(); err != nil {
		return errPinPlanChanged()
	}
	device, inode, err := directoryIdentity(plan.Report.Directory)
	if err != nil || device != plan.Device || inode != plan.Inode {
		return errPinPlanChanged()
	}
	return nil
}

// plannedGitExclude is the preview's account of where the binding's ignore rules
// go, from the same answer the apply records them with (recordGitExclude).
func plannedGitExclude(loc gitExcludeLocation) pinGitExclude {
	switch {
	case !loc.ran:
		return pinGitExclude{State: constants.PinGitExcludeNoRepository}
	case loc.err != nil:
		return pinGitExclude{State: constants.PinGitExcludeUnknown}
	default:
		return pinGitExclude{State: constants.PinGitExcludeWillRecord, File: loc.file}
	}
}

func guardedPinCreate(ctx context.Context, opts commonOpts, parsed *flag.FlagSet, profileName, expected string, newApp func(string) *App) int {
	mode, err := pinCreateMode(parsed)
	if err != nil {
		return refusePinCreate(pinCreateApplyReport{}, exitOf(err), err.Error())
	}
	dryRun := false
	parsed.Visit(func(f *flag.Flag) { dryRun = dryRun || f.Name == "dry-run" })
	if dryRun {
		return refusePinCreate(pinCreateApplyReport{}, constants.ExitUsage, "guarded binding takes -s or -i only, without preview, --tree or --no-link")
	}
	return runGuardedPinCreate(ctx, func() *App { return newApp(opts.ConfigPath) }, profileName, mode, expected)
}

// runGuardedPinCreate applies a reviewed first binding: it plans again before the
// pin lock and under it, binds through bindDirectory with the reviewed plan, and
// reads the fragment back.
func runGuardedPinCreate(ctx context.Context, load func() *App, profileName, mode, expected string) int {
	if !validReviewDigest(expected) {
		return refusePinCreate(pinCreateApplyReport{}, constants.ExitUsage, "invalid binding review digest")
	}
	app := load()
	precheck, err := app.planPinCreate(ctx, profileName, mode)
	if err != nil {
		return refusePinCreate(pinCreateApplyReport{}, exitOf(err), "could not confirm the reviewed directory binding")
	}
	plan := precheck.Report
	reply := pinCreateApplyReport{Directory: plan.Directory, Profile: plan.Profile, Mode: plan.Mode}
	if plan.ReviewDigest != expected {
		return refusePinCreate(reply, constants.ExitUnsafeRefused, "directory binding plan changed; preview again")
	}
	pinLock, err := app.acquirePinLock(plan.Directory)
	if err != nil {
		return refusePinCreate(reply, exitOf(err), "could not lock the reviewed directory")
	}
	defer pinLock.Release()

	lockedApp := load()
	reviewed, err := lockedApp.planPinCreate(ctx, profileName, mode)
	if err != nil || reviewed.Report.ReviewDigest != expected || reviewed.Report.Directory != plan.Directory ||
		lockedApp.Paths.LocksDir() != app.Paths.LocksDir() {
		return refusePinCreate(reply, constants.ExitUnsafeRefused, "directory binding plan changed; preview again")
	}
	progress, err := lockedApp.bindDirectory(ctx, plan.Directory, profileName, mode, false, &reviewed)
	if err != nil {
		// The cause is kae's own English message, which names no secret.
		if !progress.wrote {
			return refusePinCreate(reply, exitOf(err), "nothing was written: "+err.Error())
		}
		if _, statErr := os.Lstat(filepath.Join(plan.Directory, fragmentRelPath)); errors.Is(statErr, os.ErrNotExist) {
			reply.Outcome = constants.PinCreateNotBound
			return finishPinCreate(reply, exitOf(err), "the directory was not bound ("+err.Error()+"); preview again before retrying")
		}
		return uncertainPinCreate(reply, exitOf(err))
	}
	binding, exists, err := readFragmentWith(plan.Directory, func(content string) (fragmentInfo, error) {
		if content != reviewed.Fragment {
			return fragmentInfo{}, errf(constants.ExitUnsafeRefused, "invalid directory binding metadata")
		}
		return parseDirFragment(content), nil
	})
	if err != nil || !exists || binding.Profile != plan.Profile || binding.Mode != string(plan.Mode) {
		return uncertainPinCreate(reply, constants.ExitError)
	}
	reply.SchemaVersion, reply.OK, reply.Outcome = constants.SchemaVersion, true, constants.PinCreateApplied
	reply.Binding = &bindingResult{Mode: reportedPinMode(binding.Mode), Profile: binding.Profile, Accounts: binding.Accounts}
	switch {
	case progress.excludeFile != "":
		reply.GitExclude = constants.PinGitExcludeRecorded
	case plan.GitExclude.State == constants.PinGitExcludeNoRepository:
		reply.GitExclude = constants.PinGitExcludeResultNoRepository
	default:
		reply.GitExclude = constants.PinGitExcludeNotRecorded
	}
	return encodeJSON(reply)
}

func refusePinCreate(report pinCreateApplyReport, exit int, message string) int {
	report.Outcome = constants.PinCreateRefused
	return finishPinCreate(report, exit, message)
}

func uncertainPinCreate(report pinCreateApplyReport, exit int) int {
	report.Outcome = constants.PinCreateIndeterminate
	return finishPinCreate(report, exit, "directory binding may have made changes; read the binding before retrying")
}

func finishPinCreate(report pinCreateApplyReport, exit int, message string) int {
	return finishGuardedApply(&report, exit, message)
}

func (r *pinCreateApplyReport) setFailure(exit int, message string) {
	r.SchemaVersion = constants.SchemaVersion
	r.ErrorCode, r.Message = constants.ErrorCode(exit), message
}
