package cmd

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/companion"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
	"github.com/webkaz-labs/kagikae/internal/secret"
)

type doctorReport struct {
	SchemaVersion int                              `json:"schema_version"`
	OK            bool                             `json:"ok"`
	Platform      string                           `json:"platform"`
	SecretBackend string                           `json:"secret_backend"`
	Checks        reportschema.List[adapter.Check] `json:"checks"`
}

func cmdDoctor(ctx context.Context, args []string, newApp func(string) *App) int {
	flags, positionals := splitArgs(args)
	opts, ok := parseCommon("doctor", flags, false, nil)
	if !ok {
		return constants.ExitUsage
	}
	toolFilter := ""
	switch len(positionals) {
	case 0:
	case 1:
		toolFilter = positionals[0]
		// Route through the shared validateTool so doctor reuses the one
		// unknown-tool error (with its did-you-mean hint and removed-tool
		// successor message) instead of a divergent copy.
		if err := validateTool(toolFilter); err != nil {
			return finish(opts, err)
		}
	default:
		return usageLine("doctor [tool] [--json]")
	}
	app := newApp(opts.ConfigPath)
	return runDoctor(ctx, app, opts, toolFilter)
}

// runDoctor exits 0/1 (health pass/fail) by design, not via the general
// exit-code table — see docs/CLI.md.
func runDoctor(ctx context.Context, app *App, opts commonOpts, toolFilter string) int {
	report := buildDoctor(ctx, app, toolFilter, doctorOptIns{
		tokenDrift: app.resolveTokenDriftOptIn(opts, toolFilter),
		// resident_drift's socket half connects to the daemon, which has side
		// effects on it, so only --yes turns it on (docs/CLI.md § `kae doctor
		// --json`); doctor does not ask for it.
		residentSocket: opts.Yes,
	})
	if toolFilter != "" {
		// Naming a tool skips companion bindings and individual bound directories.
		// The machine-wide pin-index completeness check still runs. A filtered run that prints
		// nothing about them reads as "they are fine". stderr, not a check, so the
		// JSON contract does not grow a row for something the caller filtered out.
		notef("companion and bound-directory checks are not per-tool and were skipped; to include them, run: kae doctor")
	}
	exit := constants.ExitOK
	if !report.OK {
		exit = constants.ExitError
	}
	if opts.Format == formatJSON {
		if code := encodeJSON(report); code != constants.ExitOK {
			return code
		}
		return exit
	}
	var unused []string
	if toolFilter == "" {
		unused = app.unusedTools(report.Checks)
	}
	printDoctorReport(report, unused, opts)
	return exit
}

// resolveTokenDriftOptIn decides whether to run the opt-in, network-backed token
// drift check. It only applies to the unfiltered report and only when the pinned
// profile actually has an eligible token companion (otherwise prompting is
// noise): --yes opts in non-interactively; a JSON or non-tty run cannot prompt
// so it skips; an interactive run asks.
func (app *App) resolveTokenDriftOptIn(opts commonOpts, toolFilter string) bool {
	if toolFilter != "" {
		return false
	}
	if _, cands := app.tokenDriftCandidates(); len(cands) == 0 {
		return false
	}
	if opts.Yes {
		return true
	}
	if opts.Format == formatJSON || !stdinIsTTY() {
		return false
	}
	return promptTokenDriftCheck()
}

