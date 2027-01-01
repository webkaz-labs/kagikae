package cmd

import (
	"flag"
	"strconv"
	"strings"

	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
)

// Extra-flag registrars. Each registers a command's non-common flags on fs.
// Commands call these from their parseCommon extra closure; flagSetFor calls
// them with throwaway targets to enumerate a command's flags for
// `kae __complete flags <cmd>`. Defining each flag name exactly once here keeps
// the completion list from drifting from what the parser actually accepts.

func registerAddFlags(fs *flag.FlagSet, restore, noLogin, noRestart *bool, identity *string) {
	fs.BoolVar(restore, "restore", false, "restore the previous login after capturing (login flow only)")
	fs.BoolVar(noLogin, "no-login", false, "snapshot the current live auth state without launching a login flow")
	fs.StringVar(identity, "identity", "", "record this login identity for the account when auto-detection is unavailable")
	registerNoRestartFlag(fs, noRestart)
}

// useFlagValues is what `kae use` parses beyond commonOpts; fs is the parsed
// set, for asking which flags were given.
type useFlagValues struct {
	shared, isolated, quiet, auto, noRestart, force bool
	profile                                         string
	fs                                              *flag.FlagSet
}

func registerUseFlags(fs *flag.FlagSet, v *useFlagValues) {
	registerScopeFlags(fs, &v.shared, &v.isolated)
	fs.BoolVar(&v.auto, "auto", false, "apply a resolved profile while preserving global isolated selections")
	fs.BoolVar(&v.quiet, "quiet", false, "suppress the success report (for hooks; bare use)")
	registerNoRestartFlag(fs, &v.noRestart)
	fs.BoolVar(&v.force, "force", false, "switch even when open Claude conversations may stop at Claude's account choice")
	registerProfileFlag(fs, &v.profile)
}

// registerNoRestartFlag is --no-restart, for every command that reconciles
// resident processes after a switch (docs/CLI.md § Global Flags).
func registerNoRestartFlag(fs *flag.FlagSet, noRestart *bool) {
	fs.BoolVar(noRestart, "no-restart", false, "do not restart codex's managed daemon when it is not using the account the command leaves live; warn instead")
}

// registerFullFlag is --full and its -f short form, which status, accounts and
// ls take for account columns and subscription reading details.
func registerFullFlag(fs *flag.FlagSet, full *bool) {
	fs.BoolVar(full, "full", false, "show all account columns (Identity, Driver), absolute reset times and reading ages")
	fs.BoolVar(full, "f", false, "alias for --full")
}

func registerSessionsFlags(fs *flag.FlagSet, source *string) {
	fs.StringVar(source, "source", constants.SessionSourceManaged, "session observation source (managed_server or herdr)")
}

// parseFullCommand is parseCommon for a command whose one extra flag is
// --full (status and accounts).
func parseFullCommand(name string, flags []string) (commonOpts, bool) {
	var full bool
	opts, ok := parseCommon(name, flags, false, func(fs *flag.FlagSet) { registerFullFlag(fs, &full) })
	opts.Full = full
	return opts, ok
}

type quotaFlags struct {
	includeLocalUsage bool
	localOnly         bool
	refreshStdin      bool
	codexLiveFile     bool
	codexSharedFile   string
	fullInventory     bool
	tool              string
	explain           bool
	account           string
}

// normalOverview reports the overview watch without a Codex file trial; the
// macOS overview's default watch is this mode.
func (f quotaFlags) normalOverview() bool {
	return f.includeLocalUsage && !f.codexLiveFile && f.codexSharedFile == ""
}

func registerStatuslineFlags(fs *flag.FlagSet, diagnose, warningOnly *bool) {
	fs.BoolVar(diagnose, "diagnose", false, "explain local Claude launch attribution without recording usage")
	fs.BoolVar(warningOnly, "warning-only", false, "record as usual but print only the statusline warning")
}

