package cmd

import (
	"context"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/artifact"
	"github.com/webkaz-labs/kagikae/internal/backup"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/envprofile"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/secret"
)

// Run environments selected by kae run's -s / -i / --env flags.
const (
	runModeDefault      = ""
	runModeShared       = "shared"   // temporary login in the real home
	runModeIsolated     = "isolated" // the global isolated home, shared with kae use -i
	runModeEnv          = "env"      // inject env-profile vars only
	runModeSharedConfig = "shared-config"
	runModeRelink       = "relink-shared-config"
)

// cmdRun executes a child command with a temporarily applied account:
//
//	kae run [-s|-i|--env] [-P <profile>] <tool|all> <name> -- <cmd...>
//	kae run [-s|-i|--env] <profile> -- <cmd...>
//
// A single Claude or Codex account defaults to --shared-config.
// -s runs against the real home (backup → apply → run → recapture →
// restore, lock held the whole run); -i runs in the per-account global isolated
// home shared with kae use -i (shared lifecycle lock, no live-store tool lock or
// mutation — it can still write the account snapshot when materializing that home harvests a newer
// credential out of it); --env injects the env-profile vars only. On success the child's exit code is returned verbatim;
// kae's own exit codes apply only to failures before the child starts (and to a
// failed restore afterwards) and to a run a signal stopped (docs/CLI.md § kae run
// Semantics). The child owns stdio, so --json affects only kae's
// error reports.
func cmdRun(ctx context.Context, args []string, newApp func(string) *App) int {
	kaeArgs, childCmd := splitAtDashDash(args)
	// childCmd may be empty: for a single-tool target it defaults to that tool's
	// binary (resolved in runRun once the target is known); a profile/all target
	// or a binary-less tool still requires an explicit -- <cmd>.
	// --mode was removed in v0.8.0 (hard break); give a targeted pointer rather
	// than the flag package's "not defined" dump.
	takesValue := valueTakingFlags("--profile", "P", "--pass-env", "--pid", "--thread", "--resume")
	flags, positionals := splitValueArgs(kaeArgs, takesValue)
	var dryRun, resume, repeatedResume, removedMode, bareDash bool
	for i := 0; i < len(flags); i++ {
		a := flags[i]
		bareDash = bareDash || a == "-"
		name, value, hasValue, _ := splitFlagArg(a)
		switch name {
		case "dry-run":
			on, err := strconv.ParseBool(value)
			dryRun = dryRun || !hasValue || err != nil || on
		case "resume":
			repeatedResume = resume
			resume = true
		case "mode":
			removedMode = true
		}
		if takesValue[a] {
			if i+1 == len(flags) && (a == "--resume" || a == "-resume") {
				flags[i] = a + "="
			} else {
				i++
			}
		}
	}
	jsonPreview := dryRun && resume && jsonModeArgs(append([]string{"run"}, flags...))
	if removedMode {
		const removedModeMessage = "kae run --mode was removed in v0.8.0; use -s (real home), -i (isolated home), or --env instead"
		if jsonPreview {
			return finish(commonOpts{Format: formatJSON}, errf(constants.ExitUsage, removedModeMessage))
		}
		return usageError(removedModeMessage)
	}
	var v runFlagValues
	opts, ok := parseCommonWithFlagErrors("run", flags, true, jsonPreview, func(fs *flag.FlagSet) {
		registerRunFlags(fs, &v)
	})
	if !ok {
		return constants.ExitUsage
	}
	if jsonPreview {
		opts.Format = formatJSON
	}
	if resume && (bareDash || dryRun && !opts.DryRun) {
		return finish(opts, errf(constants.ExitUsage, "invalid command-line flags"))
	}
	runMode, err := resolveRunMode(v.shared, v.isolated, v.envMode, v.sharedConfig, v.relink)
	if err != nil {
		return finish(opts, err)
	}
	invalidResume := repeatedResume || v.status || v.force || v.noPrompt || opts.Yes || opts.DryRun
	incompatible := invalidResume || v.resume == nil || v.replace || opts.Format != formatText
	managedHeadless := v.headless && v.replace && v.resume == nil
	if v.headless && (invalidResume || v.switchOnExit || v.terminalLocal || !managedHeadless && incompatible) {
		return finish(opts, headlessUsage())
	}
	if v.switchOnExit && incompatible {
		return finish(opts, switchOnExitUsage())
	}
	// --connection-status and --resume return before runRun, which checks the
	// target.
	if v.managedLogin && (runMode != runModeIsolated || v.status || v.resume != nil) {
		return finish(opts, managedLoginUsageError())
	}
	if v.status {
		return runCodexStatusArgs(ctx, opts, v, runMode, positionals, childCmd, newApp)
	}
	if v.force && v.resume == nil {
		return finish(opts, runForceUsageError())
	}
	if v.pid != nil || v.thread != nil {
		return finish(opts, errf(constants.ExitUsage, "run --pid and --thread require --connection-status").withReason(constants.RunReasonUnsupportedOption))
	}
	for _, name := range v.passEnv {
		if !envprofile.ValidCodexTerminalEnvName(name) {
			return finish(opts, errf(constants.ExitUsage, "run --pass-env requires a permitted environment variable name").withReason(constants.RunReasonUnsupportedOption))
		}
		if !slices.Contains(opts.RunPassEnv, name) {
			opts.RunPassEnv = append(opts.RunPassEnv, name)
		}
	}
	target, name, ok := runTargetArgs(v.profile, positionals)
	if managedHeadless {
		if !ok || len(v.passEnv) != 0 || (runMode != runModeDefault && runMode != runModeSharedConfig) {
			return finish(opts, headlessUsage())
		}
		id, child, err := managedHeadlessChild(target, name, childCmd)
		if err != nil {
			return finish(opts, err)
		}
		opts.RunResume, childCmd = id, child
	} else if v.resume != nil {
		resumeChild, err := runResumeChild(v, runMode, target, name, childCmd)
		if err != nil {
			return finish(opts, err)
		}
		runMode, childCmd = runModeSharedConfig, resumeChild
		opts.RunResume = resumeChild[len(resumeChild)-1]
		if resumeChild[0] != constants.ToolClaude && v.force {
			return finish(opts, runForceUsageError())
		}
	} else if !ok {
		return usageLine("run [-s|-i|--env] [-P <profile>] <tool|all> <name> -- <cmd...> | run [-s|-i|--env] <profile> -- <cmd...> | run [--exec] --shared-config <claude|codex> <account> [-- <cmd...>] | run --resume <uuid> <claude|codex> <account> | run --relink-shared-config [--dry-run] claude <account>")
	}
	opts.RunNoPrompt, opts.RunExec, opts.RunTerminalLocal = v.noPrompt, v.replace, v.terminalLocal
	opts.RunManagedLogin = v.managedLogin
	opts.Force = v.force
	if v.headless {
		return runHeadless(ctx, opts, newApp(opts.ConfigPath), name, childCmd)
	}
	if v.switchOnExit {
		if childCmd[0] == constants.ToolCodex && !v.terminalLocal {
			return finish(opts, switchOnExitUsage())
		}
		return runSwitchOnExit(ctx, opts, newApp, name, childCmd)
	}
	app := newApp(opts.ConfigPath)
	if v.resume != nil && opts.DryRun {
		return previewRunResume(ctx, app, opts, v, name, childCmd)
	}
	return runRun(ctx, app, opts, runMode, target, name, childCmd)
}

func runForceUsageError() *cmdError {
	return errf(constants.ExitUsage, "run --force requires --resume with a Claude account").withReason(constants.RunReasonUnsupportedOption)
}

const managedLoginUsage = "run --managed-login requires -i and an explicit Claude account"

func managedLoginUsageError() *cmdError {
	return errf(constants.ExitUsage, managedLoginUsage).withReason(constants.RunReasonUnsupportedOption)
}

