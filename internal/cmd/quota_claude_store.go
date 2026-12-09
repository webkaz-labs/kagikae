package cmd

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

const (
	claudeStoreQuotaScope  = "kae:claude-sdk-store"
	claudeStoreQuotaBudget = 10 * time.Second
)

var readStoreClaudeQuota = claude.Claude.ReadStoreQuota

// claudeStoreProbe reads quota through the registration's selected managed
// login with the official client. The scope changes when the selection does.
type claudeStoreProbe struct {
	scope quotaRequestScope
	read  func(context.Context) (reading usagelimit.Reading, ok, started bool, failure claudeStoreQuotaFailure)
}

type claudeStoreQuotaFailure uint8

const (
	claudeStoreQuotaNoDiagnostic claudeStoreQuotaFailure = iota
	claudeStoreQuotaCredentialFallback
	claudeStoreQuotaCredentialChanged
	// claudeStoreQuotaWorkerWaitEnded: the read's wait ended after its
	// detached worker started; the worker may still finish on its own.
	claudeStoreQuotaWorkerWaitEnded
)

func (app *App) claudeStoreQuotaEnabled() bool {
	mode := app.Env.Getenv(constants.QuotaClaudeStoreEnv)
	return app.Env.GOOS == "darwin" && (mode == "" || mode == "1")
}

func claudeStoreQuotaCandidate(capture account.Account) bool {
	return capture.Tool == constants.ToolClaude && capture.ClaudeIdentityDigest != "" && canonicalClaudeQuotaCapture(capture)
}

// claudeStoreQuotaProbe applies one rule to selected, unselected and newly
// registered accounts: the registration's verified managed store is read in a
// fresh client configuration. Ordinary launches keep their own store.
func (app *App) claudeStoreQuotaProbe(ctx context.Context, capture account.Account) *claudeStoreProbe {
	if !app.claudeStoreQuotaEnabled() || !claudeStoreQuotaCandidate(capture) || ctx.Err() != nil {
		return nil
	}
	configured := app.Paths.DataDir
	pinned, err := app.withCanonicalClaudeData(ctx)
	if err != nil {
		return nil
	}
	home := pinned.matchingClaudeLoginSelection(ctx, capture).generation.path
	if home == "" {
		return nil
	}
	owner := pinned.claudeDeadlineOwner(ctx, capture, home)
	if owner == "" {
		return nil
	}
	return &claudeStoreProbe{
		scope: quotaRequestScope{endpoint: claudeStoreQuotaScope, authorization: owner},
		read: func(ctx context.Context) (usagelimit.Reading, bool, bool, claudeStoreQuotaFailure) {
			return pinned.readClaudeStoreQuota(ctx, configured, capture, home, owner)
		},
	}
}

// readClaudeStoreQuota accepts a reading only when the profile fetched with the
// store's credential names the registration and the store's Keychain item kept
// one revision from before the client started until after it exited.
func (app *App) readClaudeStoreQuota(ctx context.Context, configured string, capture account.Account, home, owner string) (reading usagelimit.Reading, ok, started bool, failure claudeStoreQuotaFailure) {
	// Share the lease with a running managed client: both renew through the
	// same store lock. Re-login and restore still take it exclusively.
	lease, err := app.acquireClaudeNativeLease(ctx, capture.Name, true, false)
	if err != nil || lease == nil {
		return reading, false, false, claudeStoreQuotaNoDiagnostic
	}
	defer lease.Close()
	// One store read per account: a detached worker from an earlier read
	// keeps this lock until its client exits.
	reader, err := app.acquireClaudeDataLease(ctx, claude.StoreQuotaLeasePrefix, capture.Name, false, false)
	if err != nil || reader == nil {
		return reading, false, false, claudeStoreQuotaNoDiagnostic
	}
	defer reader.Close()
	lockDir, err := app.claudeNativeDataDir()
	if err != nil {
		return reading, false, false, claudeStoreQuotaNoDiagnostic
	}
	binary, err := app.claudeBrowserExecutable(ctx)
	if err != nil {
		return reading, false, false, claudeStoreQuotaNoDiagnostic
	}
	proof := app.beginClaudeSelectedLogin(ctx, configured, home, capture)
	if proof == nil || proof.owner != owner {
		return reading, false, false, claudeStoreQuotaNoDiagnostic
	}
	work, err := os.MkdirTemp("", "kae-claude-store-quota-")
	if err != nil {
		return reading, false, false, claudeStoreQuotaNoDiagnostic
	}
	leases := claude.StoreQuotaLeases{Dir: lockDir, Account: capture.Name, Native: lease, Reader: reader}
	result, err := readStoreClaudeQuota(claude.Claude{}, ctx, app.Env, binary, work, home, leases)
	// Only the version preflight uses this directory. Leave it while its
	// leased runner cannot confirm the writer stopped.
	if !errors.Is(err, runner.ErrOwnedGroupStillRunning) {
		defer os.RemoveAll(work)
	}
	if ctx.Err() == nil && errors.Is(err, claude.ErrStoreQuotaCredentialFallback) {
		return reading, false, result.Started, claudeStoreQuotaCredentialFallback
	}
	if result.Started && errors.Is(err, runner.ErrDetachedTaskWaitEnded) {
		return reading, false, true, claudeStoreQuotaWorkerWaitEnded
	}
	if !result.Started || ctx.Err() != nil ||
		errors.Is(err, runner.ErrOwnedGroupStillRunning) ||
		result.IdentityDigest != "" && result.IdentityDigest != capture.ClaudeIdentityDigest {
		return reading, false, result.Started, claudeStoreQuotaNoDiagnostic
	}
	current, changed := proof.recheck(ctx, app, configured, app.Now().UTC())
	if (!current && !changed) || app.claudeDeadlineOwner(ctx, capture, home) != owner {
		return reading, false, result.Started, claudeStoreQuotaNoDiagnostic
	}
	if changed {
		return reading, false, result.Started, claudeStoreQuotaCredentialChanged
	}
	if err != nil || result.IdentityDigest != capture.ClaudeIdentityDigest {
		return reading, false, result.Started, claudeStoreQuotaNoDiagnostic
	}
	return usagelimit.Reading{Windows: result.Windows}, true, result.Started, claudeStoreQuotaNoDiagnostic
}
