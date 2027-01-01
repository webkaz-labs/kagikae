// Package cmd owns command parsing, report builders, and text/JSON output
// for kae. main.go dispatches here; adapters and IO live below.
package cmd

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"

	// Tool adapters register themselves with internal/adapter.
	_ "github.com/webkaz-labs/kagikae/internal/adapter/agy"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	_ "github.com/webkaz-labs/kagikae/internal/adapter/codex"
	_ "github.com/webkaz-labs/kagikae/internal/adapter/copilot"
	_ "github.com/webkaz-labs/kagikae/internal/adapter/cursor"
	_ "github.com/webkaz-labs/kagikae/internal/adapter/opencode"

	// Companion specs register themselves with internal/companion.
	_ "github.com/webkaz-labs/kagikae/internal/companion/cloudflare"
	_ "github.com/webkaz-labs/kagikae/internal/companion/gh"
	_ "github.com/webkaz-labs/kagikae/internal/companion/git"
	_ "github.com/webkaz-labs/kagikae/internal/companion/kubectl"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/extern/proc"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
)

const (
	formatText = "text"
	formatJSON = "json"

	toolName    = "kae"
	toolVersion = "v0.29.0"
)

// Root dispatches the command line.
func Root(args []string) int {
	return root(args, productionApp)
}

// RootWithProc is Root with run as the Env.Proc of every App, for a smoke
// fixture that substitutes the programs a command would run (the Keychain's
// security calls among them). Production calls Root. Like productionApp it
// panics in a test binary: a test passes testNewApp to root instead.
func RootWithProc(args []string, run proc.Runner) int {
	if testing.Testing() {
		panic("RootWithProc reached from a test: pass testNewApp to root")
	}
	return root(args, func(configPath string) *App { return newAppWithProc(configPath, run) })
}

