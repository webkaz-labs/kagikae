package cmd

import (
	"context"
	"errors"
	"flag"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/artifact"
	"github.com/webkaz-labs/kagikae/internal/backup"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/secret"
)

// loginCommand returns the interactive official login invocation per tool.
// kae never reimplements a login flow; it launches the upstream one.
// docs/ADAPTERS.md "Login Commands" is the normative source for this table.
func loginCommand(tool string) []string {
	switch tool {
	case constants.ToolClaude:
		return []string{"claude", "/login"}
	case constants.ToolCodex:
		return []string{"codex", "login"}
	case constants.ToolCursor:
		return []string{"cursor-agent", "login"}
	case constants.ToolCopilot:
		return []string{"copilot", "login"}
	default:
		return nil
	}
}

// namedClaudeCleanupTimeout bounds the comparison and restoration after a
// canceled named Claude login. It stays inside the 15-second grace that the
// desktop runner gives after SIGINT.
const namedClaudeCleanupTimeout = 10 * time.Second

func namedClaudeCleanupContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), namedClaudeCleanupTimeout)
}

func namedClaudeLoginCommand(credential []byte) []string {
	if claude.HasInferenceScope(credential) {
		return []string{"claude", "auth", "login", "--claudeai"}
	}
	return loginCommand(constants.ToolClaude)
}

// toolBinary is the executable name for a tool's CLI, used in the generated
// mise run tasks. The adapter is the single source of truth (it usually
// equals the tool id, but cursor's binary is cursor-agent); an unknown tool
// falls back to its id.
func toolBinary(tool string) string {
	if adp, err := adapter.ForTool(tool); err == nil {
		return adp.Binary()
	}
	return tool
}

// cmdAdd registers an account:
//
//	kae add <tool> [<account>] [--restore]    official login flow + snapshot
//	kae add --no-login <tool> [<account>]     snapshot the current live state
//
// With the account name omitted, kae auto-detects it from the live login
// identity: --no-login reads the current live state, the login flow reads the
// post-login state. An explicit
// name always wins. The default backs up the current auth state, launches the
// official login flow, captures the result into the account, and (with
// --restore) puts the previous login back. --no-login skips the flow and
// snapshots whatever is live now (it supports --dry-run; the login flow does
// not).
func cmdAdd(ctx context.Context, args []string, newApp func(string) *App) int {
	// --identity takes a value; splitArgs must not treat the value as a positional.
	flags, positionals := splitArgs(args, "--identity")
	opts, restore, noLogin, ok := parseAddFlags(flags)
	if !ok {
		return constants.ExitUsage
	}
	if len(positionals) < 1 || len(positionals) > 2 {
		return usageLine("add [--no-login] <tool> [<account>] [--restore]")
	}
	if noLogin && restore {
		return usageError("--restore needs the login flow; it cannot be combined with --no-login")
	}
	if !noLogin && opts.DryRun {
		return usageError("--dry-run applies to --no-login snapshots only")
	}
	// Resolve the tool prefix and validate it now; an explicit account name is
	// validated here too (an auto-detected one is sanitized at detection time).
	tool, err := resolveToolArg(positionals[0])
	if err != nil {
		return finish(opts, err)
	}
	if err := validateTool(tool); err != nil {
		return finish(opts, err)
	}
	explicitName := ""
	if len(positionals) == 2 {
		explicitName = positionals[1]
		if err := validateToolAccount(tool, explicitName); err != nil {
			return finish(opts, err)
		}
	}
	app := newApp(opts.ConfigPath)
	app.pinnedGlobalScope()
	if err := app.refuseInsideLoginCopy(tool); err != nil {
		return finish(opts, err)
	}
	if noLogin {
		return runCapture(ctx, app, opts, tool, explicitName)
	}
	return runLogin(ctx, app, opts, tool, explicitName, restore)
}

// parseAddFlags parses `kae add`'s flags, carrying --identity and --no-restart in
// opts.
func parseAddFlags(flags []string) (opts commonOpts, restore, noLogin, ok bool) {
	var noRestart bool
	identityFlag := ""
	opts, ok = parseCommon("add", flags, true, func(fs *flag.FlagSet) {
		registerAddFlags(fs, &restore, &noLogin, &noRestart, &identityFlag)
	})
	opts.NoRestart = noRestart
	opts.IdentityOverride = identityFlag
	return opts, restore, noLogin, ok
}

// runLogin launches the official login flow and snapshots the result. tool is
// already canonical (cmdAdd); explicitName is the given account name, or "" to
// auto-detect it. The name is resolved after the login flow exits, because the
// login identity only becomes live once the flow completes.
//
// Once the flow has succeeded and its lock is released, it reconciles the tool's
// resident processes against the account finally left live (docs/CLI.md § kae add
// Semantics, codex resident processes). A failed flow and an auth_unchanged exit
// reconcile nothing.
func runLogin(ctx context.Context, app *App, opts commonOpts, tool, explicitName string, restore bool) int {
	return runLoginRequest(ctx, app, opts, loginRequest{tool: tool, explicitName: explicitName, restore: restore})
}

