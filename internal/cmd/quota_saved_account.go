package cmd

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io/fs"
	"math"
	"path/filepath"
	"strings"
	"time"

	"github.com/webkaz-labs/kagikae/internal/account"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

type quotaSavedAccountReport struct {
	SchemaVersion int                                   `json:"schema_version"`
	Tool          constants.QuotaTool                   `json:"tool"`
	Account       string                                `json:"account"`
	Status        constants.QuotaSavedStatus            `json:"status"`
	EvaluatedAt   time.Time                             `json:"evaluated_at"`
	ObservedAt    time.Time                             `json:"observed_at,omitzero"`
	ReceivedAt    time.Time                             `json:"received_at,omitzero"`
	Windows       reportschema.List[quotaAccountWindow] `json:"windows"`
	Credits       constants.QuotaCredits                `json:"credits"`
	StopKind      constants.QuotaStopKind               `json:"stop_kind,omitempty"`
}

func runQuotaSavedAccount(ctx context.Context, app *App, opts commonOpts, target string) int {
	tool, name, _ := strings.Cut(target, "/")
	report, err := app.savedAccountQuota(ctx, tool, name)
	if err != nil {
		return finish(opts, err)
	}
	return encodeJSON(report)
}

func (app *App) savedAccountQuota(ctx context.Context, tool, name string) (quotaSavedAccountReport, error) {
	report := quotaSavedAccountReport{
		SchemaVersion: constants.SchemaVersion, Tool: constants.Must[constants.QuotaTool](tool), Account: name,
		Status: constants.QuotaSavedUnavailable, Credits: constants.QuotaCreditsUnknown,
	}
	dir := app.Paths.AccountDir(tool, name)
	capture, found, err := account.Load(dir)
	if err != nil {
		return report, l10n.Errorf("cannot read quota accounts")
	}
	if !found || capture.Name != name {
		return report, errf(constants.ExitNotFound, "account %s/%s is not captured", tool, name)
	}
	// The aggregate usage cache writer has no per-file size limit. The
	// reader still stops at the size of the file it verified at open time.
	cached, err := readSavedQuota(ctx, app.Paths.UsageCacheFile(), math.MaxInt64-1, func(data []byte) (usageEntry, error) {
		return decodeSavedUsage(data, tool, name)
	})
	if err != nil {
		return report, l10n.Errorf("cannot read saved quota")
	}
	var managed managedCodexReceipt
	if tool == constants.ToolCodex {
		managed, err = readSavedQuota(ctx, app.Paths.ManagedCodexUsageFile(), managedCodexReceiptBytes, func(data []byte) (managedCodexReceipt, error) {
			return decodeSavedCodexReceipt(data, name)
		})
		if err != nil {
			return report, l10n.Errorf("cannot read saved quota")
		}
	}
	report.EvaluatedAt = app.Now().UTC()
	current, found, err := account.Load(dir)
	if err != nil {
		return report, l10n.Errorf("cannot read quota accounts")
	}
	if !found || current.Name != name || !current.CapturedAt.Equal(capture.CapturedAt) {
		report.Status = constants.QuotaSavedUnknown
		return report, nil
	}
	report.applySavedQuota(capture.CapturedAt, cached, managed)
	return report, ctx.Err()
}

func (report *quotaSavedAccountReport) applySavedQuota(capturedAt time.Time, cached usageEntry, managed managedCodexReceipt) {
	now := report.EvaluatedAt
	if !managed.ReceivedAt.IsZero() && managed.expired(now) {
		managed = managedCodexReceipt{}
	}
	codexWatchReceipt := cached.Tool == constants.ToolCodex && cached.Origin == constants.UsageOriginRemote &&
		!cached.ObservedAt.IsZero() && !cached.ResponseAt.IsZero() && !cached.SnapshotAt.IsZero() &&
		cached.providerReceiptTimesOrdered(now)
	cachedConfirmed := cached.CapturedAt.Equal(capturedAt) && (codexWatchReceipt || verifiedClaudeReceipt(cached, now))
	managedConfirmed := managed.valid(capturedAt, now)
	// view is the reading that supplies the windows, read as the tool-wide
	// list reads it.
	var windows []usagelimit.Window
	var view usageView
	if cachedConfirmed {
		if windows = usagelimit.Fresh(cached.Windows, now); len(windows) > 0 {
			view = cachedUsageView(cached, windows, now)
			report.ObservedAt, report.ReceivedAt = cached.ObservedAt.UTC(), cached.ResponseAt.UTC()
		}
	}
	if managedConfirmed && managed.ReceivedAt.After(report.ReceivedAt) {
		if fresh := usagelimit.Fresh(managed.Windows, now); len(fresh) > 0 {
			windows, view = fresh, managed.replay(fresh, now)
			report.ObservedAt, report.ReceivedAt = time.Time{}, managed.ReceivedAt.UTC()
		}
	}
	limit := view.codexRateLimit
	for _, w := range usagelimit.Normalize(windows) {
		report.Windows = append(report.Windows, makeQuotaAccountWindow(w))
	}
	switch {
	case len(windows) > 0 && usageOld(report.ReceivedAt, now):
		report.Status = constants.QuotaSavedStale
	case len(windows) > 0:
		report.Status = constants.QuotaSavedAvailable
		if checkRequiredWindows(string(report.Tool), view.reportsFiveHour(), report.Windows, now).exhausted() {
			report.Status = constants.QuotaSavedExhausted
		}
	case !cachedConfirmed && len(cached.Windows) > 0 || !managedConfirmed && len(managed.Windows) > 0:
		report.Status = constants.QuotaSavedUnknown
	}
	report.Credits = limit.credits()
	report.StopKind = limit.stopKindFor(report.Status == constants.QuotaSavedExhausted, time.Time{})
}

