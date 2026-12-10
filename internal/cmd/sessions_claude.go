package cmd

import (
	"fmt"
	"time"

	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/sessionadoption"
)

// claudeSessionsReport is `kae sessions claude`: the Codex envelope over the
// statusline bridge's session records (docs/CLI.md § Claude statusline
// sessions).
type claudeSessionsReport struct {
	sessionsEnvelope
	Sessions []claudeSessionRow `json:"sessions"`
}

// claudeSessionRow carries no window value: the session ID is Claude's
// conversation identifier, not login evidence.
type claudeSessionRow struct {
	SessionID string               `json:"session_id"`
	SeenAt    time.Time            `json:"seen_at"`
	Adoption  *sessionadoption.Row `json:"adoption,omitempty"`
}

// runClaudeSessions connects to nothing, starts no process and reads no
// credential: the record file, state.json and the target account's own
// statusline record only.
func runClaudeSessions(app *App, jsonOutput bool) int {
	// Newest first, as ReadStatuslineSessions returns them.
	records, ok := claudeadapter.ReadStatuslineSessions(app.Paths.StateDir)
	report := claudeSessionsReport{sessionsEnvelope: sessionsEnvelope{
		SchemaVersion: constants.SchemaVersion, Tool: constants.ToolClaude, Source: constants.SessionSourceStatusline,
		Scope: constants.SessionScopeRealHomeShared, State: constants.SessionAvailable, ObservedAt: app.Now().UTC(),
		ActualAuth: constants.SessionUnknown,
	}, Sessions: []claudeSessionRow{}}
	if !ok {
		report.State = constants.SessionUnavailable
	}
	receipt := app.applicableReceipts().Claude
	var target sessionadoption.Fingerprint
	if receipt != nil {
		target = app.claudeTargetWindows(receipt.Account).Open(receipt.SwitchedAt)
	}
	var rows []*sessionadoption.Row
	for _, record := range records {
		row := claudeSessionRow{SessionID: record.SessionID, SeenAt: record.SeenAt.UTC()}
		if receipt != nil {
			row.Adoption = claudeSessionAdoption(receipt, record, target)
			rows = append(rows, row.Adoption)
		}
		report.Sessions = append(report.Sessions, row)
	}
	if receipt != nil {
		report.Adoption = summaryOf(receipt.Account, receipt.SwitchedAt, rows)
	}
	if jsonOutput {
		return encodeJSON(report)
	}
	printClaudeSessions(report)
	return constants.ExitOK
}

func printClaudeSessions(report claudeSessionsReport) {
	reportf("claude sessions (real-home shared statusline records), observed %s: %s; actual login: unknown",
		report.ObservedAt.Format(time.RFC3339Nano), sessionStateText(report.State))
	for _, row := range report.Sessions {
		fmt.Printf("  %s  %s", row.SessionID, l10n.Sprintf("last seen %s", row.SeenAt.Format(time.RFC3339)))
		if row.Adoption != nil {
			fmt.Printf("  %s", adoptionRowText(row.Adoption))
		}
		fmt.Println()
	}
	printAdoptionSummary(report.Adoption)
	if report.State == constants.SessionAvailable && len(report.Sessions) == 0 {
		reportf("no recorded sessions; the statusline bridge records real-home shared sessions")
	}
}