// loginRequest is what one run of the login flow is asked to do.
type loginRequest struct {
	tool         string // canonical tool id
	explicitName string // the account named, or "" to detect it from the post-login identity
	restore      bool   // put the pre-login live state back after capturing (kae add --restore)
	// activeOnly is the global form of kae relogin: explicitName is the active
	// account read before the tool lock, and the flow refuses to start once it is
	// not the active account any more.
	activeOnly bool
	// namedGlobalClaude also requires that kae has no recorded globally isolated
	// selection for Claude, even if this shell never loaded the global fragment.
	namedGlobalClaude  bool
	ordinaryGeneration time.Time
	ordinaryDir        string
	// captured receives the account a kae add registered, unless the result line
	// already says what else it needs.
	captured *string
	// deadlines receives the official deadline before the login and after a
	// captured success, for the JSON report of a named global Claude relogin.
	deadlines *[2]ordinaryClaudeDeadlineRead
}

// runLoginRequest is runLogin for a full loginRequest; the global form of
// kae relogin enters here.
func runLoginRequest(ctx context.Context, app *App, opts commonOpts, req loginRequest) int {
	tool := req.tool
	if req.namedGlobalClaude && opts.Format == formatJSON {
		req.deadlines = &[2]ordinaryClaudeDeadlineRead{}
	}
	var captured string
	req.captured = &captured
	code, before, result := loginFlow(ctx, app, opts, req)
	if code != constants.ExitOK {
		return code
	}
	slot := app.residentsAfterLogin(ctx, tool, before, residentModeOf(opts))
	if req.namedGlobalClaude && opts.Format == formatJSON {
		// The flow returns success only after it captured the changed login as
		// the registered account.
		slot.printDone(false)
		readback, expiresAt := ordinaryClaudeReadback(req.deadlines[0], req.deadlines[1])
		return encodeJSON(globalClaudeReloginReport{
			managedClaudeReloginReport: managedClaudeReloginReport{
				SchemaVersion: constants.SchemaVersion, Tool: tool, Account: req.explicitName,
				Scope: constants.ReloginScopeGlobal, Status: constants.ReloginStatusApplied,
			},
			LoginDeadline: readback, LoginExpiresAt: expiresAt,
		})
	}
	// The result line follows the reconcile, so that the reconcile's success sits
	// under it as a switch's does.
	reportMessage(result)
	if tool == constants.ToolClaude && captured != "" {
		printClaudeManagedLoginNote(app.claudeAccountsWithoutManagedLogin(ctx, []string{captured}))
	}
	slot.printDone(true)
	return code
}

