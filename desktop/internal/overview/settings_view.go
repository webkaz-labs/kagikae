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

func (a *App) settingsControls(c *ui.Context) {
	t := c.Theme()
	a.managementSurface(c, ui.Column(c.Key("appearance-group"))).Children(func() {
		settingsRow(c.Key("settings-appearance-row"), a.text("theme"), 2, nil, func() {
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
		})
		if a.overviewAppearancePrefs != nil {
			a.overviewAppearanceControls(c.Key("settings-overview-appearance"))
		}
		a.menuBarQuotaSettings(c.Key("settings-menu-bar"))
	})
	busy := a.mutationRunning() || a.collectionBusy
	a.managementSurface(c, ui.Column(c.Key("source-group"))).Children(func() {
		a.overviewSourceChoice(c.Key("settings-source-row"), busy)
		if a.Collector != nil {
			a.collectionSettingsControls(c, busy)
		}
	})
	statusline := a.Reader != nil && (runtime.GOOS == "darwin" || runtime.GOOS == "linux")
	if a.automaticRenewalAvailable() {
		a.managementSurface(c, ui.Column(c.Key("renewal-group"))).Children(func() { a.renewalSettings(c, busy) })
	}
	if statusline || a.ShortcutStatus != "" {
		a.managementSurface(c, ui.Column(c.Key("integration-group"))).Children(func() {
			if statusline {
				if a.persistentKaeUnavailable() && !a.automaticRenewalAvailable() {
					a.automaticRenewalFeedback(c, "persistentKaeSetup").Role(ui.RoleAlert).TextColor(t.Warning)
				}
				a.claudeStatuslineSettings(c.Key("settings-claude-statusline"))
			}
			if a.ShortcutStatus != "" {
				a.shortcutSettings(c)
			}
		})
	}
}

// overviewSourceChoice chooses between the CLI reading and the synthetic demo
// with both names visible, as two buttons that switch only when pressed: an
// arrow key must not discard the current readings. The button of the source
// that is not selected does what the former switch and read actions did; a
// source that cannot be chosen is disabled. With no source to choose, only the
// state shows.
func (a *App) overviewSourceChoice(c *ui.Context, busy bool) {
	t := c.Theme()
	cliSelected := a.cliIntent || a.live
	// Management can hold a CLI reading while the overview shows the demo.
	demoAvailable := cliSelected || a.managementCLI
	cliAvailable := !a.live && (a.LiveSource != nil || a.Reader != nil)
	choosable := demoAvailable || cliAvailable
	var status func()
	if !choosable || a.localQuotaOnly() {
		status = func() {
			ui.Text(c, a.overviewSourceLabel()).MinWidth(0).FontSize(t.Rem(.85)).TextColor(t.TextMuted).Role(ui.RoleStatus)
		}
	}
	label := a.text("overviewSource")
	settingsRow(c, label, 2, status, func() {
		if !choosable {
			return
		}
		choiceTrack(c, ui.Row(c.Key("settings-source-choice")).Role(ui.RoleGroup).Label(label)).Children(func() {
			a.sourceChoiceButton(c, "settings-cli", a.text("liveCompact"), cliSelected,
				!cliSelected && (a.loading || busy || !cliAvailable), func() { a.refresh(true) })
			a.sourceChoiceButton(c, "settings-demo", a.text("sourceChoiceDemo"), !cliSelected,
				cliSelected && busy, func() { a.refresh(false) })
		})
		if cliSelected && cliAvailable {
			// The CLI is the chosen source but has no reading yet (a failed or
			// pending read): the chosen button does nothing, so say how to retry.
			actionButton(c.Key("settings-cli-retry"), "refresh", a.text("readCompact"), true).
				Disabled(a.loading || busy).OnClick(func() { a.refresh(true) })
		}
		if !cliSelected && a.managementCLI {
			actionButton(c.Key("settings-demo-return"), "mark", a.text("useDemo"), true).
				Disabled(busy).OnClick(func() { a.refresh(false) })
		}
	})
}

// sourceChoiceButton is one button of the source choice. The selected one
// shows a check mark and is current; pressing it again does nothing.
func (a *App) sourceChoiceButton(c *ui.Context, key, label string, selected, disabled bool, switchTo func()) {
	button := ui.ButtonBase(c.Key(key)).Label(label).Disabled(disabled).
		FocusBind(&a.managementFocusTarget, key).HandleInput(ignoreRepeatedActivation).OnClick(func() {
		if !selected {
			switchTo()
		}
	})
	if selected {
		button.Current(ui.CurrentItem)
	}
	choiceOption(c, button, label, selected)
}