func runResumeChild(v runFlagValues, runMode, target, account string, child []string) ([]string, error) {
	id := *v.resume
	if !runner.ValidCodexThreadID(id) {
		return nil, errf(constants.ExitUsage, "run --resume requires a conversation UUID").
			withReason(constants.RunReasonInvalidResumeID)
	}
	tool, err := resolveToolArg(target)
	if err != nil || (tool != constants.ToolClaude && tool != constants.ToolCodex) || !config.ValidFileName(account) ||
		(runMode != runModeDefault && runMode != runModeSharedConfig) || child != nil || len(v.passEnv) != 0 ||
		(v.noPrompt && tool != constants.ToolClaude) || (v.terminalLocal && tool != constants.ToolCodex) {
		return nil, errf(constants.ExitUsage, "run --resume requires a Claude or Codex account on the shared-config route; use an explicit child command for other launch options").
			withReason(constants.RunReasonUnsupportedOption)
	}
	if tool == constants.ToolClaude {
		return []string{tool, "--resume", id}, nil
	}
	id = strings.ToLower(id)
	if v.terminalLocal {
		return []string{tool, "resume", id}, nil
	}
	return []string{tool, "--no-daemon", "resume", id}, nil
}

// runResumePreview is `kae run --resume --dry-run --json`: the route and
// conversation record a resume would use.
type runResumePreview struct {
	SchemaVersion      int    `json:"schema_version"`
	OK                 bool   `json:"ok"`
	DryRun             bool   `json:"dry_run"`
	Tool               string `json:"tool"`
	Account            string `json:"account"`
	Route              string `json:"route"`
	ConversationID     string `json:"conversation_id"`
	NoPrompt           bool   `json:"no_prompt"`
	ConversationStore  string `json:"conversation_store"`
	ConversationRecord string `json:"conversation_record"`
	// Action is set for Codex.
	Action constants.ResumeAction `json:"action,omitempty"`
	// AccountChoice is set for Claude.
	AccountChoice *claudeResumeChoice `json:"account_choice,omitempty"`
}

func (app *App) resumeAccount(ctx context.Context, tool, name string) (account.Account, error) {
	if err := app.requireConfig(); err != nil {
		return account.Account{}, err
	}
	registered, err := app.readAccountMetadata(ctx, tool, name)
	if err != nil || registered.Tool != tool || registered.Name != name {
		return account.Account{}, app.errAccountRecord(tool, name, err)
	}
	if err := validateAccountSecretRefs(registered, tool, name); err != nil {
		return account.Account{}, err
	}
	captured, present := registered.Artifacts[credentialArtifactName(tool)]
	if !present || !captured.Present {
		return account.Account{}, errf(constants.ExitAuthMissing, "account %s/%s has no credential snapshot", tool, name).
			withReason(constants.RunAuthMissing)
	}
	if tool == constants.ToolCodex && captured.Kind != "" && captured.Kind != constants.KindFile {
		return account.Account{}, errf(constants.ExitUnsupported, "Codex --shared-config requires a captured ChatGPT file login")
	}
	return registered, nil
}

func previewRunResume(ctx context.Context, app *App, opts commonOpts, v runFlagValues, name string, child []string) int {
	tool := child[0]
	registered, err := app.resumeAccount(ctx, tool, name)
	if err != nil {
		return finish(opts, err)
	}
	route := runModeSharedConfig
	if tool == constants.ToolCodex {
		route = constants.RunConnectionDirect
		if v.terminalLocal {
			route = constants.RunConnectionTerminalLocal
		}
	}
	conversationID := child[len(child)-1]
	store, record, transcript := app.resumeRecord(tool, name, conversationID)
	var choice *claudeResumeChoice
	if tool == constants.ToolClaude {
		answer := app.resumeAccountChoice(ctx, name, transcript)
		choice = &answer
	}
	var action constants.ResumeAction
	if tool == constants.ToolCodex {
		action = app.previewCodexAction(ctx, registered, transcript, conversationID)
	}
	if opts.Format == formatJSON {
		return encodeJSON(runResumePreview{
			SchemaVersion: constants.SchemaVersion, OK: true, DryRun: true,
			Tool: tool, Account: name, Route: route, ConversationID: conversationID, NoPrompt: v.noPrompt,
			ConversationStore: store, ConversationRecord: record, Action: action, AccountChoice: choice,
		})
	}
	if action == constants.ResumeActionCopy {
		reportf("Would continue conversation %s in a copy with %s/%s via %s from the current directory, because it belongs to another account.", conversationID, tool, name, route)
	} else {
		reportf("Would reopen conversation %s with %s/%s via %s from the current directory.", conversationID, tool, name, route)
	}
	switch record {
	case constants.RunConversationRecordPresent:
		reportf("The destination history has a record of this conversation.")
	case constants.RunConversationRecordAbsent:
		reportf("The destination history has no record of this conversation.")
	default:
		reportf("Could not check the destination history for this conversation.")
	}
	if choice != nil {
		choice.print()
	}
	return constants.ExitOK
}

func (app *App) readAccountMetadata(ctx context.Context, tool, name string) (account.Account, error) {
	dataRoot, err := app.claudeNativeDataDir()
	if err != nil {
		return account.Account{}, err
	}
	roots := app.Paths
	roots.DataDir = dataRoot
	source := quotaSourceFile{root: app.claudeNativeData, allowMissingParent: true}
	data, err := source.read(ctx, filepath.Join(roots.AccountDir(tool, name), "account.toml"), true)
	if err != nil {
		return account.Account{}, err
	}
	return account.DecodeMetadata(data)
}

func runCodexStatusArgs(ctx context.Context, opts commonOpts, v runFlagValues, runMode string, positionals, childCmd []string, newApp func(string) *App) int {
	validAccount := false
	if len(positionals) == 2 && config.ValidFileName(positionals[1]) {
		tool, err := resolveToolArg(positionals[0])
		validAccount = err == nil && tool == constants.ToolCodex
	}
	launchOptions := v.profile != "" || runMode != runModeDefault || v.noPrompt || v.replace || v.terminalLocal || v.force || v.resume != nil || len(v.passEnv) > 0 || opts.DryRun
	if !validAccount || launchOptions || childCmd != nil {
		return finish(opts, errf(constants.ExitUsage, "run --connection-status requires codex <account> and accepts no launch options or child command").withReason(constants.RunReasonUnsupportedOption))
	}
	var pid uint64
	if v.pid != nil {
		var err error
		pid, err = strconv.ParseUint(*v.pid, 10, 31)
		if err != nil || pid == 0 {
			return finish(opts, errf(constants.ExitUsage, "run --pid requires a positive process ID"))
		}
	}
	var thread string
	if v.thread != nil {
		if !runner.ValidCodexThreadID(*v.thread) {
			return finish(opts, errf(constants.ExitUsage, "run --thread requires a Codex thread UUID"))
		}
		thread = strings.ToLower(*v.thread)
	}
	return newApp(opts.ConfigPath).runCodexConnectionStatus(ctx, opts, positionals[1], int(pid), thread)
}

// resolveRunMode validates the mutually-exclusive run-environment flags and
// reports the selected mode. An omitted mode is resolved once the target is known.
func resolveRunMode(shared, isolated, envMode, sharedConfig, relink bool) (string, error) {
	set := 0
	for _, v := range []bool{shared, isolated, envMode, sharedConfig, relink} {
		if v {
			set++
		}
	}
	if set > 1 {
		return "", errf(constants.ExitUsage, "at most one of -s/--shared, -i/--isolated, --env, --shared-config, --relink-shared-config may be set").
			withReason(constants.RunReasonUnsupportedOption)
	}
	switch {
	case relink:
		return runModeRelink, nil
	case shared:
		return runModeShared, nil
	case sharedConfig:
		return runModeSharedConfig, nil
	case isolated:
		return runModeIsolated, nil
	case envMode:
		return runModeEnv, nil
	default:
		return runModeDefault, nil
	}
}