// loginFlow is runLogin up to the release of the tool lock, which its deferred
// releaseLocks performs before runLogin reconciles. before reads the credential
// live before the flow, as the flow's backup recorded it, and result is the
// report line runLogin prints after the reconcile.
func loginFlow(ctx context.Context, app *App, opts commonOpts, req loginRequest) (code int, before credentialReader, result message) {
	tool, explicitName, restore := req.tool, req.explicitName, req.restore
	if err := app.requireConfig(); err != nil {
		return finish(opts, err), nil, message{}
	}
	if err := app.refusedTool(tool); err != nil {
		return finish(opts, err), nil, message{}
	}
	command := loginCommand(tool)
	// The global item stays unread while the user settings name a managed
	// login, so a login into it renews nothing the ordinary terminal uses: a
	// restore, a re-login, or a kae add of the active account, which would stay
	// live there.
	if tool == constants.ToolClaude && (restore || req.activeOnly || req.namedGlobalClaude ||
		explicitName != "" && explicitName == app.activeAccounts()[tool]) {
		if err := app.refuseUnreadClaudeGlobalLogin(explicitName); err != nil {
			return finish(opts, err), nil, message{}
		}
	}
	// Before any backup or state change: a refusal changes nothing.
	if err := app.requireClaudeKeychainAccess(ctx, tool); err != nil {
		return finish(opts, err), nil, message{}
	}
	// The login runs with the shell's environment, which kae cannot strip a
	// variable from: under kae's isolation the tool would write the login into the
	// store kae's own variable names, while kae compares and captures the global one.
	if refusal := app.errKaeIsolatedShell(tool, req.activeOnly); refusal != nil {
		return finish(opts, refusal), nil, message{}
	}
	if req.namedGlobalClaude {
		if err := app.checkNamedGlobalClaudeStore(); err != nil {
			return finish(opts, err), nil, message{}
		}
	}
	// Plan the tool before the name is known; only plan.Account (set after login)
	// depends on it, and that is not read until captureSnapshot below.
	plan, err := app.planTool(ctx, tool, explicitName)
	if err != nil {
		return finish(opts, err), nil, message{}
	}
	be, err := app.secretBackend()
	if err != nil {
		return finish(opts, err), nil, message{}
	}
	if req.namedGlobalClaude {
		lifecycle, err := app.acquireIsolationLifecycleReaders([]string{tool})
		if err != nil {
			return finish(opts, err), nil, message{}
		}
		defer releaseLocks(lifecycle)
	}
	locks, err := app.acquireLocks([]string{tool})
	if err != nil {
		return finish(opts, err), nil, message{}
	}
	defer releaseLocks(locks)

	st, err := app.loadState()
	if err != nil {
		return finish(opts, err), nil, message{}
	}
	// Both checks read the active account under the tool lock and refuse before
	// the backup and the login flow, so a refusal changes nothing.
	active := st.Active[tool]
	if explicitName != "" {
		// The capture rechecks; refusing here keeps the browser login unasked.
		if err := claudeLoginPlaceTakenFor(st, tool, explicitName); err != nil {
			return finish(opts, err), nil, message{}
		}
	}
	if restore && explicitName != "" && explicitName == active {
		return finish(opts, errRestoreActiveAccount(tool, explicitName)), nil, message{}
	}
	if req.namedGlobalClaude {
		if err := app.checkNamedGlobalClaudeSelection(ctx, st, explicitName); err != nil {
			return finish(opts, err), nil, message{}
		}
		if !req.ordinaryGeneration.IsZero() && plan.Driver != constants.DriverClaudeKeychainPatch {
			return finish(opts, errClaudeReloginHandoffUnverified()), nil, message{}
		}
		if err := app.checkOrdinaryClaudeReloginHandoff(ctx, explicitName, req.ordinaryGeneration, opts.ConfigPath != ""); err != nil {
			return finish(opts, err), nil, message{}
		}
	} else if req.activeOnly && explicitName != active {
		return finish(opts, errf(constants.ExitUnsafeRefused,
			"the active %s account changed before login (it is no longer %s/%s); the login flow was not started; %s",
			tool, tool, explicitName, reloginRemedy(tool))), nil, message{}
	}
	reviewed := req.namedGlobalClaude && app.Env.Getenv(reviewedChromeProfileEnv) != ""
	if reviewed && (opts.Format != formatJSON || !app.globalClaudeApplyAllowed(ctx, explicitName)) {
		// Refuse before the backup and the status read; the launch rechecks.
		return finish(opts, errReviewedClaudeLoginUnavailable(explicitName)), nil, message{}
	}
	meta, err := app.createBackup(ctx, be, []toolPlan{plan}, st, constants.BackupReasonLogin)
	if err != nil {
		return finish(opts, err), nil, message{}
	}

	if req.namedGlobalClaude {
		payload, _ := backupCredential(be, meta, tool)(ctx)
		command = namedClaudeLoginCommand(payload)
		if opts.Format == formatJSON && !slices.Equal(command, reviewedClaudeLoginCommand) {
			// The interactive /login needs the terminal that JSON output hides.
			if reviewed {
				return finish(opts, errReviewedClaudeLoginUnavailable(explicitName)), nil, message{}
			}
			return finish(opts, errf(constants.ExitUnsafeRefused,
				"This Claude login needs a terminal. Run kae relogin claude %s --scope global without --json.", explicitName)), nil, message{}
		}
	}
	var loginEnv []string
	if req.activeOnly {
		if req.namedGlobalClaude && app.allowsAutomaticChromeEnrollment(opts) {
			_ = app.ensureDedicatedChromeSelection(ctx, tool, explicitName)
		}
		loginEnv = app.claudeLoginBrowserEnv(tool, explicitName)
	} else {
		loginEnv = app.clearClaudeLoginBrowserEnv(tool)
	}
	if err := app.checkOrdinaryClaudeReloginHandoff(ctx, explicitName, req.ordinaryGeneration, opts.ConfigPath != ""); err != nil {
		return finish(opts, err), nil, message{}
	}
	if !req.ordinaryGeneration.IsZero() {
		if _, bound, err := readReloginBinding(ctx, req.ordinaryDir); err != nil || bound {
			return finish(opts, errClaudeReloginHandoffUnverified()), nil, message{}
		}
		if err := validateClaudeAuthSettings(ctx, app.realToolHome(tool), app.Env.Home, claudeAuthNamedRelogin, app.claudeKaeReferenceFile()); err != nil {
			return finish(opts, err), nil, message{}
		}
	}
	if explicitName != "" {
		infof("complete the %s login flow; the result is captured as %s when it exits (previous state backed up as %s)",
			tool, tool+"/"+explicitName, meta.ID)
	} else {
		infof("complete the %s login flow; the result is captured as the detected account when it exits (previous state backed up as %s)",
			tool, meta.ID)
	}
	if req.namedGlobalClaude {
		// A reviewed Overview start must still target the reviewed registration
		// and Chrome profile when Claude opens.
		if err := app.checkReviewedChromeProfile(ctx, tool, explicitName); err != nil {
			return finish(opts, err), nil, message{}
		}
		if opts.Format == formatJSON {
			ctx = runner.WithInteractiveOutputWithheld(ctx)
		}
	}
	// Resolve Claude once, so the status reads and a reviewed launch run the same
	// executable.
	var claudeBinary string
	if req.deadlines != nil || reviewed {
		if claudeBinary, err = resolveOrdinaryClaudeExecutable(app, ctx); err != nil && reviewed {
			return finish(opts, errReviewedClaudeLoginUnavailable(explicitName)), nil, message{}
		}
	}
	if req.deadlines != nil {
		req.deadlines[0] = app.readOrdinaryClaudeDeadline(ctx, explicitName, false, claudeBinary)
	}
	if expected := app.Env.Getenv(reviewedChromeProfileEnv); reviewed {
		// Recheck after the status read, and launch with the selection that matched.
		if loginEnv, err = app.reviewedClaudeLoginEnv(ctx, opts, explicitName, expected, command); err != nil {
			return finish(opts, err), nil, message{}
		}
		command = append([]string{claudeBinary}, command[1:]...)
	}
	if tool == constants.ToolClaude {
		// While the real user settings name a managed login, the official login would
		// write into it; the empty value selects the global login item that kae
		// compares and captures (docs/ADAPTERS.md § User settings reference).
		if command, err = app.withCredentialSettings(command, ""); err != nil {
			return finish(opts, err), nil, message{}
		}
	}
	if reviewed {
		reportOperationStage(ctx, ordinaryClaudeLoginDispatched)
	}
	// Until the login is captured and recorded, or the backup is back, an interrupt, a
	// termination or a closed terminal must not end kae: they end the login, or keep it
	// from starting (docs/ARCHITECTURE.md § Run Transaction).
	hold := runner.HoldSignals()
	defer hold.Release()
	ctx = runner.WithSignalHold(ctx, hold)
	loginExit, err := app.runLoginWriter(ctx, []toolPlan{plan}, runner.Request{Name: command[0], Args: command[1:], Dir: callerDir(), Env: runner.Environ(loginEnv...)})
	if interrupted := errInterruptedBeforeStart(err, command[0]); interrupted != nil {
		return finish(opts, interrupted), nil, message{}
	}
	// os/exec also answers with the cancellation when the login ended by itself as the
	// caller canceled, so a canceled login is compared below, not reported as one that
	// did not start.
	canceled := req.namedGlobalClaude && ctx.Err() != nil
	if err != nil && (!canceled || !errors.Is(err, ctx.Err())) {
		return finish(opts, errLaunchLogin(tool, err)), nil, message{}
	}
	if reviewed && !canceled {
		reportOperationStage(ctx, ordinaryClaudeLoginReturned)
	}
	namedClaudeFailed := req.namedGlobalClaude && loginExit != 0
	if canceled {
		// The caller canceled. Compare and restore with a bounded context of their
		// own while the locks stay held, and capture nothing.
		cleanup, stop := namedClaudeCleanupContext(ctx)
		defer stop()
		ctx, namedClaudeFailed = cleanup, true
	} else {
		// A cancellation from here on stops neither the capture nor the restore.
		ctx = context.WithoutCancel(ctx)
	}
	if loginExit != 0 && !namedClaudeFailed {
		infof("%s exited with %d; capturing whatever auth state is live now", command[0], loginExit)
	}
	// Reuse the Keychain read for comparison and capture after the login child
	// exits. Kae's writes invalidate the cache.
	ctx = keychain.WithReadCache(ctx)

	// A login flow can move the credential to the tool's other store — codex under
	// `cli_auth_credentials_store = "auto"` writes its keychain item and deletes
	// auth.json — so re-resolve before comparing, capturing, or restoring. On the
	// pre-login specs the comparison below reads the store the tool abandoned, finds
	// it unchanged (empty before, empty after), and reports that a successful login
	// changed nothing.
	plan = app.refreshPlan(ctx, plan)
	plan.IdentityGiven = sanitizeIdentity(opts.IdentityOverride) != ""

	// A refused capture puts the pre-login backup back whether or not --restore
	// was given, so another account's login is not left live under this account's
	// record (captureIntoExistingRefusal).
	refuseCapture := func(refusal *captureRefusal) (int, credentialReader, message) {
		if restoreErr := app.restoreOwnBackup(ctx, be, meta, nil); restoreErr != nil {
			return finish(opts, doubleFailure(loginStepCapture.phrase(),
				refusal.err(msgf("nothing was captured"), true), restoreErr, meta.ID)), nil, message{}
		}
		return finish(opts, refusal.err(
			msgf("nothing was captured and the previous login was restored from backup %s", meta.ID), true,
		)), nil, message{}
	}
	if changed, err := loginChangedAuth(ctx, app.Env.Keychain(), be, meta, plan); err != nil {
		return finishLoginFailure(ctx, app, opts, be, meta, plan, restore, loginStepCompare, err), nil, message{}
	} else if !changed {
		if req.namedGlobalClaude {
			// The comparison skips the identity record. A failed or canceled login
			// can still have written another account's identity alone; restore only
			// that record and leave the unchanged credential alone.
			if restored, err := app.restoreChangedLoginIdentity(ctx, be, meta, plan, explicitName); err != nil && restored {
				return finish(opts, errf(constants.ExitUnsafeRefused,
					"Claude login wrote another account's profile, and restoring it failed: %v; run: kae rollback --to %s", err, meta.ID)), nil, message{}
			} else if restored {
				return finish(opts, errf(constants.ExitUnsafeRefused,
					"Claude login wrote another account's profile without changing the credential. The previous profile was restored from backup %s. Retry with kae relogin claude %s --scope global",
					meta.ID, explicitName)), nil, message{}
			}
		}
		// The live state is still the pre-login state, so there is nothing
		// to capture and (with --restore) nothing to put back.
		// The live login is still the previous one, which may be another account's
		// or an expired one, so the capture command comes behind the same
		// "verify first" wording every other no-login remedy uses.
		// A relogin of the active account exists because that live copy is stale, so
		// capturing it again would change nothing: the way forward is the login.
		if req.namedGlobalClaude {
			return finish(opts, errf(constants.ExitAuthUnchanged,
				"Claude login left the selected store unchanged. Retry with kae relogin claude %s --scope global", explicitName)), nil, message{}
		}
		if req.activeOnly {
			return finish(opts, errf(constants.ExitAuthUnchanged,
				"%s login flow exited without changing auth; nothing captured; to log in again, run: kae relogin %s",
				tool, tool)), nil, message{}
		}
		return finish(opts, errf(constants.ExitAuthUnchanged,
			"%s login flow exited without changing auth; nothing captured; the live login is still the one from before the flow; %s",
			tool, verifiedCaptureRemedy(tool, explicitName))), nil, message{}
	}

	accountName, identity := explicitName, ""
	var captureValues []artifact.Value
	var savedProfile []byte
	var refusal *captureRefusal
	var registered account.Account
	if req.namedGlobalClaude {
		read := artifact.ReadLive
		if reviewed && !namedClaudeFailed {
			read = readReviewedClaudeArtifact
		}
		var anyPresent bool
		captureValues, anyPresent, err = readLiveValuesWith(ctx, app.Env.Keychain(), plan.Specs, read)
		if err != nil {
			return finishLoginFailure(ctx, app, opts, be, meta, plan, restore, loginStepCapture, err), nil, message{}
		}
		var found bool
		if reviewed && !namedClaudeFailed {
			registered, err = app.readAccountMetadata(ctx, tool, accountName)
			profile := claude.ParseOAuthAccountIdentity(claudeCaptureProfile(plan, captureValues))
			if err != nil || opts.IdentityOverride != "" || registered.ClaudeIdentityDigest == "" || profile.Digest == "" {
				return finish(opts, app.restoreUnverifiedClaudeLogin(ctx, be, meta, plan, constants.ReloginReasonOwnershipUnverified)), nil, message{}
			}
			if profile.Digest != registered.ClaudeIdentityDigest {
				return finish(opts, app.restoreUnverifiedClaudeLogin(ctx, be, meta, plan, constants.ReloginReasonOwnershipMismatch)), nil, message{}
			}
			identity, found = profile.Email, true
		} else {
			registered, found, err = account.Load(app.Paths.AccountDir(tool, accountName))
			if err != nil {
				return finishLoginFailure(ctx, app, opts, be, meta, plan, restore, loginStepCapture, err), nil, message{}
			}
			if !namedClaudeFailed {
				identity = sanitizeIdentity(opts.IdentityOverride)
				if identity == "" {
					identity = strings.TrimSpace(claude.OAuthAccountEmail(claudeCaptureProfile(plan, captureValues)))
				}
			}
		}
		var mismatch, ownerCheckedAgainstProfile bool
		savedProfile, mismatch, ownerCheckedAgainstProfile = claudeReloginProfile(ctx, be, plan, captureValues, registered)
		if mismatch {
			return finish(opts, app.restoreUnverifiedClaudeLogin(ctx, be, meta, plan, constants.ReloginReasonOwnershipMismatch)), nil, message{}
		}
		plan.Identity = identity
		if found && anyPresent {
			refusal = app.captureValuesRefusal(ctx, be, plan, accountName == active, registered, captureValues, ownerCheckedAgainstProfile)
		}
		if refusal == nil {
			if err := capturableValuesError(plan, captureValues, anyPresent); err != nil {
				return finishLoginFailure(ctx, app, opts, be, meta, plan, restore, loginStepCapture, err), nil, message{}
			}
		}
	} else {
		accountName, identity, err = app.resolveAccount(ctx, tool, explicitName, opts.IdentityOverride)
		if err != nil {
			return finishLoginFailure(ctx, app, opts, be, meta, plan, restore, loginStepDetect, err), nil, message{}
		}
		plan.Account, plan.Identity = accountName, identity
		refusal, err = app.captureIntoExistingRefusal(ctx, be, plan, accountName == active)
		if err != nil {
			return finishLoginFailure(ctx, app, opts, be, meta, plan, restore, loginStepCapture, err), nil, message{}
		}
	}
	if refusal != nil {
		return refuseCapture(refusal)
	}

	if req.namedGlobalClaude {
		// An open Claude session may renew a credential even if sign-in fails.
		// Keep a matching live login without replacing the registered snapshot.
		if namedClaudeFailed {
			return finish(opts, errf(constants.ExitAuthUnchanged,
				"Claude sign-in did not complete. The current login was kept without updating the account snapshot. Retry with kae relogin claude %s --scope global",
				explicitName)), nil, message{}
		}
		if savedProfile != nil {
			for i, spec := range plan.Specs {
				if spec.Name == claude.OAuthIdentityArtifact {
					captureValues[i] = artifact.Value{Data: savedProfile, Present: true}
					break
				}
			}
			if plan.Identity == "" {
				plan.Identity = claude.ParseOAuthAccountIdentity(savedProfile).Email
			}
		}
	}
	toSave := captureValues
	if toSave == nil {
		if toSave, err = readCapturableValues(ctx, app.Env.Keychain(), plan, artifact.ReadLive); err != nil {
			return finishLoginFailure(ctx, app, opts, be, meta, plan, restore, loginStepCapture, err), nil, message{}
		}
	}
	if _, err = app.persistSnapshot(ctx, be, plan, toSave); err != nil {
		restore = restore && app.keepUnsavedLogin(ctx, be, plan, err)
		return finishLoginFailure(ctx, app, opts, be, meta, plan, restore, loginStepCapture, err), nil, message{}
	}

	if captureValues == nil {
		noteMissingIdentity(tool, accountName, plan.Identity)
	}
	if !req.activeOnly && plan.Identity != "" {
		if err := app.ensureDedicatedChromeSelection(ctx, tool, accountName); err != nil {
			warnf(dedicatedChromePreparationWarning, tool, accountName)
		}
	}

	if restore && explicitName == "" && accountName == active {
		// errRestoreActiveAccount's case, known only now; the new login passed the
		// attribution guard above, so it stays live.
		return constants.ExitOK, backupCredential(be, meta, tool),
			msgf("Captured %s/%s; it is the active account, so the new login stays live instead of restoring its previous copy (kept in backup %s)",
				tool, accountName, meta.ID)
	}
	// Ordinary Claude keeps the login a non-empty user settings entry names, not
	// the global item this login wrote, so making another account active would
	// leave the active record and the identity naming it while requests go out
	// as the referenced login (docs/CLI.md § kae add Semantics).
	referenced := tool == constants.ToolClaude && !restore && !req.activeOnly && accountName != active &&
		app.claudeUserSettingsReferenced()
	// A kae add without a name that turned out to be the active account wrote
	// the global login the ordinary terminal no longer reads, as the named form
	// refused up front would have (refuseUnreadClaudeGlobalLogin).
	unreadActive := tool == constants.ToolClaude && !restore && !req.activeOnly && explicitName == "" &&
		accountName == active && app.ordinaryClaudeReadsManagedLogin()
	if restore || referenced || unreadActive {
		if err := app.restoreOwnBackup(ctx, be, meta, nil); err != nil {
			return finish(opts, errf(exitOf(err),
				"captured %s/%s but restoring the previous login failed: %v; run: kae rollback --to %s",
				tool, accountName, err, meta.ID)), nil, message{}
		}
		if unreadActive {
			return constants.ExitOK, backupCredential(be, meta, tool),
				msgf("Captured %s/%s and restored the previous login; ordinary Claude terminals use the managed login of each account, not the global login this login updated; %s",
					tool, accountName, claudeReloginGuide(accountName))
		}
		if referenced && !app.claudeNamedReloginSelectsManaged() {
			// Neither the managed login nor its switch runs here, and the
			// settings name none, so no command makes the account usable.
			return constants.ExitOK, backupCredential(be, meta, tool),
				msgf("Captured %s/%s and restored the previous login; ordinary claude uses the login the Claude user settings name, and the managed login kae use claude would point them at cannot be used here: %v",
					tool, accountName, app.managedClaudeReloginBlocked())
		}
		if referenced {
			return constants.ExitOK, backupCredential(be, meta, tool),
				msgf("Captured %s/%s and restored the previous login; ordinary claude uses the login the Claude user settings name, so to use %s/%s run: %s, then: %s",
					tool, accountName, tool, accountName, claudeReloginCommand(accountName), claudeManagedUseCommand(accountName))
		}
		*req.captured = accountName
		return constants.ExitOK, backupCredential(be, meta, tool),
			msgf("Captured %s/%s and restored the previous login", tool, accountName)
	}
	if err := app.saveActive(map[string]string{tool: accountName}, ""); err != nil {
		return finish(opts, err), nil, message{}
	}
	if req.deadlines != nil && req.deadlines[0].verified {
		// Read back under the tool lock, after kae captured the changed login.
		// Without a verified baseline no comparison is possible.
		req.deadlines[1] = app.readOrdinaryClaudeDeadline(ctx, accountName, true, claudeBinary)
	}
	if !req.activeOnly {
		*req.captured = accountName
	}
	return constants.ExitOK, backupCredential(be, meta, tool), msgf("Captured %s/%s (now active)", tool, accountName)
}

