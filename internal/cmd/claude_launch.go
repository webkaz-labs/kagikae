package cmd

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/lock"
	"github.com/webkaz-labs/kagikae/internal/paths"
)

type claudeLaunchReport struct {
	SchemaVersion int    `json:"schema_version"`
	OK            bool   `json:"ok"`
	Status        string `json:"status"`
	Scope         string `json:"scope"`
	Reason        string `json:"reason"`
	Account       string `json:"account,omitempty"`

	dir, digest string
	generation  time.Time
}

func cmdClaudeLaunchDiagnostic(ctx context.Context, args []string, newApp func(string) *App) int {
	flags, positionals := splitArgs(args)
	var diagnose, warningOnly bool
	opts, ok := parseCommon("statusline", flags, false, func(fs *flag.FlagSet) {
		registerStatuslineFlags(fs, &diagnose, &warningOnly)
	})
	if !ok {
		return constants.ExitUsage
	}
	// Exactly one mode applies: the two flags do not combine, and --json and
	// --config belong to --diagnose (a plain callback takes neither).
	if len(positionals) != 1 || positionals[0] != constants.ToolClaude || diagnose == warningOnly ||
		(warningOnly && (opts.Format == formatJSON || opts.ConfigPath != "")) {
		return usageLine("statusline claude [--diagnose [--json] | --warning-only]")
	}
	if warningOnly {
		return runClaudeStatusline(ctx, true, newApp)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return finish(opts, l10n.Errorf("cannot find the home directory"))
	}
	env := claudeProcessEnv(home, newApp(opts.ConfigPath).Env.Proc)
	report, held := claudeLaunchAttribution(ctx, paths.Resolve(env.Getenv, home), env, opts.ConfigPath, os.Getppid(), time.Now(), claudeAncestorStartedAt, newApp)
	held.Release()
	if opts.Format == formatJSON {
		return encodeJSON(report)
	}
	fmt.Fprintln(os.Stdout, formatClaudeLaunchReport(report))
	return constants.ExitOK
}

func claudeLaunchAttribution(ctx context.Context, p paths.Paths, env adapter.Env, configPath string, parent int, now time.Time,
	startedAt func(context.Context, int) claudeLaunchTime, newApp func(string) *App,
) (claudeLaunchReport, *lock.Lock) {
	report := claudeLaunchReport{
		SchemaVersion: constants.SchemaVersion, OK: true,
		Status: constants.ClaudeLaunchStatusUnavailable, Scope: constants.ClaudeLaunchScopeUnknown,
	}
	name, scope := claudeStatuslineScope(p, env)
	report.Scope = scope
	if scope == constants.ClaudeLaunchScopeUnknown {
		report.Reason = constants.ClaudeLaunchReasonOverride
		return report, nil
	}
	if scope == constants.ClaudeLaunchScopeUnmanaged {
		report.Reason = constants.ClaudeLaunchReasonUnmanagedStore
		return report, nil
	}
	if claudeStatuslinePlaintextFallback(p, env, configPath) {
		// Claude without Keychain access runs on that file, whatever the
		// selection or the identity cache names.
		report.Reason = constants.ClaudeLaunchReasonPlaintextCredential
		return report, nil
	}
	var dir, digest string
	prepare := func(name string) {
		dir, digest, report.generation = claudeStatuslineAccount(ctx, p, name, configPath, newApp)
	}
	var held *lock.Lock
	if scope == constants.ClaudeLaunchScopeDirectShared {
		name, held, report.Reason = claudeDirectStatuslineAccount(ctx, p, env, parent, now, startedAt, prepare)
		if name == "" {
			return report, nil
		}
	} else {
		prepare(name)
	}
	if digest == "" {
		report.Reason = constants.ClaudeLaunchReasonSnapshotMissing
		return report, held
	}
	liveIdentity := claudeadapter.LiveOAuthIdentityDigest(env)
	switch {
	case liveIdentity == "":
		report.Reason = constants.ClaudeLaunchReasonLiveIdentityMissing
	case digest != liveIdentity:
		report.Reason = constants.ClaudeLaunchReasonIdentityMismatch
	default:
		report.Status = constants.ClaudeLaunchStatusMatched
		report.Reason = constants.ClaudeLaunchReasonIdentityMatches
		report.Account, report.dir, report.digest = name, dir, digest
	}
	return report, held
}

func formatClaudeLaunchReport(report claudeLaunchReport) string {
	var scope string
	switch report.Scope {
	case constants.ClaudeLaunchScopeAccountStore:
		scope = l10n.Sprintf("managed account store")
	case constants.ClaudeLaunchScopeManagedLogin:
		scope = l10n.Sprintf("managed login")
	case constants.ClaudeLaunchScopeTemporaryShared:
		scope = l10n.Sprintf("temporary shared launch")
	case constants.ClaudeLaunchScopeDirectShared:
		scope = l10n.Sprintf("direct shared launch")
	case constants.ClaudeLaunchScopeUnmanaged:
		scope = l10n.Sprintf("unmanaged credential store")
	default:
		scope = l10n.Sprintf("unknown launch scope")
	}
	if report.Status == constants.ClaudeLaunchStatusMatched {
		return l10n.Sprintf("Claude account %s matches the local login record (%s).", report.Account, scope)
	}
	var reason string
	switch report.Reason {
	case constants.ClaudeLaunchReasonOverride:
		reason = l10n.Sprintf("An authentication override is set.")
	case constants.ClaudeLaunchReasonUnmanagedStore:
		reason = l10n.Sprintf("Kagikae has no account binding for this store.")
	case constants.ClaudeLaunchReasonSelectionUnavailable:
		reason = l10n.Sprintf("No matching shared selection is available.")
	case constants.ClaudeLaunchReasonStartUnverified:
		reason = l10n.Sprintf("The Claude process start does not confirm the shared selection.")
	case constants.ClaudeLaunchReasonSnapshotMissing:
		reason = l10n.Sprintf("The saved login record is unavailable.")
	case constants.ClaudeLaunchReasonLiveIdentityMissing:
		reason = l10n.Sprintf("The local login record is unavailable.")
	case constants.ClaudeLaunchReasonIdentityMismatch:
		reason = l10n.Sprintf("The local and saved login records disagree.")
	case constants.ClaudeLaunchReasonPlaintextCredential:
		reason = l10n.Sprintf("A plaintext Claude credential exists beside the Keychain store.")
	}
	return l10n.Sprintf("Claude account unavailable (%s). %s", scope, reason)
}