func registerQuotaFlags(fs *flag.FlagSet, f *quotaFlags) {
	fs.BoolVar(&f.codexLiveFile, "codex-live-file", false, "try the selected managed Codex file store for an expired capture (watch only)")
	fs.StringVar(&f.codexSharedFile, "codex-shared-file", "", "try the active shared Codex file for the named account's expired capture (watch only)")
	fs.BoolVar(&f.explain, "explain", false, "include the reason for each account (pick only)")
	fs.BoolVar(&f.fullInventory, "full-inventory", false, "include all account rows in a shared Codex local projection")
	fs.BoolVar(&f.includeLocalUsage, "include-local-usage", false, "include validated local or cached readings without adding provider requests (watch only)")
	fs.BoolVar(&f.localOnly, "local-only", false, "watch local or cached readings without provider requests or persistence")
	fs.BoolVar(&f.refreshStdin, "refresh-stdin", false, "trigger a read-only JSON watch snapshot on a newline from a pipe")
	fs.StringVar(&f.tool, "tool", "", "subscription tool for quota list or pick (claude or codex)")
	fs.StringVar(&f.account, "account", "", "TOOL/ACCOUNT for saved quota (list) or reset periods (history)")
}

func registerLsFlags(fs *flag.FlagSet, f *lsFlags) {
	fs.BoolVar(&f.cachedOnly, "cached-only", false, "list account readings without provider requests or usage cache writes")
	fs.BoolVar(&f.pins, "pins", false, "list every directory bound with kae pin (alias of kae ls pin)")
	fs.BoolVar(&f.placesOnly, "places-only", false, "list a tool's places without account or subscription readings")
	registerFullFlag(fs, &f.full)
	fs.BoolVar(&f.current, "current", false, "print the current place's path for the target")
	registerPlaceFlags(fs, f)
}

// registerPlaceFlags is the place selection `kae ls`, `kae open` and `kae cd`
// share. open and cd register it alone: they always choose one place, so they
// take no --current (their default) and no --pins.
func registerPlaceFlags(fs *flag.FlagSet, f *lsFlags) {
	fs.Var(&f.at, "at", "the place number N of the target's kae ls listing")
	fs.BoolVar(&f.project, "project", false, "the nearest effective ancestor project level")
	fs.BoolVar(&f.below, "below", false, "a project level below the current directory")
	fs.BoolVar(&f.home, "home", false, "the tool's real home")
	fs.BoolVar(&f.root, "root", false, "the directory holding a project level's .claude/ or .codex/")
	registerScopeFlags(fs, &f.shared, &f.isolated)
}

// registerNavigateFlags is every flag `kae open` and `kae cd` take beyond the
// common ones.
func registerNavigateFlags(fs *flag.FlagSet, f *lsFlags) {
	registerPlaceFlags(fs, f)
	registerPickFlag(fs, &f.pick)
}

// registerPickFlag is the picker `kae open` and `kae cd` add to the place
// selection; `kae ls` prints, so it has nothing to pick.
func registerPickFlag(fs *flag.FlagSet, pick *bool) {
	fs.BoolVar(pick, "pick", false, "choose among the target's places in the picker, even when it has a current place")
}

// registerPinFlags carries -t/--tree on top of the shared scope pair: the tree mode is
// kae pin's alone, so use and run, which register the pair without it, reject -t as an
// undefined flag (exit 64).
func registerPinFlags(fs *flag.FlagSet, shared, isolated, tree, noLink *bool) {
	registerScopeFlags(fs, shared, isolated)
	fs.BoolVar(tree, "tree", false, "one private store for this directory's tree, kept across account switches (claude only)")
	fs.BoolVar(tree, "t", false, "alias for --tree")
	fs.BoolVar(noLink, "no-link", false,
		"do not leave ./.config/<tool> links to this directory's stores (and remove the ones kae made here)")
}

func registerPinReviewFlag(fs *flag.FlagSet, digest *string) {
	fs.StringVar(digest, "expect-plan", "", "apply a reviewed binding or one-tool re-bind using the review digest from its preview")
}

type runFlagValues struct {
	shared, isolated, envMode, sharedConfig, relink bool
	noPrompt, replace, terminalLocal, status        bool
	managedLogin, force, switchOnExit, headless     bool
	profile                                         string
	passEnv                                         []string
	pid, thread, resume                             *string
}

