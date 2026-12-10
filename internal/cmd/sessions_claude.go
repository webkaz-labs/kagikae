package cmd

import (
	"fmt"
	"slices"
	"time"

	claudeadapter "github.com/webkaz-labs/kagikae/internal/adapter/claude"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
)

// claudeSessionsReport is `kae sessions claude`: the Codex envelope over the
// statusline bridge's session records (docs/CLI.md § Claude statusline
// sessions).
type claudeSessionsReport struct {
	SchemaVersion int                `json:"schema_version"`
	Tool          string             `json:"tool"`
	Source        string             `json:"source"`
	Scope         string             `json:"scope"`
	State         string             `json:"state"`
	ObservedAt    time.Time          `json:"observed_at"`
	ActualAuth    string             `json:"actual_auth"`
	Truncated     bool               `json:"truncated"`
	Adoption      *adoptionSummary   `json:"adoption,omitempty"`
	Sessions      []claudeSessionRow `json:"sessions"`
}

// claudeSessionRow carries no window value: the session ID is Claude's
// conversation identifier, not login evidence.
type claudeSessionRow struct {
	SessionID string       `json:"session_id"`
	SeenAt    time.Time    `json:"seen_at"`
	Adoption  *adoptionRow `json:"adoption,omitempty"`
}

// runClaudeSessions connects to nothing, starts no process and reads no
// credential: the record file, state.json and the target account's own
// statusline record only.
func runClaudeSessions(app *App, jsonOutput bool) int {
	records, ok := claudeadapter.ReadStatuslineSessions(app.Paths.StateDir)
	report := claudeSessionsReport{
		SchemaVersion: constants.SchemaVersion, Tool: constants.ToolClaude, Source: constants.SessionSourceStatusline,
		Scope: constants.SessionScopeRealHomeShared, State: constants.SessionAvailable, ObservedAt: app.Now().UTC(),
		ActualAuth: constants.SessionUnknown, Sessions: []claudeSessionRow{},
	}
	if !ok {
		report.State = constants.SessionUnavailable
		records = nil
	}
	records = slices.Clone(records)
	slices.SortStableFunc(records, func(a, b claudeadapter.SessionRecord) int { return b.SeenAt.Compare(a.SeenAt) })
	receipt := app.adoptionReceipts().Claude
	target := claudeFingerprint(0, 0)
	if receipt != nil {
		target = app.claudeTargetWindows(receipt.Account).Open(receipt.SwitchedAt)
	}
	var rows []*adoptionRow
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

// adoptionRowText is a row's adoption for human output; it names no account.
func adoptionRowText(row *adoptionRow) string {
	switch row.State {
	case constants.AdoptionPending:
		return l10n.Sprintf("new login: waiting for the next request")
	case constants.AdoptionAdopted:
		return l10n.Sprintf("new login: used by a later request")
	case constants.AdoptionNotAdopted:
		return l10n.Sprintf("new login: not used; restart the daemon or resume the conversation")
	default:
		return l10n.Sprintf("new login: unknown (%s); check the account the conversation uses", adoptionReasonText(row.Reason))
	}
}

func adoptionReasonText(reason string) string {
	switch reason {
	case constants.AdoptionReasonIndistinguishable:
		return l10n.Sprintf("both accounts show the same reset times")
	case constants.AdoptionReasonNoWindow:
		return l10n.Sprintf("an account has no usable window")
	case constants.AdoptionReasonServerReplaced:
		return l10n.Sprintf("another daemon process answered")
	case constants.AdoptionReasonLoginMoved:
		return l10n.Sprintf("the daemon's login changed between the checks")
	default:
		return l10n.Sprintf("a check had no answer")
	}
}

// printAdoptionSummary is the report-level adoption line: the target account
// the switch report already named, the switch time and the state.
func printAdoptionSummary(summary *adoptionSummary) {
	if summary == nil {
		return
	}
	var state string
	switch summary.State {
	case constants.AdoptionPending:
		state = l10n.Sprintf("waiting for the next request")
	case constants.AdoptionAdopted:
		state = l10n.Sprintf("used by later requests")
	case constants.AdoptionNotAdopted:
		state = l10n.Sprintf("a conversation still uses the previous login")
	case constants.AdoptionUnknown:
		state = l10n.Sprintf("unknown for a conversation")
	default:
		state = l10n.Sprintf("unverified: no observed conversation")
	}
	reportf("new login %s since the switch at %s: %s", summary.Account, summary.SwitchedAt.Format(time.RFC3339), state)
}
