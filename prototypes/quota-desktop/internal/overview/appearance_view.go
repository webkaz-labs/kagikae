package overview

import "github.com/egoist/mygo/ui"

func (a *App) overviewAppearanceControls(c *ui.Context) {
	t := c.Theme()
	label := a.text("overviewAppearance")
	current := a.OverviewBackground()
	settingsRow(c.Key("settings-overview-appearance-row"), label, 2, func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(1.5)).Children(func() {
			overviewAppearanceSample(c, current)
			ui.Text(c, a.text("overviewAppearance:"+string(current)+":help")).Grow(1).MinWidth(0).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
		})
		if a.overviewAppearanceNotice != "" {
			ui.Text(c, a.text(a.overviewAppearanceNotice)).FillWidth().Role(ui.RoleStatus)
		}
	}, func() {
		selected := current
		ui.RadioGroup(c, func() {
			for _, background := range overviewBackgrounds {
				key := "overviewAppearance:" + string(background)
				description := a.text(key + ":help")
				ui.Radio(c.Key(key), &selected, background, a.text(key)).
					Description(description).Tooltip(description).FocusBind(&a.managementFocusTarget, key).
					OnChange(func() { a.setOverviewBackground(selected) })
			}
		}).FillWidth().Row().Wrap().Label(label)
	})
}

func overviewAppearanceSample(c *ui.Context, background OverviewBackground) {
	t := overviewTheme(c, background)
	shade := t.Background
	switch background {
	case OverviewTranslucent:
		shade = t.Surface.Alpha(.59)
	case OverviewWhiteText:
		shade = overviewDarkBackground()
	case OverviewGlass:
		shade = t.Background.Alpha(.82)
	}
	ui.Box(c).Size(40, 22).Radius(5).Clip().AccessHidden(true).
		LinearGradient(ui.LinearGradient{From: ui.Hex("#5778a8"), To: ui.Hex("#c2a7c7"), Angle: 145}).
		Children(func() {
			ui.Box(c).Fill().Center().Background(shade).Children(func() {
				ui.Text(c, "Aa").Bold().FontSize(12).TextColor(t.Text)
			})
		})
}
