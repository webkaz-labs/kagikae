package cmd

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
	"github.com/webkaz-labs/kagikae/internal/usagelimit"
)

type officialClaudeQuotaReport struct {
	SchemaVersion int                                          `json:"schema_version"`
	Tool          string                                       `json:"tool"`
	ReceivedAt    time.Time                                    `json:"received_at"`
	Windows       reportschema.List[officialClaudeQuotaWindow] `json:"windows"`
}

type officialClaudeQuotaWindow struct {
	ID          string    `json:"id"`
	UsedPercent float64   `json:"used_percent"`
	ResetsAt    time.Time `json:"resets_at,omitzero"`
	Minutes     int       `json:"minutes"`
}

func runOfficialClaudeQuota(ctx context.Context, app *App, opts commonOpts) int {
	windows, err := (claude.Claude{}).ReadOfficialQuota(ctx, app.Env)
	switch {
	case errors.Is(err, claude.ErrQuotaSetupFailed):
		return finish(opts, &cmdError{exit: constants.ExitError, msg: claude.ErrQuotaSetupFailed, reason: constants.QuotaClaudeSetupFailed})
	case errors.Is(err, claude.ErrQuotaClientUnavailable):
		return finish(opts, &cmdError{exit: constants.ExitError, msg: claude.ErrQuotaClientUnavailable, reason: constants.QuotaClaudeClientUnavailable})
	case errors.Is(err, claude.ErrQuotaVersionUnsupported):
		return finish(opts, &cmdError{exit: constants.ExitError, msg: claude.ErrQuotaVersionUnsupported, reason: constants.QuotaClaudeVersionUnsupported})
	case errors.Is(err, claude.ErrQuotaLoginUnavailable):
		return finish(opts, &cmdError{exit: constants.ExitError, msg: claude.ErrQuotaLoginUnavailable, reason: constants.QuotaClaudeLoginUnavailable})
	}
	now := app.Now().UTC()
	windows = usagelimit.Fresh(windows, now)
	if err != nil || len(windows) == 0 {
		return finish(opts, errf(constants.ExitError, "could not read current Claude quota windows").withReason(constants.QuotaClaudeReadingUnavailable))
	}
	if opts.Format == formatJSON {
		meters := make([]officialClaudeQuotaWindow, 0, len(windows))
		for _, w := range windows {
			meters = append(meters, officialClaudeQuotaWindow{w.ID, w.UsedPercent, w.ResetsAt, w.Minutes})
		}
		return encodeJSON(officialClaudeQuotaReport{constants.SchemaVersion, constants.ToolClaude, now, meters})
	}
	usage, _ := quotaUsageText(windows, nil, now)
	fmt.Printf("%s  %s\n", l10n.Sprintf("Default Claude Code login"), usage)
	return constants.ExitOK
}