// runTargetArgs resolves the (target, name) pair from the -P profile flag or the
// positionals. -P is sugar for `all <profile>` and takes no positional. Without
// it, two positionals are <tool|all> <name> and a lone one is a profile, as in
// `kae use <profile>`.
func runTargetArgs(profileFlag string, positionals []string) (target, name string, ok bool) {
	if profileFlag != "" {
		if len(positionals) != 0 {
			return "", "", false
		}
		return "all", profileFlag, true
	}
	switch len(positionals) {
	case 1:
		return "all", positionals[0], true
	case 2:
		return positionals[0], positionals[1], true
	}
	return "", "", false
}

// defaultChildCmd resolves the child command when kae run was given no
// -- <cmd>: a single-tool target runs that tool's upstream binary
// (claude→claude, cursor→cursor-agent, agy→agy). A profile/all target runs no
// single binary, and a tool with no launchable binary cannot be defaulted —
// both require an explicit -- <cmd>, named in the error.
func defaultChildCmd(targets []runTarget, profileName string) ([]string, error) {
	if profileName != "" || len(targets) != 1 {
		return nil, errf(constants.ExitUsage,
			"a profile target runs no single binary; name the command explicitly; run: kae run [-s|-i|--env] <tool|all> <name> -- <cmd...> or kae run [-s|-i|--env] <profile> -- <cmd...>")
	}
	tool := targets[0].Tool
	adp, err := adapter.ForTool(tool)
	if err != nil {
		return nil, err
	}
	bin := adp.Binary()
	if bin == "" {
		return nil, errf(constants.ExitUsage,
			"%s has no launchable binary; name the command explicitly; run: kae run %s %s -- <cmd...>",
			tool, tool, targets[0].Account)
	}
	return []string{bin}, nil
}

// splitAtDashDash separates kae's own arguments from the child command.
func splitAtDashDash(args []string) (kaeArgs, childCmd []string) {
	for i, arg := range args {
		if arg == "--" {
			return args[:i], args[i+1:]
		}
	}
	return args, nil
}

// targetsClaude reports whether a launch of targets points claude at a login.
func targetsClaude(targets []runTarget) bool {
	return slices.ContainsFunc(targets, func(t runTarget) bool { return t.Tool == constants.ToolClaude })
}

func runAccountEnv(targets []runTarget) string {
	if len(targets) != 1 {
		return constants.EnvKaeAccount
	}
	return constants.EnvKaeAccount + "=" + targets[0].Tool + "/" + targets[0].Account
}

// launchSharedConfigChild starts the child of a launch that points tool at a
// login. A launch that does not point claude hands the child the claude entry
// of a run kae is inside (keepClaudeRun).
func launchSharedConfigChild(ctx context.Context, opts commonOpts, tool string, env []string, locks []*lock.Lock, child []string) int {
	env = keepClaudeRun(ctx, env, tool == constants.ToolClaude)
	if opts.RunExec {
		return finish(opts, runner.ExecInteractive(ctx, env, locks, child[0], child[1:]...))
	}
	code, err := runner.RunInteractive(ctx, runner.Request{Name: child[0], Args: child[1:], Dir: callerDir(), Env: runner.Environ(env...)})
	if err != nil {
		return finish(opts, l10n.Errorf("run %s: %w", child[0], err))
	}
	return code
}

func runRun(ctx context.Context, app *App, opts commonOpts, runMode, target, name string, childCmd []string) int {
	if opts.DryRun && runMode != runModeRelink {
		return finish(opts, errf(constants.ExitUsage, "run --dry-run requires --resume or --relink-shared-config"))
	}
	if len(opts.RunPassEnv) > 0 {
		tool, err := resolveToolArg(target)
		if err != nil || tool != constants.ToolCodex || (runMode != runModeDefault && runMode != runModeSharedConfig) {
			return finish(opts, errf(constants.ExitUsage, "run --pass-env requires a Codex shared-config launch").withReason(constants.RunReasonUnsupportedOption))
		}
	}
	if err := app.requireConfig(); err != nil {
		return finish(opts, err)
	}
	// A shared run writes the live credentials; the other modes keep their own
	// handling of a tool they cannot serve, and --env never touches them.
	writesLive := runMode == runModeDefault || runMode == runModeShared
	targets, profileName, err := app.resolveTargets(oneToolForm{verb: hintRun, flags: runModeFlag(runMode), dropRefused: writesLive}, target, name)
	if err != nil {
		return finish(opts, err)
	}
	explicitAccount := profileName == "" && len(targets) == 1
	if runMode == runModeDefault {
		runMode = runModeShared
		if explicitAccount && (targets[0].Tool == constants.ToolClaude || targets[0].Tool == constants.ToolCodex) {
			runMode = runModeSharedConfig
			if targets[0].Tool == constants.ToolCodex && !opts.RunTerminalLocal && len(opts.RunPassEnv) == 0 {
				_, art, err := app.snapshotCredentialMetadata(constants.ToolCodex, targets[0].Account, credentialArtifactName(constants.ToolCodex))
				if err == nil && art.Kind == constants.KindKeychain {
					runMode = runModeIsolated
				}
			}
		}
	}
	claudeSharedConfig := runMode == runModeSharedConfig && explicitAccount && targets[0].Tool == constants.ToolClaude
	codexSharedConfig := runMode == runModeSharedConfig && explicitAccount && targets[0].Tool == constants.ToolCodex
	if opts.RunTerminalLocal && !codexSharedConfig {
		return finish(opts, errf(constants.ExitUsage, "run --terminal-local requires a Codex shared-config launch").withReason(constants.RunReasonUnsupportedOption))
	}
	if opts.RunNoPrompt && !claudeSharedConfig {
		err := errf(constants.ExitUsage, "run --no-prompt requires a Claude shared-config launch")
		if opts.RunTerminalLocal || len(opts.RunPassEnv) > 0 {
			err.withReason(constants.RunReasonUnsupportedOption)
		}
		return finish(opts, err)
	}
	if opts.RunExec && runMode != runModeSharedConfig {
		return finish(opts, errf(constants.ExitUsage, "run --exec requires a shared-config launch"))
	}
	if opts.RunManagedLogin && (runMode != runModeIsolated || !explicitAccount || targets[0].Tool != constants.ToolClaude) {
		return finish(opts, managedLoginUsageError())
	}
	if runMode == runModeSharedConfig && !claudeSharedConfig && !codexSharedConfig {
		return finish(opts, errf(constants.ExitUnsupported, "run --shared-config requires an explicit Claude or Codex account"))
	}
	if runMode == runModeRelink {
		if profileName != "" || len(targets) != 1 || targets[0].Tool != constants.ToolClaude || len(childCmd) != 0 {
			return finish(opts, errf(constants.ExitUsage, "run --relink-shared-config requires an explicit Claude account and accepts no child command"))
		}
		return app.runClaudeSharedConfig(ctx, opts, targets[0], nil, true)
	}
	if len(childCmd) == 0 {
		childCmd, err = defaultChildCmd(targets, profileName)
		if err != nil {
			return finish(opts, err)
		}
	}
	if claudeSharedConfig && opts.RunResume != "" {
		if err := app.checkResumeAccountChoice(ctx, opts, targets[0].Account, opts.RunResume); err != nil {
			return finish(opts, err)
		}
	}
	if runMode != runModeEnv && slices.ContainsFunc(targets, func(t runTarget) bool { return t.Tool == constants.ToolClaude }) {
		if err := app.prepareClaudeLaunch(ctx); err != nil {
			return finish(opts, err)
		}
	}
	switch runMode {
	case runModeShared:
		if err := app.refuseInsideLoginCopy(runTargetTools(targets)...); err != nil {
			return finish(opts, err)
		}
		code, err := app.runAuthTransaction(ctx, opts, targets, childCmd)
		if err != nil {
			return finish(opts, err)
		}
		return code
	case runModeIsolated:
		return app.runIsolatedChild(ctx, opts, targets, profileName != "", childCmd)
	case runModeSharedConfig:
		if codexSharedConfig {
			return app.runCodexSharedConfig(ctx, opts, targets[0], childCmd)
		}
		return app.runClaudeSharedConfig(ctx, opts, targets[0], childCmd, false)
	default: // runModeEnv
		return app.runEnvChild(ctx, opts, targets, childCmd)
	}
}

