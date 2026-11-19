package overview

import (
	"fmt"

	"github.com/egoist/mygo/ui"
)

type ShortcutStatus string

const (
	ShortcutRegistered ShortcutStatus = "shortcutRegistered"
	ShortcutAssigned   ShortcutStatus = "shortcutAssigned"
	ShortcutUnassigned ShortcutStatus = "shortcutUnassigned"
	ShortcutFailed     ShortcutStatus = "shortcutFailed"
	ShortcutWindowOnly ShortcutStatus = "shortcutWindowOnly"
)

func (a *App) appSettingsControls(c *ui.Context) {
	t := c.Theme()
	ui.Text(c, a.text("theme")).Bold()
	ui.RadioGroup(c, func() {
		for index, key := range []string{"system", "light", "dark"} {
			choice := ui.Radio(c.Key(key), &a.ThemeIndex, index, a.text(key))
			choice.FocusBind(&a.managementFocusTarget, fmt.Sprintf("settings-theme:%d", index))
			choice.OnChange(func() {
				if a.ThemeChanged != nil {
					a.ThemeChanged(index)
				}
			})
		}
	}).Row().Wrap().Label(a.text("theme"))
	ui.Divider(c)
	busy := a.switchApplying || a.collectionBusy
	ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
		ui.Text(c, a.text("overviewSource")).Bold()
		source := "demoCompact"
		if a.live || a.cliIntent {
			source = "liveCompact"
		}
		ui.Text(c, a.text(source)).FontSize(t.Rem(.85)).TextColor(t.TextMuted)
		if a.cliIntent || a.live || a.managementCLI {
			actionButton(c.Key("settings-demo"), "refresh", a.text("useDemo"), true).Disabled(busy).OnClick(func() { a.refresh(false) })
		}
		if !a.live && (a.LiveSource != nil || a.Reader != nil) {
			actionButton(c.Key("settings-cli"), "refresh", a.text("readCompact"), true).Disabled(a.loading || busy).OnClick(func() { a.refresh(true) })
		}
	})
	if a.Collector != nil {
		a.collectionSettingsControls(c, busy)
	}
	if a.ShortcutStatus != "" {
		ui.Divider(c)
		ui.Text(c, a.text("globalShortcut")).Bold()
		message := a.text(string(a.ShortcutStatus))
		if a.ShortcutStatus == ShortcutAssigned && a.ShortcutAssignedKeys != "" {
			message = fmt.Sprintf(a.text("shortcutAssignedKeys"), a.ShortcutAssignedKeys)
		}
		ui.Text(c, message).FillWidth().FontSize(t.Rem(.85)).Role(ui.RoleStatus)
	}
}

func (a *App) collectionSettingsControls(c *ui.Context, busy bool) {
	t := c.Theme()
	ui.Divider(c)
	ui.Text(c, a.text("collectionSettings")).Bold()
	enabled := a.collectionEnabled && a.collectionState != "demo"
	action := "collectionStart"
	if enabled {
		action = "collectionStop"
	}
	ui.Row(c).FillWidth().Wrap().Gap(t.Space(2)).Children(func() {
		actionButton(c.Key("settings-collection"), "activity", a.text(action), true).Disabled(busy).OnClick(func() { a.SetCollectionEnabled(!enabled) })
		actionButton(c.Key("settings-clear"), "close", a.text("collectionClear"), true).Disabled(busy).OnClick(func() { a.confirmClearHistory = true })
	})
	ui.Text(c, a.text("collectionPolicy")).FillWidth().FontSize(t.Rem(.85))
	ui.Text(c, a.text("conditionalPace")).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
	if busy {
		a.confirmClearHistory = false
	}
	if ui.AlertDialog(c, &a.confirmClearHistory, a.text("confirmHistoryTitle"), a.text("confirmHistoryBody"), a.text("deleteHistory"), a.text("cancelSettings")) == 0 {
		a.ClearCollection()
	}
}