// stdinIsTTY reports whether stdin is a terminal, so doctor only prompts when a
// human can answer (a pipe or CI run skips). Uses the char-device mode bit to
// avoid a terminal-detection dependency.
func stdinIsTTY() bool {
	fi, err := os.Stdin.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

// promptTokenDriftCheck asks before making the network call the token drift
// check needs. Default (blank/anything but yes) is no, matching the opt-in
// intent. Mirrors promptCompletionChoice's stderr-prompt / stdin-read pattern.
func promptTokenDriftCheck() bool {
	promptf("Check token companion identity over the network (e.g. gh api user)? [y/N]: ")
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	return isYes(line)
}

// isYes reports whether a confirmation's answer line is yes: `y` or `yes` in
// any case, around spaces. Anything else, the empty answer included, is no. The
// accepted answers do not depend on the language (docs/CLI.md § Localization).
func isYes(line string) bool {
	switch strings.TrimSpace(strings.ToLower(line)) {
	case "y", "yes":
		return true
	}
	return false
}

// doctorOptIns are the doctor checks a run opts into: the networked token drift
// check, and resident_drift's connection to the managed daemon.
type doctorOptIns struct {
	tokenDrift, residentSocket bool
}

func buildDoctor(ctx context.Context, app *App, toolFilter string, optIns doctorOptIns) *doctorReport {
	// One managed-login observation per account serves every check of this run.
	if app.claudeObservations == nil {
		app.claudeObservations = newClaudeObservationCache()
		defer func() { app.claudeObservations = nil }()
	}
	report := &doctorReport{
		SchemaVersion: constants.SchemaVersion,
		OK:            true,
		Platform:      app.Env.GOOS,
		Checks:        []adapter.Check{},
	}

	// config
	if app.ConfigErr != nil {
		report.Checks = append(report.Checks, adapter.Check{
			Code:    constants.CheckConfigValid,
			Status:  constants.StatusError,
			Message: msgf("config %s: %v", app.displayPath(app.ConfigPath), app.ConfigErr),
		})
	} else {
		report.Checks = append(report.Checks, adapter.Check{
			Code:    constants.CheckConfigValid,
			Status:  constants.StatusOK,
			Message: msgf("config: %s", app.displayPath(app.ConfigPath)),
		})
		for _, warning := range app.ConfigWarnings {
			report.Checks = append(report.Checks, adapter.Check{
				Code:   constants.CheckConfigValid,
				Status: constants.StatusWarn, Message: warning,
			})
		}
	}

	// secret backend
	be, err := app.secretBackend()
	if err != nil {
		report.SecretBackend = "unavailable"
		report.Checks = append(report.Checks, adapter.Check{
			Code:   constants.CheckSecretBackend,
			Status: constants.StatusError, Message: l10n.Of(err),
		})
	} else {
		report.SecretBackend = be.Name()
		var status constants.CheckStatus = constants.StatusOK
		checkMessage := msgf("secret backend: %s", be.Name())
		if be.Name() == secret.BackendFile {
			status = constants.StatusWarn
			checkMessage = msgf("secret backend: %s (plaintext file backend; secrets are stored unencrypted)", be.Name())
		}
		report.Checks = append(report.Checks, adapter.Check{
			Code:   constants.CheckSecretBackend,
			Status: status, Message: checkMessage,
		})
	}

	// per tool. Detect reads each tool's live credential here through app.Env, and the
	// live half of credential_stale / credential_expiring reads the active account's
	// real-home copy right after the loop (it is emitted after the snapshot half,
	// below), as credential_account_conflict does for codex. One keychain read cache
	// spans all three; doctor writes no credential. Inside a bound directory app.Env
	// names the bound store, so for claude, which has no conflict read, the real home's
	// item is one more `security` call (docs/CLI.md § Credential freshness in listings).
	liveCtx := keychain.WithReadCache(ctx)
	for _, tool := range app.enabledTools() {
		if toolFilter != "" && tool != toolFilter {
			continue
		}
		ad, err := adapter.ForTool(tool)
		if err != nil {
			report.Checks = append(report.Checks, adapter.Check{
				Tool: tool,
				Code: constants.CheckUnsupported, Status: constants.StatusError, Message: l10n.Of(err),
			})
			continue
		}
		report.Checks = append(report.Checks, ad.Doctor(liveCtx, app.Env)...)
	}
	lives := app.activeLiveCredentials(liveCtx, toolFilter)

	// upstream behaviour-assumption drift: the installed tool has moved past the
	// version kae's assumptions were verified on. Per-tool, so it honors the
	// filter, and needs no secret backend.
	// The same round runs resident_drift's `daemon version` half, whose findings
	// join the socket half's below.
	versionChecks, daemonVersionChecks := app.doctorProbeRound(ctx, toolFilter)
	report.Checks = append(report.Checks, versionChecks...)
	// ...and the assumptions nobody has re-checked in six months, which the
	// version comparison cannot see because it needs the tool to have moved.
	report.Checks = append(report.Checks, app.assumptionAgeChecks(toolFilter)...)
	// A managed daemon holding another account than the live credential, or none: a
	// local probe of its socket (no subprocess of the tool, no network), opt-in
	// because connecting has side effects on the daemon; like the version checks
	// it honors the filter and needs no secret backend. The `daemon version`
	// half's findings, from the round above, follow it.
	if optIns.residentSocket {
		report.Checks = append(report.Checks, app.residentDriftChecks(ctx, toolFilter)...)
	}
	report.Checks = append(report.Checks, daemonVersionChecks...)
	// state.json naming an account that has no snapshot. Deliberately out here and
	// not with the credential-health checks: it needs no secret backend, and an
	// unavailable backend is exactly when a user is diagnosing and least wants a
	// check to vanish.
	report.Checks = append(report.Checks, app.activeOrphanChecks(toolFilter)...)
	// A managed login the provider rejected, and automatic login maintenance
	// that is on without a working job. Neither needs the backend.
	report.Checks = append(report.Checks, app.managedLoginRejectedChecks(ctx, toolFilter)...)
	report.Checks = append(report.Checks, app.automaticJobChecks(ctx, toolFilter)...)
	// A live login that mixes two accounts: its snapshot half runs with the credential
	// health checks below, but the live read needs no backend, so it stays out here.
	report.Checks = append(report.Checks, app.credentialConflictLiveChecks(liveCtx, toolFilter)...)

	// credential health: stale snapshots and orphaned secret items. Reuse the
	// backend resolved above; skip when it is unavailable. snapshotCtx is the one
	// read cache the snapshot readers below share (credentialHealthChecks says why).
	snapshotCtx := secret.WithReadCache(ctx)
	var activeSnapshots map[string]constants.CredentialState
	if err == nil {
		healthChecks, snapshots := app.credentialHealthChecks(snapshotCtx, be, toolFilter)
		activeSnapshots = snapshots
		report.Checks = append(report.Checks, healthChecks...)
	}
	// A plaintext Claude credential beside the Keychain store: the backend only
	// attributes it, so an unavailable one still reports the file.
	report.Checks = append(report.Checks, app.claudePlaintextFallbackChecks(ctx, be, err, toolFilter)...)
	report.Checks = append(report.Checks, app.claudeAcknowledgementChecks(ctx, toolFilter)...)
	// Reported against the snapshot half's verdicts, so it says only what that half
	// does not; with no backend every snapshot counts as unknown.
	report.Checks = append(report.Checks, liveCredentialChecks(lives, activeSnapshots, app.Now(), app.loginRoutes())...)
	if err == nil {
		// Recorded identity validity and live identity drift both need the backend
		// and honor the tool filter; validity includes inactive accounts.
		cached := secret.Cached(be)
		report.Checks = append(report.Checks, app.identityRecordChecks(snapshotCtx, cached, toolFilter)...)
		report.Checks = append(report.Checks, app.identityDriftChecks(snapshotCtx, cached, toolFilter)...)
	}
	if toolFilter == "" || toolFilter == constants.ToolClaude {
		env := app.Env
		if app.shellEnv != nil {
			env = *app.shellEnv
		}
		if env.Getenv(isolationEnvVar(constants.ToolClaude)) != "" {
			name, scope := claudeStatuslineScope(app.Paths, env)
			if claudePinnedLoginDrift(app.Paths, env, scope, name) {
				report.Checks = append(report.Checks, adapter.Check{
					Tool: constants.ToolClaude, Code: constants.CheckManagedBinding, Status: constants.StatusWarn,
					Message: msgf("This shell and the recorded Claude pin use different login paths. In a fresh terminal in the original directory, check the active pin, account and original CLAUDE_CONFIG_DIR before running claude --resume."),
				})
			}
		}
		if m := app.claudeLoginMismatchReport(); m != nil {
			report.Checks = append(report.Checks, m.check())
		} else if check, ok := app.currentClaudeLoginCheck(ctx); ok {
			report.Checks = append(report.Checks, check)
		}
	}

	report.Checks = append(report.Checks, app.claudeManagedLoginChecks(ctx, toolFilter)...)

	// An incomplete index affects shared credential attribution machine-wide,
	// including when a tool filter omits the per-directory findings.
	report.Checks = append(report.Checks, app.pinChecks(toolFilter)...)

	// bound-directory health: a bound directory that is gone, or that binds an
	// account that is. Offline and backend-free; unfiltered, like the companion
	// checks, because a stale binding is a property of the directory.
	//
	// pinCredentialChecks is the other half — the credential *inside* a live
	// binding, which the snapshot checks above cannot see because a bound directory
	// does not use a snapshot. It reads the per-directory stores live and needs no
	// secret backend, so it runs even when the backend is unavailable.
	if toolFilter == "" {
		// Walked once for both halves: it is a read of the pin index plus a fragment per
		// bound directory, and the two must agree on what is bound anyway.
		stores := app.boundDirStores()
		report.Checks = append(report.Checks, app.pinCredentialChecks(ctx, stores)...)
		report.Checks = append(report.Checks, pinUnsplitChecks(stores)...)
		report.Checks = append(report.Checks, app.managedBindingChecks(ctx, stores)...)
		report.Checks = append(report.Checks, app.realHomeRefChecks(ctx)...)
		if err == nil {
			report.Checks = append(report.Checks, app.pinIdentityChecks(ctx, be, stores)...)
			// The third consumer of the same walk: whether one bound copy of an account
			// has been overtaken by another copy of it. Needs the backend for both the
			// account snapshot it compares against and the attribution it requires.
			report.Checks = append(report.Checks, app.pinSupersededChecks(ctx, be, stores)...)
		}
	}

	if toolFilter == "" || toolFilter == constants.ToolCodex {
		report.Checks = append(report.Checks, app.codexAppChecks(ctx)...)
		report.Checks = append(report.Checks, app.codexRenewalBlockedChecks(ctx, toolFilter, report.Checks)...)
	}

	if toolFilter == "" || toolFilter == constants.ToolClaude {
		report.Checks = append(report.Checks, app.claudeFailingLoginChecks(ctx, report.Checks)...)
	}

	// companion binding health (config-level). Companions are not tools, so
	// these run only for the unfiltered report.
	if err == nil && toolFilter == "" {
		report.Checks = append(report.Checks, app.companionChecks(ctx, be)...)
	}

	// companion live-identity drift (subprocess): the commit-misidentity guard.
	// Unfiltered only, like companionChecks; needs no secret backend, so it runs
	// even when the backend is unavailable.
	if toolFilter == "" {
		report.Checks = append(report.Checks, app.companionDriftChecks(ctx)...)
	}

	// companion token-identity drift (opt-in, network): the token counterpart to
	// companionDriftChecks. Runs only when the caller opted in (--yes or the
	// doctor prompt), since it makes a network call.
	if toolFilter == "" {
		report.Checks = append(report.Checks, app.companionTokenDriftChecks(ctx, optIns.tokenDrift)...)
	}

	for _, check := range report.Checks {
		if check.Status == constants.StatusError {
			report.OK = false
		}
	}
	return report
}

// companionChecks reports companion binding health: a bound token knob with no
// stored secret (the mise exec() lookup would fail at eval time) and a bound
// companion whose CLI is missing from PATH (the binding has no effect). These
// are config-level and deterministic; the live counterpart that compares actual
// git output against the bound identity is companionDriftChecks. The binary
// check is emitted once per companion id even when several profiles bind it.
func (app *App) companionChecks(ctx context.Context, be secret.Backend) []adapter.Check {
	checks := []adapter.Check{}
	binaryChecked := map[string]bool{}
	for _, profileName := range sortedKeys(app.Config.Profiles) {
		companions := app.Config.Profiles[profileName].Companions
		for _, id := range constants.Companions {
			data, bound := companions[id]
			if !bound {
				continue
			}
			spec, ok := companion.For(id)
			if !ok {
				continue
			}
			if !binaryChecked[id] {
				binaryChecked[id] = true
				if _, err := app.Env.LookPath(spec.Binary); err != nil {
					checks = append(checks, adapter.Check{
						Tool: id, Code: constants.CheckCompanionBinary, Status: constants.StatusWarn,
						Message: msgf("%s not found in PATH; the %s binding has no effect until it is installed", spec.Binary, id),
					})
				}
			}
			if spec.Secret() {
				for _, knob := range sortedKeys(data) {
					if knob == constants.CompanionKnobExpectedLogin {
						continue // non-secret metadata; never lives in the secret backend
					}
					if _, found, gerr := be.Get(ctx, companion.SecretRef(profileName, id, knob)); gerr == nil && !found {
						checks = append(checks, adapter.Check{
							Tool: id, Code: constants.CheckCompanionMissing, Status: constants.StatusWarn,
							Message: msgf("profile %s: %s token %s is not stored; run: kae companion add %s %s %s",
								profileName, id, knob, profileName, id, knob),
						})
					}
				}
			}
		}
	}
	return checks
}

// credentialHealthChecks surfaces credential staleness the switch path only
// warns about inline: expired snapshots reusing the switch-time warning's
// predicate, plus the two directions in which a snapshot and the secret backend
// can disagree — a payload the snapshot declares and the backend lacks
// (secretMissingChecks), and a stored key with no snapshot dir behind it
// (orphanChecks, only where the backend can enumerate).
//
// The snapshot-reading halves are given a coalescing view of the backend,
// because they read the same payloads: accountFreshness reads each datable account's
// credential to date it, secretMissingChecks reads it again to ask whether it is
// there at all, credentialConflictSnapshotChecks and claudeOwnerMismatchChecks read it
// once more for their verdicts, and claudeOwnerMismatchChecks reads claude's identity
// record, which buildDoctor's identityRecordChecks and identityDriftChecks read again.
// On darwin every such read is a `security` subprocess, so without the cache each
// added check multiplied them. The cache lives in ctx, which buildDoctor opens once
// for all of those readers; a caller passing a ctx without one reads uncached.
// orphanChecks keeps the **raw** backend
// on purpose — secret.Cached does not forward the Enumerator capability, and passing
// the wrapper would silently switch orphan detection off wherever it still works.
//
// It also returns the snapshot state of each tool's active account, which doctor's
// live half (liveCredentialChecks) is judged against. A tool whose active snapshot
// kae could not judge is absent from the map.
func (app *App) credentialHealthChecks(ctx context.Context, be secret.Backend, toolFilter string) ([]adapter.Check, map[string]constants.CredentialState) {
	cached := secret.Cached(be)
	checks := []adapter.Check{}
	activeStates := map[string]constants.CredentialState{}
	st, stErr := app.loadState()
	active := activeOf(st, stErr)
	routes := app.loginRoutes()
	route := func(acc account.Account) loginRoute {
		return routes(acc.Tool, isActive(active, acc))
	}
	accounts, err := account.List(app.Paths.AccountsDir())
	// Stale rows wait for the managed-login check, which starts its timeout
	// only after every saved login is read (quota list and ls do the same).
	type staleRow struct {
		index  int
		acc    account.Account
		detail message
		now    time.Time
	}
	var stale []staleRow
	if err == nil {
		for _, acc := range accounts {
			if toolFilter != "" && acc.Tool != toolFilter {
				continue
			}
			info, err := app.accountFreshness(ctx, cached, acc)
			if err != nil {
				continue
			}
			now := app.Now()
			cred := credentialStateAt(info, now)
			if isActive(active, acc) && cred.State != "" {
				activeStates[acc.Tool] = cred.State
			}
			switch cred.State {
			case constants.CredentialStale:
				stale = append(stale, staleRow{len(checks), acc, staleCredentialDetail(info, acc.Tool, acc.Name, route(acc)), now})
				checks = append(checks, adapter.Check{})
			case constants.CredentialExpiring:
				// Ahead of the deadline, so this is the window in which a re-login is
				// still a choice rather than an interruption — which is the whole
				// difference between this check and credential_stale.
				checks = append(checks, adapter.Check{
					Tool: acc.Tool, Code: constants.CheckCredentialExpiring,
					Status: constants.StatusWarn,
					Message: msgf("snapshot %q %s",
						acc.Name, expiringCredentialDetail(cred.ReloginBy, now, acc.Tool, acc.Name, route(acc))),
				})
			}
		}
	}
	if len(stale) > 0 {
		observationCtx, cancelObservation := context.WithTimeout(ctx, app.residentProbeLimit())
		defer cancelObservation()
		for _, row := range stale {
			detail := row.detail
			if stErr == nil && app.managedLaunchesUsable(ctx, observationCtx, row.acc, st.Synced, row.now) {
				detail = msgf("%s; %s", detail, msgf("managed launches through kae run %s %s still work: they use the account's managed login", row.acc.Tool, row.acc.Name))
			}
			checks[row.index] = adapter.Check{
				Tool: row.acc.Tool, Code: constants.CheckCredentialStale,
				Status:  constants.StatusWarn,
				Message: msgf("snapshot %q is stale: %s", row.acc.Name, detail),
			}
		}
	}
	checks = append(checks, app.secretMissingChecks(ctx, cached, toolFilter)...)
	if err == nil {
		checks = append(checks, credentialConflictSnapshotChecks(ctx, cached, accounts, route, toolFilter)...)
		checks = append(checks, claudeOwnerMismatchChecks(ctx, cached, accounts, active, toolFilter, app.ordinaryClaudeReadsManagedLogin())...)
	}
	return append(checks, app.orphanChecks(ctx, be, toolFilter)...), activeStates
}

// managedLaunchesUsable reports whether an account's managed launches use a
// selected managed login rather than its saved login, and that login is
// neither recorded as rejected nor past a dated deadline. Its re-login warning follows the same store and
// deadline (docs/CLI.md § kae quota Semantics).
func (app *App) managedLaunchesUsable(ctx, observationCtx context.Context, acc account.Account, isolated map[string]string, now time.Time) bool {
	store, managed := app.managedLoginCredential(ctx, observationCtx, acc, now, isolated)
	return store == constants.ReloginWarningStoreManaged &&
		(managed == nil || managed.State != constants.ClaudeLoginRejected) &&
		quotaDecisionCredential(credentialState{}, store, managed, now).State != constants.CredentialStale
}

// activeOrphanChecks reports a tool whose recorded active account kae cannot
// confirm — no captured snapshot by that name, or a snapshot whose metadata will
// not load. Either way kae believes it applied an account it cannot see, and
// `kae status` displays a name that may not be there.
//
// It compares the two records rather than watching for a cause, because several
// paths reach this state — an interrupted `kae account rename`, a `kae rollback`
// restoring a backup's stale `active_before`, a writer outside kae altogether — and
// that list is not closed. **docs/CLI.md § `kae doctor --json` owns it; do not
// re-enumerate it
// here**, or the next cause has to be added in two places and will be added to one.
//
// Offline and backend-free — it compares two things kae has already loaded, which
// is why it is wired in beside the other backend-free checks rather than with the
// credential-health ones: those are skipped when the secret backend is unavailable,
// and that is precisely when a user is diagnosing. Warn, never error: the recorded
// name is bookkeeping, and the live credential it refers to may well still be fine.
//
// An unreadable `state.json` is reported here too. Nothing else in doctor looks at
// that file — `config_valid` reflects `config.toml` only — so silently returning
// would leave kae's most basic piece of bookkeeping unchecked by the command whose
// job is to check it.
func (app *App) activeOrphanChecks(toolFilter string) []adapter.Check {
	st, err := app.loadState()
	if err != nil {
		return []adapter.Check{{
			Code: constants.CheckActiveOrphan, Status: constants.StatusWarn,
			Message: msgf(
				"could not read %s (%v), so kae cannot say which account is active for any tool; "+
					"run: kae use <tool> <account> (rewrites it)",
				app.displayPath(app.Paths.StateFile()), err,
			),
		}}
	}
	checks := []adapter.Check{}
	for _, tool := range constants.Tools {
		if toolFilter != "" && tool != toolFilter {
			continue
		}
		name := st.Active[tool]
		if name == "" {
			continue
		}
		_, found, lerr := account.Load(app.Paths.AccountDir(tool, name))
		switch {
		case lerr != nil:
			checks = append(checks, adapter.Check{
				Tool: tool, Code: constants.CheckActiveOrphan, Status: constants.StatusWarn,
				Message: msgf(
					"state records %s/%s as active but its snapshot could not be read (%v), so kae cannot confirm it",
					tool, name, lerr,
				),
			})
		case !found:
			checks = append(checks, adapter.Check{
				Tool: tool, Code: constants.CheckActiveOrphan, Status: constants.StatusWarn,
				Message: msgf(
					"state records %s/%s as active but that snapshot no longer exists, so kae cannot say which %s account is live; "+
						"to pick one, run: kae use %s <account> (kae ls shows the captured ones)",
					tool, name, tool, tool,
				),
			})
		}
	}
	return checks
}

// orphanChecks warns when a stored secret item has no matching snapshot dir (a
// leftover from manual cleanup), and says so instead when the account's record is
// there but cannot be read, or its directory is there without one: removing that
// account is no remedy. For a store outside the data directory it names no removal:
// the item can be another data directory's account. It runs only where the backend can
// enumerate; the darwin keychain cannot list by service, so the check is silently
// skipped there (documented gap; docs/SECURITY.md).
func (app *App) orphanChecks(ctx context.Context, be secret.Backend, toolFilter string) []adapter.Check {
	enum, ok := be.(secret.Enumerator)
	if !ok {
		return nil
	}
	keys, err := enum.Keys(ctx)
	if err != nil {
		return nil // best-effort: orphan detection never fails doctor
	}
	checks := []adapter.Check{}
	seen := map[string]bool{}
	for _, key := range keys {
		tool, acct, ok := secret.AccountKey(key)
		if !ok {
			continue // backup, companion, or env-profile key: no snapshot dir behind it
		}
		id := tool + "/" + acct
		if seen[id] {
			continue
		}
		seen[id] = true
		if toolFilter != "" && tool != toolFilter {
			continue
		}
		_, found, err := account.Load(app.Paths.AccountDir(tool, acct))
		if err != nil {
			checks = append(checks, adapter.Check{
				Tool: tool, Code: constants.CheckAccountUnreadable,
				Status: constants.StatusWarn, Message: l10n.Of(app.errAccountRecord(tool, acct, err)),
			})
			continue
		}
		if found {
			continue
		}
		if !app.storeInDataDir(be) {
			checks = append(checks, adapter.Check{
				Tool: tool, Code: constants.CheckSecretOrphan,
				Status: constants.StatusWarn,
				Message: msgf("the secret store has an item for %s/%s, but this data directory (%s) has no record of that account; another data directory may be using it, so kae does not remove it",
					tool, acct, app.displayPath(app.Paths.DataDir)),
			})
			continue
		}
		if kept := app.accountDirKept(tool, acct); kept != nil {
			checks = append(checks, adapter.Check{
				Tool: tool, Code: constants.CheckAccountUnreadable,
				Status: constants.StatusWarn, Message: l10n.Of(kept),
			})
			continue
		}
		checks = append(checks, adapter.Check{
			Tool: tool, Code: constants.CheckSecretOrphan,
			Status: constants.StatusWarn,
			Message: msgf("secret item for %s/%s has no snapshot dir; to remove it, run: kae account rm %s %s",
				tool, acct, tool, acct),
		})
	}
	return checks
}

// secretMissingChecks warns when a snapshot declares a stored payload the secret
// backend does not have — the direction orphanChecks cannot see. That one asks
// "does this stored key still have a snapshot dir"; this one asks the reverse of
// every artifact each snapshot records, which is the half that matters more:
// applying such an account cannot restore the artifact, and until now nothing
// said so.
//
// It works on every backend precisely because it needs no enumeration — it looks
// up refs the snapshots name. orphanChecks is skipped on the darwin keychain for
// want of a listing primitive, so on the primary platform this is the *only*
// check of the two.
//
// Warn, like every other bookkeeping finding: the live login this account was
// switched to may well still be working, and a diagnostic must not fail the
// command that is reporting it.
//
// One backend read per present artifact, coalesced with accountFreshness's reads of
// the same payloads by the cache its caller installs — so adding this check does not
// add a `security` subprocess for a credential that was already going to be read.
// What is genuinely new is the reads for artifacts nothing else looks at (a
// non-datable tool's, and every non-credential artifact).
func (app *App) secretMissingChecks(ctx context.Context, be secret.Backend, toolFilter string) []adapter.Check {
	accounts, err := account.List(app.Paths.AccountsDir())
	if err != nil {
		return nil // the inventory itself is unreadable; not this check's finding
	}
	checks := []adapter.Check{}
	for _, acc := range accounts {
		if toolFilter != "" && acc.Tool != toolFilter {
			continue
		}
		for _, name := range acc.ArtifactNames() {
			art := acc.Artifacts[name]
			if !art.Present {
				continue // captured as absent: there is no payload to be missing
			}
			if _, found, err := be.Get(ctx, art.SecretRef); err != nil || found {
				// A read error is the secret backend's own finding (secret_backend
				// already reports an unusable store); reporting it per artifact would
				// blame every account for one broken backend.
				continue
			}
			checks = append(checks, adapter.Check{
				Tool: acc.Tool, Code: constants.CheckSecretMissing,
				Status: constants.StatusWarn,
				Message: msgf(
					"snapshot %q declares a stored %s payload the secret backend does not have, so applying "+
						"it cannot restore that artifact; %s",
					acc.Name, name, verifiedCaptureRemedy(acc.Tool, acc.Name),
				),
			})
		}
	}
	return checks
}

// unusedTools is toolsNotInUse as checks show it. An error keeps its tool in the
// report: a login that could not be read is one.
func (app *App) unusedTools(checks []adapter.Check) []string {
	keep := map[string]bool{}
	for _, check := range checks {
		if check.Status == constants.StatusError || check.Code == constants.CheckAuthPresent && check.Status == constants.StatusOK {
			keep[check.Tool] = true
		}
	}
	return app.toolsNotInUse(keep)
}

// toolsNotInUse names the enabled tools the everyday text reports leave out
// (docs/CLI.md § Human Text): no account of the tool is registered, selected or
// globally isolated, and keep, the caller's evidence of a login, does not hold it.
// Unreadable accounts or state leave none out.
func (app *App) toolsNotInUse(keep map[string]bool) []string {
	accounts, err := account.List(app.Paths.AccountsDir())
	if err != nil {
		return nil
	}
	st, err := app.loadState()
	if err != nil {
		return nil
	}
	return slices.DeleteFunc(app.enabledTools(), func(tool string) bool {
		return keep[tool] || st.Active[tool] != "" || st.Synced[tool] != "" ||
			slices.ContainsFunc(accounts, func(acc account.Account) bool { return acc.Tool == tool })
	})
}

// unusedToolCheck reports whether a finding of code says nothing about a tool not
// in use. Any other finding, such as env_conflict or file_mode, shows for every tool.
func unusedToolCheck(code constants.CheckCode) bool {
	switch code {
	case constants.CheckBinaryPresent, constants.CheckAuthPresent, constants.CheckDriver,
		constants.CheckCredentialStore, constants.CheckUnsupported, constants.CheckUpstreamVersion:
		return true
	}
	return false
}

func printDoctorReport(report *doctorReport, unused []string, opts commonOpts) {
	color := colorEnabled(opts.NoColor)
	reportf("platform: %s, secret backend: %s", report.Platform, report.SecretBackend)
	fmt.Println()
	for _, check := range report.Checks {
		if unusedToolCheck(check.Code) && slices.Contains(unused, check.Tool) {
			continue
		}
		label := paint(string(check.Status), fmt.Sprintf("[%s]", check.Status), color)
		if check.Tool != "" {
			fmt.Printf("%s %s: %s\n", label, check.Tool, l10n.Render(check.Message))
		} else {
			fmt.Printf("%s %s\n", label, l10n.Render(check.Message))
		}
	}
	if len(unused) > 0 {
		fmt.Println()
		reportf("Tools not in use: %s; to check one, run: kae doctor <tool>", l10n.List(unused))
	}
	fmt.Println()
	if report.OK {
		reportf("no blocking problems found")
	} else {
		reportf("errors found; fix them before switching")
	}
}