// runEnvChild injects each target's env-profile vars and runs the child. No
// home redirect and no lock — the live credential store is never touched.
func (app *App) runEnvChild(ctx context.Context, opts commonOpts, targets []runTarget, childCmd []string) int {
	be, err := app.secretBackend()
	if err != nil {
		return finish(opts, err)
	}
	var extraEnv []string
	for _, tgt := range targets {
		entries, err := app.envModeEnv(ctx, be, tgt.Tool, tgt.Account)
		if err != nil {
			return finish(opts, l10n.Errorf("%s: %w", tgt.Tool, err))
		}
		extraEnv = append(extraEnv, app.clearClaudeLoginBrowserEnv(tgt.Tool)...)
		extraEnv = append(extraEnv, entries...)
	}
	extraEnv = keepClaudeRun(ctx, append(extraEnv, runAccountEnv(targets)), targetsClaude(targets))
	code, err := runner.RunInteractive(ctx, runner.Request{Name: childCmd[0], Args: childCmd[1:], Dir: callerDir(), Env: runner.Environ(extraEnv...)})
	if err != nil {
		return finish(opts, l10n.Errorf("run %s: %w", childCmd[0], err))
	}
	return code
}

// runIsolatedChild points each supported target at the global isolated home
// shared with kae use -i. It holds the lifecycle readers and any Claude account
// lease until the child returns.
func (app *App) runIsolatedChild(ctx context.Context, opts commonOpts, targets []runTarget, fromProfile bool, childCmd []string) int {
	supported, err := isolatableTargets(targets, fromProfile, msgf("run -i (isolated home)"), "run -i")
	if err != nil {
		return finish(opts, err)
	}
	lifecycleLocks, err := app.acquireIsolationLifecycleReaders(runTargetTools(supported))
	if err != nil {
		return finish(opts, err)
	}
	defer releaseLocks(lifecycleLocks)
	be, err := app.secretBackend()
	if err != nil {
		return finish(opts, err)
	}
	// Resolve Claude contention before another target's preparation writes.
	claudeIndex := slices.IndexFunc(supported, func(target runTarget) bool { return target.Tool == constants.ToolClaude })
	var claudeHome string
	var launchLocks []*lock.Lock
	var managed claudeManagedCredential
	if claudeIndex >= 0 {
		target := supported[claudeIndex]
		parallel := app.claudeRunAllowsParallel()
		lease, prepare, err := app.acquireClaudeSharedRun(ctx, target.Account, !parallel)
		if err != nil {
			return finish(opts, err)
		}
		defer lease.Release()
		if opts.RunManagedLogin {
			managed, childCmd, err = app.beginClaudeManagedCredential(ctx, target.Account, childCmd, parallel)
			if err != nil {
				return finish(opts, err)
			}
			defer managed.lease.Release()
		}
		// Before preparation can harvest or write the account store, and again
		// for the home the child will use.
		if err := checkClaudeUserSecureStorage(ctx, app.Paths.GlobalIsolatedHomeDir(target.Tool, target.Account)); err != nil {
			return finish(opts, err)
		}
		if managed.active() {
			// The account store is not this route's credential: leave it,
			// and any legacy copy, unread and unwritten.
			claudeHome, err = managed.prepareHome(ctx, app, target.Account, lease, prepare, parallel)
		} else {
			claudeHome, err = app.prepareClaudeIsolatedRun(ctx, be, target, lease, prepare, parallel, fromProfile)
		}
		if err != nil {
			return finish(opts, err)
		}
		if err := checkClaudeUserSecureStorage(ctx, claudeHome); err != nil {
			return finish(opts, err)
		}
		launchLocks = append(lifecycleLocks, lease)
		if managed.active() {
			if err := managed.confirm(ctx, app, target.Account, claudeHome); err != nil {
				return finish(opts, err)
			}
			launchLocks = append(launchLocks, managed.lease)
		}
	}
	extraEnv := []string{runAccountEnv(targets)}
	type homeRow struct{ tool, account, home string }
	var rows []homeRow
	for i, tgt := range supported {
		home := claudeHome
		if i != claudeIndex {
			var err error
			home, err = app.prepareGlobalIsolatedHome(ctx, be, tgt.Tool, tgt.Account, fromProfile, dirCredentialBind)
			if err != nil {
				return finish(opts, l10n.Errorf("prepare isolated home for %s/%s: %w", tgt.Tool, tgt.Account, err))
			}
		}
		if tgt.Tool == constants.ToolCodex {
			extraEnv = append(extraEnv, codexOwnLoginEnv(home)...)
		} else {
			extraEnv = append(extraEnv, isolationEnvVar(tgt.Tool)+"="+home)
		}
		extraEnv = append(extraEnv, app.claudeLoginBrowserEnv(tgt.Tool, tgt.Account)...)
		// The credential variable too, and pointed at the account's own store rather
		// than at this home: the home is already per-account, but the *credential* has
		// to be the same copy every other binding of that account reads, or the child's
		// first refresh invalidates all of them. Without this line the child would look
		// for a credential under the home's own name and find none.
		if cred, ok := app.credentialEntry(tgt.Tool, tgt.Account); ok {
			if i == claudeIndex && managed.active() {
				// The selected managed generation by reference, instead of the
				// account store: the child keeps this home's settings and history.
				cred.dir = managed.dir
				extraEnv = append(extraEnv, managed.scopeEnv(tgt.Account, home)...)
			}
			extraEnv = append(extraEnv, cred.envVar+"="+cred.dir)
		}
		rows = append(rows, homeRow{tgt.Tool, tgt.Account, home})
	}
	// Confusion guard: name the shared home so it is never invisible that
	// run -i and kae use -i share one store per account.
	for _, r := range rows {
		infof("run -i: %s runs in %s\n  (shared with `kae use -i %s`; concurrent `kae use -s` in other shells is not blocked)",
			r.tool, r.home, r.account)
	}
	if managed.active() {
		infof("run -i: claude uses the managed login of %s from %s", supported[claudeIndex].Account, managed.dir)
	}
	if len(launchLocks) > 0 {
		ctx = runner.WithRunLocks(ctx, launchLocks...)
	}
	extraEnv = keepClaudeRun(ctx, extraEnv, targetsClaude(targets))
	code, err := runner.RunInteractive(ctx, runner.Request{Name: childCmd[0], Args: childCmd[1:], Dir: callerDir(), Env: runner.Environ(extraEnv...)})
	if managed.active() {
		// Still under the leases: the session may have signed the shared
		// credential in or out.
		managed.afterExit(ctx, app, supported[claudeIndex].Account)
	}
	if err != nil {
		return finish(opts, l10n.Errorf("run %s: %w", childCmd[0], err))
	}
	return code
}

// isolatableTargets splits targets into those with a home-isolation env var
// (returned) and those without. A tool without one is skipped with a warning
// when it came from a profile (fromProfile = true; claude/codex stay isolated),
// or returns an exit-5 error for a single explicit tool. modeDesc names the mode
// in the exit-5 message, as a message so it renders in the selected language;
// flagName names the surface (a command token) in the skip warning. An
// empty result with no error cannot occur — a profile of only unsupported tools
// returns exit 5.
func isolatableTargets(targets []runTarget, fromProfile bool, modeDesc message, flagName string) ([]runTarget, error) {
	var supported []runTarget
	for _, tgt := range targets {
		if isolationEnvVar(tgt.Tool) != "" {
			supported = append(supported, tgt)
			continue
		}
		if !fromProfile {
			return nil, errf(constants.ExitUnsupported,
				"%s has no home-isolation env var; %s supports claude and codex only", tgt.Tool, modeDesc)
		}
		warnf("%s has no home-isolation env var; it keeps the real home (%s isolates claude and codex only)",
			tgt.Tool, flagName)
	}
	if len(supported) == 0 {
		return nil, errf(constants.ExitUnsupported,
			"no tool in this profile supports home isolation; nothing to isolate")
	}
	return supported, nil
}

