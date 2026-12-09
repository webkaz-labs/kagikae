package cmd

import (
	"slices"

	"github.com/webkaz-labs/kagikae/internal/constants"
)

// globalSelection is the recorded global selection a switch for the tool
// starts from. It does not describe a running session's login.
type globalSelection struct {
	Tool    string `json:"tool"`
	Mode    string `json:"mode"`
	Account string `json:"account,omitempty"`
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
		selection := globalSelection{Tool: tool, Mode: constants.GlobalSelectionUnknown}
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

func (app *App) reportsAccountDecisions(opts commonOpts) bool {
	return opts.Format == formatJSON && app.Env.Getenv(constants.EnvKaeAccountDecisions) == "1"
}

// An unreadable recorded selection leaves both decisions absent.
func (report *lsReport) setAccountDecisions(loaded loadedState) {
	if loaded.err != nil || loaded.st == nil {
		return
	}
	rows := make([]selectionCandidate, 0, len(report.Accounts))
	for i := range report.Accounts {
		item := &report.Accounts[i]
		item.ReloginWarningStore = reloginWarningStore(item.Tool, item.Account, item.SharedConfigLoginAt, loaded.st.Synced)
		rows = append(rows, selectionCandidate{item.Tool, item.Account, item.Active})
	}
	selections := globalSelections(rows, loaded.st.Synced)
	report.GlobalSelection = &selections
}

// An unknown selection leaves both decisions absent. A baseline precedes the
// managed-login lookup, so it carries only the selection.
func (report *quotaSnapshot) setAccountDecisions() {
	if report.SelectionState != constants.QuotaSelectionKnown || report.GlobalIsolated == nil {
		return
	}
	isolated := make(map[string]string, len(*report.GlobalIsolated))
	for _, selection := range *report.GlobalIsolated {
		isolated[selection.Tool] = selection.Account
	}
	rows := make([]selectionCandidate, 0, len(report.Accounts))
	for i := range report.Accounts {
		row := &report.Accounts[i]
		if report.Phase != constants.QuotaPhaseBaseline {
			row.ReloginWarningStore = reloginWarningStore(row.Tool, row.Account, row.SharedConfigLoginAt, isolated)
		}
		rows = append(rows, selectionCandidate{row.Tool, row.Account, row.Active != nil && *row.Active})
	}
	selections := globalSelections(rows, isolated)
	report.GlobalSelection = &selections
}
