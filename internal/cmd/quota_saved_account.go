package cmd

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"io/fs"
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
		Status: constants.QuotaSavedUnavailable,
	}
	dir := app.Paths.AccountDir(tool, name)
	capture, found, err := account.Load(dir)
	if err != nil {
		return report, l10n.Errorf("cannot read quota accounts")
	}
	if !found || capture.Name != name {
		return report, errf(constants.ExitNotFound, "account %s/%s is not captured", tool, name)
	}
	var cached usageEntry
	var managed managedCodexReceipt
	if err := readScopedQuotaCache(ctx, app.Paths.UsageCacheFile(), 0, "entries", func(d *jsontext.Decoder) error {
		return readScopedUsageEntry(d, tool, name, &cached)
	}); err != nil {
		return report, l10n.Errorf("cannot read saved quota")
	}
	if tool == constants.ToolCodex {
		if err := readScopedQuotaCache(ctx, app.Paths.ManagedCodexUsageFile(), managedCodexReceiptBytes, "accounts", func(d *jsontext.Decoder) error {
			return readScopedCodexReceipt(d, name, &managed)
		}); err != nil {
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
	var windows []usagelimit.Window
	if cached.CapturedAt.Equal(capturedAt) && !capturedAt.IsZero() && cached.Origin == constants.UsageOriginRemote &&
		!cached.ObservedAt.Before(capturedAt) && !cached.ResponseAt.Before(cached.ObservedAt) &&
		!cached.ResponseAt.After(now) && (report.Tool == constants.QuotaTool(constants.ToolCodex) || verifiedClaudeReceipt(cached, now)) {
		report.ObservedAt, report.ReceivedAt = cached.ObservedAt.UTC(), cached.ResponseAt.UTC()
		windows = cached.Windows
	}
	if managed.ReceivedAt.After(report.ReceivedAt) && managed.valid(capturedAt, now) {
		report.ObservedAt, report.ReceivedAt = time.Time{}, managed.ReceivedAt.UTC()
		windows = managed.Windows
	}
	if report.ReceivedAt.IsZero() {
		if len(cached.Windows) > 0 || len(managed.Windows) > 0 {
			report.Status = constants.QuotaSavedUnknown
		}
		return
	}
	for _, w := range usagelimit.Normalize(usagelimit.Fresh(windows, now)) {
		if w.Minutes > 0 && w.ID == usagelimit.IDForMinutes(w.Minutes) {
			report.Windows = append(report.Windows, makeQuotaAccountWindow(w))
		}
	}
	if len(report.Windows) > 0 {
		report.Status = constants.QuotaSavedAvailable
		if usageOld(report.ReceivedAt, now) {
			report.Status = constants.QuotaSavedStale
		}
	}
}

// The on-disk caches share a file across accounts. Only the requested account's
// value gets decoded into quota data.
func readScopedQuotaCache(ctx context.Context, path string, limit int64, collection string, read func(*jsontext.Decoder) error) error {
	parent, err := filepath.EvalSymlinks(filepath.Dir(path))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	source := quotaSourceFile{maxBytes: limit}
	file, err := source.open(ctx, filepath.Join(parent, filepath.Base(path)), true, nil, false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer file.Close()
	d := jsontext.NewDecoder(io.LimitReader(file, source.file.Size+1))
	if err := readQuotaCacheDelimiter(d, '{'); err != nil {
		return err
	}
	var version int
	seenCollection := false
	for d.PeekKind() == '"' {
		key, err := d.ReadToken()
		if err != nil {
			return err
		}
		switch key.String() {
		case "schema_version":
			err = json.UnmarshalDecode(d, &version)
		case collection:
			seenCollection = true
			err = read(d)
		default:
			err = d.SkipValue()
		}
		if err != nil {
			return err
		}
	}
	if err := readQuotaCacheDelimiter(d, '}'); err != nil {
		return err
	}
	if _, err := d.ReadToken(); version != constants.SchemaVersion || !seenCollection || !errors.Is(err, io.EOF) || !source.current(ctx) {
		return fs.ErrInvalid
	}
	return ctx.Err()
}

func readQuotaCacheDelimiter(d *jsontext.Decoder, want jsontext.Kind) error {
	token, err := d.ReadToken()
	if err != nil {
		return err
	}
	if token.Kind() != want {
		return fs.ErrInvalid
	}
	return nil
}

func readScopedUsageEntry(d *jsontext.Decoder, tool, name string, target *usageEntry) error {
	if err := readQuotaCacheDelimiter(d, '['); err != nil {
		return err
	}
	for d.PeekKind() != ']' {
		raw, err := d.ReadValue()
		if err != nil {
			return err
		}
		var key struct {
			Tool    string `json:"tool"`
			Account string `json:"account"`
		}
		if err := json.Unmarshal(raw, &key); err != nil {
			return err
		}
		if key.Tool == tool && key.Account == name {
			if target.Account != "" {
				return fs.ErrInvalid
			}
			var receipt struct {
				Origin                string              `json:"origin"`
				CapturedAt            time.Time           `json:"captured_at"`
				ObservedAt            time.Time           `json:"observed_at"`
				ResponseAt            time.Time           `json:"response_at"`
				SnapshotAt            time.Time           `json:"snapshot_at"`
				Windows               []usagelimit.Window `json:"windows"`
				ClaudeCaptureVerified bool                `json:"claude_capture_verified"`
			}
			if err := json.Unmarshal(raw, &receipt); err != nil {
				return err
			}
			*target = usageEntry{
				Tool: tool, Account: name, Origin: receipt.Origin, CapturedAt: receipt.CapturedAt,
				ObservedAt: receipt.ObservedAt, ResponseAt: receipt.ResponseAt, SnapshotAt: receipt.SnapshotAt,
				Windows: receipt.Windows, ClaudeCaptureVerified: receipt.ClaudeCaptureVerified,
			}
		}
	}
	return readQuotaCacheDelimiter(d, ']')
}

func readScopedCodexReceipt(d *jsontext.Decoder, name string, target *managedCodexReceipt) error {
	if err := readQuotaCacheDelimiter(d, '{'); err != nil {
		return err
	}
	for d.PeekKind() == '"' {
		key, err := d.ReadToken()
		if err != nil {
			return err
		}
		if key.String() == name {
			var receipt struct {
				CapturedAt time.Time           `json:"captured_at"`
				ReceivedAt time.Time           `json:"received_at"`
				Windows    []usagelimit.Window `json:"windows"`
			}
			err = json.UnmarshalDecode(d, &receipt)
			*target = managedCodexReceipt{
				CapturedAt: receipt.CapturedAt, ReceivedAt: receipt.ReceivedAt, Windows: receipt.Windows,
			}
		} else {
			err = d.SkipValue()
		}
		if err != nil {
			return err
		}
	}
	return readQuotaCacheDelimiter(d, '}')
}