// prepareGlobalIsolatedHome materializes the per-account private home under
// isolation/global/<tool>/<account>/ (the captured credential written into it)
// and returns its path. Shared by kae use -i (runUseIsolated) and kae run -i so
// both point at the same home for a given account. The real ~/.<tool> and the
// global live credential store are never touched.
//
// The home becomes the tool's isolation env var (global_fragment.go), so it is
// a bound directory in exactly the sense writeDirCredential means: on a keychain
// platform the credential belongs in the item that home's environment resolves — which since v0.17.0 is the
// account's, not the home's (migratePreSplitHome, and the credential variable this
// function exports), not in a
// file the tool stops reading.
//
// fromProfile carries the same profile-vs-explicit split isolatableTargets
// applies to a tool with no isolation env var, and it lives here rather than in
// the callers so a third one cannot get it wrong: a tool resolved from a profile
// whose credential store cannot be scoped to a directory is warned about and
// still gets its home for everything else, while a tool the user named is the
// whole request and the error stands. The home is returned in the tolerated case
// too — it exists by then, and returning "" would set the isolation env var to
// the empty string.
func (app *App) prepareGlobalIsolatedHome(ctx context.Context, be secret.Backend, tool, account string, fromProfile bool, use dirCredentialUse) (string, error) {
	home := app.Paths.GlobalIsolatedHomeDir(tool, account)
	if err := os.MkdirAll(home, 0o700); err != nil {
		return "", l10n.Errorf("create global isolated home: %w", err)
	}
	// use -i calls this under the state lock.
	ctx = withOneSnapshotWait(ctx)
	// Held from the first write to the last, so a busy store refuses before the home's own
	// copy is moved.
	storeLock, err := app.acquireCredentialStoreLock(tool, account)
	if err != nil {
		return home, err
	}
	defer storeLock.Release()
	// Before the write, like the pin-level pass: a home bound before the credential
	// split still holds its own copy, and writing the snapshot over the account's
	// store without harvesting that one first is a logout.
	if use == dirCredentialBind {
		app.migratePreSplitHome(ctx, be, tool, account, home)
	}
	// Never a stale label: this home is keyed by the account, so anything in it was written
	// while bound to that account and a disagreement is a live login (modeLabelStale states
	// the same rule for the isolated bind mode).
	err = app.materializeLockedDirCredential(ctx, be, tool, account, home, false, use)
	if err != nil && fromProfile && warnUnisolatableCredential(err, tool, account) {
		err = nil
	}
	return home, err
}

// toolsToRestore decides, per copied tool, whether run -s's post-child restore should
// put the pre-child copy of its credential back (restoreWouldKillNewerLogin says when
// not), and warns about each tool it leaves alone. recaptured holds the tools whose
// recapture filed the live login into the account snapshot.
func (app *App) toolsToRestore(ctx context.Context, be secret.Backend,
	meta backup.Meta, copied []toolPlan, recaptured map[string]bool,
) map[string]bool {
	restore := make(map[string]bool, len(copied))
	for _, plan := range copied {
		if app.restoreWouldKillNewerLogin(ctx, be, meta, plan, recaptured[plan.Tool]) {
			// Warned before the write it replaces, as every warning on this path is.
			if _, ok := loginDaterFor(plan.Tool); ok {
				warnf("%s refreshed its login during the run and %s/%s was already the active account, so the live %s login stays as the child left it; backup %s holds the older one, which %s may be unable to refresh",
					plan.Tool, plan.Tool, plan.Account, plan.Tool, meta.ID, plan.Tool)
				continue
			}
			warnf("%s refreshed its credential during the run and %s/%s was already the active "+
				"account, so restoring backup %s would put back a copy %s can no longer refresh; leaving "+
				"the live %s credential as the child left it",
				plan.Tool, plan.Tool, plan.Account, meta.ID, plan.Tool, plan.Tool)
			continue
		}
		restore[plan.Tool] = true
	}
	return restore
}

// runTarget is one tool/account pair resolved from CLI arguments.
type runTarget struct {
	Tool    string
	Account string
}

// hintVerb is the command whose one-tool form an undefined-profile hint spells.
type hintVerb int

const (
	hintUse hintVerb = iota
	hintRun
	hintPin
)

// oneToolForm is what resolveTargets needs to word that hint for the command the
// user typed: the verb, the mode flags they gave it (spelled as typed, so the hint
// does not drop -i), and for a pin whether this directory is already bound.
type oneToolForm struct {
	verb  hintVerb
	flags string
	bound bool
	// dropRefused makes a profile resolution drop, with one warning, each tool
	// whose adapter refuses it as a whole (adapter.WholeToolRefuser), for the
	// operations that would write that tool's live credential. An explicit
	// tool/account is never dropped, so it reaches its refusal (exit 5).
	dropRefused bool
}

// spell joins the non-empty words of a command line.
func spell(words ...string) string {
	kept := words[:0:0]
	for _, w := range words {
		if w != "" {
			kept = append(kept, w)
		}
	}
	return strings.Join(kept, " ")
}

// runModeFlag is the flag a run mode is selected with ("" for the default).
func runModeFlag(runMode string) string {
	switch runMode {
	case runModeShared:
		return "-s"
	case runModeIsolated:
		return "-i"
	case runModeEnv:
		return "--env"
	case runModeSharedConfig:
		return "--shared-config"
	case runModeRelink:
		return "--relink-shared-config"
	}
	return ""
}

// pinModeFlag is the flag a pin bind mode is selected with ("" for the default).
func pinModeFlag(mode string) string {
	switch mode {
	case modeIsolated:
		return "-i"
	case modeTree:
		return "-t"
	}
	return ""
}

// profileThenPinRemedy is the way to bind one tool's account in a directory that
// has no binding: a profile holding the pair, then a pin of that profile.
// pinCommand is the pin command as the caller spells it ("kae pin", "kae pin -i").
func profileThenPinRemedy(tool, accountName, pinCommand string) message {
	return msgf("kae profile set <profile> %s %s, then: %s <profile>", tool, accountName, pinCommand)
}

// command is the command line that targets one tool's account. Inside a bound
// directory a pin is `kae pin <tool> <account>`, which re-binds that one tool; a
// new profile pinned there would replace the whole binding. Outside one it is the
// profile that binds it. The result is a string or, when it carries words of its
// own, a message, so either fills a hint's %s.
func (f oneToolForm) command(tool, accountName string) any {
	switch f.verb {
	case hintRun:
		return spell("kae run", f.flags, tool, accountName)
	case hintPin:
		if f.bound {
			return spell("kae pin", tool, accountName)
		}
		return profileThenPinRemedy(tool, accountName, spell("kae pin", f.flags))
	}
	return spell("kae use", f.flags, tool, accountName)
}

// oneToolHint ends the undefined-profile error when name is not a profile but is
// a tool (or a unique prefix of one) or a captured account name: a lone name is
// always read as a profile, so `kae use main` and `kae use claude` otherwise end
// without the `<tool> <account>` form that does what was meant. It is empty for
// any other name.
func (app *App) oneToolHint(form oneToolForm, name string) message {
	if tool, err := resolveToolArg(name); err == nil && constants.IsTool(tool) {
		return msgf("; %q is a tool, not a profile; to target one tool's account, run: %s",
			name, form.command(tool, "<account>"))
	}
	if !config.ValidName(name) {
		return message{}
	}
	var tools []string
	for _, tool := range constants.Tools {
		if _, found, err := account.Load(app.Paths.AccountDir(tool, name)); err == nil && found {
			tools = append(tools, tool)
		}
	}
	if len(tools) == 0 {
		return message{}
	}
	tool := "<tool>"
	if len(tools) == 1 {
		tool = tools[0]
	}
	return msgf("; %q is an account name, not a profile; to target it on one tool, run: %s",
		name, form.command(tool, name))
}