func readReviewedClaudeArtifact(ctx context.Context, kc keychain.Keychain, sp artifact.Spec) (artifact.Value, error) {
	if sp.Name == claude.OAuthIdentityArtifact {
		return claude.ReadOAuthIdentityArtifact(sp), nil
	}
	return artifact.ReadLive(ctx, kc, sp)
}

func claudeCaptureProfile(plan toolPlan, values []artifact.Value) []byte {
	for i, spec := range plan.Specs {
		if spec.Name == claude.OAuthIdentityArtifact {
			return values[i].Data
		}
	}
	return nil
}

// claudeReloginProfile checks the live claude credential's owner against the live
// profile, or against the verified registered profile when the live one is
// incomplete. mismatch reports another account. verified reports a confirmation
// against the registration: a complete live profile whose digest is the
// registered one, or the verified registered profile naming the credential's
// owner. Only then may the capture skip comparing the snapshot's saved credential
// (captureValuesRefusal). savedProfile is the registered profile that confirmed.
func claudeReloginProfile(ctx context.Context, be secret.Backend, plan toolPlan, values []artifact.Value,
	registered account.Account,
) (savedProfile []byte, mismatch, verified bool) {
	_, owner, known := liveClaudeCredentialOwner(plan, values)
	if !known {
		return nil, false, false
	}
	live := claude.ParseOAuthAccountIdentity(claudeCaptureProfile(plan, values))
	if live.User != "" && claudeProfileDisowns(live, owner) {
		return nil, true, false
	}
	if live.User != "" && live.Organization != "" && live.Digest == registered.ClaudeIdentityDigest {
		return nil, false, registered.ClaudeIdentityDigest != ""
	}
	// When the live profile is incomplete, compare with the registered
	// profile rather than assuming its saved credential has the right owner.
	ref := registered.Artifacts[claude.OAuthIdentityArtifact].SecretRef
	if registered.Tool != plan.Tool || registered.Name != plan.Account ||
		ref != account.SecretRef(plan.Tool, plan.Account, claude.OAuthIdentityArtifact) {
		return nil, false, false
	}
	recorded, _ := storedPayload(ctx, be, registered, claude.OAuthIdentityArtifact)
	profile := claude.ParseOAuthAccountIdentity(recorded)
	if profile.Digest == "" || profile.Digest != registered.ClaudeIdentityDigest {
		return nil, false, false
	}
	if claudeProfileDisowns(profile, owner) {
		return nil, true, false
	}
	// Keep the verified saved profile when it established ownership.
	// Capture must not discard the evidence for the next re-login.
	return recorded, false, true
}

