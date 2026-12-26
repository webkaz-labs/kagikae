package cmd

import (
	"context"
	"fmt"

	"github.com/webkaz-labs/kagikae/internal/account"
	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/artifact"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/keychain"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
	"github.com/webkaz-labs/kagikae/internal/secret"
)

type captureResult struct {
	Tool     string                     `json:"tool"`
	Account  string                     `json:"account"`
	Driver   string                     `json:"driver"`
	Captured bool                       `json:"captured"`
	Actions  reportschema.List[action]  `json:"actions"`
	Warnings reportschema.List[message] `json:"warnings"`
	// Residents is the switch report's `residents`, always empty: the capture
	// changes no login and does not connect to the daemon (docs/CLI.md § kae add
	// Semantics).
	Residents reportschema.List[residentEntry] `json:"residents"`
}

type captureReport struct {
	SchemaVersion int                              `json:"schema_version"`
	OK            bool                             `json:"ok"`
	DryRun        bool                             `json:"dry_run"`
	Results       reportschema.List[captureResult] `json:"results"`
}

// runCapture snapshots the current live auth state into an account; the
// CLI surface is kae add --no-login (cmdAdd). tool must already be canonical
// (cmdAdd resolves the prefix and validates it); explicitName is the given
// account name, or "" to auto-detect it from the live login identity.
func runCapture(ctx context.Context, app *App, opts commonOpts, tool, explicitName string) int {
	report, err := buildCapture(ctx, app, opts, tool, explicitName)
	if err != nil {
		return finish(opts, err)
	}
	if opts.Format == formatJSON {
		return encodeJSON(report)
	}
	printCaptureReport(app, report)
	if tool == constants.ToolClaude && !report.DryRun {
		printClaudeManagedLoginNote(app.claudeAccountsWithoutManagedLogin(ctx, []string{report.Results[0].Account}))
	}
	return constants.ExitOK
}

func buildCapture(ctx context.Context, app *App, opts commonOpts, tool, explicitName string) (*captureReport, error) {
	if err := app.requireConfig(); err != nil {
		return nil, err
	}
	// Before the name is resolved: resolving it reads the tool's live login, and a
	// refused tool has no login kae reads or names.
	if err := app.refusedTool(tool); err != nil {
		return nil, err
	}
	// Coalesce the `security` reads of one tool's keychain service: identity
	// detection and the snapshot read both read the same item (codex keyring),
	// so without a cache --no-login capture would invoke `security` twice. The
	// path only reads the live keychain (the snapshot is written to the secret
	// backend, not the keychain) and runs no child process, so the cache never
	// serves a stale credential; it simply expires with ctx.
	ctx = keychain.WithReadCache(ctx)
	// With no explicit name, default it to the sanitized live login identity;
	// the raw identity is recorded in the snapshot either way.
	accountName, identity, err := app.resolveAccount(ctx, tool, explicitName, opts.IdentityOverride)
	if err != nil {
		return nil, err
	}
	plan, err := app.planTool(ctx, tool, accountName)
	if err != nil {
		return nil, err
	}
	plan.Identity, plan.IdentityGiven = identity, sanitizeIdentity(opts.IdentityOverride) != ""
	report := &captureReport{
		SchemaVersion: constants.SchemaVersion,
		OK:            true,
		DryRun:        opts.DryRun,
		Results: []captureResult{{
			Tool: tool, Account: accountName, Driver: plan.Driver,
			Captured: !opts.DryRun, Actions: app.actionsOf(plan.Specs),
			Warnings: plan.Warnings, Residents: []residentEntry{},
		}},
	}
	if opts.DryRun {
		return report, nil
	}
	be, err := app.secretBackend()
	if err != nil {
		return nil, err
	}
	locks, err := app.acquireLocks([]string{tool})
	if err != nil {
		return nil, err
	}
	defer releaseLocks(locks)

	// The same refusal as the login form (loginFlow), with nothing to restore:
	// this form changes no live state.
	active := app.activeAccounts()[tool] == accountName
	if refusal, err := app.captureIntoExistingRefusal(ctx, be, plan, active); err != nil {
		return nil, err
	} else if refusal != nil {
		return nil, refusal.err(msgf("nothing was changed"), false)
	}
	if err := app.captureSnapshot(ctx, be, plan); err != nil {
		return nil, err
	}
	if err := app.saveActive(map[string]string{tool: accountName}, ""); err != nil {
		return nil, err
	}
	noteMissingIdentity(tool, accountName, identity)
	if identity != "" {
		if err := app.ensureDedicatedChromeSelection(ctx, tool, accountName); err != nil {
			report.Results[0].Warnings = append(report.Results[0].Warnings, msgf(dedicatedChromePreparationWarning, tool, accountName))
		}
	}
	return report, nil
}

