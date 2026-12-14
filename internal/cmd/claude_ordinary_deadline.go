package cmd

import (
	"context"
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

const claudeOrdinaryDeadlineFile = "ordinary-login-deadline.json"

var probeClaudeOrdinaryRevision = (*App).boundedClaudeStoreRevision

var observeOrdinaryClaudeStatus = claude.ObserveDefaultLoginDeadline

func (app *App) ordinaryClaudeDeadlineOwner(ctx context.Context, capture account.Account) string {
	owner, _ := app.ordinaryClaudeDeadlineIdentity(ctx, capture)
	return owner
}

// Verify the current registration and local routing around every revision check.
func (app *App) ordinaryClaudeDeadlineIdentity(ctx context.Context, capture account.Account) (owner string, organizationKnown bool) {
	if ctx.Err() != nil || app.Env.GOOS != "darwin" || capture.Tool != constants.ToolClaude ||
		!config.ValidFileName(capture.Name) || strings.HasPrefix(capture.Name, "-") || capture.ClaudeIdentityDigest == "" ||
		claudeNativeRoutingOverride(app.Env) || len((claude.Claude{}).CredentialOverrideWarnings(app.Env)) > 0 {
		return "", false
	}
	st, err := app.loadState()
	if err != nil || st.Active[constants.ToolClaude] != capture.Name {
		return "", false
	}
	if _, isolated := st.Synced[constants.ToolClaude]; isolated {
		return "", false
	}
	home := filepath.Join(app.Env.Home, ".claude")
	if app.realToolHome(constants.ToolClaude) != home || app.checkNamedGlobalClaudeStore() != nil ||
		checkClaudeNativePolicy(app.Env.GOOS) != nil {
		return "", false
	}
	userSettings := app.claudeUserSettingsPath()
	// The empty value of the credential directory entry selects this default
	// login, so it overrides nothing here (docs/ADAPTERS.md § User settings reference).
	emptyRef := ""
	if ref, err := readClaudeUserSettingsRefAt(userSettings); err == nil && ref.Present && ref.Value == "" {
		emptyRef = userSettings
	}
	if validateClaudeAuthSettingsFiles(ctx, claudeAuthNative, emptyRef, userSettings, filepath.Join(home, "settings.local.json")) != nil {
		return "", false
	}
	if _, err := os.Lstat(filepath.Join(home, ".credentials.json")); !errors.Is(err, os.ErrNotExist) {
		return "", false
	}
	current, err := app.readAccountMetadata(ctx, constants.ToolClaude, capture.Name)
	digest, organizationKnown := claude.LiveOAuthIdentityRecord(app.Env)
	if err != nil || !sameClaudeRenewalCapture(current, capture) ||
		digest != capture.ClaudeIdentityDigest {
		return "", false
	}
	return reloginReviewDigest("claude-ordinary-default-login", capture.Name, capture.ClaudeIdentityDigest, capture.CapturedAt.UTC().Format(time.RFC3339Nano)), organizationKnown
}

func (app *App) ordinaryClaudeLoginRevision(ctx context.Context, capture account.Account, observe bool) (claudeDeadlineRevisionResponse, error) {
	if observe && !app.claudeOrdinaryObservationConsented() {
		return claudeDeadlineRevisionResponse{Failure: constants.ClaudeOrdinaryObservationConsent}, nil
	}
	login, err := app.ordinaryClaudeLoginUser(ordinaryLoginUID, user.LookupId)
	if err != nil {
		if observe {
			return claudeDeadlineRevisionResponse{Failure: constants.ClaudeOrdinaryObservationItem}, nil
		}
		return claudeDeadlineRevisionResponse{}, err
	}
	path := ordinaryLoginKeychainPath(login)
	before, err := claude.OrdinaryLoginRevision(ctx, app.Env, path)
	if !observe {
		return claudeDeadlineRevisionResponse{LoginItemRevision: before}, err
	}
	if err != nil {
		return claudeDeadlineRevisionResponse{Failure: constants.ClaudeOrdinaryObservationItem}, nil
	}
	if !revisionSettledBefore(before, app.Now().UTC()) {
		return claudeDeadlineRevisionResponse{Failure: constants.ClaudeOrdinaryObservationChanged}, nil
	}
	if !app.claudeOrdinaryObservationConsented() {
		return claudeDeadlineRevisionResponse{Failure: constants.ClaudeOrdinaryObservationConsent}, nil
	}
	if app.claudeRenewal == nil || app.claudeRenewal.snapshot == nil {
		return claudeDeadlineRevisionResponse{Failure: constants.ClaudeOrdinaryObservationSnapshot}, nil
	}
	saved, found := app.claudeRenewalSnapshot(ctx, capture, credentialArtifactName(constants.ToolClaude))
	defer clear(saved)
	if !found {
		return claudeDeadlineRevisionResponse{Failure: constants.ClaudeOrdinaryObservationSnapshot}, nil
	}
	if !app.claudeOrdinaryObservationConsented() {
		return claudeDeadlineRevisionResponse{Failure: constants.ClaudeOrdinaryObservationConsent}, nil
	}
	deadline, err := claude.ReadOrdinaryLoginDeadlineSilently(ctx, app.Env, path, saved)
	switch {
	case errors.Is(err, claude.ErrOrdinaryLoginUnmatched):
		return claudeDeadlineRevisionResponse{Failure: constants.ClaudeOrdinaryObservationGrant}, nil
	case err != nil:
		return claudeDeadlineRevisionResponse{Failure: constants.ClaudeOrdinaryObservationKeychainRead}, nil
	}
	after, err := claude.OrdinaryLoginRevision(ctx, app.Env, path)
	if err != nil || before != after || ctx.Err() != nil {
		return claudeDeadlineRevisionResponse{Failure: constants.ClaudeOrdinaryObservationChanged}, nil
	}
	return claudeDeadlineRevisionResponse{LoginItemRevision: before, Deadline: &deadline}, nil
}

func (app *App) selectOrdinaryClaudeRegistration(ctx context.Context) (*App, account.Account, error) {
	pinned, err := app.withCanonicalClaudeData(ctx)
	if err != nil {
		return nil, account.Account{}, err
	}
	st, err := pinned.loadState()
	if err != nil || !config.ValidFileName(st.Active[constants.ToolClaude]) {
		return nil, account.Account{}, os.ErrInvalid
	}
	capture, err := pinned.readAccountMetadata(ctx, constants.ToolClaude, st.Active[constants.ToolClaude])
	return pinned, capture, err
}

type ordinaryClaudeLoginEstimate struct {
	OrdinaryStoreDeadline   time.Time `json:"ordinary_store_deadline,omitzero"`
	OrdinaryStoreAccount    string    `json:"ordinary_store_account,omitempty"`
	OrdinaryStoreGeneration time.Time `json:"ordinary_store_generation,omitzero"`
}

func (estimate ordinaryClaudeLoginEstimate) forOutput(opts commonOpts, mode string) ordinaryClaudeLoginEstimate {
	if opts.Format == formatJSON && mode != constants.ClaudeOrdinaryStoreDeadlineWithAccount {
		return estimate.withoutAccount()
	}
	return estimate
}

func (estimate ordinaryClaudeLoginEstimate) withoutAccount() ordinaryClaudeLoginEstimate {
	estimate.OrdinaryStoreAccount = ""
	estimate.OrdinaryStoreGeneration = time.Time{}
	return estimate
}

// Use the matching registration metadata to label the official date for display.
// A verified re-login reminder separately requires the current grant to match the saved one.
// binary is the Claude executable the job registered with binding uses now.
func (app *App) ordinaryClaudeStoreDeadline(ctx context.Context, binding automaticAgentBinding, binary string) ordinaryClaudeLoginEstimate {
	if !app.claudeOrdinaryObservationConsented() {
		return ordinaryClaudeLoginEstimate{}
	}
	configured := app.Paths.DataDir
	pinned, capture, err := app.selectOrdinaryClaudeRegistration(ctx)
	if err != nil {
		return ordinaryClaudeLoginEstimate{}
	}
	owner, organizationKnown := pinned.ordinaryClaudeDeadlineIdentity(ctx, capture)
	if owner == "" {
		return ordinaryClaudeLoginEstimate{}
	}
	agent := newAutomaticClaudeAgent(app.Env.Home)
	if !automaticToolCurrent(binary) {
		return ordinaryClaudeLoginEstimate{}
	}
	executable, err := os.Stat(binary)
	if err != nil {
		return ordinaryClaudeLoginEstimate{}
	}
	bindingCurrent := func() bool {
		current, err := agent.read()
		if err != nil || current != binding || resolveAutomaticExecutable(binding.kae, false) != binding.kae || !automaticToolCurrent(binary) {
			return false
		}
		info, err := os.Stat(binary)
		return err == nil && os.SameFile(executable, info)
	}
	currentOrganizationKnown := false
	deadline, settled := app.observeSettledOrdinaryClaudeStatus(ctx, pinned, configured, capture.Name, owner,
		func(ctx context.Context) (claude.LoginDeadline, error) {
			return observeOrdinaryClaudeStatus(ctx, binary, pinned.Env)
		},
		func() bool { return bindingCurrent() && app.claudeOrdinaryObservationConsented() },
		func() bool {
			currentOwner, known := pinned.ordinaryClaudeDeadlineIdentity(ctx, capture)
			currentOrganizationKnown = known
			return currentOwner == owner && pinned.checkClaudeConfiguredData(configured) == nil &&
				app.claudeOrdinaryObservationConsented() && bindingCurrent()
		})
	if !settled {
		return ordinaryClaudeLoginEstimate{}
	}
	estimate := ordinaryClaudeLoginEstimate{OrdinaryStoreDeadline: deadline.Latest}
	if organizationKnown && currentOrganizationKnown && !capture.CapturedAt.IsZero() {
		estimate.OrdinaryStoreAccount = capture.Name
		estimate.OrdinaryStoreGeneration = capture.CapturedAt.UTC()
	}
	return estimate
}

// observeSettledOrdinaryClaudeStatus runs read between two probes of the
// default Keychain item. It calls read only after the item settled before the
// read began and ready holds. It returns the dated deadline read, and settled
// only when the item stayed the same through the read and current still holds.
func (app *App) observeSettledOrdinaryClaudeStatus(ctx context.Context, pinned *App, configured, name, owner string,
	read func(context.Context) (claude.LoginDeadline, error), ready, current func() bool,
) (claude.LoginDeadline, bool) {
	started := app.Now().UTC()
	before, err := probeClaudeOrdinaryRevision(pinned, ctx, configured, name, owner, true, false)
	if err != nil || !revisionSettledBefore(before.LoginItemRevision, started) || !ready() {
		return claude.LoginDeadline{}, false
	}
	deadline, err := read(ctx)
	if err != nil || !deadline.Reported || deadline.Latest.IsZero() {
		return claude.LoginDeadline{}, false
	}
	after, err := probeClaudeOrdinaryRevision(pinned, ctx, configured, name, owner, true, false)
	return deadline, err == nil && after.LoginItemRevision == before.LoginItemRevision && ctx.Err() == nil &&
		current() && !app.Now().UTC().Before(started)
}

func (app *App) diagnoseOrdinaryClaudeDeadline(ctx context.Context) string {
	if !app.claudeOrdinaryObservationConsented() {
		return constants.ClaudeOrdinaryObservationConsent
	}
	configured := app.Paths.DataDir
	pinned, capture, err := app.selectOrdinaryClaudeRegistration(ctx)
	if err != nil {
		return constants.ClaudeOrdinaryObservationRoute
	}
	name := capture.Name
	owner := pinned.ordinaryClaudeDeadlineOwner(ctx, capture)
	if owner == "" {
		return constants.ClaudeOrdinaryObservationRoute
	}
	file, receipt, end, valid := pinned.readOrdinaryClaudeDeadlineReceipt(ctx, name)
	if valid && pinned.ordinaryClaudeReceiptCurrent(ctx, configured, owner, capture, file, receipt) {
		if !app.claudeOrdinaryObservationConsented() {
			return constants.ClaudeOrdinaryObservationConsent
		}
		if end == nil {
			return constants.ClaudeOrdinaryObservationNoDate
		}
		return constants.ClaudeOrdinaryObservationVerified
	}
	reply, err := probeClaudeOrdinaryRevision(pinned, ctx, configured, name, owner, true, true)
	if !app.claudeOrdinaryObservationConsented() {
		return constants.ClaudeOrdinaryObservationConsent
	}
	if err != nil || pinned.ordinaryClaudeDeadlineOwner(ctx, capture) != owner ||
		pinned.checkClaudeConfiguredData(configured) != nil {
		return constants.ClaudeOrdinaryObservationChild
	}
	if reply.Failure != "" {
		return reply.Failure
	}
	if reply.Deadline == nil || reply.Deadline.Latest.IsZero() {
		return constants.ClaudeOrdinaryObservationNoDate
	}
	return constants.ClaudeOrdinaryObservationNoReceipt
}

func (app *App) observeOrdinaryClaudeDeadline(ctx context.Context, configured string, capture account.Account, allowed func(context.Context) bool) {
	if !allowed(ctx) || app.checkClaudeConfiguredData(configured) != nil {
		return
	}
	owner := app.ordinaryClaudeDeadlineOwner(ctx, capture)
	if owner == "" {
		return
	}
	file, receipt, _, valid := app.readOrdinaryClaudeDeadlineReceipt(ctx, capture.Name)
	if valid && app.ordinaryClaudeReceiptCurrent(ctx, configured, owner, capture, file, receipt) {
		return
	}
	started := app.Now().UTC()
	observation, err := probeClaudeOrdinaryRevision(app, ctx, configured, capture.Name, owner, true, true)
	at := app.Now().UTC()
	if err != nil || observation.Deadline == nil || !revisionSettledBefore(observation.LoginItemRevision, started) ||
		at.Before(started) {
		return
	}
	verify := func(ctx context.Context) bool {
		if !allowed(ctx) || app.ordinaryClaudeDeadlineOwner(ctx, capture) != owner {
			return false
		}
		revision, err := probeClaudeOrdinaryRevision(app, ctx, configured, capture.Name, owner, true, false)
		return err == nil && revision.LoginItemRevision == observation.LoginItemRevision && allowed(ctx) &&
			app.ordinaryClaudeDeadlineOwner(ctx, capture) == owner && app.checkClaudeConfiguredData(configured) == nil
	}
	app.saveClaudeDeadlineReceipt(ctx, app.Paths.AccountDir(constants.ToolClaude, capture.Name), claudeOrdinaryDeadlineFile,
		observation.LoginItemRevision, *observation.Deadline, at, owner, verify)
}

func (app *App) ordinaryClaudeReloginDue(ctx context.Context) (string, time.Time) {
	name, generation, current := app.ordinaryClaudeReloginHandoff(ctx)
	if !current {
		return "", time.Time{}
	}
	return name, generation
}

func (app *App) ordinaryClaudeReloginHandoff(ctx context.Context) (string, time.Time, bool) {
	configured := app.Paths.DataDir
	pinned, capture, err := app.selectOrdinaryClaudeRegistration(ctx)
	if err != nil {
		return "", time.Time{}, false
	}
	name := capture.Name
	file, receipt, end, valid := pinned.readOrdinaryClaudeDeadlineReceipt(ctx, name)
	if !valid || end == nil || end.After(app.Now().Add(reloginLeadTime)) || receipt.ObservedAt.Before(capture.CapturedAt) {
		return "", time.Time{}, false
	}
	owner := pinned.ordinaryClaudeDeadlineOwner(ctx, capture)
	return name, capture.CapturedAt.UTC(), owner != "" && pinned.ordinaryClaudeReceiptCurrent(ctx, configured, owner, capture, file, receipt)
}

func (app *App) readOrdinaryClaudeDeadlineReceipt(ctx context.Context, name string) (*quotaSourceFile, claudeDeadlineReceipt, *time.Time, bool) {
	file := &quotaSourceFile{root: app.claudeNativeData, maxBytes: claudeDeadlineReceiptLimit}
	raw, err := file.read(ctx, filepath.Join(app.Paths.AccountDir(constants.ToolClaude, name), claudeOrdinaryDeadlineFile), true)
	receipt, end, valid := decodeClaudeDeadlineReceipt(raw)
	return file, receipt, end, err == nil && valid
}

func (app *App) ordinaryClaudeReceiptCurrent(ctx context.Context, configured, owner string, capture account.Account, file *quotaSourceFile, receipt claudeDeadlineReceipt) bool {
	now := app.Now().UTC()
	if receipt.ObservedAt.After(now) {
		return false
	}
	revision, err := probeClaudeOrdinaryRevision(app, ctx, configured, capture.Name, owner, true, false)
	return err == nil && receipt.boundTo(owner, revision.LoginItemRevision) && file.current(ctx) && app.ordinaryClaudeDeadlineOwner(ctx, capture) == owner &&
		app.checkClaudeConfiguredData(configured) == nil && !app.Now().UTC().Before(now) && ctx.Err() == nil
}
