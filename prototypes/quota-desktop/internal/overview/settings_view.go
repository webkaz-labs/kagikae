package overview

import (
	"fmt"

	"github.com/egoist/mygo/ui"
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
	ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
		ui.Text(c, a.text("overviewSource")).Bold()
		source := "demoCompact"
		if a.live || a.cliIntent {
			source = "liveCompact"
		}
		ui.Text(c, a.text(source)).FontSize(t.Rem(.85)).TextColor(t.TextMuted)
	})
	busy := a.switchApplying || a.collectionBusy
	if a.cliIntent || a.live || a.managementCLI {
		ui.Button(c.Key("settings-demo"), a.text("useDemo")).Disabled(busy).OnClick(func() { a.refresh(false) })
	}
	if !a.live && (a.LiveSource != nil || a.Reader != nil) {
		ui.Button(c.Key("settings-cli"), a.text("readCompact")).Disabled(a.loading || busy).OnClick(func() { a.refresh(true) })
	}
	if a.Collector == nil {
		return
	}
	ui.Divider(c)
	ui.Text(c, a.text("collectionSettings")).Bold()
	ui.Text(c, a.text("collectionPolicy")).FillWidth().FontSize(t.Rem(.85))
	enabled := a.collectionEnabled && a.collectionState != "demo"
	action := "collectionStart"
	if enabled {
		action = "collectionStop"
	}
	ui.Row(c).FillWidth().Wrap().Gap(t.Space(2)).Children(func() {
		ui.Button(c.Key("settings-collection"), a.text(action)).Disabled(busy).OnClick(func() { a.SetCollectionEnabled(!enabled) })
		ui.Button(c.Key("settings-clear"), a.text("collectionClear")).Disabled(busy).OnClick(func() { a.confirmClearHistory = true })
	})
	ui.Text(c, a.text("conditionalPace")).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
	if busy {
		a.confirmClearHistory = false
	}
	if ui.AlertDialog(c, &a.confirmClearHistory, a.text("confirmHistoryTitle"), a.text("confirmHistoryBody"), a.text("deleteHistory"), a.text("cancelSettings")) == 0 {
		a.ClearCollection()
	}
}
