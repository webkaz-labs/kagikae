package overview

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"regexp"
	"time"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
)

type Source func(context.Context) ([]Account, error)

var (
	errRead  = errors.New("account overview could not be read")
	safeName = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,128}$`)
	tools    = map[string]bool{"claude": true, "codex": true, "agy": true, "opencode": true, "cursor": true, "copilot": true}
)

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
	var report struct {
		Schema   int             `json:"schema_version"`
		Accounts []Account       `json:"accounts"`
		Isolated json.RawMessage `json:"global_isolated"`
	}
	if len(raw) > 1<<20 || json.Unmarshal(raw, &report) != nil || report.Schema != 1 || report.Accounts == nil {
		return nil, errRead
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
		if !tools[a.Tool] || !safeName.MatchString(a.Name) || seen[a.key()] {
			return nil, errRead
		}
		seen[a.key()] = true
		if isolated != nil || a.Tool == "claude" || a.Tool == "codex" {
			a.setGlobalSelection(isolated)
		}
		if a.Credential != "" && a.Credential != "ok" && a.Credential != "expiring" && a.Credential != "stale" {
			return nil, errRead
		}
		if a.Usage != nil {
			if (a.Usage.Source != "local" && a.Usage.Source != "cache") || a.Usage.Windows == nil {
				return nil, errRead
			}
			for _, w := range a.Usage.Windows {
				if !validQuotaWindow(w) {
					return nil, errRead
				}
			}
			a.Usage.validateRecordTime(a.Tool, now)
		}
	}
	return report.Accounts, nil
}