// captureSnapshot reads the live auth artifacts of plan's tool and persists
// them as the plan's account snapshot. Callers hold the tool lock and update
// state themselves.
func (app *App) captureSnapshot(ctx context.Context, be secret.Backend, plan toolPlan) error {
	values, err := readCapturableValues(ctx, app.Env.Keychain(), plan, artifact.ReadLive)
	if err != nil {
		return err
	}
	_, err = app.persistSnapshot(ctx, be, plan, values)
	return err
}

func readCapturableValues(ctx context.Context, kc keychain.Keychain, plan toolPlan, read func(context.Context, keychain.Keychain, artifact.Spec) (artifact.Value, error)) ([]artifact.Value, error) {
	values, anyPresent, err := readLiveValuesWith(ctx, kc, plan.Specs, read)
	if err != nil {
		return nil, err
	}
	if err := capturableValuesError(plan, values, anyPresent); err != nil {
		return nil, err
	}
	return values, nil
}

// capturableValuesError reports why read live values cannot be captured: no
// credential at all, or one account's tokens under another's record. persistSnapshot
// refuses the rest.
func capturableValuesError(plan toolPlan, values []artifact.Value, anyPresent bool) error {
	if !anyPresent {
		return errf(constants.ExitAuthMissing, "no live %s auth state found; log in with the official CLI first%s",
			plan.Tool, warningsDetail(plan.Warnings))
	}
	if credentialConflicted(plan.Tool, plan.Specs, values) {
		// Filed under any name, a login that carries one account's tokens under
		// another's account record is partly another account's (docs/CREDENTIAL-RULES.md).
		return errCredentialConflict(plan.Tool, plan.Account)
	}
	return nil
}

// readLiveValues reads each spec's current live value. anyPresent reports
// whether at least one credential artifact exists live (none means "not
// logged in"). An identity-only artifact never counts: claude's /oauthAccount
// identity cache outlives a logout, so on its own it must not make a
// credential-less state look like a capturable login.
func readLiveValues(ctx context.Context, kc keychain.Keychain, specs []artifact.Spec) (values []artifact.Value, anyPresent bool, err error) {
	return readLiveValuesWith(ctx, kc, specs, artifact.ReadLive)
}

func readLiveValuesWith(ctx context.Context, kc keychain.Keychain, specs []artifact.Spec, read func(context.Context, keychain.Keychain, artifact.Spec) (artifact.Value, error)) (values []artifact.Value, anyPresent bool, err error) {
	values = make([]artifact.Value, len(specs))
	for i, sp := range specs {
		value, err := read(ctx, kc, sp)
		if err != nil {
			return nil, false, err
		}
		values[i] = value
		if value.Present && !sp.IdentityOnly {
			anyPresent = true
		}
	}
	return values, anyPresent, nil
}

