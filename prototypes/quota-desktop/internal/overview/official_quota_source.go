package overview

import (
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"path/filepath"
	"time"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/runner"
)

const officialQuotaTimeout = 25 * time.Second

type officialQuotaReading struct {
	Account    string
	ReceivedAt time.Time
	Windows    []Window
}

func readOfficialQuota(ctx context.Context, binary string, run runner.ReadRun, now func() time.Time) (officialQuotaReading, error) {
	if !absolutePath(binary) || run == nil || now == nil || ctx.Err() != nil {
		return officialQuotaReading{}, errRead
	}
	ctx, cancel := context.WithTimeout(ctx, officialQuotaTimeout)
	defer cancel()
	result, err := run(ctx, runner.ReadRequest{
		Binary: binary, Dir: filepath.Dir(binary), Args: []string{"quota", "codex", "--json"},
	})
	if ctx.Err() != nil || err != nil || result.ExitCode != 0 || len(result.Stdout) > 1<<20 {
		return officialQuotaReading{}, errRead
	}
	return decodeOfficialQuota(result.Stdout, now())
}

func decodeOfficialQuota(raw []byte, now time.Time) (officialQuotaReading, error) {
	var report struct {
		Schema     int       `json:"schema_version"`
		Tool       string    `json:"tool"`
		Account    string    `json:"account"`
		ReceivedAt time.Time `json:"received_at"`
		Windows    []struct {
			ID      string         `json:"id"`
			Used    *float64       `json:"used_percent"`
			Reset   jsontext.Value `json:"resets_at"`
			Minutes int            `json:"minutes"`
		} `json:"windows"`
	}
	if json.Unmarshal(raw, &report, json.RejectUnknownMembers(true)) != nil ||
		report.Schema != 1 || report.Tool != "codex" || !pinAccountName(report.Account) ||
		report.ReceivedAt.IsZero() || report.ReceivedAt.After(now) || now.Sub(report.ReceivedAt) > officialQuotaTimeout ||
		len(report.Windows) == 0 || len(report.Windows) > 2 {
		return officialQuotaReading{}, errRead
	}
	windows := make([]Window, 0, len(report.Windows))
	for _, item := range report.Windows {
		if item.Used == nil || item.Minutes <= 0 {
			return officialQuotaReading{}, errRead
		}
		w := Window{ID: item.ID, Used: *item.Used, Minutes: item.Minutes}
		if item.Reset != nil && (item.Reset.Kind() != jsontext.KindString || json.Unmarshal(item.Reset, &w.ResetsAt) != nil) {
			return officialQuotaReading{}, errRead
		}
		if !validQuotaWindow(w) || w.Minutes == 300 && w.ID != "five_hour" || w.Minutes == 10080 && w.ID != "seven_day" ||
			!w.ResetsAt.IsZero() && !w.ResetsAt.After(report.ReceivedAt) || len(windows) > 0 && windows[0].Minutes == w.Minutes {
			return officialQuotaReading{}, errRead
		}
		windows = append(windows, w)
	}
	return officialQuotaReading{Account: report.Account, ReceivedAt: report.ReceivedAt, Windows: windows}, nil
}