func runTargetTools(targets []runTarget) []string {
	tools := make([]string, 0, len(targets))
	for _, target := range targets {
		tools = append(tools, target.Tool)
	}
	return tools
}

// resolveTargets expands <tool|all> <name> into concrete tool/account pairs. form
// is the command being run; it only words the hint on an undefined profile name
// (oneToolHint).
func (app *App) resolveTargets(form oneToolForm, target, name string) ([]runTarget, string, error) {
	if target == "all" {
		profile, ok := app.Config.Profiles[name]
		if !ok {
			return nil, "", errf(constants.ExitNotFound,
				"profile %q is not defined in %s%s%s", name, app.ConfigPath,
				didYouMean(name, app.Config.ProfileNames()), app.oneToolHint(form, name))
		}
		targets := []runTarget{}
		for _, tool := range app.enabledTools() {
			if accountName, mapped := profile.Accounts[tool]; mapped {
				targets = append(targets, runTarget{Tool: tool, Account: accountName})
			}
		}
		if len(targets) == 0 {
			return nil, "", errf(constants.ExitNotFound, "profile %q maps no enabled tools", name)
		}
		if form.dropRefused {
			refused := app.refusedTools(runTargetTools(targets), func(tool string, cause error) {
				warnf("skipping %s, which cannot be switched here (%v); the other tools are applied. To silence this, run: kae profile unset %s %s (or set enabled = false under [tools.%s])",
					tool, cause, name, tool, tool)
			})
			if len(refused) > 0 {
				targets = slices.DeleteFunc(targets, func(t runTarget) bool { return refused[t.Tool] != nil })
				if len(targets) == 0 {
					return nil, "", errf(constants.ExitUnsupported, "no tool in this profile can be switched; nothing to apply")
				}
			}
		}
		return targets, name, nil
	}
	tool, err := canonicalToolAccount(target, name)
	if err != nil {
		return nil, "", err
	}
	return []runTarget{{Tool: tool, Account: name}}, "", nil
}

// envModeEnv resolves one tool/account env profile into KEY=VALUE entries.
func (app *App) envModeEnv(ctx context.Context, be secret.Backend, tool, accountName string) ([]string, error) {
	profile, found, err := envprofile.Load(app.Paths.EnvProfileDir(tool, accountName))
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, errf(constants.ExitNotFound,
			"env profile %s/%s not found; run: kae env set %s %s KEY=VALUE",
			tool, accountName, tool, accountName)
	}
	return envprofile.EnvStrings(ctx, be, profile)
}

