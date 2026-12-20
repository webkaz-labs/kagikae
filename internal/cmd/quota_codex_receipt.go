package cmd

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io/fs"
	"os"
	"slices"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

const (
	managedCodexReceiptBytes      = 64 << 10
	managedCodexReceiptMaxWindows = 2
	managedCodexReceiptLifetime   = 7 * 24 * time.Hour
)

type managedCodexUsageFile struct {
	SchemaVersion int                            `json:"schema_version"`
	Accounts      map[string]managedCodexReceipt `json:"accounts"`
}

// A resident quota receipt has no local-file owner mapping or forecast markers.
type managedCodexReceipt struct {
	CapturedAt time.Time           `json:"captured_at"`
	ReceivedAt time.Time           `json:"received_at,omitzero"`
	Windows    []usagelimit.Window `json:"windows,omitempty"`
	// StopKind and CreditsAvailable come from the response that supplied
	// Windows and are replaced with them.
	StopKind         constants.QuotaStopKind `json:"stop_kind,omitempty"`
	CreditsAvailable bool                    `json:"credits_available,omitempty"`
	OrdinaryUsage    *codexUsagePermission   `json:"ordinary_usage,omitempty"`
}

// codexRateLimitState is what the App Server response that supplied a
// reading's windows stated beside them. The zero value states nothing.
type codexRateLimitState struct {
	receivedAt time.Time
	// stop is time_based, credits_depleted or empty.
	stop             constants.QuotaStopKind
	creditsAvailable bool
}

// newCodexRateLimitState keeps what a verified response stated beside its
// windows.
func newCodexRateLimitState(receivedAt time.Time, quota codex.OfficialQuota) codexRateLimitState {
	state := codexRateLimitState{receivedAt: receivedAt, creditsAvailable: quota.CreditsAvailable}
	switch quota.Stop {
	case codex.RateLimitStopTime:
		state.stop = constants.QuotaStopTimeBased
	case codex.RateLimitStopCredits:
		state.stop = constants.QuotaStopCreditsDepleted
	}
	return state
}

// rateLimit reads the stored statement of the windows' response. A stop kind
// it does not know states nothing.
func (r managedCodexReceipt) rateLimit() codexRateLimitState {
	state := codexRateLimitState{receivedAt: r.ReceivedAt, creditsAvailable: r.CreditsAvailable}
	if r.StopKind == constants.QuotaStopTimeBased || r.StopKind == constants.QuotaStopCreditsDepleted {
		state.stop = r.StopKind
	}
	return state
}

func (s codexRateLimitState) credits() constants.QuotaCredits {
	switch {
	case s.stop == constants.QuotaStopCreditsDepleted:
		return constants.QuotaCreditsDepleted
	case s.creditsAvailable:
		return constants.QuotaCreditsNotDepleted
	}
	return constants.QuotaCreditsUnknown
}

// stopKindFor is a row's stop_kind: empty unless the row is exhausted or its
// ordinary usage was denied at deniedAt. A denied row reads the windows'
// response only when that response also stated the denial.
func (s codexRateLimitState) stopKindFor(exhausted bool, deniedAt time.Time) constants.QuotaStopKind {
	switch {
	case !deniedAt.IsZero() && (s.receivedAt.IsZero() || !s.receivedAt.Equal(deniedAt)):
		return constants.QuotaStopUnknown
	case deniedAt.IsZero() && !exhausted:
		return ""
	case s.stop != "":
		return s.stop
	}
	return constants.QuotaStopUnknown
}

type codexUsagePermission struct {
	ObservedAt time.Time `json:"observed_at"`
	Allowed    *bool     `json:"allowed"`
}

