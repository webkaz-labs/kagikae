package cmd

import (
	"context"
	"fmt"
	"path/filepath"
	"time"

	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
	"github.com/webkaz-labs/kagikae/internal/sessionadoption"
)

// claudeSessionsReport is `kae sessions claude`: the Codex envelope over the
// statusline bridge's session records, and the session registry's running
// sessions (docs/CLI.md § Claude sessions).
type claudeSessionsReport struct {
	sessionsEnvelope
	Registry claudeRegistryState                 `json:"registry"`
	Sessions reportschema.List[claudeSessionRow] `json:"sessions"`
}

// claudeRegistryState is the registry reading's state.
type claudeRegistryState struct {
	State     string `json:"state"`
	Truncated bool   `json:"truncated"`
	// UnreadableRecords is whether a live process's record could not be read.
	UnreadableRecords bool `json:"unreadable_records,omitempty"`
	// ownConfigDir is an unavailable state that the user's own CLAUDE_CONFIG_DIR
	// causes (readSwitchClaudeRegistry); text then says so.
	ownConfigDir bool
}

func claudeRegistryStateOf(r claudeadapter.RegistryReading) claudeRegistryState {
	return claudeRegistryState{State: r.State, Truncated: r.Truncated, UnreadableRecords: r.Unreadable}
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

// readSwitchClaudeRegistry is the registry of the conversations a shared
// switch may reach. It is unavailable when the user's own CLAUDE_CONFIG_DIR
// puts the configuration the switch edits elsewhere than the registry and the
// transcripts kae reads: the running sessions are then not the ones it reaches.
func (app *App) readSwitchClaudeRegistry() (claudeadapter.RegistryReading, claudeRegistryState) {
	registry := app.readClaudeRegistry()
	if registry.State != constants.SessionUnsupported &&
		!samePath((claudeadapter.Claude{}).UsageHome(app.realHomeEnv()), filepath.Join(app.Env.Home, ".claude")) {
		registry = claudeadapter.RegistryReading{State: constants.SessionUnavailable}
		state := claudeRegistryStateOf(registry)
		state.ownConfigDir = true
		return registry, state
	}
	return registry, claudeRegistryStateOf(registry)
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
	}, Registry: claudeRegistryStateOf(registry)}
	if !ok {
		report.State = constants.SessionUnavailable
	}
	var adopt func(claudeadapter.SessionRecord) *sessionadoption.Row
	receipt := app.applicableReceipts().Claude
	if receipt != nil {
		target := app.claudeTargetWindows(receipt.Account).Open(receipt.SwitchedAt)
		adopt = func(record claudeadapter.SessionRecord) *sessionadoption.Row {
			return claudeSessionAdoption(receipt, record, target)
		}
	}
	var adoptions []*sessionadoption.Row
	report.Sessions, adoptions = claudeSessionRows(records, registry.Sessions, adopt)
	if receipt != nil {
		// The mark can turn an unknown row pending, so the summary follows it.
		app.markClaudeAccountChoice(context.Background(), report.Sessions, registry.Sessions)
		report.Adoption = summaryOf(receipt.Account, receipt.SwitchedAt, adoptions)
	}
	if jsonOutput {
		return encodeJSON(report)
	}
	printClaudeSessions(report)
	return constants.ExitOK
}

// markClaudeAccountChoice marks pending with the reason account_choice each
// row whose running session may be stopped at Claude's account choice under
// the live login (docs/CLI.md § Session adoption after a switch): a pending
// row, or an unknown one the windows could not settle (no_window,
// indistinguishable), since a held conversation has not answered under the new
// login. It judges as the check before a switch does, for those sessions only;
// what it cannot judge changes nothing, and adopted rows stay adopted.
func (app *App) markClaudeAccountChoice(ctx context.Context, rows []claudeSessionRow, running []claudeadapter.RegistrySession) {
	pending := map[string]bool{}
	for _, row := range rows {
		if row.Registry != nil && accountChoiceCandidate(row.Adoption) {
			pending[row.SessionID] = true
		}
	}
	if len(pending) == 0 || !samePath((claudeadapter.Claude{}).UsageHome(app.realHomeEnv()), filepath.Join(app.Env.Home, ".claude")) {
		return
	}
	var candidates []claudeadapter.RegistrySession
	for _, s := range running {
		if pending[s.SessionID] {
			candidates = append(candidates, s)
		}
	}
	sessions := app.realHomeClaudeSessions(candidates)
	if len(sessions) == 0 {
		return
	}
	spec, err := app.realHomeClaudeIdentitySpec(ctx)
	if err != nil {
		return
	}
	live, ok := claudeadapter.AccountPartyFromIdentity(claudeadapter.ParseOAuthAccountIdentity(claudeadapter.ReadOAuthIdentityArtifact(spec).Data))
	if !ok {
		return
	}
	owners := map[string]claudeadapter.AccountParty{}
	for _, s := range sessions {
		if owner, ok := app.claudeSessionOwner(s); ok && owner != live {
			owners[s.SessionID] = owner
		}
	}
	if len(owners) == 0 {
		return
	}
	approvals := claudeadapter.ReadAccountMoveApprovals(spec.Target)
	if !approvals.Known {
		return
	}
	for i := range rows {
		if owner, ok := owners[rows[i].SessionID]; ok && !approvals.Approved(claudeadapter.AccountMove{From: owner, To: live}) {
			// Rows and the summary's adoption rows share the object.
			*rows[i].Adoption = sessionadoption.Row{State: sessionadoption.Pending, Reason: constants.AdoptionReasonAccountChoice}
		}
	}
}