// runAuthTransaction is the shared-mode kae run (-s): lock, backup, apply the
// target accounts, run the child, recapture refreshed credentials into the
// account snapshots, then restore the previous live state. It shares the
// lock-backup-apply-restore skeleton with buildSwitch (docs/ARCHITECTURE.md
// "Run Transaction") but diverges after apply, so the two stay separate.
func (app *App) runAuthTransaction(ctx context.Context, opts commonOpts, targets []runTarget, childCmd []string) (int, error) {
	childEnv := []string{runAccountEnv(targets)}
	// userConfig is the user's own CLAUDE_CONFIG_DIR, which a claude child keeps.
	// Without one (private) the child runs in its managed login's directory, so
	// Claude keeps its account record there and not in ~/.claude.json.
	var claudeTarget, userConfig string
	// unsetForCopy are the claude variables a copying run takes out of the child's
	// environment, so it reads the global login the run copies in.
	var unsetForCopy []string
	claudeVars := []string{isolationEnvVar(constants.ToolClaude), credentialEnvVar(constants.ToolClaude)}
	for _, target := range targets {
		if target.Tool != constants.ToolClaude {
			continue
		}
		claudeTarget = target.Account
		original, global := app.Env, app.realHomeEnv()
		defer func() { app.Env = original }()
		app.Env = original
		app.Env.Getenv = func(key string) string {
			if slices.Contains(claudeVars, key) {
				return global.Getenv(key)
			}
			return original.Getenv(key)
		}
		app.Env.LookupEnv = func(key string) (string, bool) {
			if slices.Contains(claudeVars, key) {
				return global.LookupEnv(key)
			}
			value := original.Getenv(key)
			return value, original.IsSet(key)
		}
		userConfig = global.Getenv(isolationEnvVar(constants.ToolClaude))
		if !app.claudeManagedLoginPlatform() {
			for _, key := range claudeVars {
				if original.IsSet(key) && !global.IsSet(key) {
					unsetForCopy = append(unsetForCopy, key)
				}
			}
		}
		break
	}
	// Where kae cannot enroll a managed login, a claude target copies its saved
	// login in like every other tool (docs/CLI.md § kae run Semantics).
	claudeReference := claudeTarget != "" && app.claudeManagedLoginPlatform()
	claudeCopy := claudeTarget != "" && !claudeReference
	private := userConfig == ""
	plans, err := app.loadPlansWithSnapshots(ctx, targets)
	if err != nil {
		return 0, err
	}
	// kae's claude entry for a claude the child starts by name, prepared before the
	// locks: resolving a mise shim runs mise.
	var entry claudeRunEntry
	if claudeReference {
		if entry, err = app.prepareClaudeRunEntry(ctx); err != nil {
			return 0, err
		}
	}

	be, err := app.secretBackend()
	if err != nil {
		return 0, err
	}
	tools := make([]string, len(plans))
	for i, plan := range plans {
		tools[i] = plan.Tool
	}
	// A claude child in its login's directory takes the leases of a shared-config
	// launch, whose isolation lifecycle reader comes before the tool locks in the
	// global order (docs/ARCHITECTURE.md § Locking).
	var lifecycle []string
	if claudeReference && private {
		lifecycle = append(lifecycle, constants.ToolClaude)
	}
	// The lock is held for the entire child run: shared mode mutates the live
	// credential store, so a concurrent switch would corrupt the restore.
	stopWaiting := app.waitForLocks()
	defer stopWaiting()
	locks, _, err := app.acquireLocksWaiting(ctx, tools, lifecycle...)
	if err != nil {
		return 0, err
	}
	defer releaseLocks(locks)
	// Another process may have changed the accounts before the locks were held.
	if plans, err = app.loadPlansWithSnapshots(ctx, targets); err != nil {
		return 0, err
	}
	st, err := app.loadStateBeforeWrites()
	if err != nil {
		return 0, err
	}
	// Nothing from here on may wait: a signal does not end kae while it has something
	// to put back.
	stopWaiting()
	// On macOS a claude child runs on the account's managed login, held under its lease
	// for the child run, and the claude plan keeps only the identity artifacts the
	// backup holds.
	loginDir, releaseLease, err := app.adoptRunClaudeReference(ctx, opts, plans, private)
	if err != nil {
		return 0, err
	}
	defer releaseLease()
	// A claude reference plan applies nothing and holds only the identity artifacts the
	// run may write back. Every other plan, claude's too where it has no reference, copies
	// its snapshot in and goes through the recapture and the restore below.
	copied := slices.DeleteFunc(slices.Clone(plans), func(plan toolPlan) bool { return plan.Reference != "" })
	var identitySpecs []artifact.Spec
	if loginDir != "" {
		// Only the user's own directory holds a record the run may have to put back:
		// the login's directory keeps the child's record away from ~/.claude.json.
		if !private {
			identitySpecs = plans[slices.IndexFunc(plans, func(plan toolPlan) bool { return plan.Reference != "" })].Specs
		}
		// A claude child takes the login through --settings, which wins over the real
		// user settings. Any other child starts as given, and a claude it starts by
		// name reaches the login through kae's claude entry on its PATH.
		if childCmd, err = withClaudeCredentialSettings(childCmd, loginDir, true); err != nil {
			return 0, err
		}
		childEnv = append(childEnv, entry.env(loginDir, os.Getpid())...)
		credential, config := credentialEnvVar(constants.ToolClaude), isolationEnvVar(constants.ToolClaude)
		if private {
			// In place of a kae home the caller's environment may name.
			childEnv = append(childEnv, config+"="+loginDir)
		}
		scope := claudeRunScope(claudeTarget, func(key string) string {
			if key == credential || (key == config && private) {
				return loginDir
			}
			return app.Env.Getenv(key)
		})
		childEnv = append(childEnv, credential+"="+loginDir, constants.EnvKaeClaudeRunAccount+"="+scope)
		childEnv = append(childEnv, app.claudeLoginBrowserEnv(constants.ToolClaude, claudeTarget)...)
	} else if claudeCopy {
		// The child reads the global login this run copies in.
		childEnv = append(childEnv, unsetForCopy...)
		childEnv = append(childEnv, constants.EnvKaeClaudeRunAccount+"="+claudeRunScope(claudeTarget, app.Env.Getenv))
	}
	// From the refusals that precede the backup to the apply no child runs, so one read of
	// each store serves them all, like the switch's; the child, the recapture and the
	// restore below read again. A write through windowBe invalidates its own entry.
	windowCtx := keychain.WithReadCache(secret.WithReadCache(ctx))
	windowBe := secret.Cached(be)
	// The refusals of a switch that precede its backup: a login that holds other saved
	// logins, live or saved, and a snapshot that cannot be applied.
	if err := app.preflightOtherLogins(windowCtx, windowBe, copied); err != nil {
		return 0, err
	}
	// The same check as a switch, before the backup: on macOS it files a later login of
	// the account's credential store into its snapshot and stops nothing.
	app.checkTargetAccountStores(windowCtx, windowBe, plans, true)
	meta, err := app.createBackup(windowCtx, windowBe, plans, st, constants.BackupReasonRun)
	if err != nil {
		return 0, err
	}
	// From here to the end of the restore an interrupt, a termination or a closed
	// terminal must not end kae: they end the child, or keep it from starting. A run
	// with nothing to put back keeps their ordinary effect.
	if len(copied) > 0 || identitySpecs != nil {
		hold := runner.HoldSignals()
		defer hold.Release()
		ctx, windowCtx = runner.WithSignalHold(ctx, hold), runner.WithSignalHold(windowCtx, hold)
	}
	// A copied claude login reaches every ordinary Claude while the child runs, so the
	// run is marked in the shared selection, which then attributes none of them.
	var endTemporary func()
	if claudeCopy {
		if endTemporary, err = app.beginTemporaryClaudeSelection(st); err != nil {
			return 0, err
		}
	}

	// Read after the backup: the identity the child may rewrite, which the backup holds.
	var identityBefore []artifact.Value
	if identitySpecs != nil {
		if identityBefore, _, err = readLiveValues(ctx, app.Env.Keychain(), identitySpecs); err != nil {
			identityBefore = nil
		}
	}
	appliedTools := map[string]bool{}
	for _, plan := range copied {
		if err := app.applySnapshot(windowCtx, windowBe, plan); err != nil {
			appliedTools[plan.Tool] = true
			if restoreErr := app.restoreOwnBackup(ctx, be, meta, appliedTools); restoreErr != nil {
				return 0, doubleFailure(msgf("apply %s", plan.Tool), err, restoreErr, meta.ID)
			}
			if endTemporary != nil {
				endTemporary()
			}
			return 0, errf(exitOf(err), "apply %s"+restoredFromBackup, plan.Tool, meta.ID, err)
		}
		appliedTools[plan.Tool] = true
	}

	childEnv = keepClaudeRun(ctx, childEnv, claudeTarget != "")
	childCode, runErr := app.runLoginWriter(ctx, copied, runner.Request{Name: childCmd[0], Args: childCmd[1:], Dir: callerDir(), Env: runner.Environ(childEnv...)})

	// Coalesce the live reads that follow — the recapture, the restore decision and its
	// attribution all read the same credential and identity, which on darwin is a
	// `security` subprocess each (measured: three post-child reads collapse to one).
	// Opened **after** the child and never around it: the whole reason no cache spans a
	// child run is that the child rotates tokens under kae (docs/ARCHITECTURE.md
	// § Caching). By this line it has exited and the per-tool locks are still held, so
	// nothing can change the store while these reads agree; the writes below invalidate
	// their own entries.
	//
	// Moving this line above the child is **unobservable today**, which is worth knowing
	// before someone "tidies" it there: applySnapshot writes the credential immediately
	// before the child, and that write invalidates the service, so no entry survives into
	// the child window and there is no read in between. The placement is the invariant,
	// not a filter — it starts mattering the moment anything reads between the apply and
	// the child (a verification read, a second tool's probe). Measured 2026-08-06.
	ctx = keychain.WithReadCache(ctx)
	// And kae's own secret store, the pair switch.go opens for the identical two guards
	// (switch.go, before recaptureActiveBeforeSwitch). Without it this path reads two
	// different snapshot refs — the identity one in keepSnapshotIdentity, the credential one
	// in accountFreshness — and they happen not to collide only because claude's artifact
	// names sort with the credential first, so accountFreshness returns before reaching the
	// identity key. That is an accident of naming, not a property; a second rotating tool
	// named the other way round would silently double the reads.
	//
	// Nothing in this window reads a ref an earlier step wrote — the recapture writes
	// snapshot refs and everything after it reads *backup* refs, which is what AGENTS.md
	// requires of the restore anyway. So the safety here is **absence of a read-after-write**,
	// not invalidation: removing invalidation-on-Set leaves every fixture on this path green
	// (measured by review). Invalidation is real and pinned in internal/secret's own tests,
	// and it is what a future edit adding a read after persistSnapshot would start relying on.
	be = secret.Cached(be)
	ctx = secret.WithReadCache(ctx)

	// The child may have moved the credential to the tool's other store (codex
	// under `auto` writes its keychain item and deletes auth.json on its first
	// save), so re-resolve before reading or writing anything: both the recapture
	// below and the restore after it must act on the store the tool reads now
	// (refreshPlan).
	for i := range copied {
		copied[i] = app.refreshPlan(ctx, copied[i])
	}

	// Recapture: the child may have refreshed OAuth tokens; persist them into
	// the account snapshots so the next switch applies fresh credentials.
	//
	// Through the **same guards** the switch-away recapture applies and no other
	// (keepSnapshotIdentity, liveOwnerDiffers, recaptureWouldDowngrade and
	// credentialConflicted; a guard added to one path alone is how the two stop
	// agreeing about what a recapture may overwrite). This used to call
	// captureSnapshot directly, so a child that logged in as another account filed that
	// credential *and* that identity under the target account's name, and a child whose
	// refresh failed filed the tombstone over a snapshot that still worked. Both
	// measured; so was a third the plan did not name — captureSnapshot builds the
	// snapshot from plan.Identity, which the run paths never set, so every `run -s`
	// blanked the recorded login identity of the account it ran as.
	//
	// plan.Meta is the pre-run snapshot (loadPlansWithSnapshots read it, refreshPlan
	// carries it through), which is the right baseline: it is what kae applied before
	// the child, so a live identity that changed since is the child's doing. The
	// restore below reads the **backup** rather than this snapshot for its own
	// attribution, and must keep doing so — by then this recapture has rewritten it.
	//
	// One thing this path does not inherit from the switch-away recapture, and the
	// reason the guards alone were not enough. There, a refusal is safe because
	// createBackup already holds the copy being declined; here `meta` predates the
	// child, so the child's copy exists only in the live store the restore below is
	// about to overwrite. Refusing therefore *destroyed* the credential — a logout
	// reported as success, which is the class this release exists to close. So the
	// warnings are deferred until a backup of the post-child state exists to name.
	//
	// Two things here are measured-unobservable rather than untested, written down so
	// nobody adds a test that cannot fail (2026-08-07). Running the downgrade guard
	// *before* the identity one changes no outcome: keepSnapshotIdentity rewrites only
	// the identity artifact's value, and liveValuesFreshness skips it, so the downgrade
	// check reads the same credential either way. And the `err != nil` arm below differs
	// from `!anyPresent` in wording alone, with no fixture that can make a live read
	// fail while the artifacts stay resolvable.
	// Paired rather than a slice plus a map keyed on the tool: the pair is only ever walked
	// in order, and keying by tool would rely on "at most one plan per tool" without saying
	// so anywhere. Each decline keeps its own plan, reason and kind, because the warning
	// and its remedy are per tool.
	type declinedRecapture struct {
		plan toolPlan
		why  message
		kind declinedKind
	}
	var declined []declinedRecapture
	// The tools whose live login this recapture filed into the snapshot: only those may
	// keep it live instead of the restore (toolsToRestore).
	recaptured := make(map[string]bool, len(copied))
	for _, plan := range copied {
		values, anyPresent, err := readLiveValues(ctx, app.Env.Keychain(), plan.Specs)
		if err != nil {
			warnRecaptureFailed(plan.Tool, plan.Account, err)
			continue
		}
		if !anyPresent {
			// The adapter's own warnings ride along: captureSnapshot used to append them
			// to its auth_missing error, and `run -s` prints them nowhere else, so an
			// env_conflict is otherwise invisible in exactly the case it may explain.
			warnLoggedOutDuringRunUnchanged(plan.Tool, plan.Account, warningsDetail(plan.Warnings))
			continue
		}
		// keepSnapshotIdentity guards an IdentityOnly artifact, which only claude
		// declares: it reaches the claude plan this path copies off macOS.
		if why := keepSnapshotIdentity(ctx, be, plan.Specs, plan.Tool, plan.Account, plan.Meta, values); !why.Empty() {
			declined = append(declined, declinedRecapture{plan, why, declinedOneAccount})
			continue
		}
		if liveOwnerDiffers(ctx, be, plan.Tool, plan.Specs, plan.Meta, values) {
			// The credential-owner counterpart of the identity guard above, at the same
			// position as on the switch: the child logged in as another account.
			declined = append(declined, declinedRecapture{plan, outsideLoginReason(plan.Tool, plan.Account), declinedOneAccount})
			continue
		}
		if why, kind := app.recaptureWouldDowngrade(ctx, be, plan.Tool, plan.Account, plan.Meta, values); !why.Empty() {
			if kind == declinedWorthless {
				// No backup for this one: there is nothing to keep.
				warnSnapshotUnchanged(plan.Tool, plan.Account, why)
				continue
			}
			// kae cannot order the two copies, or the older one may still refresh, so it may
			// neither say the live one is finished nor let the restore below take it. Same
			// treatment as an unattributable copy: back it up and name it.
			declined = append(declined, declinedRecapture{plan, why, kind})
			continue
		}
		if credentialConflicted(plan.Tool, plan.Specs, values) {
			// A refresh wrote one account's tokens under another's account record, the
			// switch-away recapture's third refusal; kept in the backup below like the
			// others, never filed under plan.Account. Like the switch, it declines only
			// what the child changed: a live login still byte-equal to the snapshot
			// (already mixed, which doctor reports) has nothing to recapture, and
			// declining it would add a backup and a warning to every run.
			if !valuesDiverge(ctx, be, plan.Specs, plan.Meta, values) {
				continue
			}
			declined = append(declined, declinedRecapture{plan, credentialConflictReason(plan.Tool, plan.Account), declinedMixed})
			continue
		}
		if holdsOtherLogins(plan.Tool, plan.Specs, values) {
			// The child enabled a second saved login. The run began with none, saved or
			// live, so the login always differs from the snapshot and no divergence
			// check is needed.
			declined = append(declined, declinedRecapture{plan, otherLoginsReason(plan.Tool, plan.Account), declinedOtherLogins})
			continue
		}
		// Carry the snapshot's own recorded identity: the run paths leave plan.Identity
		// empty, and persistSnapshot writes whatever it is given.
		snapPlan := plan
		snapPlan.Identity = plan.Meta.Identity
		if _, err := app.persistSnapshot(ctx, be, snapPlan, values); err != nil {
			if !rotatesSingleUse(plan.Tool) {
				warnRecaptureFailed(plan.Tool, plan.Account, err)
				continue
			}
			// The restore below overwrites the only copy of the login the child refreshed.
			declined = append(declined, declinedRecapture{plan, recaptureFailed(plan.Tool, plan.Account, err), unsavedKind(err)})
			continue
		}
		recaptured[plan.Tool] = true
	}
	if len(declined) > 0 {
		preID := ""
		declinedPlans := make([]toolPlan, len(declined))
		for i, d := range declined {
			declinedPlans[i] = d.plan
		}
		if preMeta, err := app.createBackup(ctx, be, declinedPlans, st, constants.BackupReasonRunUnattributable); err != nil {
			warnf("could not back up the live state kae declined to adopt: %v", err)
		} else {
			preID = preMeta.ID
		}
		for _, d := range declined {
			warnRecaptureDeclined(d.plan.Tool, d.plan.Account, d.why, preID, declinedByRun, d.kind)
			// The backup records the active account, which the run did not change.
			if active := st.Active[d.plan.Tool]; d.kind == declinedOlder && preID != "" && active != "" && active != d.plan.Account {
				infof("after that rollback, the live %s login is %s/%s's while kae still records %s/%s as the active account",
					d.plan.Tool, d.plan.Tool, d.plan.Account, d.plan.Tool, active)
			}
		}
	}

	restore := app.toolsToRestore(ctx, be, meta, copied, recaptured)
	// Of the claude plan only the identity record of the user's own CLAUDE_CONFIG_DIR is
	// the run's to put back, and only when it changed during the run: writing it
	// unchanged could race another writer of the file. kae cannot tell the child's
	// change from another writer's, such as a /login in another terminal, so it puts
	// back either. A child in its login's directory leaves ~/.claude.json to the others.
	identityChanged := false
	if identitySpecs != nil {
		after, _, err := readLiveValues(ctx, app.Env.Keychain(), identitySpecs)
		changed := err != nil || !sameLiveValues(identityBefore, after)
		if changed {
			restore[constants.ToolClaude] = true
		}
		// Worth a warning only when both reads succeeded.
		identityChanged = changed && err == nil && identityBefore != nil
	}
	if err := app.restoreOwnBackup(ctx, be, meta, restore); err != nil {
		return 0, errf(exitOf(err),
			"child finished but restoring the previous auth state failed: %v; run: kae rollback --to %s",
			err, meta.ID)
	}
	if endTemporary != nil {
		endTemporary()
	}
	app.pruneBackups(ctx, be)
	if len(restore) > 0 {
		infof("previous auth state restored (backup %s)", meta.ID)
	}
	if identityChanged {
		// Claude records the account it runs on there (docs/CLI.md § kae run
		// Semantics), although another writer could have changed it too.
		warnf("the account in %s changed while the child ran and kae wrote it back: claude records there the account it runs on, so the child's claude/%s most likely changed it",
			filepath.Join(userConfig, ".claude.json"), claudeTarget)
	}

	if interrupted := errInterruptedBeforeStart(runErr, childCmd[0]); interrupted != nil {
		return 0, interrupted
	}
	if runErr != nil && !errors.Is(runErr, context.Canceled) {
		return childCode, l10n.Errorf("run %s: %w", childCmd[0], runErr)
	}
	return childCode, nil
}

// errInterruptedBeforeStart is the refusal for a signal that kept child from starting
// (runner.SignaledBeforeStartError), or nil when err is anything else.
func errInterruptedBeforeStart(err error, child string) *cmdError {
	early := (*runner.SignaledBeforeStartError)(nil)
	if !errors.As(err, &early) {
		return nil
	}
	return errf(128+int(early.Signal), "kae was interrupted before %s started, so it did not run", child)
}
