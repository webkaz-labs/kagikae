package overview

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/command"
)

const paletteButtonKey = "command-palette-open"

func (a *App) openCommandPalette(opener string) {
	a.paletteOpener = opener
	a.palette.Open = true
}

func (a *App) commandPalette(c *ui.Context, background OverviewBackground, showAccounts, canReviewRelogin bool) {
	if a.closed || a.quickSwitchOpen {
		a.palette.Open = false
	} else if !a.palette.Open && !c.FocusTakesText() && c.Shortcut(ui.Cmd, ui.KeyK) && !c.ShortcutRepeated() {
		a.openCommandPalette(ui.FocusedValue(c, &a.focusTarget))
	}
	var items []command.Item
	if a.palette.Open {
		c.Root().ObserveInput(func(event ui.InputEvent) {
			if event.Kind == ui.InputPointerDown {
				a.paletteRepeatEnter = false
			} else if event.Kind == ui.InputKeyDown && event.Key == ui.KeyEnter {
				a.paletteRepeatEnter = event.Repeat
			}
		})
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
		project := command.Item{ID: "project", Title: a.text("managementProject"), Disabled: !a.managementEnabled()}
		if project.Disabled {
			project.Detail = a.text("managementUnconnected")
		}
		items = append(items, project, command.Item{ID: "activity", Title: a.text("activityAction"), Disabled: !a.ActivityEnabled()})
		if showAccounts && canReviewRelogin {
			items = append(items, command.Item{ID: "relogin", Title: a.text("commandReviewRelogin")})
		}
		if showAccounts {
			blocked := a.quickSwitchDisabledReason()
			for _, row := range a.visibleAccounts() {
				if target, ok := a.switchTargetForAccount(row, false); ok {
					items = append(items, command.Item{
						ID:       "switch:" + row.key(),
						Title:    target.Account + a.separator() + target.Tool + a.separator() + a.text("commandReviewSwitch"),
						Keywords: a.text("commandSwitchKeywords"), Detail: blocked, Disabled: blocked != "",
					})
				}
			}
		}
	}
	query := a.palette.Query
	var id string
	var chosen bool
	if a.palette.Open {
		t := *c.Theme()
		t.Background, _ = overviewRaisedSurface(c, background)
		ui.Themed(c.Key("command-palette-theme"), &t).Background(ui.Transparent).Children(func() {
			id, chosen = a.paletteDialog(c, items)
		})
	} else {
		id, chosen = a.paletteDialog(c, items)
	}
	repeated := a.paletteRepeatEnter
	a.paletteRepeatEnter = false
	if !chosen {
		return
	}
	if repeated {
		// The input method may have consumed the first Enter to commit text.
		a.palette.Open, a.palette.Query = true, query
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
	case "project":
		a.requestManagement(managementProject)
	case "activity":
		a.requestActivity()
	case "settings":
		a.requestAppSettings()
	case "relogin":
		a.openReloginOverview()
	}
}
