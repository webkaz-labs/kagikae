package overview

import "github.com/egoist/mygo/ui"

func (a *App) overviewUpdateControls(c *ui.Context, showRelogin bool, candidates []Account) {
	t := c.Theme()
	label := a.text("commandPalette")
	palette := ui.ButtonBase(c.Key(paletteButtonKey)).Label(label).Tooltip(label).
		Height(overviewActionSize).AlignItems(ui.Center).Gap(t.Space(.25)).Padding(0, t.Space(.75)).TextColor(t.TextMuted).
		FocusBind(&a.focusTarget, paletteButtonKey).KeyShortcuts(ui.Cmd, ui.KeyK).
		HandleInput(ignoreRepeatedActivation).OnClick(func() { a.openCommandPalette(paletteButtonKey) })
	palette.Children(func() {
		mark := ui.Box(c).Size(24, 24).Center().AccessHidden(true)
		iconActionFeedback(c, mark, palette, ui.Transparent)
		mark.Children(func() { ui.Icon(c, actionIcons["palette"]).Size(16, 16) })
		ui.Text(c, ui.ShortcutText(ui.Cmd, ui.KeyK)).FontSize(t.Rem(.72)).AccessHidden(true)
	})
	readCLI := a.cliIntent || a.live
	name := "refresh"
	switch {
	case a.cliIntent && !a.live:
		name = "readCompact"
	case readCLI:
		name = "refreshLive"
	}
	if showRelogin {
		a.reloginOverviewToggle(c, candidates)
	}
	a.overviewRefreshAction(c.Key("refresh"), a.text(name), readCLI, true)
	if !readCLI && (a.LiveSource != nil || a.Reader != nil) {
		a.overviewRefreshAction(c.Key("live"), a.text("readCompact"), true, false)
	}
}

func (a *App) overviewRefreshAction(c *ui.Context, label string, readCLI, primary bool) {
	t := c.Theme()
	help := label
	if readCLI {
		switch {
		case a.localQuotaOnly():
			help = a.text("localQuotaReadHint")
		case a.watchOwnsRefresh():
			help = a.text("watchRefreshHint")
		case !a.forecastOpen:
			help = a.text("cacheHint") + "\n" + a.text("cacheCompact")
		default:
			help = label + "\n" + a.text("cacheHint")
		}
	}
	if primary {
		source := a.overviewSourceLabel() + " / " + a.text("usedCompact")
		if a.Collector != nil {
			source += " · " + a.collectionStatus()
		}
		help = source + "\n" + help
	}
	pending := a.loading || a.overviewPending
	icon, color, status := "refresh", t.TextMuted, ""
	role := ui.RoleStatus
	if !primary {
		icon = "sessions"
	} else {
		switch {
		case a.overviewPending:
			status = a.text("overviewPending")
		case a.loading && a.watchRefreshPending:
			status = a.text("loadingWatchRefresh")
		case a.loading:
			status = a.text("loading")
		case a.failed:
			key := "failure"
			if a.cliIntent && !a.live {
				key = "initialFailure"
			}
			icon, color, status, role = "warning", t.Danger, a.text(key), ui.RoleAlert
		case a.accountPartial && a.live:
			icon, color, status = "info", t.Warning, a.text("partial")
		}
	}
	if primary && pending {
		icon, color = "clock", t.Accent
	}
	if c.Preferences().HighContrast {
		color = t.Text
	}
	button := ui.ButtonBase(c).Label(label).Description(help).Tooltip(help).Size(overviewActionSize, overviewActionSize).
		Shrink(0).Center().Radius(overviewActionSize / 2).TextColor(color).
		Disabled(a.loading || a.mutationRunning() || a.collectionBusy).OnClick(func() { a.refresh(readCLI) })
	if status != "" {
		detail := status + "\n" + help
		button.Description(detail).Tooltip(detail)
	}
	rest := ui.Transparent
	if pending && primary {
		rest = t.SurfaceHover
	}
	iconActionFeedback(c, button, button, rest)
	button.Children(func() { ui.Icon(c, actionIcons[icon]).Size(18, 18).AccessHidden(true) })
	if status != "" {
		ui.Box(c).Absolute().Size(1, 1).Role(role).Label(status)
	}
}