// root is Root with an injectable App factory. Commands that build no App keep
// their exported names.
func root(args []string, newApp func(string) *App) int {
	if supplyUser(runtime.GOOS, osUsername()) {
		build := newApp
		newApp = func(configPath string) *App {
			app := build(configPath)
			app.Env.UserSupplied = true
			return app
		}
	}
	ctx, closeProgress := operationStageContext(context.Background())
	defer closeProgress()
	selectLanguage(args)
	if len(args) == 0 || args[0] != claudeRunEntryCommand {
		ctx = withInheritedClaudeRun(ctx, leaveClaudeRunEntry(func() string { return osPaths().ClaudeRunEntryDir() }))
	}
	if code, ok := claudeBrowserRequest(ctx, args, newApp); ok {
		return code
	}
	if len(args) == 0 {
		leave, code, ok := enterWorkDir(args)
		if !ok {
			return code
		}
		defer leave()
		return cmdStatus(ctx, nil, true, newApp)
	}
	if args[0] == "--help" || args[0] == "-h" {
		printHelp()
		return constants.ExitOK
	}
	if args[0] == "--version" || args[0] == "-v" {
		return CmdVersion(args[1:])
	}
	if code, ok := helpRequest(args); ok {
		return code
	}
	leave, code, ok := enterWorkDir(args)
	if !ok {
		return code
	}
	defer leave()
	if strings.HasPrefix(args[0], "-") {
		return cmdStatus(ctx, args, false, newApp)
	}
	switch args[0] {
	// Hidden: kae's claude entry on the PATH of a claude run -s child
	// (run_claude_entry.go). Not in `kae help` or completionCommands.
	case claudeRunEntryCommand:
		return cmdClaudeRunEntry(args[1:])
	case claudeDeadlineRevisionCommand:
		return runClaudeDeadlineRevision(ctx, args[1:], newApp)
	case claudeadapter.StoreQuotaWorkerCommand:
		if len(args) != 1 {
			return constants.ExitUsage
		}
		signal.Ignore(syscall.SIGPIPE, syscall.SIGHUP, syscall.SIGINT)
		return claudeadapter.ServeStoreQuotaWorker(os.Stdin, os.Stdout)
	case "__chrome-profiles":
		return cmdChromeProfiles(ctx, args[1:], newApp)
	case "__install":
		return cmdInstall(args[1:], newApp)
	case "init":
		return cmdInit(ctx, args[1:], newApp)
	case "edit":
		return cmdEdit(ctx, args[1:], newApp)
	case "doctor", "d":
		return cmdDoctor(ctx, args[1:], newApp)
	case "add":
		return cmdAdd(ctx, args[1:], newApp)
	case "use", "u":
		return cmdUse(ctx, args[1:], newApp)
	case "approve":
		return cmdApprove(ctx, args[1:], newApp)
	case "pin", "p":
		return cmdPin(ctx, args[1:], newApp)
	case "pin-plugins":
		return cmdPinPlugins(args[1:], newApp)
	case "unpin":
		return cmdUnpin(ctx, args[1:], newApp)
	case "uninstall":
		return cmdUninstall(ctx, args[1:], newApp)
	case automaticReloginServiceCommand:
		return runAutomaticReloginService(ctx, args[1:], newApp)
	case automaticClaudeServiceCommand:
		return runClaudeAutomaticService(ctx, args[1:], newApp)
	case "relogin":
		return cmdRelogin(ctx, args[1:], newApp)
	case "apply":
		return CmdApply(ctx, args[1:])
	case "run", "r":
		return cmdRun(ctx, args[1:], newApp)
	case "env":
		return cmdEnv(ctx, args[1:], newApp)
	case "companion":
		return cmdCompanion(ctx, args[1:], newApp)
	case "mise":
		return cmdMise(ctx, args[1:], newApp)
	// Folded into the use/pin × -s/-i surface in v0.7.2;
	// the pointers stay for one release.
	case "bond":
		return removedCommand("bond", "v0.7.2", "kae pin --shared [<profile>]")
	case "as":
		return removedCommand("as", "v0.7.2", "kae pin <tool> <account>")
	// Removed in v0.5.0; the pointers
	// stay for one release. `s` is no longer a switch pointer — it is the
	// status alias (below).
	case "switch":
		return removedCommand(args[0], "v0.5.0", "kae use <profile> | kae use <tool> <account>")
	case "login":
		return removedCommand(args[0], "v0.5.0", "kae add <tool> <account>")
	case "capture":
		return removedCommand(args[0], "v0.5.0", "kae add --no-login <tool> <account>")
	case "current":
		return usageError("kae %s was removed in %s; run: kae (the bare status summary)", args[0], "v0.5.0")
	case "accounts":
		return cmdAccounts(ctx, args[1:], newApp)
	case "ls":
		return cmdLs(ctx, args[1:], newApp)
	case "open":
		return cmdOpen(ctx, args[1:], newApp)
	// The kae shell function (completion.go) handles cd itself; the binary only
	// sees it without the function.
	case "cd":
		return CmdCd(args[1:])
	// Hidden: the path the kae shell function's cd moves to (open.go). Omitted
	// from `kae help` and from completionCommands, like __complete.
	case cdPathCommand:
		return cmdCdPath(ctx, args[1:], newApp)
	case "account":
		return cmdAccount(ctx, args[1:], newApp)
	case "profile":
		return cmdProfile(ctx, args[1:], newApp)
	case "status", "s":
		return cmdStatus(ctx, args[1:], false, newApp)
	case "preservation":
		return cmdPreservation(ctx, args[1:], newApp)
	case "backup":
		return cmdBackup(ctx, args[1:], newApp)
	case "resume":
		return cmdResume(ctx, args[1:], newApp)
	case "sessions":
		return cmdSessions(ctx, args[1:], newApp)
	case "app":
		return cmdApp(ctx, args[1:], newApp)
	case "quota":
		return cmdQuota(ctx, args[1:], newApp)
	case "statusline":
		return cmdStatusline(ctx, args[1:], newApp)
	case "rollback":
		return cmdRollback(ctx, args[1:], newApp)
	case "completion":
		return cmdCompletion(ctx, args[1:], newApp)
	// Hidden shell-completion backend (complete.go): omitted from `kae help`
	// and from completionCommands; consumed by generated shell scripts and the
	// mise `complete run="…"` directives.
	case "__complete":
		return cmdComplete(ctx, args[1:], newApp)
	// Hidden credential helper invoked by the companion mise exec() template to
	// resolve a token at env-eval time (companion.go). Not in `kae help`.
	case "__companion-token":
		return cmdCompanionToken(ctx, args[1:], newApp)
	case "schema":
		return CmdSchema(args[1:])
	case "version":
		return CmdVersion(args[1:])
	case "help":
		return cmdHelp(args[1:])
	default:
		return unknownCommand(args[0])
	}
}

// splitArgs separates flags from positionals so flags may follow
// positionals (kae switch all main --json). The shared value-taking flags
// (--format, --config) are always recognized; commands with their own
// value flags pass the names via valueFlags (e.g. splitArgs(args, "--mode")),
// or their value is misparsed as a positional.
func splitArgs(args []string, valueFlags ...string) (flags, positionals []string) {
	return splitValueArgs(args, valueTakingFlags(valueFlags...))
}

