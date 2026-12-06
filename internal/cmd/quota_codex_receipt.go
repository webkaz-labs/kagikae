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

const managedCodexReceiptBytes = 64 << 10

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

func (r managedCodexReceipt) current(capturedAt, now time.Time) bool {
	if capturedAt.IsZero() || !r.CapturedAt.Equal(capturedAt) || r.ReceivedAt.Before(capturedAt) ||
		r.ReceivedAt.After(now) || usageOld(r.ReceivedAt, now) || len(r.Windows) == 0 || len(r.Windows) > 2 {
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
	raw, err := readCodexPrivateRecord(ctx, app.Paths.ManagedCodexUsageFile(), managedCodexReceiptBytes)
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
		if !config.ValidFileName(label) || !old.current(old.CapturedAt, now) {
			delete(prior, label)
		}
	}
	for label, receipt := range receipts {
		if receipt.ReceivedAt.After(prior[label].ReceivedAt) && receipt.current(receipt.CapturedAt, now) {
			prior[label] = receipt
		}
	}
	data, err := json.Marshal(managedCodexUsageFile{SchemaVersion: constants.SchemaVersion, Accounts: prior})
	if err == nil && len(data) <= managedCodexReceiptBytes && ctx.Err() == nil {
		_ = patch.WriteFileAtomic(app.Paths.ManagedCodexUsageFile(), data, 0o600)
	}
}

func (display *localUsageProjection) projectManagedCodexReceipts(views map[toolAccount]usageView, captured []account.Account, beforeLocal *usageCache, now time.Time) {
	for _, acc := range captured {
		receipt, found := display.cache.managedCodex[acc.Name]
		if acc.Tool != constants.ToolCodex || !found || !receipt.current(acc.CapturedAt, now) {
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
		if entry, ok := beforeLocal.byAccount(key.tool, key.account); ok {
			cacheAt := entry.ObservedAt
			if entry.Origin == constants.UsageOriginRemote && entry.ResponseAt.After(cacheAt) && !entry.ResponseAt.After(now) {
				cacheAt = entry.ResponseAt
			}
			if !cacheAt.After(now) && !cacheAt.Before(receipt.ReceivedAt) && (entry.Origin == constants.UsageOriginRemote || current.empty()) {
				if windows := usagelimit.Fresh(entry.Windows, now); len(windows) > 0 {
					views[key] = cachedUsageView(entry, windows, now)
					display.cache.upsert(entry)
					continue
				}
			}
		}
		if windows := usagelimit.Fresh(receipt.Windows, now); len(windows) > 0 {
			views[key] = usageView{
				Source: constants.UsageSourceCache, Delivery: constants.UsageDeliveryCacheReplay,
				ObservedAt: receipt.ReceivedAt, Windows: windows, managedCodexReplay: true,
			}
		}
	}
}
