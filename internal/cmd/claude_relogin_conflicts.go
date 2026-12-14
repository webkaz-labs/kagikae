package cmd

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
)

// reloginSettingsConflict names one blocker of a Claude shared-config relogin
// (docs/CLI.md § Claude shared-config relogin). Item is a setting class or a
// file name, never a workspace path or an MCP server name: those can embed
// local paths and secrets, so they are counted instead of printed.
type reloginSettingsConflict struct {
	Kind  constants.ReloginConflictKind `json:"kind"`
	Item  string                        `json:"item"`
	Count int                           `json:"count,omitempty"`
	Path  string                        `json:"path,omitempty"`
}

// claudeReloginLoss is an outgoing setting the new store would not hold.
// Inherited marks a value kae inherited (an inheritance record covers it);
// Removed marks one the outgoing store deleted after that.
type claudeReloginLoss struct {
	Pointer            string
	Inherited, Removed bool
}

// claudeReloginLossConflicts groups losses by kind and setting class.
func claudeReloginLossConflicts(losses []claudeReloginLoss, configPath string) []reloginSettingsConflict {
	type key struct {
		kind constants.ReloginConflictKind
		item string
	}
	counts := make(map[key]int)
	for _, loss := range losses {
		kind := constants.ReloginConflictPrivateSetting
		switch {
		case loss.Removed:
			kind = constants.ReloginConflictRemovedInherited
		case loss.Inherited:
			kind = constants.ReloginConflictInherited
		}
		counts[key{kind, claudeReloginSettingClass(loss.Pointer)}]++
	}
	keys := slices.SortedFunc(maps.Keys(counts), func(a, b key) int {
		return strings.Compare(string(a.kind)+" "+a.item, string(b.kind)+" "+b.item)
	})
	conflicts := make([]reloginSettingsConflict, 0, len(keys))
	for _, k := range keys {
		conflict := reloginSettingsConflict{Kind: k.kind, Item: k.item, Path: configPath}
		if counts[k] > 1 {
			conflict.Count = counts[k]
		}
		conflicts = append(conflicts, conflict)
	}
	return conflicts
}

func claudeReloginSettingClass(pointer string) string {
	switch {
	case pointer == "/theme":
		return "theme"
	case pointer == "/hasCompletedOnboarding":
		return "onboarding"
	case pointer == "/lastOnboardingVersion":
		return "onboarding_version"
	case strings.HasPrefix(pointer, "/mcpServers/"):
		return "mcp_server"
	case strings.HasSuffix(pointer, "/disabledMcpServers"):
		return "workspace_disabled_mcp_servers"
	case strings.HasSuffix(pointer, "/hasTrustDialogAccepted"):
		return "workspace_trust"
	}
	return "setting"
}

// printReloginConflictHints writes one line per blocker, then the step that
// clears each kind once. account fills the commands the steps name.
func printReloginConflictHints(w io.Writer, account string, conflicts []reloginSettingsConflict) {
	var steps []string
	for _, c := range conflicts {
		item := c.Item
		if c.Count > 1 {
			item = fmt.Sprintf("%s (%d)", item, c.Count)
		}
		fmt.Fprintln(w, "  "+l10n.Sprintf("Blocking item: %s %s", c.Kind, item))
		var step string
		switch c.Kind {
		case constants.ReloginConflictSharedLink:
			step = l10n.Sprintf("Back up the local change and relink it with: kae run --relink-shared-config claude %s", account)
		case constants.ReloginConflictSharedSource:
			step = l10n.Sprintf("Repair the shared source %s under the real home, then retry", c.Item)
		case constants.ReloginConflictPrivateSetting:
			step = l10n.Sprintf("The new store would not hold it; remove the item from %s, then retry", c.Path)
		case constants.ReloginConflictInherited:
			step = l10n.Sprintf("The shared source changed it; run kae run claude %s once so the previous store takes the shared value, then retry", account)
		case constants.ReloginConflictRemovedInherited:
			step = l10n.Sprintf("A setting kae inherited was deleted from the previous store; no kae step releases it, so the previous login stays selected")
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