func valueTakingFlags(valueFlags ...string) map[string]bool {
	takesValue := map[string]bool{
		"--format": true, "-format": true,
		"--config": true, "-config": true,
	}
	for _, name := range valueFlags {
		base := strings.TrimLeft(name, "-")
		takesValue["--"+base] = true
		takesValue["-"+base] = true
	}
	return takesValue
}

func splitValueArgs(args []string, takesValue map[string]bool) (flags, positionals []string) {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !strings.HasPrefix(arg, "-") {
			positionals = append(positionals, arg)
			continue
		}
		flags = append(flags, arg)
		if takesValue[arg] && i+1 < len(args) {
			i++
			flags = append(flags, args[i])
		}
	}
	return flags, positionals
}

type versionReport struct {
	SchemaVersion int                       `json:"schema_version"`
	Tool          string                    `json:"tool"`
	Version       string                    `json:"version"`
	Major         int                       `json:"major"`
	Minor         int                       `json:"minor"`
	Patch         int                       `json:"patch"`
	Contract      string                    `json:"contract"`
	Capabilities  reportschema.List[string] `json:"capabilities"`
}

func CmdVersion(args []string) int {
	flags, positionals := splitArgs(args)
	opts, ok := parseCommon("version", flags, false, nil)
	if !ok {
		return constants.ExitUsage
	}
	if len(positionals) != 0 {
		return usageLine("version [--format text|json]")
	}
	report := buildVersionReport()
	if opts.Format == formatJSON {
		return encodeJSON(report)
	}
	fmt.Printf("%s %s\n", report.Tool, report.Version)
	return constants.ExitOK
}

func buildVersionReport() versionReport {
	major, minor, patch := parseToolVersion(toolVersion)
	contract := "stable"
	if major == 0 {
		contract = "pre_stable"
	}
	return versionReport{
		SchemaVersion: constants.SchemaVersion,
		Tool:          toolName,
		Version:       toolVersion,
		Major:         major,
		Minor:         minor,
		Patch:         patch,
		Contract:      contract,
		Capabilities: []string{
			constants.CapabilityCodexTerminalLocalV1,
			constants.CapabilityCodexThreadTurnStateV1,
			constants.CapabilityCodexTerminalQueueV1,
			constants.CapabilityCodexTerminalResumeQueueV1,
			constants.CapabilityManagedHeadlessResumeV1,
		},
	}
}

func parseToolVersion(version string) (int, int, int) {
	version = strings.TrimPrefix(strings.TrimSpace(version), "v")
	parts := strings.Split(version, ".")
	if len(parts) != 3 {
		return 0, 0, 0
	}
	major, _ := strconv.Atoi(parts[0])
	minor, _ := strconv.Atoi(parts[1])
	patch, _ := strconv.Atoi(parts[2])
	return major, minor, patch
}

// printHelp writes `kae help` on stdout. Each section is one constant format the
// catalog translates (docs/CLI.md § Localization); the synopsis column and the
// flag names stay verbatim in every language. Each section's format ends in a
// newline, which reportf's own then turns into the blank line before the next. In
// English the sections join into the text testdata/help.en.golden holds.
func printHelp() {
	reportf(helpIntro)
	reportf(helpUsage)
	reportf(helpFlags)
	reportf("Tools: %s", l10n.List(constants.Tools))
}

const helpIntro = `kae - switch AI coding CLI subscription accounts (kagikae)

Two verbs by scope plus run: use = switch now (global), pin = bind this
directory (-s/--shared default, -i/--isolated), run = one process.
`

