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
// statusline bridge's session records, and the session registry's running
// sessions (docs/CLI.md § Claude sessions).
type claudeSessionsReport struct {
	sessionsEnvelope
	Registry claudeRegistryState `json:"registry"`
	Sessions []claudeSessionRow  `json:"sessions"`
}

// claudeRegistryState is the registry reading's state.
type claudeRegistryState struct {
	State     string `json:"state"`
	Truncated bool   `json:"truncated"`
}

// claudeSessionRow carries no window value: the session ID is Claude's
// conversation identifier, not login evidence. SeenAt is set for a session
// the bridge recorded, Registry for one running in the registry.
type claudeSessionRow struct {
	SessionID string               `json:"session_id"`
	SeenAt    *time.Time           `json:"seen_at,omitempty"`
	Registry  *claudeRegistryRow   `json:"registry,omitempty"`
	Adoption  *sessionadoption.Row `json:"adoption,omitempty"`
}

type claudeRegistryRow struct {
	Status    string    `json:"status"`
	StartedAt time.Time `json:"started_at"`
	CWD       string    `json:"cwd,omitempty"`
}

// readClaudeRegistry is the real-home session registry.
func (app *App) readClaudeRegistry() claudeadapter.RegistryReading {
	if app.claudeRegistry != nil {
		return app.claudeRegistry()
	}
	return claudeadapter.ReadSessionRegistry(app.Env.Home)
}

// runClaudeSessions connects to nothing, starts no process and reads no
// credential: the record file, the registry records, state.json and the
// target account's own statusline record only.
func runClaudeSessions(app *App, jsonOutput bool) int {
	// Newest first, as ReadStatuslineSessions returns them.
	records, ok := claudeadapter.ReadStatuslineSessions(app.Paths.StateDir)
	registry := app.readClaudeRegistry()
	report := claudeSessionsReport{sessionsEnvelope: sessionsEnvelope{
		SchemaVersion: constants.SchemaVersion, Tool: constants.ToolClaude, Source: constants.SessionSourceStatusline,
		Scope: constants.SessionScopeRealHomeShared, State: constants.SessionAvailable, ObservedAt: app.Now().UTC(),
		ActualAuth: constants.SessionUnknown,
	}, Registry: claudeRegistryState{State: registry.State, Truncated: registry.Truncated}, Sessions: claudeSessionRows(records, registry.Sessions)}
	if !ok {
		report.State = constants.SessionUnavailable
	}
	if receipt := app.applicableReceipts().Claude; receipt != nil {
		target := app.claudeTargetWindows(receipt.Account).Open(receipt.SwitchedAt)
		index := map[string]int{}
		for i, row := range report.Sessions {
			index[row.SessionID] = i
		}
		var rows []*sessionadoption.Row
		for _, record := range records {
			row := &report.Sessions[index[record.SessionID]]
			row.Adoption = claudeSessionAdoption(receipt, record, target)
			rows = append(rows, row.Adoption)
		}
		report.Adoption = summaryOf(receipt.Account, receipt.SwitchedAt, rows)
	}
	if jsonOutput {
		return encodeJSON(report)
	}
	printClaudeSessions(report)
	return constants.ExitOK
}

// claudeSessionRows joins the records (newest seen first) and the running
// sessions (newest started first) by session ID: running sessions first, then
// the other records.
func claudeSessionRows(records []claudeadapter.SessionRecord, running []claudeadapter.RegistrySession) []claudeSessionRow {
	seen := map[string]*time.Time{}
	for _, record := range records {
		at := record.SeenAt.UTC()
		seen[record.SessionID] = &at
	}
	rows := make([]claudeSessionRow, 0, len(records)+len(running))
	listed := map[string]bool{}
	for _, s := range running {
		listed[s.SessionID] = true
		rows = append(rows, claudeSessionRow{SessionID: s.SessionID, SeenAt: seen[s.SessionID], Registry: &claudeRegistryRow{
			Status: s.Status, StartedAt: s.StartedAt.UTC(), CWD: s.CWD,
		}})
	}
	for _, record := range records {
		if !listed[record.SessionID] {
			rows = append(rows, claudeSessionRow{SessionID: record.SessionID, SeenAt: seen[record.SessionID]})
		}
	}
	return rows
}

func printClaudeSessions(report claudeSessionsReport) {
	reportf("claude sessions (real-home shared statusline records), observed %s: %s; actual login: unknown",
		report.ObservedAt.Format(time.RFC3339Nano), sessionStateText(report.State))
	reportf("Claude session registry: %s", sessionStateText(report.Registry.State))
	registryRead := report.Registry.State == constants.SessionAvailable
	for _, row := range report.Sessions {
		fmt.Printf("  %s", row.SessionID)
		if r := row.Registry; r != nil {
			fmt.Printf("  %s", l10n.Sprintf("running since %s: %s", r.StartedAt.Format(time.RFC3339), claudeRegistryStatusText(r.Status)))
			if r.CWD != "" {
				fmt.Printf("  %s", r.CWD)
			}
		}
		if row.SeenAt != nil {
			fmt.Printf("  %s", l10n.Sprintf("last seen %s", row.SeenAt.Format(time.RFC3339)))
		}
		if row.Registry == nil && registryRead {
			fmt.Printf("  %s", l10n.Sprintf("not running"))
		}
		if row.Adoption != nil {
			fmt.Printf("  %s", adoptionRowText(row.Adoption))
		}
		fmt.Println()
	}
	printAdoptionSummary(report.Adoption)
	if report.Registry.Truncated {
		reportf("session observation truncated")
	}
	if report.State == constants.SessionAvailable && registryRead && len(report.Sessions) == 0 {
		reportf("no running or recorded sessions")
	} else if report.State == constants.SessionAvailable && !registryRead && len(report.Sessions) == 0 {
		reportf("no recorded sessions; the statusline bridge records real-home shared sessions")
	}
}

func claudeRegistryStatusText(status string) string {
	if status == constants.SessionBusy {
		return l10n.Sprintf("busy")
	}
	return sessionStatusText(status)
}