func registerRunFlags(fs *flag.FlagSet, v *runFlagValues) {
	registerScopeFlags(fs, &v.shared, &v.isolated)
	fs.BoolVar(&v.envMode, "env", false, "inject the env-profile vars only (no home redirect, no lock)")
	fs.BoolVar(&v.sharedConfig, "shared-config", false, "share settings and sessions with a private account login")
	fs.BoolVar(&v.managedLogin, "managed-login", false, "with -i, use the Claude account's selected managed login for credentials")
	fs.BoolVar(&v.relink, "relink-shared-config", false, "back up Claude's local overrides, restore shared links, and exit")
	fs.BoolVar(&v.noPrompt, "no-prompt", false, "require verifiable Claude login and workspace setup before launch")
	fs.BoolVar(&v.replace, "exec", false, "replace kae with the shared-config command")
	fs.BoolVar(&v.terminalLocal, "terminal-local", false, "require the terminal-local Codex connection")
	fs.BoolVar(&v.switchOnExit, "switch-on-exit", false, "with --resume, offer to reopen the conversation here under another account after a clean exit")
	fs.BoolVar(&v.headless, "headless", false, "with --resume, send one prompt from standard input to an authorized account")
	fs.Func("pass-env", "pass a named environment variable only to the terminal-local Codex executor (repeatable)", func(name string) error {
		v.passEnv = append(v.passEnv, name)
		return nil
	})
	fs.BoolVar(&v.status, "connection-status", false, "report existing Codex connections without starting one")
	fs.Func("pid", "filter Codex connection status by terminal launch PID", func(value string) error {
		v.pid = &value
		return nil
	})
	fs.Func("thread", "filter Codex connection status by thread UUID", func(value string) error {
		v.thread = &value
		return nil
	})
	fs.BoolVar(&v.force, "force", false, "with --resume, resume a Claude conversation that may stop at Claude's account choice")
	fs.Func("resume", "reopen a saved Claude or Codex conversation by UUID under the selected account", func(value string) error {
		v.resume = &value
		return nil
	})
	registerProfileFlag(fs, &v.profile)
}

func registerMiseInitFlags(fs *flag.FlagSet, profile, mode *string, auto, write *bool) {
	registerProfileFlag(fs, profile)
	// --mode is still parsed so an old `--mode bond|pin|home|overlay` invocation
	// gets a clear rejection rather than "flag not defined".
	fs.StringVar(mode, "mode", constants.ModeAuth, "rendered integration (auth only; bind directories with kae pin)")
	fs.BoolVar(auto, "auto", false, "add a [hooks.enter] running kae use --auto --quiet")
	fs.BoolVar(write, "write", false, "write/update .mise.toml in the current directory")
}

func registerAccountRmFlags(fs *flag.FlagSet, force *bool) {
	fs.BoolVar(force, "force", false, "remove even the active account, dropping it from state")
}

func registerProfileRmFlags(fs *flag.FlagSet, force *bool) {
	fs.BoolVar(force, "force", false, "remove even the default profile, clearing default_profile")
}

func registerProfileDefaultFlags(fs *flag.FlagSet, clear *bool) {
	fs.BoolVar(clear, "clear", false, "clear default_profile")
}

func registerRollbackFlags(fs *flag.FlagSet, to *string, noRestart *bool) {
	fs.StringVar(to, "to", "", "backup id to restore (default: most recent restorable)")
	registerNoRestartFlag(fs, noRestart)
}

// registerUnpinFlags is the `kae unpin` extra-flag registrar, shared with the
// completion flag registry so `kae unpin --<TAB>` offers it.
func registerUnpinFlags(fs *flag.FlagSet, purge *bool) {
	fs.BoolVar(purge, "purge", false, "also delete this directory's per-directory keychain credentials (sessions and settings are kept)")
}

func registerCompletionFlags(fs *flag.FlagSet, install, refresh, noFunction *bool) {
	fs.BoolVar(install, "install", false, "register the completion script interactively")
	fs.BoolVar(noFunction, "no-function", false, "print the completion alone, without the kae shell function (the shape of a completion file)")
	fs.BoolVar(refresh, "refresh", false, "rewrite already-registered completion files from this binary (no shell arg; never creates a new registration)")
}

// commandFlagSpec describes how a command builds its flag set, so flagSetFor can
// reproduce it for `kae __complete flags`.
type commandFlagSpec struct {
	dryRun bool                // whether parseCommon was called with withDryRun
	extra  func(*flag.FlagSet) // the command's extra-flag registrar (throwaway targets)
}

