package overview

import (
	"maps"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
)

func (a *App) menuBarQuotaSettings(c *ui.Context) {
	if a.menuBarQuotaPrefs == nil {
		return
	}
	label := a.text("menuBarQuota")
	current := a.menuBarQuotaTarget
	mode := current.Mode
	if a.menuBarQuotaDraft != "" {
		mode = a.menuBarQuotaDraft
	}
	t := c.Theme()
	ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
		ui.Text(c, label).Bold()
		ui.RadioGroup(c, func() {
			for _, option := range [...]struct {
				mode menuBarQuotaMode
				key  string
			}{
				{menuBarQuotaLogo, "menuBarQuotaLogo"},
				{menuBarQuotaActive, "menuBarQuotaActive"},
				{menuBarQuotaFixed, "menuBarQuotaFixed"},
			} {
				key := "settings-menu-bar-quota:" + string(option.mode)
				ui.Radio(c.Key(key), &mode, option.mode, a.text(option.key)).
					FocusBind(&a.managementFocusTarget, key).OnChange(func() {
					a.menuBarQuotaDraft = ""
					if mode == menuBarQuotaLogo {
						a.setMenuBarQuotaTarget(menuBarQuotaTarget{Mode: mode})
					} else if mode != current.Mode {
						a.menuBarQuotaDraft = mode
					}
				})
			}
		}).Row().Wrap().Label(label)
	})
	if mode == menuBarQuotaActive || mode == menuBarQuotaFixed {
		a.menuBarQuotaPicker(c, mode, current)
	}
	if a.menuBarQuotaNotice != "" {
		ui.Text(c, a.text(a.menuBarQuotaNotice)).FillWidth().Role(ui.RoleStatus)
	}
}

func (a *App) menuBarQuotaPicker(c *ui.Context, mode menuBarQuotaMode, current menuBarQuotaTarget) {
	label := a.text("chooseAccount")
	if mode == menuBarQuotaActive {
		label = a.text("menuBarQuotaChooseTool")
	}
	var options []string
	targets := map[string]menuBarQuotaTarget{}
	add := func(target menuBarQuotaTarget) {
		name := a.menuBarQuotaTargetLabel(target)
		if _, exists := targets[name]; !exists {
			options = append(options, name)
			targets[name] = target
		}
	}
	if mode == menuBarQuotaActive {
		for _, tool := range slices.Sorted(maps.Keys(tools)) {
			add(menuBarQuotaTarget{Mode: mode, Tool: tool})
		}
	} else {
		for _, row := range visible(a.Accounts, "") {
			target := menuBarQuotaTarget{Mode: mode, Tool: row.Tool, Account: row.Name}
			if target.valid() {
				add(target)
			}
		}
	}
	selected := label
	if mode == current.Mode {
		selected = a.menuBarQuotaTargetLabel(current)
		add(current)
	}
	if len(options) == 0 {
		ui.Text(c, a.text("empty")).TextColor(c.Theme().TextMuted).Role(ui.RoleStatus)
		return
	}

	const key = "settings-menu-bar-quota-target"
	pickerKey := key + ":" + string(mode)
	if mode == menuBarQuotaFixed {
		// MyGo tracks the highlighted row by index. Close an open picker
		// when a refreshed account list changes which identity an index names.
		pickerKey += ":" + strings.Join(options, "\n")
	}
	ui.Select(c.Key(pickerKey), &selected, options).MaxWidth(c.Theme().Space(90)).Label(label).
		FocusBind(&a.managementFocusTarget, key).Tooltip(a.MenuBarQuota().Description).
		OnChange(func() {
			if target, ok := targets[selected]; ok {
				a.setMenuBarQuotaTarget(target)
				if a.menuBarQuotaTarget == target {
					a.menuBarQuotaDraft = ""
				}
			}
		})
}

func (a *App) menuBarQuotaTargetLabel(target menuBarQuotaTarget) string {
	if target.Mode == menuBarQuotaFixed {
		return target.Tool + "/" + target.Account
	}
	if row, _ := a.menuBarQuotaAccount(target); row.Name != "" {
		return row.key()
	}
	return target.Tool
}
