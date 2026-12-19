package overview

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"regexp"
	"slices"
	"time"

	"github.com/webkaz-labs/kagikae/desktop/internal/runner"
)

type Source func(context.Context) ([]Account, error)

var (
	errRead  = errors.New("account overview could not be read")
	safeName = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,128}$`)
	tools    = map[string]bool{"claude": true, "codex": true, "agy": true, "opencode": true, "cursor": true, "copilot": true}
	// hiddenTools are tools kae still reports that the app never shows. They
	// stay valid on the wire so a report naming one still decodes.
	hiddenTools = map[string]bool{"cursor": true}
)

// shownTools returns the tools of an account map the app shows, sorted. It is
// display-only: wire decoding and the data keep every tool kae reports.
func shownTools(accounts map[string]string) []string {
	var out []string
	for tool := range accounts {
		if !hiddenTools[tool] {
			out = append(out, tool)
		}
	}
	slices.Sort(out)
	return out
}

func Live(binary string, run runner.Run) (Source, error) {
	if !filepath.IsAbs(binary) || filepath.Clean(binary) != binary {
		return nil, errors.New("kae binary must be an absolute clean path")
	}
	return func(ctx context.Context) ([]Account, error) {
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		raw, err := run(ctx, binary, "ls", "account", "--json")
		if err != nil {
			return nil, errRead
		}
		return decode(raw)
	}, nil
}

func decode(raw []byte) ([]Account, error) {
	result, err := decodeAccountInventory(raw)
	return result.accounts, err
}

func decodeAccountInventory(raw []byte) (accountResult, error) {
	var report struct {
		Schema    int                `json:"schema_version"`
		Accounts  []Account          `json:"accounts"`
		Isolated  json.RawMessage    `json:"global_isolated"`
		Selection *[]globalSelection `json:"global_selection"`
		Shared    json.RawMessage    `json:"shared_claude_usage"`
		Plaintext *[]string          `json:"claude_plaintext_fallback"`
		Mismatch  json.RawMessage    `json:"claude_login_mismatch"`
	}
	if len(raw) > 1<<20 || json.Unmarshal(raw, &report) != nil || report.Schema != 1 || report.Accounts == nil {
		return accountResult{}, errRead
	}
	var selections []isolatedSelection
	var isolated map[string]string
	if len(report.Isolated) > 0 && json.Unmarshal(report.Isolated, &selections) == nil && selections != nil {
		isolated = indexIsolatedSelections(selections)
	}
	seen := map[string]bool{}
	now := time.Now()
	for i := range report.Accounts {
		a := &report.Accounts[i]
		a.QuotaHistory = a.QuotaHistory.through(now)
		if a.QuotaGeneration.After(now) {
			a.QuotaGeneration = quotaRecordTime{}
		}
		if !tools[a.Tool] || !safeName.MatchString(a.Name) || seen[a.key()] {
			return accountResult{}, errRead
		}
		seen[a.key()] = true
		if isolated != nil || a.Tool == "claude" || a.Tool == "codex" {
			a.setGlobalSelection(isolated)
		}
		if a.Credential != "" && a.Credential != "ok" && a.Credential != "expiring" && a.Credential != "stale" {
			return accountResult{}, errRead
		}
		if !validReloginWarningStore(a.Tool, a.ReloginWarningStore) {
			return accountResult{}, errRead
		}
		if a.Tool != "claude" || a.SharedConfigLoginAt.After(now) {
			a.ReloginWarningStore = storeWithoutDiscardedLogin(a.ReloginWarningStore, a.SharedConfigLoginAt)
			a.SharedConfigLoginAt = time.Time{}
		}
		if a.ReloginWarningStore == reloginWarningManagedLogin && a.SharedConfigLoginAt.IsZero() {
			a.ReloginWarningStore = ""
		}
		a.SharedLoginObservation = a.SharedLoginObservation.checked(a.Tool, a.SharedConfigLoginAt, now)
		if a.Usage != nil {
			u := a.Usage
			if u.Windows == nil || !u.validStatuslineEvidence(a.Tool, now) {
				return accountResult{}, errRead
			}
			if u.Source == "app_server" {
				if a.Tool != "codex" || len(u.Windows) == 0 || !u.Observation.hasResponseBy(now) ||
					(!u.ObservedAt.Equal(u.Observation.At) && !u.ObservedAt.Equal(u.Observation.At.Truncate(time.Second))) {
					return accountResult{}, errRead
				}
				a.QuotaObservedAt = u.Observation.At
			} else if u.Source != "local" && u.Source != "cache" {
				return accountResult{}, errRead
			}
			for _, w := range u.Windows {
				if !validQuotaWindow(w) {
					return accountResult{}, errRead
				}
			}
			u.validateRecordTime(a.Tool, now)
		}
		a.QuotaPreviousPeriods = a.QuotaPreviousPeriods.checked(a.Tool, a.QuotaGeneration.Time, a.Usage, now)
	}
	if report.Selection != nil {
		index, ok := indexGlobalSelections(*report.Selection, accountKeys(report.Accounts, func(a Account) [2]string { return [2]string{a.Tool, a.Name} }))
		if !ok {
			return accountResult{}, errRead
		}
		for i := range report.Accounts {
			report.Accounts[i].setCLISelection(index)
		}
	}
	report.Accounts = slices.DeleteFunc(report.Accounts, func(a Account) bool { return hiddenTools[a.Tool] })
	result := accountResult{accounts: report.Accounts, isolatedSelections: isolated}
	result.claudePlaintext = claudePlaintextPaths(report.Plaintext)
	result.claudeLoginMismatch = decodeClaudeLoginMismatch(report.Mismatch)
	if len(report.Shared) != 0 {
		var reading Reading
		var fields quotaPercentages
		if strictJSON(report.Shared, &reading) && json.Unmarshal(report.Shared, &fields) == nil &&
			validSharedClaudeQuota(&reading, &fields) && !reading.ObservedAt.After(now) {
			result.sharedClaudeUsage = &reading
		}
	}
	return result, nil
}
