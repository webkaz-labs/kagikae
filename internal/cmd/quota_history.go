package cmd

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/webkaz-labs/kagikae/internal/config"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/patch"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

type quotaHistorySample struct {
	Tool              constants.QuotaTool                `json:"tool"`
	Account           string                             `json:"account"`
	AccountGeneration string                             `json:"account_generation,omitempty"`
	ClaudeSource      constants.QuotaHistoryClaudeSource `json:"claude_source,omitempty"`
	CodexSource       constants.QuotaHistoryCodexSource  `json:"codex_source,omitempty"`
	// ContinuedFrom is set on a Claude saved-login sample whose forecast chain
	// begins in an earlier capture of the registration's lineage: carried by a
	// running watch, or restored through an earlier sample's ContinuedFrom. It
	// is the oldest observation of that chain, at or after which a restarted
	// chain may use earlier captures' samples.
	ContinuedFrom time.Time `json:"continued_from,omitzero"`
	usagelimit.Sample
}
type quotaHistory struct {
	SchemaVersion int                                   `json:"schema_version"`
	Samples       reportschema.List[quotaHistorySample] `json:"samples"`
}

const (
	quotaHistoryByteLimit          = 16 << 20
	quotaHistoryRetention          = 7 * 24 * time.Hour
	quotaWeeklyComparisonRetention = 2 * quotaHistoryRetention
)

const quotaHistoryTooLarge = "quota history exceeds the size limit"

var errQuotaHistoryTooLarge = l10n.Errorf(quotaHistoryTooLarge)

func (app *App) quotaHistoryFile() string {
	return filepath.Join(app.Paths.StateDir, "quota", "history.json")
}

func readQuotaHistory(path string, now time.Time) (quotaHistory, error) {
	h, err := loadQuotaHistory(path)
	if err == nil {
		h.prune(now, false)
	}
	return h, err
}

func loadQuotaHistory(path string) (quotaHistory, error) {
	h := quotaHistory{SchemaVersion: constants.SchemaVersion, Samples: []quotaHistorySample{}}
	dir, dirErr := os.Lstat(filepath.Dir(path))
	if dirErr == nil && (!dir.IsDir() || dir.Mode()&os.ModeSymlink != 0) {
		return h, l10n.Errorf("cannot read quota history")
	}
	if dirErr != nil && !os.IsNotExist(dirErr) {
		return h, l10n.Errorf("cannot read quota history")
	}
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return h, nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return h, l10n.Errorf("cannot read quota history")
	}
	if info.Size() > quotaHistoryByteLimit {
		return h, l10n.Errorf(quotaHistoryTooLarge)
	}
	f, err := os.Open(path)
	if err != nil {
		return h, l10n.Errorf("cannot read quota history")
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, quotaHistoryByteLimit+1))
	if len(data) > quotaHistoryByteLimit {
		return h, l10n.Errorf(quotaHistoryTooLarge)
	}
	if err != nil || json.Unmarshal(data, &h) != nil || h.SchemaVersion != constants.SchemaVersion {
		return quotaHistory{}, l10n.Errorf("cannot read quota history")
	}
	for _, sample := range h.Samples {
		if !validQuotaHistorySample(sample) {
			return quotaHistory{}, l10n.Errorf("cannot read quota history")
		}
	}
	return h, nil
}

func (h *quotaHistory) prune(now time.Time, keepPreviousWeek bool) {
	cutoff := now.Add(-quotaHistoryRetention)
	comparisonCutoff := now.Add(-quotaWeeklyComparisonRetention)
	kept := make([]quotaHistorySample, 0, len(h.Samples))
	for _, sample := range h.Samples {
		if sample.At.After(now) {
			continue
		}
		if sample.At.Before(cutoff) {
			w := sample.Window
			if !keepPreviousWeek || w.ID != constants.UsageWindowSevenDay || sample.AccountGeneration == "" ||
				sample.At.Before(comparisonCutoff) || !w.ResetsAt.After(cutoff) || !w.ResetsAt.Before(now) ||
				sample.At.Before(w.ResetsAt.Add(-quotaHistoryRetention)) {
				continue
			}
		}
		kept = append(kept, sample)
	}
	h.Samples = kept
}

