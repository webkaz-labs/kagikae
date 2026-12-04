package overview

import (
	"encoding/json"
	"fmt"
	"runtime"
	"strings"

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
	if a.overviewAppearancePrefs != nil {
		a.overviewAppearanceControls(c)
	}
	ui.Divider(c)
	busy := a.mutationRunning() || a.collectionBusy
	ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
		ui.Text(c, a.text("overviewSource")).Bold()
		ui.Text(c, a.overviewSourceLabel()).FontSize(t.Rem(.85)).TextColor(t.TextMuted)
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
	if a.Reader != nil && (runtime.GOOS == "darwin" || runtime.GOOS == "linux") {
		a.claudeStatuslineSettings(c.Key("settings-claude-statusline"))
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

func (a *App) overviewAppearanceControls(c *ui.Context) {
	t := c.Theme()
	label := a.text("overviewAppearance")
	ui.Text(c, label).Bold()
	current := a.OverviewBackground()
	selected := current
	ui.RadioGroup(c, func() {
		for _, background := range overviewBackgrounds {
			key := "overviewAppearance:" + string(background)
			description := a.text(key + ":help")
			ui.Radio(c.Key(key), &selected, background, a.text(key)).
				Description(description).Tooltip(description).FocusBind(&a.managementFocusTarget, key).
				OnChange(func() { a.setOverviewBackground(selected) })
		}
	}).Row().Wrap().Label(label)
	ui.Row(c).AlignItems(ui.Center).Gap(t.Space(1.5)).Children(func() {
		overviewAppearanceSample(c, current)
		ui.Text(c, a.text("overviewAppearance:"+string(current)+":help")).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
	})
	if a.overviewAppearanceNotice != "" {
		ui.Text(c, a.text(a.overviewAppearanceNotice)).FillWidth().Role(ui.RoleStatus)
	}
}

func overviewAppearanceSample(c *ui.Context, background OverviewBackground) {
	ink, shade := ui.Hex("#262c38"), ui.Hex("#f4f5f7")
	switch background {
	case OverviewTranslucent:
		shade = ui.RGBA(255, 255, 255, .59)
	case OverviewWhiteText:
		ink, shade = ui.Hex("#ffffff"), ui.RGBA(13, 18, 28, .87)
	case OverviewGlass:
		ink, shade = ui.Hex("#ffffff"), ui.RGBA(13, 18, 28, .58)
	}
	ui.Box(c).Size(40, 22).Radius(5).Clip().AccessHidden(true).
		LinearGradient(ui.LinearGradient{From: ui.Hex("#5778a8"), To: ui.Hex("#c2a7c7"), Angle: 145}).
		Children(func() {
			ui.Box(c).Fill().Center().Background(shade).Children(func() {
				ui.Text(c, "Aa").Bold().FontSize(12).TextColor(ink)
			})
		})
}

func (a *App) claudeStatuslineSettings(c *ui.Context) {
	t := c.Theme()
	ui.Divider(c)
	section := ui.Column(c).FillWidth().Gap(t.Space(1))
	open := ui.Local(section, "open", func() bool { return false })
	section.Children(func() {
		disclosure := ui.CollapsibleBase(c, open)
		label := a.text("claudeStatuslineSettings")
		trigger := disclosure.Trigger.Label(label).FillWidth().AlignItems(ui.Center).Gap(t.Space(1)).Radius(t.Radius).
			FocusBind(&a.managementFocusTarget, "settings-claude-statusline")
		if trigger.Hovered() {
			trigger.Background(t.SurfaceHover)
		}
		trigger.Children(func() {
			ui.Icon(c, actionIcons["back"]).Size(12, 12).Rotate(180 + 90*disclosure.Progress()).AccessHidden(true)
			ui.Text(c, label).Bold()
		})
		disclosure.Panel(func() {
			feedback := ui.Local(ui.Text(c, a.text("claudeStatuslineHint")).FillWidth().FontSize(t.Rem(.8)), "copy", func() string { return "" })
			binary := a.Reader.binary
			actionButton(c.Key("copy-claude-statusline"), "copy", a.text("claudeStatuslineCopy"), true).
				OnClick(func() {
					// Claude executes the command as shell text. Quote the configured path as one literal word.
					command := "'" + strings.ReplaceAll(binary, "'", "'\"'\"'") + "' statusline claude"
					snippet, _ := json.MarshalIndent(map[string]map[string]string{
						"statusLine": {"type": "command", "command": command},
					}, "", "  ")
					c.WriteClipboardThen(string(snippet), func(err error) {
						*feedback = "claudeStatuslineCopied"
						if err != nil {
							*feedback = "claudeStatuslineCopyFailed"
						}
					})
				})
			if *feedback != "" {
				ui.Text(c, a.text(*feedback)).FillWidth().FontSize(t.Rem(.8)).Role(ui.RoleStatus)
			}
		}).FillWidth().Gap(t.Space(1))
	})
}

func (a *App) collectionSettingsControls(c *ui.Context, busy bool) {
	t := c.Theme()
	ui.Divider(c)
	policy, helpLabel, helpText := "collectionPolicy", "collectionForecastHelp", "conditionalPace"
	localOnly := a.localQuotaOnly()
	if localOnly {
		policy, helpLabel, helpText = "collectionLocalPolicy", "collectionLocalHelp", "forecastLocalOnly"
	}
	heading := ui.Row(c.Key("collection-heading")).FillWidth().AlignItems(ui.Center).Gap(t.Space(1))
	helpOpen := ui.Local(heading, "forecast-help", func() bool { return false })
	heading.Children(func() {
		ui.Text(c, a.text("collectionSettings")).Bold().Role(ui.RoleHeading).Level(2)
		help := ui.Button(c.Key("collection-forecast-help"), "").Label(a.text(helpLabel)).
			Role(ui.RoleDisclosure).Expanded(*helpOpen).Padding(t.Space(1.5)).Tooltip(a.text(helpText)).
			OnClick(func() { *helpOpen = !*helpOpen }).Children(func() {
			ui.Icon(c, actionIcons["info"]).Size(16, 16).AccessHidden(true)
		})
		if *helpOpen {
			help.OnShortcut(0, ui.KeyEscape, func() { *helpOpen = false })
		}
	})
	if *helpOpen {
		ui.Text(c, a.text(helpText)).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
	}
	enabled := a.collectionActive()
	action := "collectionStart"
	if enabled {
		action = "collectionStop"
	}
	sharedSupported, sharedTarget := a.Collector.codexSharedFileChoice()
	sharedActive := a.activeSharedCodexAccount()
	liveSupported, selected := a.Collector.codexLiveFileChoice()
	showLive := liveSupported && (selected || sharedActive == "" && sharedTarget == "")
	showShared := sharedSupported && (sharedActive != "" || sharedTarget != "")
	if showLive {
		hint := a.text("collectionCodexLiveFileHelp")
		if enabled {
			hint += " " + a.text("collectionCodexLiveFileStopFirst")
		}
		ui.Checkbox(c.Key("settings-codex-live-file"), &selected, a.text("collectionCodexLiveFile")).
			Disabled(busy || enabled).Description(hint).Tooltip(hint).
			FocusBind(&a.managementFocusTarget, "settings-codex-live-file").OnChange(func() {
			if !a.closed && !a.collectionActive() && !a.collectionBusy && !a.mutationRunning() {
				a.Collector.selectCodexLiveFile(selected)
			}
		})
		if selected {
			status := a.text("selectionUnknown")
			if a.isolatedSelections != nil {
				status = a.text("collectionCodexSelectionNone")
				if account := a.isolatedSelections["codex"]; account != "" {
					status = fmt.Sprintf(a.text("collectionCodexSelectionRecorded"), account)
				}
			}
			ui.Text(c, status).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted).Role(ui.RoleStatus)
		}
	}
	if showShared {
		target := sharedTarget
		if target == "" {
			target = sharedActive
		}
		selected := sharedTarget != ""
		hint := a.text("collectionCodexSharedFileHelp")
		if enabled {
			hint += " " + a.text("collectionCodexLiveFileStopFirst")
		}
		ui.Checkbox(c.Key("settings-codex-shared-file"), &selected, fmt.Sprintf(a.text("collectionCodexSharedFile"), target)).
			Disabled(busy || enabled).Description(hint).Tooltip(hint).
			FocusBind(&a.managementFocusTarget, "settings-codex-shared-file").OnChange(func() {
			if a.closed || a.collectionActive() || a.collectionBusy || a.mutationRunning() {
				return
			}
			if !selected {
				a.Collector.selectCodexSharedFile("")
			} else if target == a.activeSharedCodexAccount() {
				a.Collector.selectCodexSharedFile(target)
			}
		})
		if sharedTarget != "" && sharedActive != sharedTarget {
			ui.Text(c, a.text("collectionCodexSharedSelectionChanged")).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted).Role(ui.RoleStatus)
		}
	}
	ui.Row(c).FillWidth().Wrap().Gap(t.Space(2)).Children(func() {
		actionButton(c.Key("settings-collection"), "activity", a.text(action), true).Disabled(busy).OnClick(func() { a.SetCollectionEnabled(!enabled) })
		if !localOnly {
			actionButton(c.Key("settings-clear"), "close", a.text("collectionClear"), true).Disabled(busy).OnClick(func() { a.confirmClearHistory = true })
		}
	})
	if enabled && (showLive || showShared) {
		ui.Text(c, a.text("collectionCodexLiveFileStopFirst")).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
	}
	ui.Text(c, a.text(policy)).FillWidth().FontSize(t.Rem(.85))
	if localOnly {
		return
	}
	if busy {
		a.confirmClearHistory = false
	}
	if ui.AlertDialog(c, &a.confirmClearHistory, a.text("confirmHistoryTitle"), a.text("confirmHistoryBody"), a.text("deleteHistory"), a.text("cancelSettings")) == 0 {
		a.ClearCollection()
	}
}

func (a *App) activeSharedCodexAccount() string {
	mode, shared, _ := recordedGlobalSelection(a.Accounts, "codex")
	if mode == "shared" && pinAccountName(shared) {
		return shared
	}
	return ""
}

func (a *App) collectionActive() bool {
	return a.collectionEnabled && a.collectionState != "demo"
}
