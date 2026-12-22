package cmd

import (
	"slices"

	"github.com/webkaz-labs/kagikae/internal/constants"
)

// claudeReloginUncarried is what a relogin of account does not carry from the
// outgoing store into the new one, by pointer
// (docs/CLI.md § Claude shared-config relogin). A pointer embeds a workspace path or
// an MCP server name, so only kinds and counts leave it.
type claudeReloginUncarried struct {
	account string
	// uncopied stay in the outgoing store alone.
	uncopied []string
	// lost were inherited by an outgoing store whose document is gone; dropped are
	// those of them the new store does not inherit again.
	lost, dropped []string
}

// reloginUncarriedSetting is one kind of them in a preview report.
type reloginUncarriedSetting struct {
	Kind    constants.ReloginSettingKind    `json:"kind"`
	Count   int                             `json:"count"`
	Outcome constants.ReloginSettingOutcome `json:"outcome"`
}

func (u claudeReloginUncarried) warnings() []message {
	var warnings []message
	switch kinds := claudeRunSettingKinds(u.lost, 0); {
	case kinds.Empty():
	case len(u.dropped) == 0:
		warnings = append(warnings, msgf("the Claude configuration in the previous store of claude/%s is missing; the settings it had inherited (%s) follow the real home", u.account, kinds))
	default:
		warnings = append(warnings, msgf("the Claude configuration in the previous store of claude/%s is missing; of the settings it had inherited (%s), workspace trust and account-move approvals are not inherited again and the others follow the real home, so accept again in Claude what you need",
			u.account, kinds))
	}
	if len(u.uncopied) != 0 {
		warnings = append(warnings, msgf("kae cannot carry some of claude/%s's own Claude settings into the new login's store (%s); the previous store keeps them, so set them again in Claude after the re-login",
			u.account, claudeRunSettingKinds(u.uncopied, 0)))
	}
	return warnings
}

func (u claudeReloginUncarried) report() []reloginUncarriedSetting {
	var settings []reloginUncarriedSetting
	add := func(pointers []string, outcome constants.ReloginSettingOutcome) {
		for i, count := range claudeRunKindCounts(pointers) {
			if count != 0 {
				settings = append(settings, reloginUncarriedSetting{Kind: claudeRunKindNames[i].kind, Count: count, Outcome: outcome})
			}
		}
	}
	add(u.uncopied, constants.ReloginSettingLeftBehind)
	add(u.dropped, constants.ReloginSettingNotInherited)
	add(slices.DeleteFunc(slices.Clone(u.lost), func(pointer string) bool { return slices.Contains(u.dropped, pointer) }), constants.ReloginSettingFollowsShared)
	return settings
}