func (h *quotaHistory) revokeSeed(key toolAccount, generation string) bool {
	if generation == "" {
		return false
	}
	changed := false
	for i := range h.Samples {
		sample := &h.Samples[i]
		if string(sample.Tool) == key.tool && sample.Account == key.account && sample.AccountGeneration == generation && sample.canSeed() {
			sample.AccountGeneration, sample.ContinuedFrom = "", time.Time{}
			changed = true
		}
	}
	return changed
}

func writeQuotaHistory(path string, h *quotaHistory, now time.Time) error {
	// Later revocations must consult the same retained records we write here.
	h.prune(now, true)
	err := commitQuotaHistory(path, *h)
	if err != errQuotaHistoryTooLarge {
		return err
	}
	before := len(h.Samples)
	h.prune(now, false)
	if len(h.Samples) == before {
		return err
	}
	return commitQuotaHistory(path, *h)
}

func commitQuotaHistory(path string, h quotaHistory) error {
	if h.SchemaVersion != constants.SchemaVersion {
		return l10n.Errorf("cannot write quota history")
	}
	for _, sample := range h.Samples {
		if !validQuotaHistorySample(sample) {
			return l10n.Errorf("cannot write quota history")
		}
	}
	data, err := json.Marshal(h)
	if err != nil {
		return l10n.Errorf("cannot write quota history")
	}
	if len(data) > quotaHistoryByteLimit {
		return errQuotaHistoryTooLarge
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return l10n.Errorf("cannot write quota history")
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return l10n.Errorf("cannot write quota history")
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return l10n.Errorf("cannot write quota history")
	}
	if patch.WriteFileAtomic(path, data, 0o600) != nil {
		return l10n.Errorf("cannot write quota history")
	}
	return nil
}

// canSeed reports a saved-login GET sample that can seed the GET series.
func (s quotaHistorySample) canSeed() bool {
	return s.AccountGeneration != "" &&
		(s.Tool == constants.ToolCodex && s.CodexSource == "" || s.ClaudeSource == constants.QuotaHistoryClaudeSaved)
}

// canSeedCodexAppServer reports a verified App Server sample. It seeds only
// the App Server series, so neither source bridges the other's gaps.
func (s quotaHistorySample) canSeedCodexAppServer() bool {
	return s.AccountGeneration != "" && s.Tool == constants.ToolCodex && s.CodexSource == constants.QuotaHistoryCodexAppServer
}

func validQuotaHistorySample(s quotaHistorySample) bool {
	if (s.Tool != constants.ToolClaude && s.Tool != constants.ToolCodex) || !config.ValidFileName(s.Account) || s.At.IsZero() || s.At.Year() < 1 || s.At.Year() > 9999 {
		return false
	}
	if s.ClaudeSource != "" && (s.Tool != constants.ToolClaude ||
		s.ClaudeSource != constants.QuotaHistoryClaudeSaved && s.ClaudeSource != constants.QuotaHistoryClaudeManaged) {
		return false
	}
	if s.CodexSource != "" && (s.Tool != constants.ToolCodex || s.CodexSource != constants.QuotaHistoryCodexAppServer) {
		return false
	}
	if s.AccountGeneration != "" {
		generation, err := time.Parse(time.RFC3339Nano, s.AccountGeneration)
		if err != nil || generation.IsZero() || generation.Year() < 1 || generation.Year() > 9999 {
			return false
		}
		if !s.ContinuedFrom.IsZero() && (s.ClaudeSource != constants.QuotaHistoryClaudeSaved || s.ContinuedFrom.Year() < 1 || !s.ContinuedFrom.Before(generation)) {
			return false
		}
	} else if !s.ContinuedFrom.IsZero() {
		return false
	}
	w := s.Window
	if !usagelimit.ValidPercent(w.UsedPercent) {
		return false
	}
	minutes := int(w.Length() / time.Minute)
	if w.Minutes < 0 || minutes <= 0 || usagelimit.IDForMinutes(minutes) != w.ID {
		return false
	}
	return w.ResetsAt.IsZero() || (w.ResetsAt.Year() >= 1 && w.ResetsAt.Year() <= 9999 && w.ResetsAt.After(s.At))
}
