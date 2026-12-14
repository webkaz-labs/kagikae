package cmd

import (
	"slices"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
)

func TestGlobalSelections(t *testing.T) {
	main := selectionCandidate{constants.ToolClaude, "main", true}
	side := selectionCandidate{constants.ToolClaude, "side", false}
	codex := selectionCandidate{constants.ToolCodex, "main", false}
	for _, tc := range []struct {
		name     string
		rows     []selectionCandidate
		isolated map[string]string
		want     []globalSelection
	}{
		{
			"shared active",
			[]selectionCandidate{main, side},
			nil,
			[]globalSelection{{constants.ToolClaude, constants.GlobalSelectionShared, "main"}},
		},
		{
			"isolated before active",
			[]selectionCandidate{main, side},
			map[string]string{constants.ToolClaude: "side"},
			[]globalSelection{{constants.ToolClaude, constants.GlobalSelectionIsolated, "side"}},
		},
		{
			"unlisted isolated account",
			[]selectionCandidate{main, side},
			map[string]string{constants.ToolClaude: "alt"},
			[]globalSelection{{constants.ToolClaude, constants.GlobalSelectionUnknown, ""}},
		},
		{"no active account", []selectionCandidate{side, codex}, nil, []globalSelection{
			{constants.ToolClaude, constants.GlobalSelectionUnknown, ""}, {constants.ToolCodex, constants.GlobalSelectionUnknown, ""},
		}},
		{
			"two active accounts",
			[]selectionCandidate{main, {constants.ToolClaude, "side", true}},
			nil,
			[]globalSelection{{constants.ToolClaude, constants.GlobalSelectionUnknown, ""}},
		},
		{
			"isolation of another tool",
			[]selectionCandidate{main},
			map[string]string{constants.ToolCodex: "main"},
			[]globalSelection{{constants.ToolClaude, constants.GlobalSelectionShared, "main"}},
		},
		{"no accounts", nil, map[string]string{constants.ToolClaude: "main"}, []globalSelection{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := globalSelections(tc.rows, tc.isolated); !slices.Equal(got, tc.want) {
				t.Fatalf("selections = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestQuotaSnapshotGlobalSelection(t *testing.T) {
	for _, tc := range []struct {
		name      string
		selection string
		isolated  *reportschema.List[globalIsolatedStatus]
		phase     string
		want      *[]globalSelection
	}{
		{
			"complete", string(constants.QuotaSelectionKnown), &reportschema.List[globalIsolatedStatus]{{Tool: constants.ToolClaude, Account: "main"}}, string(constants.QuotaPhaseComplete),
			&[]globalSelection{{constants.ToolClaude, constants.GlobalSelectionIsolated, "main"}},
		},
		{
			"baseline", string(constants.QuotaSelectionKnown), &reportschema.List[globalIsolatedStatus]{}, string(constants.QuotaPhaseBaseline),
			&[]globalSelection{{constants.ToolClaude, constants.GlobalSelectionShared, "main"}},
		},
		{"unknown selection", string(constants.QuotaSelectionUnknown), nil, string(constants.QuotaPhaseComplete), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report := quotaSnapshot{SelectionState: constants.QuotaSelectionState(tc.selection), GlobalIsolated: tc.isolated, Phase: constants.QuotaPhase(tc.phase), Accounts: []quotaAccount{
				{Tool: constants.ToolClaude, Account: "main", Active: new(true)},
			}}
			report.setAccountDecisions(func() bool { return true })
			if (report.GlobalSelection == nil) != (tc.want == nil) || tc.want != nil && !slices.Equal(*report.GlobalSelection, *tc.want) {
				t.Fatalf("selection = %+v, want %+v", report.GlobalSelection, tc.want)
			}
		})
	}
}

// A listing or watch without a claude row leaves the Claude home unread: the
// managed-login lookup reads the real user settings off macOS.
func TestAccountDecisionsWithoutClaudeRowsSkipTheManagedLookup(t *testing.T) {
	unread := func() bool { t.Fatal("the decisions consulted the Claude user settings for Codex rows"); return false }
	listing := lsReport{Accounts: []accountItem{{Tool: constants.ToolCodex, Account: "main", Active: true}}}
	listing.setAccountDecisions(nil, "", unread)
	snapshot := quotaSnapshot{
		SelectionState: constants.QuotaSelectionKnown, GlobalIsolated: &reportschema.List[globalIsolatedStatus]{},
		Phase: constants.QuotaPhaseComplete, Accounts: []quotaAccount{{Tool: constants.ToolCodex, Account: "main", Active: new(true)}},
	}
	snapshot.setAccountDecisions(unread)
}
