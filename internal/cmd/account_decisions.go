package cmd

import (
	"slices"
	"sync"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/reportschema"
)

// globalSelection is the recorded global selection a switch for the tool
// starts from. It does not describe a running session's login.
type globalSelection struct {
	Tool    constants.ToolName            `json:"tool"`
	Mode    constants.GlobalSelectionMode `json:"mode"`
	Account string                        `json:"account,omitempty"`
}

type selectionCandidate struct {
	tool, account string
	active        bool
}

// globalSelections picks, for each listed tool, its global isolated account
// when one is recorded, otherwise its single shared active account. A
// selection naming an unlisted account cannot be applied, so it is unknown.
func globalSelections(rows []selectionCandidate, isolated map[string]string) []globalSelection {
	out := []globalSelection{}
	for _, tool := range constants.Tools {
		var listed, active []string
		for _, row := range rows {
			if row.tool != tool {
				continue
			}
			listed = append(listed, row.account)
			if row.active {
				active = append(active, row.account)
			}
		}
		if listed == nil {
			continue
		}
		selection := globalSelection{Tool: constants.Must[constants.ToolName](tool), Mode: constants.GlobalSelectionUnknown}
		if account := isolated[tool]; account != "" {
			if slices.Contains(listed, account) {
				selection.Mode, selection.Account = constants.GlobalSelectionIsolated, account
			}
		} else if len(active) == 1 {
			selection.Mode, selection.Account = constants.GlobalSelectionShared, active[0]
		}
		out = append(out, selection)
	}
	return out
}

// referenced is the account whose managed login the real Claude user settings
// name (claudeUserSettingsReferenceAccount), "" for none. managedClaude is
// claudeNamedReloginSelectsManaged, which picks each Claude row's
// relogin_command (accountReloginCommand); it runs at most once, and only for
// a listing with a claude row, so other listings leave the Claude home unread.
func (report *lsReport) setAccountDecisions(isolated map[string]string, referenced string, managedClaude func() bool) {
	managed := claudeRowRoute(managedClaude)
	rows := make([]selectionCandidate, 0, len(report.Accounts))
	for i := range report.Accounts {
		item := &report.Accounts[i]
		item.ReloginWarningStore = reloginWarningStore(string(item.Tool), item.Account, item.SharedConfigLoginAt, isolated)
		item.ReloginCommand = accountReloginCommand(string(item.Tool), item.Account, managed(item.Tool, item.Active))
		item.UserSettingsReference = userSettingsReferenceRow(item.Tool, item.Account, referenced)
		rows = append(rows, selectionCandidate{string(item.Tool), item.Account, item.Active})
	}
	report.GlobalSelection = globalSelections(rows, isolated)
}

// isolatedSelections maps each tool to its recorded global isolated account.
// known is false when the snapshot could not read the selection.
func (report *quotaSnapshot) isolatedSelections() (isolated map[string]string, known bool) {
	if report.SelectionState != constants.QuotaSelectionKnown || report.GlobalIsolated == nil {
		return nil, false
	}
	isolated = make(map[string]string, len(*report.GlobalIsolated))
	for _, selection := range *report.GlobalIsolated {
		isolated[string(selection.Tool)] = selection.Account
	}
	return isolated, true
}

// An unknown selection leaves both decisions absent. A baseline precedes the
// managed-login lookup, so it carries only the selection. managedClaude is as
// lsReport.setAccountDecisions takes it.
func (report *quotaSnapshot) setAccountDecisions(managedClaude func() bool) {
	isolated, known := report.isolatedSelections()
	if !known {
		return
	}
	managed := claudeRowRoute(managedClaude)
	rows := make([]selectionCandidate, 0, len(report.Accounts))
	for i := range report.Accounts {
		row := &report.Accounts[i]
		if report.Phase != constants.QuotaPhaseBaseline {
			row.ReloginWarningStore = reloginWarningStore(string(row.Tool), row.Account, row.SharedConfigLoginAt, isolated)
			row.ReloginCommand = accountReloginCommand(string(row.Tool), row.Account, managed(row.Tool, row.Active != nil && *row.Active))
		}
		row.UserSettingsReference = userSettingsReferenceRow(row.Tool, row.Account, report.userSettingsAccount)
		rows = append(rows, selectionCandidate{string(row.Tool), row.Account, row.Active != nil && *row.Active})
	}
	report.GlobalSelection = reportschema.ListPtr(globalSelections(rows, isolated))
}

// claudeRowRoute builds each row's loginRoute, consulting managedClaude once,
// on the first claude row.
func claudeRowRoute(managedClaude func() bool) func(tool constants.ToolName, active bool) loginRoute {
	managed := sync.OnceValue(managedClaude)
	return func(tool constants.ToolName, active bool) loginRoute {
		return loginRoute{active: active, managedClaude: tool == constants.ToolClaude && managed()}
	}
}