func (app *App) restoreUnverifiedClaudeLogin(ctx context.Context, be secret.Backend, meta backup.Meta, plan toolPlan, reason string) error {
	if err := app.restoreOwnBackup(ctx, be, meta, nil); err != nil {
		return errf(constants.ExitUnsafeRefused,
			"Claude did not confirm the signed-in account as %s/%s, and restoring the previous login failed: %v; run: kae rollback --to %s",
			plan.Tool, plan.Account, err, meta.ID).withReason(reason)
	}
	return errf(constants.ExitUnsafeRefused,
		"Claude did not confirm the signed-in account as %s/%s. Nothing was captured and the previous login was restored from backup %s.",
		plan.Tool, plan.Account, meta.ID).withReason(reason)
}

// restoreChangedLoginIdentity restores only an identity record that now names
// another account than the record backed up before the login, or than the
// registration when the backup had none. A refresh of the same account's record
// stays live.
//
// The live profile must identify its provider account. The backup supplies the
// baseline when it names an account, and the registration supplies it otherwise.
func (app *App) restoreChangedLoginIdentity(ctx context.Context, be secret.Backend, meta backup.Meta, plan toolPlan, name string) (bool, error) {
	for _, sp := range plan.Specs {
		if sp.Name != claude.OAuthIdentityArtifact {
			continue
		}
		live := claude.ParseOAuthAccountIdentity(claude.ReadOAuthIdentityArtifact(sp).Data)
		rec, recorded := backupRecord(meta, plan.Tool, sp.Name)
		if live.Digest == "" || !recorded {
			return false, nil
		}
		var baseline claude.OAuthAccountIdentity
		if rec.Present {
			if value, err := storedValue(ctx, be, rec.SecretRef, true, false, func() error { return os.ErrNotExist }); err == nil {
				baseline = claude.ParseOAuthAccountIdentity(value.Data)
			}
		}
		if baseline.Digest == "" {
			if acc, found, err := account.Load(app.Paths.AccountDir(plan.Tool, name)); err == nil && found {
				if stored, ok := storedPayload(ctx, be, acc, sp.Name); ok {
					baseline = claude.ParseOAuthAccountIdentity(stored)
				}
			}
		}
		workspaceChanged := baseline.Organization != "" && live.Organization != "" && baseline.Organization != live.Organization
		if baseline.Digest == "" || (baseline.User == live.User && !workspaceChanged) {
			return false, nil
		}
		current, _ := app.currentSpecs(ctx, meta)
		return true, app.restoreRecord(ctx, be, current, rec, false)
	}
	return false, nil
}

