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

// Verify the current registration and local routing around every revision
// check. The observation also requires an exact match of the saved grant.
func (app *App) ordinaryClaudeDeadlineOwner(ctx context.Context, capture account.Account) string {
	if ctx.Err() != nil || app.Env.GOOS != "darwin" || capture.Tool != constants.ToolClaude ||
		!config.ValidFileName(capture.Name) || strings.HasPrefix(capture.Name, "-") || capture.ClaudeIdentityDigest == "" ||
		claudeNativeRoutingOverride(app.Env) || len((claude.Claude{}).CredentialOverrideWarnings(app.Env)) > 0 {
		return ""
	}
	st, err := app.loadState()
	if err != nil || st.Active[constants.ToolClaude] != capture.Name {
		return ""
	}
	if _, isolated := st.Synced[constants.ToolClaude]; isolated {
		return ""
	}
	home := filepath.Join(app.Env.Home, ".claude")
	if app.realToolHome(constants.ToolClaude) != home || app.checkNamedGlobalClaudeStore() != nil ||
		checkClaudeNativePolicy(app.Env.GOOS) != nil ||
		validateClaudeAuthSettingsFiles(ctx, claudeAuthNative, filepath.Join(home, "settings.json"), filepath.Join(home, "settings.local.json")) != nil {
		return ""
	}
	if _, err := os.Lstat(filepath.Join(home, ".credentials.json")); !errors.Is(err, os.ErrNotExist) {
		return ""
	}
	current, err := app.readAccountMetadata(ctx, constants.ToolClaude, capture.Name)
	if err != nil || !sameClaudeRenewalCapture(current, capture) ||
		claude.LiveOAuthIdentityDigest(app.Env) != capture.ClaudeIdentityDigest {
		return ""
	}
	return reloginReviewDigest("claude-ordinary-default-login", capture.Name, capture.ClaudeIdentityDigest, capture.CapturedAt.UTC().Format(time.RFC3339Nano))
}

func (app *App) ordinaryClaudeLoginRevision(ctx context.Context, capture account.Account, observe bool) (claudeDeadlineRevisionResponse, error) {
	if observe && !app.claudeOrdinaryObservationConsented() {
		return claudeDeadlineRevisionResponse{}, os.ErrInvalid
	}
	login, err := app.ordinaryClaudeLoginUser(ordinaryLoginUID, user.LookupId)
	if err != nil {
		return claudeDeadlineRevisionResponse{}, err
	}
	path := ordinaryLoginKeychainPath(login)
	before, err := claude.OrdinaryLoginRevision(ctx, app.Env, path)
	if err != nil || !observe {
		return claudeDeadlineRevisionResponse{LoginItemRevision: before}, err
	}
	if !before.Modified.Before(app.Now().UTC().Truncate(time.Second)) {
		return claudeDeadlineRevisionResponse{}, os.ErrInvalid
	}
	if !app.claudeOrdinaryObservationConsented() || app.claudeRenewal == nil || app.claudeRenewal.snapshot == nil {
		return claudeDeadlineRevisionResponse{}, os.ErrInvalid
	}
	saved, found := app.claudeRenewalSnapshot(ctx, capture, credentialArtifactName(constants.ToolClaude))
	defer clear(saved)
	if !found || !app.claudeOrdinaryObservationConsented() {
		return claudeDeadlineRevisionResponse{}, os.ErrInvalid
	}
	deadline, err := claude.ReadOrdinaryLoginDeadlineSilently(ctx, app.Env, path, saved)
	if err != nil {
		return claudeDeadlineRevisionResponse{}, err
	}
	after, err := claude.OrdinaryLoginRevision(ctx, app.Env, path)
	if err != nil || before != after || ctx.Err() != nil {
		return claudeDeadlineRevisionResponse{}, os.ErrInvalid
	}
	return claudeDeadlineRevisionResponse{LoginItemRevision: before, Deadline: &deadline}, nil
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
	if err != nil || observation.Deadline == nil || !observation.Modified.Before(started.Truncate(time.Second)) ||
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

func (app *App) ordinaryClaudeReloginDue(ctx context.Context) string {
	configured := app.Paths.DataDir
	pinned, err := app.withCanonicalClaudeData(ctx)
	if err != nil {
		return ""
	}
	st, err := pinned.loadState()
	if err != nil {
		return ""
	}
	name := st.Active[constants.ToolClaude]
	if !config.ValidFileName(name) {
		return ""
	}
	capture, err := pinned.readAccountMetadata(ctx, constants.ToolClaude, name)
	if err != nil {
		return ""
	}
	file, receipt, end, valid := pinned.readOrdinaryClaudeDeadlineReceipt(ctx, name)
	if !valid || end == nil || end.After(app.Now().Add(reloginLeadTime)) {
		return ""
	}
	owner := pinned.ordinaryClaudeDeadlineOwner(ctx, capture)
	if owner == "" || !pinned.ordinaryClaudeReceiptCurrent(ctx, configured, owner, capture, file, receipt) {
		return ""
	}
	return name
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
	return err == nil && revision.Modified.Before(receipt.ObservedAt.Truncate(time.Second)) &&
		receipt.Binding == claudeDeadlineBinding(owner, revision.LoginItemRevision, receipt.ObservedAt, receipt.End) &&
		file.current(ctx) && app.ordinaryClaudeDeadlineOwner(ctx, capture) == owner &&
		app.checkClaudeConfiguredData(configured) == nil && !app.Now().UTC().Before(now) && ctx.Err() == nil
}