func newManagedCodexReceipt(capturedAt, receivedAt time.Time, quota codex.OfficialQuota) managedCodexReceipt {
	r := managedCodexReceipt{CapturedAt: capturedAt}
	if len(usagelimit.Fresh(quota.Windows, receivedAt)) != 0 {
		state := newCodexRateLimitState(receivedAt, quota)
		r.ReceivedAt, r.Windows, r.StopKind, r.CreditsAvailable = receivedAt, quota.Windows, state.stop, state.creditsAvailable
	}
	if quota.OrdinaryUsage != codex.OrdinaryUsageUnknown {
		allowed := quota.OrdinaryUsage == codex.OrdinaryUsageAllowed
		r.OrdinaryUsage = &codexUsagePermission{ObservedAt: receivedAt, Allowed: &allowed}
	}
	return r
}

func (p *codexUsagePermission) valid(capturedAt time.Time) bool {
	return p != nil && p.Allowed != nil && !capturedAt.IsZero() && !p.ObservedAt.Before(capturedAt)
}

func (r managedCodexReceipt) ordinaryUsageDeniedAt(capturedAt, now time.Time) time.Time {
	p := r.OrdinaryUsage
	if r.CapturedAt.Equal(capturedAt) && p.valid(capturedAt) && !p.ObservedAt.After(now) && !*p.Allowed {
		return p.ObservedAt
	}
	return time.Time{}
}

// merge keeps the separate observation times of window readings and the
// account's explicit permission. A later response can update either one.
func (r managedCodexReceipt) merge(incoming managedCodexReceipt, now time.Time) managedCodexReceipt {
	if !r.CapturedAt.Equal(incoming.CapturedAt) {
		r = managedCodexReceipt{CapturedAt: incoming.CapturedAt}
	}
	if incoming.ReceivedAt.After(r.ReceivedAt) && incoming.valid(r.CapturedAt, now) {
		r.Windows, r.ReceivedAt = incoming.Windows, incoming.ReceivedAt
		r.StopKind, r.CreditsAvailable = incoming.StopKind, incoming.CreditsAvailable
	}
	p := incoming.OrdinaryUsage
	if p.valid(r.CapturedAt) && !p.ObservedAt.After(now) &&
		(!r.OrdinaryUsage.valid(r.CapturedAt) || p.ObservedAt.After(r.OrdinaryUsage.ObservedAt)) {
		r.OrdinaryUsage = p
	}
	return r
}

func (r managedCodexReceipt) valid(capturedAt, now time.Time) bool {
	if capturedAt.IsZero() || !r.CapturedAt.Equal(capturedAt) || r.ReceivedAt.Before(capturedAt) ||
		r.ReceivedAt.After(now) || r.expired(now) || len(r.Windows) == 0 || len(r.Windows) > managedCodexReceiptMaxWindows {
		return false
	}
	return validReceiptWindows(r.Windows)
}

func (r managedCodexReceipt) expired(now time.Time) bool {
	return now.Sub(r.ReceivedAt) >= managedCodexReceiptLifetime
}

// validReceiptWindows accepts windows of distinct known lengths under their
// contract IDs.
func validReceiptWindows(windows []usagelimit.Window) bool {
	for i, w := range windows {
		if w.Minutes <= 0 || w.Minutes > int((1<<63-1)/time.Minute) || w.ID != usagelimit.IDForMinutes(w.Minutes) ||
			!usagelimit.ValidPercent(w.UsedPercent) ||
			slices.ContainsFunc(windows[:i], func(other usagelimit.Window) bool { return other.ID == w.ID }) {
			return false
		}
	}
	return true
}

func (r managedCodexReceipt) liveView(now time.Time) usageView {
	view := usageView{
		Source: constants.UsageSourceAppServer, Delivery: constants.UsageDeliveryRemoteResponse,
		ObservedAt: r.ReceivedAt, ResponseAt: r.ReceivedAt, Windows: usagelimit.Fresh(r.Windows, now),
		codexRateLimit: r.rateLimit(),
	}
	view.retainElapsedCodexWindows(constants.ToolCodex, r.Windows, now)
	return view
}

func (app *App) loadDisplayUsageCache(ctx context.Context) (usageCache, bool) {
	cache, ok := loadUsageCache(app.Paths.UsageCacheFile())
	cache.managedCodex, _ = app.loadManagedCodexReceipts(ctx)
	return cache, ok
}

