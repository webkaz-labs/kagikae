package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/l10n"
	"github.com/webkaz-labs/kagikae/internal/patch"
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

// claudeReloginCarriedTrust holds the outgoing store's private workspace trust,
// which relogin copies into the new store instead of treating as lost.
type claudeReloginCarriedTrust []string

// claudeReloginCarryTrust collects every accepted workspace trust in the
// outgoing document that no inheritance record covers. The workspace need not
// exist or appear in the shared source.
func claudeReloginCarryTrust(oldDoc []byte, oldJournal claudeRunInheritance) (claudeReloginCarriedTrust, error) {
	var old struct {
		Projects map[string]json.RawMessage `json:"projects"`
	}
	if err := json.Unmarshal(oldDoc, &old); err != nil {
		return nil, err
	}
	before, err := patch.ParseJSONPointerDocument(oldDoc)
	if err != nil {
		return nil, err
	}
	var carried claudeReloginCarriedTrust
	for workspace := range old.Projects {
		pointer := claudeRunTrustPointer(workspace)
		value, exists, err := before.Get(pointer)
		if err != nil {
			return nil, err
		}
		if exists && string(value) == "true" && !slices.Contains(oldJournal[pointer], claudeRunValueDigest(value)) {
			carried = append(carried, pointer)
		}
	}
	slices.Sort(carried)
	return carried, nil
}

// applyTo writes the carried acceptances into doc, keeping any value doc holds.
func (c claudeReloginCarriedTrust) applyTo(doc []byte) ([]byte, error) {
	if len(c) == 0 {
		return doc, nil
	}
	editor, err := patch.ParseJSONPointerDocument(doc)
	if err != nil {
		return nil, err
	}
	for _, pointer := range c {
		if _, exists, err := editor.Get(pointer); err != nil {
			return nil, err
		} else if exists {
			continue
		}
		if err := editor.Edit(pointer, json.RawMessage("true")); err != nil {
			return nil, err
		}
	}
	return editor.Bytes()
}

// claudeReloginPrivateConflicts groups lost pointers by setting class.
func claudeReloginPrivateConflicts(lost []string, configPath string) []reloginSettingsConflict {
	counts := make(map[string]int)
	for _, pointer := range lost {
		counts[claudeReloginSettingClass(pointer)]++
	}
	conflicts := make([]reloginSettingsConflict, 0, len(counts))
	for _, item := range slices.Sorted(maps.Keys(counts)) {
		conflict := reloginSettingsConflict{Kind: constants.ReloginConflictPrivateSetting, Item: item, Path: configPath}
		if counts[item] > 1 {
			conflict.Count = counts[item]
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
// clears each kind once.
func printReloginConflictHints(w io.Writer, conflicts []reloginSettingsConflict) {
	var steps []string
	for _, c := range conflicts {
		item := c.Item
		if c.Count > 1 {
			item = fmt.Sprintf("%s (%d)", item, c.Count)
		}
		fmt.Fprintln(w, l10n.Sprintf("  Blocking setting: %s %s", c.Kind, item))
		var step string
		switch c.Kind {
		case constants.ReloginConflictSharedLink:
			step = l10n.Sprintf("  Back up the local change and relink it with: kae run --relink-shared-config claude <account>")
		case constants.ReloginConflictSharedSource:
			step = l10n.Sprintf("  Repair the shared source %s under the real home, then retry", c.Item)
		case constants.ReloginConflictPrivateSetting:
			step = l10n.Sprintf("  The new store would not hold it; remove the item from %s, then retry", c.Path)
		case constants.ReloginConflictUnreadableConfig:
			step = l10n.Sprintf("  Repair %s so it is a JSON object, then retry", c.Path)
		}
		if step != "" && !slices.Contains(steps, step) {
			steps = append(steps, step)
		}
	}
	for _, step := range steps {
		fmt.Fprintln(w, step)
	}
}