const helpUsage = `Usage:
  kae [-f|--full]                      status report (same as kae status): this
                                       directory's pin, global profile, tools,
                                       profiles
  kae init                             create config and directories
  kae edit                             open the config in $VISUAL / $EDITOR
  kae doctor [tool] [--json]           environment / auth health checks (alias: kae d)
  kae add <tool> [<account>]           register an account (official login
                                       flow + snapshot; --no-login snapshots
                                       the current login instead; --restore
                                       puts the previous login back afterwards,
                                       so <account> is not made live)
  kae use [-s|-i] [-P <profile>]       bare: resolve the profile and apply it
                                       idempotently (the former kae apply)
  kae use --auto [-P <profile>]       automatic apply; retain global isolation
                                       (--quiet suppresses success output)
  kae use [-s|-i] <profile>            switch every tool now (alias: kae u)
  kae use <tool> <account>             switch one tool now
  kae pin [-s|-i|-t] [<profile>]       bind this directory (alias: kae p);
                                       -s shares settings/sessions with the real
                                       home (credential private), -i isolates,
                                       -t keeps one store for the directory's
                                       tree across account switches (claude only)
  kae pin <tool> <account>             re-bind one tool inside a bound dir
  kae pin-plugins status [--json]     audit Claude plugins in private pins
  kae pin-plugins set <off|ask|auto> [--expected N] [<plugin@marketplace>]
                                      choose a private-pin plugin policy
  kae pin-plugins apply              apply that policy in this directory
  kae pin --dry-run <tool> <account>   preview that re-bind without writing
  kae pin --json --expect-plan <digest> <tool> <account>
                                       apply one reviewed re-bind
  kae pin --dry-run [-s|-i] <profile>  preview a first binding of this dir
  kae pin --json --expect-plan <digest> [-s|-i] <profile>
                                       apply that reviewed first binding
  kae unpin [--purge] [--json]         delete this directory's kae-owned mise
                                       fragment (--purge: also its per-directory
                                       credentials); your mise.toml is untouched
  kae uninstall [--dry-run] [--yes]    remove owned integrations and a recorded direct binary
  kae relogin [<tool>]                 log in again: in a bound directory, into
                                       its store, capturing the result back into
                                       that account's snapshot; elsewhere, the
                                       tool's active global account
  kae relogin [<tool>] --dry-run [--json]
  kae relogin <tool> <account> --dry-run [--scope <scope>]
                                       preview the account's store and its use
  kae relogin claude <account> [--scope directory|global]
                                       log in again to the account's managed login
  kae relogin codex <account> [--scope shared-config] [--json]
                                      log in again to a managed shared-config store
  kae relogin codex <account> --browser-login prepare|apply|discard [--json]
                                      prepare or apply a browser approval separately
  kae relogin claude <account> --scope shared-config [--json]
                                      select a new Claude shared-config login
  kae relogin claude <account> --renew-managed (--yes|--dry-run) [--json]
                                      check eligibility for managed Keychain renewal
  kae relogin codex <account> --device-code [--json]
                                      approve an idle Codex shared-config login with a device code
  kae relogin <claude|codex> <account> --setup-browser [--dry-run] [--json]
  kae relogin <claude|codex> <account> --verify-browser [--json]
                                       verify the configured Chrome login on macOS
  kae relogin --due --dry-run [--json]
                                       list saved logins to review
  kae relogin --automatic status|enable|disable [claude] [--json]
  kae relogin --watch [--json]          refresh due managed Codex logins and watch
                                       saved Claude login deadlines
  kae run [-s|-i|--env] <t|all> <n> -- C
  kae run [-s|-i|--env] <profile> -- C
  kae run [--exec] [--no-prompt] --shared-config claude <account> [-- C]
  kae run [--exec] --shared-config codex <account> [-- C]
                                       run C with an account applied (alias: kae r);
                                       -s uses the real home and restores
                                       the previous login after; -i runs in the
                                       per-account isolated home (shared with use -i,
                                       no lock); --env injects env-profile vars only
                                       Claude account targets default to --shared-config,
                                       sharing settings and sessions via the selected login
  kae run [--dry-run] [--no-prompt] [--force] --resume <session-uuid> claude <account>
  kae run [--dry-run] [--terminal-local] --resume <thread-uuid> codex <account>
  kae run --switch-on-exit --resume <session-uuid> claude <account>
  kae run --switch-on-exit --terminal-local --resume <thread-uuid> codex <account>
                                       offer one account switch after a clean exit
  kae run --headless --resume <uuid> <claude|codex> <account>
                                       send one prompt from stdin to an authorized account
  kae run -i --managed-login claude <account> [-- C]
                                       isolated home with the selected managed login
  kae run --relink-shared-config [--dry-run] claude <account>
                                       back up local overrides and restore shared links
  kae env set|unset|list ...           env-mode profiles (API keys)
  kae companion add|rm|list|show ...   bind git/gh/cloud CLI auth to a profile
                                       (per-directory; takes effect via kae pin)
                                       show: the git/gh identity in effect
  kae mise init [-P profile] [--auto] [--write]
                                       render the auth-mode tasks + opt-in hook
                                       (bind directories with kae pin instead)
  kae accounts [-f] [--json]           registered accounts
  kae account rm|rename|set-identity ...
                                       manage a captured account: rm <tool>
                                       <account> [--force], rename <tool> <old>
                                       <new>, set-identity <tool> <account> <value>
  kae profile list|save|set|unset|rm|default ...
                                       list or define profiles: list, save
                                       <name> (from the active accounts), set
                                       <name> <tool> <account>, unset <name>
                                       <tool>, rm <name>, default [<name>|--clear]
  kae ls [<target>] [-f] [--json]      places and accounts: groups account, pin,
                                       each relevant tool, repo, kae; a target
                                       (account|pin|repo|kae|<tool>) shows one
  kae ls <tool> --places-only [--json]
                                       places without account or subscription readings
  kae ls account --cached-only [--json]
                                       account readings without provider requests or cache writes
  kae ls <target> --current|--at N     print one place's path; a tool target
                                       takes -s <tool>, -i <tool> <account>,
                                       --project|--below|--home and --root
  kae open [<target>] [--at N|--pick]  open a place in the file manager (the
                                       current place unless --at or --pick; same
                                       targets and selectors as kae ls, no
                                       account; several places open the picker)
  kae cd [<target>] [--at N|--pick]    move the shell to a place; needs the kae
                                       shell function that eval "$(kae
                                       completion zsh)" (or bash) defines
  kae app open codex [<account>] [--dry-run] [--json]
                                       open the ChatGPT app with another account
                                       beside the shared one (macOS); without an
                                       account, open the shared app or bring it
                                       to the front
  kae app list [--light] [--json]      list the shared one and those ChatGPT apps
  kae app rm codex <account> [--dry-run] [--yes] [--json]
                                       delete one with its settings; the shared
                                       conversations stay
  kae status [-f] [--json]             status report (alias: kae s);
                                       -f/--full on status, accounts and ls adds
                                       Identity and Driver, absolute reset times
                                       and reading ages
  kae preservation list [--json]       list preserved credential records
  kae preservation restore <id>        restore to the original credential store
  kae preservation rm <id>             delete a preserved record with confirmation
  kae backup list [--json]             list switch backups
  kae resume codex [<account>] [--json]
                                       choose one of the codex conversations of all
                                       accounts and go on with it under the current
                                       account or the one you name; --json lists them
  kae sessions codex [--source managed_server|herdr] [--json]  observe existing sessions from an explicit source
  kae sessions claude [--json]         list running and recorded real-home Claude sessions, offline
  kae quota watch [--include-local-usage] [--codex-live-file|--codex-shared-file ACCOUNT] [--json]
                                      collect quota and conditional forecasts every 10 minutes
  kae quota watch --local-only [--json]
  kae quota codex [--json]             read the signed-in Codex account quota once
  kae quota claude [--json]            read quota for the default Claude Code login once
  kae quota list --tool <claude|codex> --json
                                      list saved and local account quota
  kae quota list --account TOOL/ACCOUNT --json
                                      show saved quota for one account
  kae quota pick --tool <claude|codex> --json [--explain]
                                      recommend an account from available quota
  kae quota history [--json]           show seven days of quota samples
  kae quota clear [--dry-run] [--yes] [--json]
                                      preview deletion; stop watch and use --yes to delete
  kae statusline claude               read Claude statusline JSON, save quota windows and print them
  kae statusline claude --diagnose [--json]
                                      explain local Claude account attribution
  kae statusline claude --warning-only
                                      save quota windows and print only the warning
  kae approve claude [<from> <to>] [--cross-organization] [--dry-run] [--yes] [--json]
                                      let Claude conversations move between registered accounts
  kae rollback [--to <backup-id>]      restore a backup
  kae completion <bash|zsh|fish>       print a shell completion script and the
                                       kae shell function (--no-function: the
                                       completion alone, for a completion file)
  kae schema --json                    print the JSON Schema of the --json reports
  kae version | --version | -v
  kae help [<command> [<subcommand>]] | --help | -h
                                       this list, or one command's lines, examples
                                       and flags (same as kae <command> --help)
`

const helpFlags = `Flags (structured commands):
  --json                shorthand for --format json
  --format text|json    output format
  --dry-run             preview without writing (add --no-login/use/rollback;
                        also uninstall, app, account, profile, preservation,
                        quota clear)
  --yes                 answer confirmations yes without asking
  --no-restart          warn instead of restarting codex's managed daemon (use/add/rollback)
  --force               switch even when open Claude conversations may stop (use);
                        remove an active account or default profile (account rm/profile rm)
  --no-color            disable color
  --config <path>       explicit config file path
`

// removedCommand reports a removed or renamed command and names its
// replacement (kept for one release). replacement is inserted verbatim in every
// language, so it holds only a command line; a replacement that needs explaining
// gets its own constant format instead (see "current" in root and CmdApply).
func removedCommand(old, version, replacement string) int {
	return usageError("kae %s was removed in %s; run: %s", old, version, replacement)
}