func (app *App) loadManagedCodexReceipts(ctx context.Context) (map[string]managedCodexReceipt, bool) {
	path := app.Paths.ManagedCodexUsageFile()
	raw, err := readCodexPrivateRecord(ctx, path, managedCodexReceiptBytes)
	// An atomic writer can replace the record while the checked reader has it open.
	if (errors.Is(err, fs.ErrInvalid) || errors.Is(err, quotaSourceBindingChanged)) && ctx.Err() == nil {
		raw, err = readCodexPrivateRecord(ctx, path, managedCodexReceiptBytes)
	}
	if err != nil {
		return nil, errors.Is(err, fs.ErrNotExist)
	}
	var disk managedCodexUsageFile
	if json.Unmarshal([]byte(raw), &disk) != nil || disk.SchemaVersion != constants.SchemaVersion || disk.Accounts == nil {
		return nil, false
	}
	return disk.Accounts, true
}

// The caller holds the Codex acquisition lease across the exchange and write.
func (app *App) rememberManagedCodexReceipts(ctx context.Context, receipts map[string]managedCodexReceipt, now time.Time) {
	if err := os.MkdirAll(app.Paths.StateDir, 0o700); err != nil {
		return
	}
	prior, ok := app.loadManagedCodexReceipts(ctx)
	if !ok {
		return
	}
	if prior == nil {
		prior = make(map[string]managedCodexReceipt)
	}
	for label, old := range prior {
		if !config.ValidFileName(label) {
			delete(prior, label)
			continue
		}
		// Preserve newer stored evidence through a temporary clock rollback.
		windowAt := now
		if old.ReceivedAt.After(now) {
			windowAt = old.ReceivedAt
		}
		if !old.valid(old.CapturedAt, windowAt) || len(usagelimit.Fresh(old.Windows, windowAt)) == 0 {
			old.ReceivedAt, old.Windows, old.StopKind, old.CreditsAvailable = time.Time{}, nil, "", false
		}
		if !old.OrdinaryUsage.valid(old.CapturedAt) {
			old.OrdinaryUsage = nil
		}
		if old.ReceivedAt.IsZero() && old.OrdinaryUsage != nil && now.Sub(old.OrdinaryUsage.ObservedAt) >= managedCodexReceiptLifetime {
			capture, found, err := account.Load(app.Paths.AccountDir(constants.ToolCodex, label))
			if err == nil && (!found || !capture.CapturedAt.Equal(old.CapturedAt)) {
				old.OrdinaryUsage = nil
			}
		}
		if old.ReceivedAt.IsZero() && old.OrdinaryUsage == nil {
			delete(prior, label)
		} else {
			prior[label] = old
		}
	}
	var accepted bool
	for label, receipt := range receipts {
		if receipt.valid(receipt.CapturedAt, now) || receipt.OrdinaryUsage.valid(receipt.CapturedAt) && !receipt.OrdinaryUsage.ObservedAt.After(now) {
			prior[label] = prior[label].merge(receipt, now)
			accepted = true
		}
	}
	if !accepted {
		return
	}
	data, err := json.Marshal(managedCodexUsageFile{SchemaVersion: constants.SchemaVersion, Accounts: prior})
	if err == nil && len(data) <= managedCodexReceiptBytes && ctx.Err() == nil {
		_ = patch.WriteFileAtomic(app.Paths.ManagedCodexUsageFile(), data, 0o600)
	}
}