func settingsRow(c *ui.Context, label string, level int, status, controls func()) {
	settingsLine(c, func() { settingsRowDetails(c, label, level, status).FillWidth() }, controls)
}

// settingsLine lays out a settings row: its details, then its controls in the
// action column the other rows share at wide widths, or below at narrow ones.
func settingsLine(c *ui.Context, details, controls func()) {
	t := c.Theme()
	row := ui.Grid(c).FillWidth().Columns(1).AlignItems(ui.Center).GapX(t.Space(3)).GapY(t.Space(.5))
	if managementWideContent(c) {
		row.Columns(2)
	}
	row.Children(func() {
		details()
		ui.Row(c.Key("controls")).FillWidth().MinWidth(0).Wrap().AlignItems(ui.Center).Gap(t.Space(1)).Children(controls)
	})
}

func settingsIconRow(c *ui.Context, label string, level int, status, controls func()) {
	width, _ := c.Size()
	if managementWideContent(c) || width < 400 || c.Preferences().TextScale > 1 {
		settingsRow(c, label, level, status, controls)
		return
	}
	t := c.Theme()
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
		settingsRowDetails(c, label, level, status).Grow(1)
		ui.Row(c.Key("controls")).Shrink(0).AlignItems(ui.Center).Gap(t.Space(1)).Children(controls)
	})
}

func settingsRowDetails(c *ui.Context, label string, level int, status func()) ui.Element {
	return ui.Column(c.Key("details")).MinWidth(0).Gap(c.Theme().Space(.5)).Children(func() {
		heading := ui.Text(c, label).Bold().MinWidth(0).Role(ui.RoleHeading).Level(level)
		if level == 2 {
			// A group's own heading reads at the size of the other tabs' panels.
			heading.FontSize(c.Theme().Rem(panelHeadingRem))
		}
		if status != nil {
			status()
		}
	})
}

func settingsStatus(c *ui.Context, full, label, icon string, color ui.Color, role ui.Role) {
	settingsStatusRow(c, true, full, label, icon, color, role)
}

// settingsStatusRow is settingsStatus that fills the width or, inline, sits
// after a heading on its line.
func settingsStatusRow(c *ui.Context, fill bool, full, label, icon string, color ui.Color, role ui.Role) {
	t := c.Theme()
	row := ui.Row(c).MinWidth(0).AlignItems(ui.Start).Gap(t.Space(1)).Role(role).Label(full)
	if fill {
		row.FillWidth()
	} else {
		row.Shrink(1)
	}
	if label != full {
		row.Tooltip(full).Focusable()
	}
	row.Children(func() {
		ui.Icon(c, actionIcons[icon]).Size(t.Rem(1), t.Rem(1)).Shrink(0).TextColor(color).AccessHidden(true)
		text := ui.Text(c, label).Grow(1).MinWidth(0).FontSize(t.Rem(.85)).AccessHidden(true)
		if role == ui.RoleAlert {
			text.TextColor(color)
		}
	})
}

// settingsBrief is a short muted line with its full statement as its tooltip
// and accessibility description.
func settingsBrief(c *ui.Context, brief, full string) ui.Element {
	t := c.Theme()
	text := ui.Text(c, brief).FillWidth().MinWidth(0).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
	if brief != full {
		text.Description(full).Tooltip(full).Focusable()
	}
	return text
}

func (a *App) shortcutSettings(c *ui.Context) {
	t := c.Theme()
	label := a.text("globalShortcut")
	message := a.text(string(a.ShortcutStatus))
	if a.ShortcutStatus == ShortcutAssigned && a.ShortcutAssignedKeys != "" {
		message = fmt.Sprintf(a.text("shortcutAssignedKeys"), a.ShortcutAssignedKeys)
	}
	if a.ShortcutStatus == ShortcutRegistered || a.ShortcutStatus == ShortcutAssigned {
		a.settingsDisclosure(c.Key("settings-shortcut"), "settings-shortcut", label, message, nil, func() {
			ui.Text(c, message).FillWidth().FontSize(t.Rem(.85)).Role(ui.RoleStatus)
		})
		return
	}
	ui.Text(c, label).Bold().Role(ui.RoleHeading).Level(2)
	switch a.ShortcutStatus {
	case ShortcutFailed:
		settingsStatus(c, message, a.text("shortcutFailedBrief"), "warning", t.Warning, ui.RoleAlert)
	case ShortcutUnassigned:
		settingsStatus(c, message, a.text("shortcutUnassignedBrief"), "warning", t.Warning, ui.RoleAlert)
	default:
		settingsStatus(c, message, message, "info", t.TextMuted, ui.RoleStatus)
	}
}