func registerReloginFlags(fs *flag.FlagSet, scope, browserLogin, automatic **string, verifyBrowser, due, watch, deviceCode, setupBrowser, renewManaged *bool) {
	fs.Func("automatic", "show or change automatic login maintenance", func(value string) error {
		*automatic = &value
		return nil
	})
	fs.BoolVar(watch, "watch", false, "refresh due managed Codex logins and watch saved Claude login deadlines")
	fs.BoolVar(due, "due", false, "preview accounts whose saved login needs review; requires --dry-run")
	fs.BoolVar(deviceCode, "device-code", false, "approve an idle managed Codex login using a device code")
	fs.BoolVar(renewManaged, "renew-managed", false, "check or renew a managed Claude Keychain login")
	fs.BoolVar(setupBrowser, "setup-browser", false, "open a dedicated Chrome profile for this account on macOS")
	fs.BoolVar(verifyBrowser, "verify-browser", false, "verify the login from the configured Chrome profile on macOS")
	fs.Func("browser-login", "prepare, apply, or discard a verified Codex browser login", func(value string) error {
		*browserLogin = &value
		return nil
	})
	fs.Func("scope", "store scope for preview or named relogin", func(value string) error {
		*scope = &value
		return nil
	})
}

type pinPluginExpectation struct {
	revision int64
	mode     constants.PinPluginMode
	plugin   string
}

func registerPinPluginFlags(fs *flag.FlagSet, expected *pinPluginExpectation) {
	fs.Func("expected", "save only when the pin plugin policy revision matches", func(value string) error {
		number, selection, supplied := strings.Cut(value, ":")
		parsed, err := strconv.ParseInt(number, 10, 64)
		if err != nil || parsed < 0 || parsed > config.MaxPinPluginsRevision {
			return l10n.Errorf("expected revision must be between 0 and %d", config.MaxPinPluginsRevision)
		}
		want := pinPluginExpectation{revision: parsed}
		if supplied {
			raw, plugin, ok := strings.Cut(selection, ":")
			mode, valid := constants.Parse[constants.PinPluginMode](raw)
			if !ok || !valid || mode == constants.PinPluginsOff && plugin != "" || mode != constants.PinPluginsOff && !config.ValidPinPlugin(plugin) {
				return l10n.Errorf("expected selection must be N:off: or N:MODE:plugin@marketplace")
			}
			want.mode, want.plugin = mode, plugin
		}
		*expected = want
		return nil
	})
}