func (display *localUsageProjection) projectManagedCodexReceipts(views map[toolAccount]usageView, captured []account.Account, now time.Time, fallback map[toolAccount]managedCodexReceipt) {
	for _, acc := range captured {
		receipt, found := display.cache.managedCodex[acc.Name]
		if acc.Tool != constants.ToolCodex || !found || !receipt.valid(acc.CapturedAt, now) {
			continue
		}
		windows := usagelimit.Fresh(receipt.Windows, now)
		if len(windows) == 0 {
			continue
		}
		key := toolAccount{acc.Tool, acc.Name}
		current := views[key]
		entry, _ := display.cache.byAccount(key.tool, key.account)
		at := quotaReadingTime(current)
		if current.untimedCodexRollout() {
			at = time.Time{}
		} else if current.empty() {
			if local, ok := display.newest[key]; ok {
				if usableRolloutRecordedAt(local.RecordedAt, local.ModTime, now) {
					at = local.RecordedAt
				}
			} else if len(usagelimit.Fresh(entry.Windows, now)) > 0 {
				at = entry.codexRolloutRecordedAt(now)
			}
		}
		if !receipt.ReceivedAt.After(at) {
			continue
		}
		if entry.Origin == constants.UsageOriginRemote {
			cacheAt := entry.ObservedAt
			if entry.ResponseAt.After(cacheAt) && !entry.ResponseAt.After(now) {
				cacheAt = entry.ResponseAt
			}
			if !cacheAt.After(now) && !cacheAt.Before(receipt.ReceivedAt) &&
				len(usagelimit.Fresh(entry.Windows, now)) > 0 {
				continue
			}
		}
		if fallback != nil {
			// A provider watch uses the same source checks without treating a
			// stored receipt as evidence for acquisition or forecasting.
			fallback[key] = receipt
			continue
		}
		view := receipt.replay(windows, now)
		prior := listingCodexFallback(current, entry, now)
		view.appServerFallback = &prior
		views[key] = view
	}
}

func (u *usageJSON) codexQuotaEvidenceAt() time.Time {
	if u == nil || u.recordedAt.IsZero() && (u.Source == constants.UsageSourceLocal || u.cacheOrigin == constants.UsageOriginLocal) {
		return time.Time{}
	}
	return u.readingAt()
}

// Apply display fallback only after collection, ownership and forecast decisions.
func (report *quotaSnapshot) projectManagedCodexFallback() {
	if len(report.managedFallback) == 0 {
		return
	}
	for i := range report.Accounts {
		row := &report.Accounts[i]
		receipt, found := report.managedFallback[toolAccount{string(row.Tool), row.Account}]
		if !found || row.State == constants.QuotaWatchClockReversed || accountGeneration(receipt.CapturedAt) != row.generation ||
			!receipt.valid(receipt.CapturedAt, report.ObservedAt) {
			continue
		}
		if !receipt.ReceivedAt.After(row.Usage.codexQuotaEvidenceAt()) {
			continue
		}
		if windows := usagelimit.Fresh(receipt.Windows, report.ObservedAt); len(windows) > 0 {
			row.Usage = receipt.replay(windows, report.ObservedAt).report()
			row.Forecasts, row.SampledSnapshotAt = []usagelimit.Forecast{}, ""
			if row.LiveFileStatus == constants.QuotaLiveFileSampled {
				row.LiveFileStatus = ""
			}
			if row.LiveFileStatus == "" && (row.State == constants.QuotaWatchUnavailable || row.State == constants.QuotaSampled) {
				row.State = constants.QuotaCacheReplay
				row.keepReasonWithState()
			}
		}
	}
}

func (r managedCodexReceipt) replay(windows []usagelimit.Window, now time.Time) usageView {
	view := usageView{
		Source: constants.UsageSourceCache, Delivery: constants.UsageDeliveryCacheReplay,
		ObservedAt: r.ReceivedAt, Windows: windows, managedCodexReplay: true, cacheOrigin: constants.UsageOriginRemote,
		codexRateLimit: r.rateLimit(),
	}
	view.retainElapsedCodexWindows(constants.ToolCodex, r.Windows, now)
	view.hasElapsedCodexWindow = slices.ContainsFunc(r.Windows, func(w usagelimit.Window) bool {
		return w.ResetsAt.After(r.ReceivedAt) && !w.ResetsAt.After(now)
	})
	return view
}