// readSavedQuota decodes one whole saved file. A missing file is an empty value.
func readSavedQuota[T any](ctx context.Context, path string, limit int64, decode func([]byte) (T, error)) (T, error) {
	var none T
	parent, err := filepath.EvalSymlinks(filepath.Dir(path))
	if errors.Is(err, fs.ErrNotExist) {
		return none, nil
	}
	if err != nil {
		return none, err
	}
	path = filepath.Join(parent, filepath.Base(path))
	read := func() ([]byte, error) {
		source := quotaSourceFile{maxBytes: limit}
		return source.read(ctx, path, true)
	}
	data, err := read()
	// A watch can replace the file while the checked reader has it open.
	if errors.Is(err, quotaSourceBindingChanged) {
		data, err = read()
	}
	if errors.Is(err, fs.ErrNotExist) {
		return none, nil
	}
	if err != nil {
		return none, err
	}
	return decode(data)
}

type savedQuotaWindows []usagelimit.Window

func (windows *savedQuotaWindows) UnmarshalJSON(data []byte) error {
	var entries []struct {
		usagelimit.Window
		UsedPercent jsontext.Value `json:"used_percent"`
	}
	if err := json.Unmarshal(data, &entries); err != nil {
		return err
	}
	decoded := make([]usagelimit.Window, 0, len(entries))
	for _, entry := range entries {
		used, ok := usagelimit.ParsePercent(entry.UsedPercent)
		if !ok {
			return fs.ErrInvalid
		}
		entry.Window.UsedPercent = used
		decoded = append(decoded, entry.Window)
	}
	if !validReceiptWindows(decoded) {
		return fs.ErrInvalid
	}
	*windows = decoded
	return nil
}

// The saved files hold several accounts. The decoders below turn only the
// requested account's value into quota data.
func decodeSavedUsage(data []byte, tool, name string) (usageEntry, error) {
	var file struct {
		SchemaVersion int              `json:"schema_version"`
		Entries       []jsontext.Value `json:"entries"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return usageEntry{}, err
	}
	if file.SchemaVersion != constants.SchemaVersion || file.Entries == nil {
		return usageEntry{}, fs.ErrInvalid
	}
	var target usageEntry
	for _, raw := range file.Entries {
		var key struct {
			Tool    string `json:"tool"`
			Account string `json:"account"`
		}
		if err := json.Unmarshal(raw, &key); err != nil {
			return usageEntry{}, err
		}
		if key.Tool != tool || key.Account != name {
			continue
		}
		if target.Account != "" {
			return usageEntry{}, fs.ErrInvalid
		}
		var receipt struct {
			Origin                string            `json:"origin"`
			CapturedAt            time.Time         `json:"captured_at"`
			ObservedAt            time.Time         `json:"observed_at"`
			ResponseAt            time.Time         `json:"response_at"`
			SnapshotAt            time.Time         `json:"snapshot_at"`
			Windows               savedQuotaWindows `json:"windows"`
			ClaudeCaptureVerified bool              `json:"claude_capture_verified"`
			CodexFiveHourElapsed  bool              `json:"codex_five_hour_elapsed"`
		}
		if err := json.Unmarshal(raw, &receipt); err != nil {
			return usageEntry{}, err
		}
		target = usageEntry{
			Tool: tool, Account: name, Origin: receipt.Origin, CapturedAt: receipt.CapturedAt,
			ObservedAt: receipt.ObservedAt, ResponseAt: receipt.ResponseAt, SnapshotAt: receipt.SnapshotAt,
			Windows: receipt.Windows, ClaudeCaptureVerified: receipt.ClaudeCaptureVerified,
			CodexFiveHourElapsed: receipt.CodexFiveHourElapsed,
		}
	}
	return target, nil
}

func decodeSavedCodexReceipt(data []byte, name string) (managedCodexReceipt, error) {
	var file struct {
		SchemaVersion int                       `json:"schema_version"`
		Accounts      map[string]jsontext.Value `json:"accounts"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return managedCodexReceipt{}, err
	}
	if file.SchemaVersion != constants.SchemaVersion || file.Accounts == nil {
		return managedCodexReceipt{}, fs.ErrInvalid
	}
	raw, found := file.Accounts[name]
	if !found {
		return managedCodexReceipt{}, nil
	}
	var receipt struct {
		CapturedAt       time.Time               `json:"captured_at"`
		ReceivedAt       time.Time               `json:"received_at"`
		Windows          savedQuotaWindows       `json:"windows"`
		StopKind         constants.QuotaStopKind `json:"stop_kind"`
		CreditsAvailable bool                    `json:"credits_available"`
	}
	if err := json.Unmarshal(raw, &receipt); err != nil {
		return managedCodexReceipt{}, err
	}
	if len(receipt.Windows) > managedCodexReceiptMaxWindows {
		return managedCodexReceipt{}, fs.ErrInvalid
	}
	return managedCodexReceipt{
		CapturedAt: receipt.CapturedAt, ReceivedAt: receipt.ReceivedAt, Windows: receipt.Windows,
		StopKind: receipt.StopKind, CreditsAvailable: receipt.CreditsAvailable,
	}, nil
}