// loginChangedAuth reports whether any live artifact differs from the
// pre-login backup, i.e. whether the login flow actually changed auth.
// A missing backup payload counts as changed so an internal inconsistency
// never blocks a legitimate capture.
func loginChangedAuth(ctx context.Context, kc keychain.Keychain, be secret.Backend, meta backup.Meta, plan toolPlan) (bool, error) {
	records := map[string]backup.ArtifactRecord{}
	for _, rec := range meta.Artifacts {
		if rec.Tool == plan.Tool {
			records[rec.Name] = rec
		}
	}
	for _, sp := range plan.Specs {
		// An identity-only artifact is identity metadata, not auth. claude rewrites
		// /oauthAccount (at minimum its profileFetchedAt) on any login, so
		// counting it here would report "auth changed" for a re-login to the
		// same account and defeat the auth_unchanged guard.
		if sp.IdentityOnly {
			continue
		}
		live, err := artifact.ReadLive(ctx, kc, sp)
		if err != nil {
			return false, l10n.Errorf("read live %s/%s: %w", plan.Tool, sp.Name, err)
		}
		rec, ok := records[sp.Name]
		if !ok {
			return true, nil
		}
		// Unlike recapture, login propagates a backend-read error rather than
		// treating it as a change, so an internal read failure surfaces.
		differs, err := snapshotArtifactDiffers(ctx, be, rec.SecretRef, rec.Present, live)
		if err != nil {
			return false, l10n.Errorf("read backup payload %s: %w", rec.SecretRef, err)
		}
		if differs {
			return true, nil
		}
	}
	return false, nil
}

