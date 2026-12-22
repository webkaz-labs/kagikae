package l10n

// machineOutput is a permanent allowlist: functions whose literal prints are
// machine lines, never localized (docs/CLI.md § Localization, "Machine lines"):
// generated files and blocks, the `# warning:` comments written into them, and
// the `export` lines printed for a shell to run. Keyed "file:function"; an entry
// that matches no literal print fails the test.
var machineOutput = map[string]bool{
	"internal/config/config.go:InitialContent":                 true, // config.toml kae init writes
	"internal/cmd/completion_install.go:renderMiseHookBlock":   true, // global mise hook block
	"internal/cmd/fragment.go:renderDirFragment":               true, // per-directory mise fragment
	"internal/cmd/fragment.go:recordGitExclude":                true, // info/exclude entry
	"internal/cmd/fragment.go:exportFallback":                  true, // export lines
	"internal/cmd/global_fragment.go:App.renderGlobalFragment": true, // global mise fragment
	"internal/cmd/global_fragment.go:App.globalExportFallback": true, // export lines
	"internal/cmd/miseinit.go:App.miseBlock":                   true, // .mise.toml block and tasks
	"internal/cmd/miseinit.go:writeEnvEntries":                 true, // [env] and its # warning: comments
}

// notLocalized is the permanent allowlist of errors kae never shows a person, so
// they are not messages and stay English (docs/CLI.md § Localization, "Where
// messages are composed"). Keyed "file" or "file:function", with the reason;
// an entry that matches no `fmt.Errorf` or `errors.New` call fails the test.
var notLocalized = map[string]string{
	"internal/cmd/run_claude_managed_isolated.go": "errClaudeManagedCredentialUnreadable stays inside readCredential's caller: bind " +
		"reports every read failure as the localized unverified-login error and never prints the sentinel; " +
		"drop this entry if the sentinel is ever displayed",
	"internal/cmd/resident_daemon_version.go": "errDaemonCommandMissing is matched by the Codex turn check with errors.Is, which then " +
		"refuses the switch with its own localized error, and the version probe drops it; drop this entry if the sentinel is ever displayed",
	"internal/adapter/codex/sessions.go": "ObserveSessions exports only an allowlisted SessionObservation and reduces every internal error to " +
		"unavailable, partial or unsupported without printing it; errSessionShape is matched by identity and carries no peer data; " +
		"drop this entry if an error ever escapes the observer or is displayed",

	"internal/preservation/store.go": "every error reaches a person only through cmd's preservationError, " +
		"which maps the sentinels to its own messages and never prints the rest: a backend error may carry " +
		"credential material, so translating one would imply it may be shown; drop this entry if cmd ever shows a store error other than through preservationError",
	"internal/wsrpc/wsrpc.go": "the resident-daemon probe and codex session observer reduce every error to " +
		"observation tokens and print none: a peer's message may carry personal data, so translating one would " +
		"imply it may be shown; drop this entry if cmd ever shows a wsrpc error",
	"internal/desktopapp/desktopapp.go": "its only caller, cmd's ChatGPT app handling, reduces every error to a " +
		"residents token and a fixed warning and prints none of them; drop this entry if cmd ever shows a desktopapp error",
	"internal/companion/companion.go:Spec.validate": "called only by Register, which panics at init on a " +
		"programmer error in the companion registry",
	"internal/runner/runner.go": "its one sentinel, ErrStillRunning, is matched by cmd's daemon restart with " +
		"errors.Is, which then says restart_pending in a warning of its own and prints the error nowhere; " +
		"drop this entry if cmd ever shows it; an error added to runner.go later is not covered by this reason " +
		"and needs one of its own or a message",
}