func (a *App) renewalSettings(c *ui.Context, busy bool) {
	t := c.Theme()
	unavailable := a.persistentKaeUnavailable()
	ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(1)).Children(func() {
		ui.Text(c, a.text("automaticRenewal")).Bold().Role(ui.RoleHeading).Level(2)
		if !unavailable {
			ui.Box(c.Key("settings-renewal-scope")).Size(24, 24).Shrink(0).Center().Radius(t.Radius).
				Role(ui.RoleImage).Label(a.text("settingsRenewalHelp")).Tooltip(a.text("settingsRenewalScope")).Focusable().
				Children(func() {
					ui.Icon(c, actionIcons["info"]).Size(16, 16).TextColor(t.TextMuted).AccessHidden(true)
				})
		}
	})
	if unavailable {
		a.automaticRenewalFeedback(c, "persistentKaeSetup").Role(ui.RoleAlert).TextColor(t.Warning)
	}
	codex := a.codexRenewalSettings(c, busy)
	if codex && a.claudeRenewalShown() {
		_, edge := overviewRaisedSurface(c, a.effectiveOverviewBackground(c))
		ui.Divider(c).Background(edge)
	}
	a.claudeRenewalSettings(c, busy)
}

func (a *App) settingsDisclosure(c *ui.Context, focus, label, description string, actions, content func()) {
	t := c.Theme()
	section := ui.Column(c).FillWidth().Gap(t.Space(1))
	open := ui.Local(section, "open", func() bool { return false })
	section.Children(func() {
		header := ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(1))
		header.Children(func() {
			if content == nil {
				ui.Text(c, label).Bold().FontSize(t.Rem(panelHeadingRem)).Role(ui.RoleHeading).Level(2)
			} else {
				trigger := ui.ButtonBase(c).Role(ui.RoleDisclosure).Label(label).Description(description).Expanded(*open).
					AlignSelf(ui.Start).MaxWidthPercent(100).AlignItems(ui.Center).Padding(t.Space(1)).Gap(t.Space(1)).Radius(t.Radius).
					FocusBind(&a.managementFocusTarget, focus).HandleInput(ignoreRepeatedActivation).
					OnClick(func() { *open = !*open })
				if trigger.Hovered() {
					trigger.Background(t.SurfaceHover)
				}
				trigger.Children(func() {
					angle := float32(180)
					if *open {
						angle = -90
					}
					ui.Icon(c, actionIcons["back"]).Size(12, 12).Shrink(0).Rotate(angle).AccessHidden(true)
					ui.Text(c, label).FontSize(t.Rem(.85))
				})
			}
			if actions != nil {
				ui.Box(c).Grow(1)
				actions()
			}
		})
		if *open && content != nil {
			section.OnShortcut(0, ui.KeyEscape, func() {
				*open = false
				a.managementFocusTarget = focus
			})
			content()
		}
	})
}

func (a *App) claudeStatuslineSettings(c *ui.Context) {
	t := c.Theme()
	a.settingsDisclosure(c, "settings-claude-statusline", a.text("claudeStatuslineSettings"), "", nil, func() {
		hint := ui.Text(c, a.text("claudeStatuslineHint")).FillWidth().FontSize(t.Rem(.8))
		if a.persistentKaeUnavailable() {
			return
		}
		feedback := ui.Local(hint, "copy", func() string { return "" })
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(1)).Children(func() {
			managementIconAction(c.Key("copy-claude-statusline"), "copy", a.text("claudeStatuslineCopy")).
				OnClick(func() {
					command := a.claudeStatuslineCommand()
					if command == "" {
						return
					}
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
				ui.Text(c, a.text(*feedback)).FontSize(t.Rem(.8)).Role(ui.RoleStatus)
			}
		})
	})
}