// keepUnsavedLogin backs up the new live login of plan, whose save failed with err, and
// says how to get it back, before a restore overwrites its only copy. It reports whether
// the restore may go on: with no such backup the new login stays live. It answers for a
// tool whose saves take the snapshot lock.
func (app *App) keepUnsavedLogin(ctx context.Context, be secret.Backend, plan toolPlan, err error) bool {
	if !rotatesSingleUse(plan.Tool) {
		return true
	}
	st, backupErr := app.loadState()
	var kept backup.Meta
	if backupErr == nil {
		kept, backupErr = app.createBackup(ctx, be, []toolPlan{plan}, st, constants.BackupReasonRunUnattributable)
	}
	if backupErr != nil {
		warnf("the new %s login stays live instead of the previous one, because kae could not back it up: %v", plan.Tool, backupErr)
		return false
	}
	infoLoginInBackup(plan.Tool, plan.Account, kept.ID, declinedByRun, unsavedKind(err))
	return true
}

// finishLoginFailure reports a failed post-login step. With --restore the
// user asked to end up on the previous login no matter what; put it back
// even when the failed step leaves auth in the post-login state. Without it
// the previous login comes back only when the flow left none: a login that was
// interrupted after it had logged the tool out.
func finishLoginFailure(ctx context.Context, app *App, opts commonOpts, be secret.Backend, meta backup.Meta, plan toolPlan, restore bool, step loginStep, err error) int {
	if !restore {
		_, anyPresent, readErr := readLiveValues(ctx, app.Env.Keychain(), plan.Specs)
		restore = readErr == nil && !anyPresent
	}
	if restore {
		if restoreErr := app.restoreOwnBackup(ctx, be, meta, nil); restoreErr != nil {
			return finish(opts, doubleFailure(step.phrase(), err, restoreErr, meta.ID))
		}
		switch step {
		case loginStepCompare:
			return finish(opts, errf(exitOf(err), "compare auth after login"+restoredFromBackup, meta.ID, err))
		case loginStepDetect:
			return finish(opts, errf(exitOf(err), "detect the logged-in account"+restoredFromBackup, meta.ID, err))
		default:
			return finish(opts, errf(exitOf(err), "capture after login"+restoredFromBackup, meta.ID, err))
		}
	}
	switch step {
	case loginStepCompare:
		return finish(opts, l10n.Errorf("compare auth after login failed (previous state is in backup %s): %w", meta.ID, err))
	case loginStepDetect:
		return finish(opts, l10n.Errorf("detect the logged-in account failed (previous state is in backup %s): %w", meta.ID, err))
	default:
		return finish(opts, l10n.Errorf("capture after login failed (previous state is in backup %s): %w", meta.ID, err))
	}
}

