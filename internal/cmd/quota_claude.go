package cmd

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

type officialClaudeQuotaReport struct {
	SchemaVersion int                 `json:"schema_version"`
	Tool          string              `json:"tool"`
	ReceivedAt    time.Time           `json:"received_at"`
	Windows       []usagelimit.Window `json:"windows"`
}

func runOfficialClaudeQuota(ctx context.Context, app *App, opts commonOpts) int {
	unavailable := l10n.Errorf("could not read Claude quota (requires a supported Claude Code version (%s) and a subscription)", claude.OfficialQuotaVersionList())
	work, err := os.MkdirTemp("", "kae-claude-quota-")
	if err != nil {
		return finish(opts, unavailable)
	}
	defer os.RemoveAll(work)
	windows, err := (claude.Claude{}).ReadOfficialQuota(ctx, app.Env, work)
	if err != nil {
		return finish(opts, unavailable)
	}
	now := app.Now().UTC()
	windows = usagelimit.Fresh(windows, now)
	if len(windows) == 0 {
		return finish(opts, unavailable)
	}
	report := officialClaudeQuotaReport{constants.SchemaVersion, constants.ToolClaude, now, windows}
	if opts.Format == formatJSON {
		return encodeJSON(report)
	}
	usage, _ := quotaUsageText(report.Windows, nil, report.ReceivedAt)
	fmt.Printf("%s  %s\n", l10n.Sprintf("Default Claude Code login"), usage)
	return constants.ExitOK
}
