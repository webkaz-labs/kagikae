package cmd

import (
	"context"
	"fmt"
	"time"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/adapter/codex"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
	"github.com/webkaz-labs/kagikae/internal/runner"
)

type herdrSessionsReport struct {
	SchemaVersion int                                   `json:"schema_version"`
	Tool          string                                `json:"tool"`
	Source        string                                `json:"source"`
	Scope         string                                `json:"scope"`
	State         string                                `json:"state"`
	ObservedAt    time.Time                             `json:"observed_at"`
	ActualAuth    string                                `json:"actual_auth"`
	Truncated     bool                                  `json:"truncated"`
	Sessions      reportschema.List[codex.HerdrSession] `json:"sessions"`
}

func runHerdrSessions(ctx context.Context, app *App, jsonOutput bool) int {
	observation := codex.EmptyHerdrSessions(app.Now())
	if expected, socket, ok := codex.HerdrCallerContext(app.Env.Getenv); ok {
		if _, state := socketOf(adapter.DaemonSpec{Socket: socket}, app.euid()); state == "" {
			observation = codex.ObserveHerdrSessions(ctx, runner.QueryBounded, callerDir(), expected, app.Now())
		}
	}
	report := herdrSessionsReport{
		SchemaVersion: constants.SchemaVersion, Tool: constants.ToolCodex, Source: constants.SessionSourceHerdr,
		Scope: constants.SessionScopeCallerPane, State: observation.State, ObservedAt: observation.ObservedAt,
		ActualAuth: constants.SessionUnknown, Sessions: observation.Sessions,
	}
	if jsonOutput {
		return encodeJSON(report)
	}
	printHerdrSessions(report)
	return constants.ExitOK
}

func printHerdrSessions(report herdrSessionsReport) {
	reportf("codex sessions (Herdr current caller pane), observed %s: %s; actual login: unknown", report.ObservedAt.Format(time.RFC3339Nano), sessionStateText(report.State))
	for _, row := range report.Sessions {
		fmt.Printf("  %s: %s", l10n.Sprintf("session reference (%s): %s", row.SessionRef.Kind, row.SessionRef.Value), l10n.Sprintf("Herdr-reported status: %s", row.HerdrStatus))
		if row.CWD != "" {
			fmt.Printf("  %s", row.CWD)
		}
		fmt.Println()
	}
}
