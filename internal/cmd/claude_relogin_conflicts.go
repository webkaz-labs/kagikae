package cmd

import (
	"fmt"
	"io"
	"slices"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
)

// reloginSettingsConflict names one blocker of a Claude shared-config relogin
// (docs/CLI.md § Claude shared-config relogin). Item is a file name. Nothing sets
// Count now; the schema keeps it for a reader of the published form.
type reloginSettingsConflict struct {
	Kind  constants.ReloginConflictKind `json:"kind"`
	Item  string                        `json:"item"`
	Count int                           `json:"count,omitempty"`
	Path  string                        `json:"path,omitempty"`
}

// printReloginConflictHints writes one line per blocker, then the step that
// clears each kind once. account fills the commands the steps name.
func printReloginConflictHints(w io.Writer, account string, conflicts []reloginSettingsConflict) {
	var steps []string
	for _, c := range conflicts {
		fmt.Fprintln(w, "  "+l10n.Sprintf("Blocking item: %s %s", c.Kind, c.Item))
		var step string
		switch c.Kind {
		case constants.ReloginConflictSharedLink:
			step = l10n.Sprintf("Back up the local change and relink it with: kae run --relink-shared-config claude %s", account)
		case constants.ReloginConflictSharedSource:
			step = l10n.Sprintf("Repair the shared source %s under the real home, then retry", c.Item)
		case constants.ReloginConflictUnreadableConfig:
			if c.Path != "" {
				step = l10n.Sprintf("Repair %s so that kae can read it, then retry", c.Path)
			}
		}
		if step != "" && !slices.Contains(steps, step) {
			steps = append(steps, step)
		}
	}
	for _, step := range steps {
		fmt.Fprintln(w, "  "+step)
	}
}
