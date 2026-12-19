package overview

import (
	"maps"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
)

// radioHelpIndent is the indent, in spaces, that puts a radio's help line
// under its label rather than under the radio mark.
const radioHelpIndent = 5.5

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
	row := c.Key("settings-menu-bar-quota-row")
	t := row.Theme()
	var status func()
	if a.menuBarQuotaNotice != "" {
		status = func() {
			ui.Text(row, a.text(a.menuBarQuotaNotice)).MinWidth(0).FontSize(t.Rem(.85)).
				TextColor(t.TextMuted).Role(ui.RoleStatus)
		}
	}
	settingsRow(row, label, 2, status, func() {
		ui.Column(row).MinWidth(0).FillWidth().AlignItems(ui.Start).Gap(t.Space(1)).Children(func() {
			ui.RadioGroup(row, func() {
				for _, option := range [...]struct {
					mode menuBarQuotaMode
					key  string
				}{
					{menuBarQuotaLogo, "menuBarQuotaLogo"},
					{menuBarQuotaActive, "menuBarQuotaActive"},
					{menuBarQuotaFixed, "menuBarQuotaFixed"},
				} {
					key := "settings-menu-bar-quota:" + string(option.mode)
					help := a.text(option.key + ":help")
					ui.Radio(row.Key(key), &mode, option.mode, a.text(option.key)).
						Description(help).FocusBind(&a.managementFocusTarget, key).OnChange(func() {
						a.menuBarQuotaDraft = ""
						if mode == menuBarQuotaLogo {
							a.setMenuBarQuotaTarget(menuBarQuotaTarget{Mode: mode})
						} else if mode != current.Mode {
							a.menuBarQuotaDraft = mode
						}
					})
					// The line sits under its radio, indented past the radio mark.
					ui.Text(row.Key(key+":help"), help).MinWidth(0).FontSize(t.Rem(.8)).TextColor(t.TextMuted).
						Padding(0, 0, 0, t.Space(radioHelpIndent)).AccessHidden(true)
				}
			}).Label(label)
			if mode == menuBarQuotaActive || mode == menuBarQuotaFixed {
				a.menuBarQuotaPicker(row, mode, current)
				if mode == current.Mode {
					a.menuBarQuotaDisplaySettings(row)
				}
			}
		})
	})
}

func (a *App) menuBarQuotaDisplaySettings(c *ui.Context) {
	remaining, colored := a.menuBarQuotaRemaining, a.menuBarQuotaColored
	ui.Row(c).FillWidth().Wrap().GapX(c.Theme().Space(5)).GapY(c.Theme().Space(.5)).Children(func() {
		for _, group := range [...]struct {
			label   string
			state   *bool
			options [2]string
			save    func(bool)
		}{
			{"menuBarQuotaBarMode", &remaining, [2]string{"menuBarQuotaUsed", "menuBarQuotaRemaining"}, a.setMenuBarQuotaRemaining},
			{
				"menuBarQuotaStyle", &colored,
				[2]string{"menuBarQuotaMonochrome", "menuBarQuotaColor"},
				func(value bool) { a.saveMenuBarQuota(a.menuBarQuotaTarget, value) },
			},
		} {
			ui.RadioGroup(c.Key(group.label), func() {
				for i, key := range group.options {
					ui.Radio(c.Key(key), group.state, i == 1, a.text(key)).
						FocusBind(&a.managementFocusTarget, key).
						OnChange(func() { group.save(*group.state) })
				}
			}).Row().Wrap().Label(a.text(group.label))
		}
	})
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
			if !hiddenTools[tool] {
				add(menuBarQuotaTarget{Mode: mode, Tool: tool})
			}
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
	ui.Select(c.Key(pickerKey), &selected, options).MinWidth(0).MaxWidth(c.Theme().Rem(24)).Label(label).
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