// loginStep is the post-login step finishLoginFailure reports as failed.
type loginStep int

const (
	loginStepCompare loginStep = iota // compare auth after login
	loginStepDetect                   // detect the logged-in account
	loginStepCapture                  // capture after login
)

// phrase names the step for doubleFailure, which takes the operation as a message.
func (st loginStep) phrase() message {
	switch st {
	case loginStepCompare:
		return msgf("compare auth after login")
	case loginStepDetect:
		return msgf("detect the logged-in account")
	}
	return msgf("capture after login")
}

// errRestoreActiveAccount refuses `kae add --restore` for the account that is
// already active: the previous live state it would put back is that same account's
// older copy, so an expired login would stay expired with the new one only in the
// snapshot.
func errRestoreActiveAccount(tool, accountName string) *cmdError {
	return errf(constants.ExitUsage,
		"%s/%s is the active account, so --restore would put its previous login back over the new one; nothing was changed; %s",
		tool, accountName, reloginRemedy(tool))
}

// errKaeIsolatedShell is the login flow's refusal of a shell whose environment
// carries kae's isolation (kaeIsolationVar), or nil when it carries none. relogin
// is the global form of kae relogin, which is never inside a bound directory, so
// its remedy is the bound directory above; kae add's is a shell outside it. Under
// tool's global isolated home there is no bound directory to name, and no shell
// kae can name either (docs/ROADMAP.md § Re-login under global isolated mode).
func (app *App) errKaeIsolatedShell(tool string, relogin bool) *cmdError {
	envVar, globalIsolated := app.kaeIsolationVar(tool)
	switch {
	case envVar == "":
		return nil
	case globalIsolated:
		return errf(constants.ExitUsage,
			"kae's global isolated home for %s is active in this shell (%s points into it, as kae use -i sets it), so a global %s login here would write into that home instead of the global store kae captures; kae cannot log %s in globally until that isolation is off in this shell",
			tool, envVar, tool, tool)
	case relogin:
		return errf(constants.ExitUsage,
			"this directory is not bound, but this shell carries a bound directory's isolation (%s points into kae's stores), so a global %s login here would land in that store; run kae relogin in the bound directory itself, or in a shell where that binding is not active",
			envVar, tool)
	default:
		return errf(constants.ExitUsage,
			"this shell carries a bound directory's isolation (%s points into kae's stores), so the %s login flow would write into that store instead of the global one; run kae add outside the bound directory, in a shell where its binding is not active; to log in a bound directory's account, run kae relogin %s in that directory",
			envVar, tool, tool)
	}
}
