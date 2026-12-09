package overview

import "slices"

// globalSelection is the CLI's recorded global selection a switch for the
// tool starts from.
type globalSelection struct {
	Tool    string `json:"tool"`
	Mode    string `json:"mode"`
	Account string `json:"account,omitempty"`
}

type cliSelection struct {
	target switchTarget
	known  bool
}

// indexGlobalSelections accepts one entry for each listed tool, each naming
// a listed account unless the CLI could not decide.
func indexGlobalSelections(entries []globalSelection, accounts [][2]string) (map[string]cliSelection, bool) {
	listedTools := map[string]bool{}
	for _, key := range accounts {
		listedTools[key[0]] = true
	}
	index := make(map[string]cliSelection, len(entries))
	for _, entry := range entries {
		if _, duplicate := index[entry.Tool]; duplicate || !listedTools[entry.Tool] {
			return nil, false
		}
		var selection cliSelection
		switch entry.Mode {
		case "unknown":
			if entry.Account != "" {
				return nil, false
			}
		case "shared", "isolated":
			if !slices.Contains(accounts, [2]string{entry.Tool, entry.Account}) {
				return nil, false
			}
			selection = cliSelection{switchTarget{Tool: entry.Tool, Account: entry.Account}, true}
			if entry.Mode == "isolated" {
				selection.target.Mode = switchIsolated
			}
		default:
			return nil, false
		}
		index[entry.Tool] = selection
	}
	return index, len(index) == len(listedTools)
}

func accountKeys[T any](rows []T, key func(T) [2]string) [][2]string {
	keys := make([][2]string, 0, len(rows))
	for _, row := range rows {
		keys = append(keys, key(row))
	}
	return keys
}

func (row *Account) setCLISelection(index map[string]cliSelection) {
	row.cliSelection = nil
	if index != nil {
		selection := index[row.Tool]
		row.cliSelection = &selection
	}
}

// cliSwitchSelection reports the CLI's selection when every row of the tool
// carries the same one. Rows from an older CLI leave the choice to the caller;
// rows from different reports agree on no selection.
func cliSwitchSelection(rows []Account, tool string) (target switchTarget, known, decided bool) {
	var first *cliSelection
	for i := range rows {
		row := &rows[i]
		if row.Tool != tool {
			continue
		}
		if row.cliSelection == nil {
			return switchTarget{}, false, false
		}
		if first == nil {
			first = row.cliSelection
		} else if *first != *row.cliSelection {
			return switchTarget{}, false, true
		}
	}
	if first == nil {
		return switchTarget{}, false, false
	}
	return first.target, first.known, true
}
