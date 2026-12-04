package overview

import "github.com/egoist/mygo/ui"

func (a *App) overviewUpdateControls(c *ui.Context, showRelogin bool, candidates []Account) {
	t := c.Theme()
	palette := actionButton(c.Key(paletteButtonKey), "palette", a.text("commandPalette"), false).
		Height(overviewActionSize).Gap(t.Space(.5)).TextColor(t.TextMuted).
		FocusBind(&a.focusTarget, paletteButtonKey).KeyShortcuts(ui.Cmd, ui.KeyK).
		HandleInput(ignoreRepeatedActivation).OnClick(func() { a.openCommandPalette(paletteButtonKey) })
	palette.Children(func() {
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
	if button.Hovered() || pending && primary {
		button.Background(t.SurfaceHover)
	}
	if c.Preferences().HighContrast {
		button.Border(1, t.Text)
	}
	button.Children(func() { ui.Icon(c, actionIcons[icon]).Size(18, 18).AccessHidden(true) })
	if status != "" {
		ui.Box(c).Absolute().Size(1, 1).Role(role).Label(status)
	}
}
