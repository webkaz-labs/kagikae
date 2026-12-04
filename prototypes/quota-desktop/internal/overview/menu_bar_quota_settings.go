package overview

import (
	"maps"
	"slices"

	"github.com/egoist/mygo/ui"
)

func (a *App) menuBarQuotaSettings(c *ui.Context) {
	if a.menuBarQuotaPrefs == nil {
		return
	}
	label := a.text("menuBarQuota")

	current := a.menuBarQuotaTarget
	selected := a.menuBarQuotaTargetLabel(current)
	options := []string{a.text("menuBarQuotaLogo")}
	targets := map[string]menuBarQuotaTarget{
		options[0]: {Mode: menuBarQuotaLogo},
	}
	add := func(target menuBarQuotaTarget) {
		label := a.menuBarQuotaTargetLabel(target)
		if _, exists := targets[label]; !exists {
			options = append(options, label)
			targets[label] = target
		}
	}
	for _, tool := range slices.Sorted(maps.Keys(tools)) {
		add(menuBarQuotaTarget{Mode: menuBarQuotaActive, Tool: tool})
	}
	for _, row := range visible(a.Accounts, "") {
		target := menuBarQuotaTarget{Mode: menuBarQuotaFixed, Tool: row.Tool, Account: row.Name}
		if target.valid() {
			add(target)
		}
	}
	add(current)
	t := c.Theme()
	ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
		ui.Text(c, label).Bold()
		ui.Select(c.Key("settings-menu-bar-quota"), &selected, options).Grow(1).MaxWidth(t.Space(90)).Label(label).
			FocusBind(&a.managementFocusTarget, "settings-menu-bar-quota").Tooltip(a.MenuBarQuota().Description).
			OnChange(func() { a.setMenuBarQuotaTarget(targets[selected]) })
	})
	if a.menuBarQuotaNotice != "" {
		ui.Text(c, a.text(a.menuBarQuotaNotice)).FillWidth().Role(ui.RoleStatus)
	}
}

func (a *App) menuBarQuotaTargetLabel(target menuBarQuotaTarget) string {
	switch target.Mode {
	case menuBarQuotaActive:
		return a.text("menuBarQuotaActive") + " · " + target.Tool
	case menuBarQuotaFixed:
		return a.text("menuBarQuotaFixed") + " · " + target.Tool + "/" + target.Account
	default:
		return a.text("menuBarQuotaLogo")
	}
}