// commandFlagSpecs maps each public command (and its router aliases) to its flag
// spec. A command with only the common flags is absent (the zero spec yields the
// common set). Subcommand-only flags are attached to the parent command so
// `kae account --<TAB>` / `kae profile --<TAB>` still offer them.
var commandFlagSpecs = map[string]commandFlagSpec{
	"relogin": {dryRun: true, extra: func(fs *flag.FlagSet) {
		registerReloginFlags(fs, new(*string), new(*string), new(*string), new(bool), new(bool), new(bool), new(bool), new(bool), new(bool))
	}},
	"sessions":   {extra: func(fs *flag.FlagSet) { registerSessionsFlags(fs, new(string)) }},
	"uninstall":  {dryRun: true, extra: func(fs *flag.FlagSet) { registerUninstallFlags(fs, new([]string)) }},
	"add":        {dryRun: true, extra: func(fs *flag.FlagSet) { registerAddFlags(fs, new(bool), new(bool), new(bool), new(string)) }},
	"approve":    {dryRun: true, extra: func(fs *flag.FlagSet) { registerApproveFlags(fs, new(bool)) }},
	"use":        {dryRun: true, extra: func(fs *flag.FlagSet) { registerUseFlags(fs, new(useFlagValues)) }},
	"status":     {extra: func(fs *flag.FlagSet) { registerFullFlag(fs, new(bool)) }},
	"statusline": {extra: func(fs *flag.FlagSet) { registerStatuslineFlags(fs, new(bool), new(bool)) }},
	"accounts":   {extra: func(fs *flag.FlagSet) { registerFullFlag(fs, new(bool)) }},
	"ls":         {extra: func(fs *flag.FlagSet) { registerLsFlags(fs, new(lsFlags)) }},
	"open":       {extra: func(fs *flag.FlagSet) { registerNavigateFlags(fs, new(lsFlags)) }},
	"cd":         {extra: func(fs *flag.FlagSet) { registerNavigateFlags(fs, new(lsFlags)) }},
	"pin": {dryRun: true, extra: func(fs *flag.FlagSet) {
		registerPinFlags(fs, new(bool), new(bool), new(bool), new(bool))
		registerPinReviewFlag(fs, new(string))
	}},
	"pin-plugins": {dryRun: true, extra: func(fs *flag.FlagSet) { registerPinPluginFlags(fs, new(pinPluginExpectation)) }},
	"unpin":       {extra: func(fs *flag.FlagSet) { registerUnpinFlags(fs, new(bool)) }},
	"run": {dryRun: true, extra: func(fs *flag.FlagSet) {
		registerRunFlags(fs, &runFlagValues{})
	}},
	"mise": {extra: func(fs *flag.FlagSet) {
		registerMiseInitFlags(fs, new(string), new(string), new(bool), new(bool))
	}},
	"completion":   {extra: func(fs *flag.FlagSet) { registerCompletionFlags(fs, new(bool), new(bool), new(bool)) }},
	"app":          {dryRun: true, extra: func(fs *flag.FlagSet) { registerAppListFlags(fs, new(bool)) }},
	"preservation": {dryRun: true},
	"quota":        {dryRun: true, extra: func(fs *flag.FlagSet) { registerQuotaFlags(fs, &quotaFlags{}) }},
	"rollback":     {dryRun: true, extra: func(fs *flag.FlagSet) { registerRollbackFlags(fs, new(string), new(bool)) }},
	"account": {dryRun: true, extra: func(fs *flag.FlagSet) {
		registerAccountRmFlags(fs, new(bool)) // account rm --force
	}},
	"profile": {dryRun: true, extra: func(fs *flag.FlagSet) {
		registerProfileRmFlags(fs, new(bool))      // profile rm --force
		registerProfileDefaultFlags(fs, new(bool)) // profile default --clear
	}},
}

// commandAliases maps the router's command aliases to their canonical name so
// flagSetFor keys commandFlagSpecs by canonical name only (the completion script
// passes the command word verbatim, alias or not).
var commandAliases = map[string]string{"u": "use", "p": "pin", "r": "run", "d": "doctor", "s": "status"}

// flagSetFor builds the flag set a command parses (common flags + the command's
// extras), so `kae __complete flags <cmd>` can list exactly the flags the parser
// accepts. An unknown command yields the common flags only.
func flagSetFor(cmd string) *flag.FlagSet {
	if canon, ok := commandAliases[cmd]; ok {
		cmd = canon
	}
	fs := newFlagSet(cmd)
	var opts commonOpts
	spec := commandFlagSpecs[cmd]
	registerCommonFlags(fs, &opts, spec.dryRun)
	if spec.extra != nil {
		spec.extra(fs)
	}
	return fs
}

// flagCompletions returns the command's flags as completion tokens (`--name`, or
// `-n` for single-character flags), in flag.FlagSet's lexical order.
func flagCompletions(cmd string) []string {
	var out []string
	flagSetFor(cmd).VisitAll(func(f *flag.Flag) {
		if len(f.Name) == 1 {
			out = append(out, "-"+f.Name)
		} else {
			out = append(out, "--"+f.Name)
		}
	})
	return out
}

// valuedFlagCompletions lists both dash spellings accepted by flag.FlagSet.
// Shells use these tokens only to consume values, not as display candidates.
func valuedFlagCompletions(cmd string) []string {
	var out []string
	flagSetFor(cmd).VisitAll(func(f *flag.Flag) {
		if flagTakesValue(f) {
			out = append(out, "-"+f.Name, "--"+f.Name)
		}
	})
	return out
}

// flagTakesValue reports whether the flag package reads the argument after f as
// its value: every flag but a boolean one.
func flagTakesValue(f *flag.Flag) bool {
	value, ok := f.Value.(interface{ IsBoolFlag() bool })
	return !ok || !value.IsBoolFlag()
}