// accountChoiceCandidate is whether a row's adoption may carry account_choice:
// pending, or unknown because the windows cannot tell the logins apart.
func accountChoiceCandidate(row *sessionadoption.Row) bool {
	if row == nil {
		return false
	}
	switch row.State {
	case sessionadoption.Pending:
		return true
	case sessionadoption.Unknown:
		return row.Reason == sessionadoption.ReasonNoWindow || row.Reason == sessionadoption.ReasonIndistinguishable
	}
	return false
}

// claudeSessionRows joins the records (newest seen first) and the running
// sessions (newest started first) by session ID: running sessions first, then
// the other records. adopt, when set, gives each record's adoption row; the
// adoption rows return in record order.
func claudeSessionRows(records []claudeadapter.SessionRecord, running []claudeadapter.RegistrySession,
	adopt func(claudeadapter.SessionRecord) *sessionadoption.Row,
) ([]claudeSessionRow, []*sessionadoption.Row) {
	recorded := make(map[string]claudeSessionRow, len(records))
	var adoptions []*sessionadoption.Row
	for _, record := range records {
		at := record.SeenAt.UTC()
		row := claudeSessionRow{SessionID: record.SessionID, SeenAt: &at}
		if adopt != nil {
			row.Adoption = adopt(record)
			adoptions = append(adoptions, row.Adoption)
		}
		recorded[record.SessionID] = row
	}
	rows := make([]claudeSessionRow, 0, len(records)+len(running))
	for _, s := range running {
		row, ok := recorded[s.SessionID]
		if !ok {
			row = claudeSessionRow{SessionID: s.SessionID}
		}
		delete(recorded, s.SessionID)
		row.Registry = &claudeRegistryRow{Status: s.Status, StartedAt: s.StartedAt.UTC(), CWD: s.CWD}
		rows = append(rows, row)
	}
	for _, record := range records {
		if row, ok := recorded[record.SessionID]; ok {
			delete(recorded, record.SessionID)
			rows = append(rows, row)
		}
	}
	return rows, adoptions
}

func printClaudeSessions(report claudeSessionsReport) {
	reportf("claude sessions (real-home statusline records and session registry), observed %s; actual login: unknown",
		report.ObservedAt.Format(time.RFC3339Nano))
	reportf("statusline records: %s", sessionStateText(report.State))
	reportf("Claude session registry: %s", sessionStateText(report.Registry.State))
	// A reading that omits running sessions cannot show one closed.
	registryRead := report.Registry.State == constants.SessionAvailable && !report.Registry.Truncated && !report.Registry.UnreadableRecords
	for _, row := range report.Sessions {
		fmt.Printf("  %s", row.SessionID)
		if r := row.Registry; r != nil {
			fmt.Printf("  %s", l10n.Sprintf("running since %s: %s", r.StartedAt.Format(time.RFC3339), sessionStatusText(r.Status)))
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
	held := 0
	for _, row := range report.Sessions {
		if row.Adoption != nil && row.Adoption.Reason == constants.AdoptionReasonAccountChoice {
			held++
		}
	}
	if held == 1 {
		reportf("1 conversation waiting for the next request may be stopped at Claude's account choice; choose in that conversation's own screen")
	} else if held > 1 {
		reportf("%d conversations waiting for the next request may be stopped at Claude's account choice; choose in each conversation's own screen", held)
	}
	if report.Registry.Truncated {
		reportf("session observation truncated")
	}
	if report.Registry.UnreadableRecords {
		reportf("a running Claude session's registry record could not be read")
	}
	if report.State == constants.SessionAvailable && registryRead && len(report.Sessions) == 0 {
		reportf("no running or recorded sessions")
	} else if report.State == constants.SessionAvailable && !registryRead && len(report.Sessions) == 0 {
		reportf("no recorded sessions; the statusline bridge records real-home shared sessions")
	}
}
