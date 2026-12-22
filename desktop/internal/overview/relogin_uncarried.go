package overview

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
)

// uncarriedSetting is one kind of Claude setting a re-login does not carry into the
// new login's store (docs/CLI.md § Claude shared-config relogin).
type uncarriedSetting struct {
	Kind    string `json:"kind"`
	Count   int    `json:"count"`
	Outcome string `json:"outcome"`
}

// uncarriedOutcomes are the outcomes the app has words for, in the order shown.
var uncarriedOutcomes = []string{"left_behind", "not_inherited", "follows_shared"}

// uncarriedSettingsView says, by kind and count, which Claude settings the re-login
// does not carry and what to do about them. It holds nothing back.
func (a *App) uncarriedSettingsView(c *ui.Context, action *browserRelogin) {
	var notices []notice
	for _, outcome := range uncarriedOutcomes {
		var kinds []string
		for _, setting := range action.uncarried {
			if setting.Outcome != outcome || setting.Count < 1 {
				continue
			}
			kind := a.text("reloginSetting:" + setting.Kind)
			if kind == "" {
				kind = a.text("reloginSettingOther")
			}
			if setting.Count > 1 {
				kind = fmt.Sprintf(a.text("reloginSettingCount"), kind, setting.Count)
			}
			kinds = append(kinds, kind)
		}
		if len(kinds) > 0 {
			notices = append(notices, notice{text: fmt.Sprintf(a.text("reloginUncarried:"+outcome), strings.Join(kinds, a.listComma())), level: noticeInfo})
		}
	}
	if len(notices) > 0 {
		ui.Column(c.Key("relogin-uncarried")).FillWidth().Role(ui.RoleStatus).Children(func() {
			if action.status == "reloginBrowserClaudeApplied" {
				// The applied report carries none, so these are the preview's.
				ui.Text(c, a.text("reloginUncarriedChecked")).FillWidth().FontSize(c.Theme().Rem(.8)).TextColor(c.Theme().TextMuted)
			}
			a.noticeBand(c, notices)
		})
	}
}
