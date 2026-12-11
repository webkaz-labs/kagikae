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
	// The following report a read that ended before the client started.
	claudeStoreQuotaReadBusy
	claudeStoreQuotaLoginBusy
	claudeStoreQuotaOwnerMismatch
	claudeStoreQuotaLoginUnavailable
	claudeStoreQuotaKeychainUnverified
	claudeStoreQuotaClientUnavailable
	claudeStoreQuotaClientTimeout
	claudeStoreQuotaDeferred
	claudeStoreQuotaNotStarted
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
	probe, _ := app.claudeStoreQuotaProbeWithReason(ctx, capture)
	return probe
}

// claudeStoreQuotaProbeWithReason also returns the watch's unavailable
// reason when no store can be read for the registration.
func (app *App) claudeStoreQuotaProbeWithReason(ctx context.Context, capture account.Account) (*claudeStoreProbe, string) {
	switch {
	case ctx.Err() != nil:
		return nil, ""
	case app.Env.GOOS != "darwin":
		// The source does not exist here; the saved credential explains the row.
		return nil, ""
	case !app.claudeStoreQuotaEnabled():
		return nil, constants.QuotaClaudeStoreDisabled
	case !claudeStoreQuotaCandidate(capture):
		return nil, constants.QuotaClaudeStoreLoginUnavailable
	}
	configured := app.Paths.DataDir
	pinned, err := app.withCanonicalClaudeData(ctx)
	if err != nil {
		return nil, constants.QuotaClaudeStoreNotStarted
	}
	home := pinned.matchingClaudeLoginSelection(ctx, capture).generation.path
	if home == "" {
		return nil, constants.QuotaClaudeStoreLoginUnavailable
	}
	owner := pinned.claudeDeadlineOwner(ctx, capture, home)
	if owner == "" {
		return nil, constants.QuotaClaudeStoreLoginUnavailable
	}
	return &claudeStoreProbe{
		scope: quotaRequestScope{endpoint: claudeStoreQuotaScope, authorization: owner},
		read: func(ctx context.Context) (usagelimit.Reading, bool, bool, claudeStoreQuotaFailure) {
			return pinned.readClaudeStoreQuota(ctx, configured, capture, home, owner)
		},
	}, ""
}

// unavailableReason is the watch's reason for a read whose client did not
// start; it is empty for the other outcomes.
func (f claudeStoreQuotaFailure) unavailableReason() string {
	switch f {
	case claudeStoreQuotaReadBusy:
		return constants.QuotaClaudeStoreReadBusy
	case claudeStoreQuotaLoginBusy:
		return constants.QuotaClaudeStoreLoginBusy
	case claudeStoreQuotaOwnerMismatch:
		return constants.QuotaClaudeStoreOwnerMismatch
	case claudeStoreQuotaLoginUnavailable:
		return constants.QuotaClaudeStoreLoginUnavailable
	case claudeStoreQuotaKeychainUnverified:
		return constants.QuotaClaudeStoreKeychainUnverified
	case claudeStoreQuotaClientUnavailable:
		return constants.QuotaClaudeStoreClientUnavailable
	case claudeStoreQuotaClientTimeout:
		return constants.QuotaClaudeStoreClientTimeout
	case claudeStoreQuotaDeferred:
		return constants.QuotaClaudeStoreDeferred
	case claudeStoreQuotaNotStarted:
		return constants.QuotaClaudeStoreNotStarted
	}
	return ""
}

// claudeStoreLeaseFailure names a lease that could not be taken: busy means
// another holder, anything else is a failure before the client started.
func claudeStoreLeaseFailure(err error, busy claudeStoreQuotaFailure) claudeStoreQuotaFailure {
	if exitOf(err) == constants.ExitLockBusy {
		return busy
	}
	return claudeStoreQuotaNotStarted
}

// claudeStoreStartFailure names why the adapter returned before its client
// started.
func claudeStoreStartFailure(ctx context.Context, err error) claudeStoreQuotaFailure {
	switch {
	case ctx.Err() != nil:
		return claudeStoreQuotaDeferred
	case errors.Is(err, claude.ErrQuotaClientTimeout):
		return claudeStoreQuotaClientTimeout
	case errors.Is(err, claude.ErrQuotaClientUnavailable), errors.Is(err, claude.ErrQuotaVersionUnsupported):
		return claudeStoreQuotaClientUnavailable
	case errors.Is(err, claude.ErrStoreQuotaKeychainUnverified):
		return claudeStoreQuotaKeychainUnverified
	}
	return claudeStoreQuotaNotStarted
}

// readClaudeStoreQuota accepts a reading only when the profile fetched with the
// store's credential names the registration and the store's Keychain item kept
// one revision from before the client started until after it exited.
func (app *App) readClaudeStoreQuota(ctx context.Context, configured string, capture account.Account, home, owner string) (reading usagelimit.Reading, ok, started bool, failure claudeStoreQuotaFailure) {
	// Share the lease with a running managed client: both renew through the
	// same store lock. Re-login and restore still take it exclusively.
	if ctx.Err() != nil {
		// Earlier accounts used the tick's budget.
		return reading, false, false, claudeStoreQuotaDeferred
	}
	lease, err := app.acquireClaudeNativeLease(ctx, capture.Name, true, false)
	if err != nil || lease == nil {
		return reading, false, false, claudeStoreLeaseFailure(err, claudeStoreQuotaLoginBusy)
	}
	defer lease.Close()
	// One store read per account: a detached worker from an earlier read
	// keeps this lock until its client exits.
	reader, err := app.acquireClaudeDataLease(ctx, claude.StoreQuotaLeasePrefix, capture.Name, false, false)
	if err != nil || reader == nil {
		return reading, false, false, claudeStoreLeaseFailure(err, claudeStoreQuotaReadBusy)
	}
	defer reader.Close()
	lockDir, err := app.claudeNativeDataDir()
	if err != nil {
		return reading, false, false, claudeStoreQuotaNotStarted
	}
	binary, err := app.claudeBrowserExecutable(ctx)
	switch {
	case err != nil && ctx.Err() != nil:
		return reading, false, false, claudeStoreQuotaDeferred
	case err != nil:
		return reading, false, false, claudeStoreQuotaClientUnavailable
	}
	selected := app.claudeDeadlineOwner(ctx, capture, home)
	switch {
	case ctx.Err() != nil:
		return reading, false, false, claudeStoreQuotaDeferred
	case selected == "":
		return reading, false, false, claudeStoreQuotaLoginUnavailable
	case selected != owner:
		return reading, false, false, claudeStoreQuotaOwnerMismatch
	}
	proof := app.beginClaudeSelectedLoginAs(ctx, configured, capture, selected)
	switch {
	case proof == nil && ctx.Err() != nil:
		return reading, false, false, claudeStoreQuotaDeferred
	case proof == nil:
		// The selected login's Keychain revision was unreadable or unsettled.
		return reading, false, false, claudeStoreQuotaKeychainUnverified
	}
	work, err := os.MkdirTemp("", "kae-claude-store-quota-")
	if err != nil {
		return reading, false, false, claudeStoreQuotaNotStarted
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
	if !result.Started {
		return reading, false, false, claudeStoreStartFailure(ctx, err)
	}
	if ctx.Err() != nil ||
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
