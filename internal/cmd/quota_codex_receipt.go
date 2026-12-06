package cmd

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io/fs"
	"os"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

const (
	managedCodexReceiptBytes    = 64 << 10
	managedCodexReceiptLifetime = 7 * 24 * time.Hour
)

type managedCodexUsageFile struct {
	SchemaVersion int                            `json:"schema_version"`
	Accounts      map[string]managedCodexReceipt `json:"accounts"`
}

// A resident quota receipt has no local-file owner mapping or forecast markers.
type managedCodexReceipt struct {
	CapturedAt time.Time           `json:"captured_at"`
	ReceivedAt time.Time           `json:"received_at"`
	Windows    []usagelimit.Window `json:"windows"`
}

func (r managedCodexReceipt) valid(capturedAt, now time.Time) bool {
	if capturedAt.IsZero() || !r.CapturedAt.Equal(capturedAt) || r.ReceivedAt.Before(capturedAt) ||
		r.ReceivedAt.After(now) || now.Sub(r.ReceivedAt) >= managedCodexReceiptLifetime || len(r.Windows) == 0 || len(r.Windows) > 2 {
		return false
	}
	for i, w := range r.Windows {
		if w.Minutes <= 0 || w.Minutes > int((1<<63-1)/time.Minute) || w.ID != usagelimit.IDForMinutes(w.Minutes) ||
			!usagelimit.ValidPercent(w.UsedPercent) || i > 0 && w.Minutes == r.Windows[0].Minutes {
			return false
		}
	}
	return true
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

// The provider-enabled watch owns the quota-history lease throughout this write.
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
		if !config.ValidFileName(label) || !old.valid(old.CapturedAt, now) || len(usagelimit.Fresh(old.Windows, now)) == 0 {
			delete(prior, label)
		}
	}
	for label, receipt := range receipts {
		if receipt.ReceivedAt.After(prior[label].ReceivedAt) && receipt.valid(receipt.CapturedAt, now) {
			prior[label] = receipt
		}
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
		at := quotaReadingTime(current)
		if local, ok := display.newest[key]; ok && current.empty() {
			at = local.ModTime
			if !local.RecordedAt.IsZero() && !local.RecordedAt.After(now) {
				at = local.RecordedAt
			}
		}
		if !receipt.ReceivedAt.After(at) {
			continue
		}
		if entry, ok := display.cache.byAccount(key.tool, key.account); ok {
			cacheAt := entry.ObservedAt
			if entry.Origin == constants.UsageOriginRemote && entry.ResponseAt.After(cacheAt) && !entry.ResponseAt.After(now) {
				cacheAt = entry.ResponseAt
			}
			if !cacheAt.After(now) && !cacheAt.Before(receipt.ReceivedAt) && (entry.Origin == constants.UsageOriginRemote || current.empty()) &&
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
		view.replacedLocalUsage = current.Delivery == constants.UsageDeliveryLocalFile && !current.empty()
		views[key] = view
	}
}

// Apply display fallback only after collection, ownership and forecast decisions.
func (report *quotaSnapshot) projectManagedCodexFallback() {
	if len(report.managedFallback) == 0 {
		return
	}
	for i := range report.Accounts {
		row := &report.Accounts[i]
		receipt, found := report.managedFallback[toolAccount{row.Tool, row.Account}]
		if !found || row.State == constants.ForecastClockReversed || accountGeneration(receipt.CapturedAt) != row.generation ||
			!receipt.valid(receipt.CapturedAt, report.ObservedAt) ||
			row.Usage != nil && !receipt.ReceivedAt.After(row.Usage.readingAt()) {
			continue
		}
		if windows := usagelimit.Fresh(receipt.Windows, report.ObservedAt); len(windows) > 0 {
			row.Usage = receipt.replay(windows, report.ObservedAt).report()
			row.Forecasts, row.SampledSnapshotAt = []usagelimit.Forecast{}, ""
			if row.LiveFileStatus == constants.QuotaLiveFileSampled {
				row.LiveFileStatus = ""
			}
			switch row.State {
			case constants.QuotaUnavailable, constants.QuotaSampled:
				row.State = constants.QuotaCacheReplay
			}
		}
	}
}

func (r managedCodexReceipt) replay(windows []usagelimit.Window, now time.Time) usageView {
	view := usageView{
		Source: constants.UsageSourceCache, Delivery: constants.UsageDeliveryCacheReplay,
		ObservedAt: r.ReceivedAt, Windows: windows, managedCodexReplay: true, cacheOrigin: constants.UsageOriginRemote,
	}
	view.retainElapsedCodexWindows(constants.ToolCodex, r.Windows, now)
	return view
}