// persistSnapshot writes already-read live values as plan's account snapshot
// (secret payloads + account.toml). Split from captureSnapshot so the
// switch-away recapture can reuse the value it already read for the divergence
// check, issuing no second keychain read. It returns the account it saved, so a
// caller that applies the snapshot next need not load it back.
func (app *App) persistSnapshot(ctx context.Context, be secret.Backend, plan toolPlan, values []artifact.Value) (account.Account, error) {
	if plan.Tool == constants.ToolClaude {
		st, err := app.loadClaudeLoginState()
		if err != nil {
			return account.Account{}, err
		}
		if err := claudeLoginPlaceTakenFor(st, plan.Tool, plan.Account); err != nil {
			return account.Account{}, err
		}
	}
	// Fail closed: every caller has its own refusal and message, and this is the one
	// no caller can skip. A saved login that holds a second saved login is never stored.
	if holdsOtherLogins(plan.Tool, plan.Specs, values) {
		return account.Account{}, errCaptureOtherLogins(plan.Tool, plan.Account)
	}
	if plan.Tool == constants.ToolCodex {
		if err := refuseLosingCodexRefreshToken(ctx, be, plan, values); err != nil {
			return account.Account{}, err
		}
	}
	var credential, identityRecord []byte
	for i, sp := range plan.Specs {
		switch {
		case !values[i].Present:
		case sp.Name == credentialArtifactName(plan.Tool):
			credential = values[i].Data
		case sp.Name == claudeadapter.OAuthIdentityArtifact:
			identityRecord = values[i].Data
		}
	}
	held, err := app.acquireSnapshotLock(ctx, plan.Tool, plan.Account)
	if err != nil {
		return account.Account{}, err
	}
	defer held.Release()
	if err := app.refuseOlderCapture(ctx, be, plan.Tool, plan.Account, credential); err != nil {
		return account.Account{}, err
	}
	acc := account.Account{
		Version:    1,
		Tool:       plan.Tool,
		Name:       plan.Account,
		Driver:     plan.Driver,
		Identity:   plan.Identity,
		CapturedAt: app.Now().UTC(),
		Artifacts:  map[string]account.Artifact{},
	}
	// Both records must be captured for a continuation to be proven, so the
	// registered credential is read only then.
	if credential != nil && identityRecord != nil {
		if continuation := app.claudeQuotaContinuationOf(ctx, be, plan.Tool, plan.Account); continuation.continues(credential, identityRecord) {
			acc.QuotaLineage = continuation.lineage
		}
	}
	for i, sp := range plan.Specs {
		ref := account.SecretRef(plan.Tool, plan.Account, sp.Name)
		if values[i].Present {
			if err := be.Set(ctx, ref, values[i].Data); err != nil {
				return account.Account{}, l10n.Errorf("store captured payload: %w", err)
			}
			if plan.Tool == constants.ToolClaude && sp.Name == claudeadapter.OAuthIdentityArtifact {
				acc.ClaudeIdentityDigest = claudeadapter.OAuthIdentityDigest(values[i].Data)
			}
		} else if err := be.Delete(ctx, ref); err != nil {
			return account.Account{}, l10n.Errorf("clear stale payload: %w", err)
		}
		// No keychain account is recorded: apply resolves the item from the adapter
		// for the environment it is writing, so a captured account could only ever be
		// the wrong answer there (account.Artifact says why). A backup record does keep
		// it, because a restore addresses the item it captured.
		acc.Artifacts[sp.Name] = account.Artifact{
			Kind: sp.Kind, Target: sp.Target, Pointer: sp.Pointer,
			SecretRef: ref, Present: values[i].Present,
		}
	}
	if err := account.Save(app.Paths.AccountDir(plan.Tool, plan.Account), acc); err != nil {
		return account.Account{}, err
	}
	return acc, nil
}

// refuseLosingCodexRefreshToken keeps a saved login that can be renewed from
// being replaced by one that cannot (docs/CREDENTIAL-RULES.md § Login copies).
func refuseLosingCodexRefreshToken(ctx context.Context, be secret.Backend, plan toolPlan, values []artifact.Value) error {
	ad := codex.Codex{}
	for i, sp := range plan.Specs {
		// Compared with nothing first, so an ordinary login costs no read of the store.
		if sp.Name != credentialArtifactName(plan.Tool) || !values[i].Present || ad.Freshness(values[i].Data).HasRefresh {
			continue
		}
		saved, found, err := be.Get(ctx, account.SecretRef(plan.Tool, plan.Account, sp.Name))
		if err != nil {
			return err
		}
		if found && ad.LosesRefreshToken(saved, values[i].Data) {
			return errf(constants.ExitUnsafeRefused, "This login has no refresh token, as in the copies kae makes of a login. kae kept the saved login for codex/%s.", plan.Account)
		}
	}
	return nil
}

func printCaptureReport(app *App, report *captureReport) {
	for _, result := range report.Results {
		if report.DryRun {
			reportf("Would capture %s/%s (driver: %s)", result.Tool, result.Account, result.Driver)
		} else {
			reportf("Captured %s/%s (driver: %s)", result.Tool, result.Account, result.Driver)
		}
		for _, act := range result.Actions {
			if act.Pointer != "" {
				fmt.Printf("  %s %s %s\n", act.Kind, act.Target, act.Pointer)
			} else {
				fmt.Printf("  %s %s\n", act.Kind, act.Target)
			}
		}
		printResultWarnings(result.Warnings)
	}
}
