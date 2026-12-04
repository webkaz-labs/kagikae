package overview

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/command"
)

func (a *App) commandPalette(c *ui.Context, showAccounts, canReviewRelogin bool) {
	if c.WindowHidden() || a.quickSwitchOpen {
		a.palette.Open = false
	} else if !a.palette.Open && !c.FocusTakesText() && c.Shortcut(ui.Cmd, ui.KeyK) && !c.ShortcutRepeated() {
		a.palette.Open = true
		a.paletteOpener = ui.FocusedValue(c, &a.focusTarget)
	}
	var items []command.Item
	if a.palette.Open {
		a.palette.Label = a.text("commandPalette")
		a.palette.Placeholder = a.text("commandSearch")
		a.palette.EmptyText = a.text("commandEmpty")
		a.palette.Height = 192
		if showAccounts {
			items = append(items, command.Item{ID: "outlook", Title: a.text("forecastOverview")})
		}
		if a.Manage != nil {
			if a.managementEnabled() {
				items = append(items, command.Item{ID: "sessions", Title: a.text("sessionsAction")})
				if showAccounts {
					items = append(items, command.Item{ID: "accounts", Title: a.text("accounts")})
				}
			}
			items = append(items, command.Item{ID: "settings", Title: a.text("settingsAction")})
		}
		if showAccounts && canReviewRelogin {
			items = append(items, command.Item{ID: "relogin", Title: a.text("commandReviewRelogin")})
		}
		if showAccounts {
			blocked := a.quickSwitchDisabledReason()
			for _, row := range a.visibleAccounts() {
				if target, ok := a.switchTargetForAccount(row, false); ok {
					items = append(items, command.Item{
						ID:       "switch:" + row.key(),
						Title:    target.Account + " · " + target.Tool + " · " + a.text("commandReviewSwitch"),
						Keywords: a.text("commandSwitchKeywords"), Detail: blocked, Disabled: blocked != "",
					})
				}
			}
		}
	}
	id, chosen := command.Palette(c, &a.palette, items)
	if !chosen {
		return
	}
	if key, ok := strings.CutPrefix(id, "switch:"); ok {
		if a.quickSwitchDisabledReason() == "" && a.startQuickSwitch(key) {
			a.quickSwitchReturnFocus = a.paletteOpener
			if a.quickSwitchReturnFocus == "" {
				a.quickSwitchReturnFocus = "account-search"
			}
		}
		return
	}
	switch id {
	case "outlook":
		a.toggleForecast()
	case "sessions":
		a.requestSessions()
	case "accounts":
		a.requestManagement(managementAccount)
	case "settings":
		a.requestAppSettings()
	case "relogin":
		a.openReloginOverview()
	}
}