func (a *App) claudeStatuslineCommand() string {
	binary := a.Reader.binary
	var env []string
	if p := a.persistentKae; p != nil {
		if p.unavailable || p.check(p.binary) != nil {
			p.unavailable = true
			return ""
		}
		binary, env = p.binary, p.statuslineEnv
	}
	quote := func(word string) string { return "'" + strings.ReplaceAll(word, "'", "'\"'\"'") + "'" }
	words := make([]string, 0, len(env)+3)
	for _, assignment := range env {
		key, value, _ := strings.Cut(assignment, "=")
		words = append(words, key+"="+quote(value))
	}
	return strings.Join(append(words, quote(binary), "statusline", "claude"), " ")
}

func (a *App) collectionSettingsControls(c *ui.Context, busy bool) {
	t := c.Theme()
	_, edge := overviewRaisedSurface(c, a.effectiveOverviewBackground(c))
	ui.Divider(c).Background(edge)
	localOnly := a.localQuotaOnly()
	enabled := a.collectionActive()
	action, icon := "collectionStart", "play"
	if enabled {
		action, icon = "collectionStop", "pause"
	}
	a.collectionSettingsSources(c, busy, enabled)
	var status func()
	if !a.managementCollectionPinned() {
		status = func() {
			ui.Text(c, a.collectionStatus()).MinWidth(0).FontSize(t.Rem(.85)).TextColor(t.TextMuted).Role(ui.RoleStatus)
		}
	}
	settingsIconRow(c.Key("settings-collection-row"), a.text("collectionSettings"), 2, status, func() {
		managementIconAction(c.Key("settings-collection"), icon, a.text(action)).
			Disabled(busy).HandleInput(ignoreRepeatedActivation).OnClick(func() { a.SetCollectionEnabled(!enabled) })
	})
	a.collectionSettingsDetails(c, busy, localOnly)
	if !localOnly {
		if busy {
			a.confirmClearHistory = false
		}
		if ui.AlertDialogWith(c, &a.confirmClearHistory, a.text("confirmHistoryTitle"), a.text("confirmHistoryBody"),
			ui.AlertButton{Label: a.text("deleteHistory"), Destructive: true},
			ui.AlertButton{Label: a.text("cancelSettings")}) == 0 {
			a.ClearCollection()
		}
	}
}

func (a *App) collectionSettingsSources(c *ui.Context, busy, enabled bool) {
	t := c.Theme()
	sharedSupported, sharedTarget := a.Collector.codexSharedFileChoice()
	sharedActive := a.activeSharedCodexAccount()
	liveSupported, liveSelected := a.Collector.codexLiveFileChoice()
	showLive := liveSupported && (liveSelected || sharedActive == "" && sharedTarget == "")
	showShared := sharedSupported && (sharedActive != "" || sharedTarget != "")
	if showLive {
		a.collectionLiveFileControl(c, busy, enabled, liveSelected)
	}
	if showShared {
		a.collectionSharedFileControl(c, busy, enabled, sharedActive, sharedTarget)
	}
	if showShared && sharedTarget != "" && sharedActive != sharedTarget {
		ui.Text(c, a.text("collectionCodexSharedSelectionChanged")).FillWidth().FontSize(t.Rem(.8)).
			TextColor(t.Warning).Role(ui.RoleAlert)
	}
	if enabled && (showLive || showShared) {
		ui.Text(c, a.text("collectionCodexLiveFileStopFirst")).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
	}
}

func (a *App) collectionSettingsDetails(c *ui.Context, busy, localOnly bool) {
	t := c.Theme()
	policy, helpText := "collectionPolicy", "conditionalPace"
	if localOnly {
		policy, helpText = "collectionLocalPolicy", "forecastLocalOnly"
	}
	a.settingsDisclosure(c.Key("settings-collection-details"), "settings-collection-details", a.text("collectionDetails"), a.text(helpText), nil, func() {
		ui.Text(c, a.text(policy)).FillWidth().FontSize(t.Rem(.85))
		ui.Text(c, a.text(helpText)).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
		if !localOnly {
			actionButton(c.Key("settings-clear"), "close", a.text("collectionClear"), true).AlignSelf(ui.Start).
				Disabled(busy).HandleInput(ignoreRepeatedActivation).OnClick(func() { a.confirmClearHistory = true })
		}
	})
}

func (a *App) collectionLiveFileControl(c *ui.Context, busy, enabled, selected bool) {
	t := c.Theme()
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

func (a *App) collectionSharedFileControl(c *ui.Context, busy, enabled bool, sharedActive, sharedTarget string) {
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
