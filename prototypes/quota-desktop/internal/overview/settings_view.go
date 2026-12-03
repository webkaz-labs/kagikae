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
	ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
		ui.Text(c, a.text("theme")).Bold().Role(ui.RoleHeading).Level(2)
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
	ui.Divider(c)
	busy := a.mutationRunning() || a.collectionBusy
	ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
		ui.Text(c, a.text("overviewSource")).Bold().Role(ui.RoleHeading).Level(2)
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
	statusline := a.Reader != nil && (runtime.GOOS == "darwin" || runtime.GOOS == "linux")
	if a.automaticRenewalAvailable() {
		a.renewalSettings(c, busy)
	}
	if statusline {
		ui.Divider(c)
		if a.persistentKaeUnavailable() && !a.automaticRenewalAvailable() {
			a.automaticRenewalFeedback(c, "persistentKaeSetup").Role(ui.RoleAlert).TextColor(t.Warning)
		}
		a.claudeStatuslineSettings(c.Key("settings-claude-statusline"))
	}
	if a.ShortcutStatus != "" {
		ui.Divider(c)
		a.shortcutSettings(c)
	}
}

func (a *App) shortcutSettings(c *ui.Context) {
	t := c.Theme()
	label := a.text("globalShortcut")
	message := a.text(string(a.ShortcutStatus))
	if a.ShortcutStatus == ShortcutAssigned && a.ShortcutAssignedKeys != "" {
		message = fmt.Sprintf(a.text("shortcutAssignedKeys"), a.ShortcutAssignedKeys)
	}
	if a.ShortcutStatus == ShortcutRegistered || a.ShortcutStatus == ShortcutAssigned {
		a.settingsDisclosure(c.Key("settings-shortcut"), "settings-shortcut", label, "", func() {
			ui.Text(c, message).FillWidth().FontSize(t.Rem(.85)).Role(ui.RoleStatus)
		})
		return
	}
	ui.Text(c, label).Bold().Role(ui.RoleHeading).Level(2)
	status := ui.Text(c, message).FillWidth().FontSize(t.Rem(.85)).Role(ui.RoleStatus)
	if a.ShortcutStatus == ShortcutFailed || a.ShortcutStatus == ShortcutUnassigned {
		status.Role(ui.RoleAlert).TextColor(t.Warning)
	}
}

func (a *App) renewalSettings(c *ui.Context, busy bool) {
	t := c.Theme()
	ui.Divider(c)
	ui.Text(c, a.text("automaticRenewal")).Bold().Role(ui.RoleHeading).Level(2)
	switch {
	case a.persistentKaeUnavailable():
		a.automaticRenewalFeedback(c, "persistentKaeSetup").Role(ui.RoleAlert).TextColor(t.Warning)
	case a.automaticRenewal.report.status == "enabled", a.automaticRenewal.report.status == "disabled",
		a.claudeRenewal.report.status == "active", a.claudeRenewal.report.status == "disabled",
		a.claudeRenewal.report.status == "job_not_registered":
		ui.Text(c, a.text("settingsRenewalScope")).FillWidth().FontSize(t.Rem(.85)).TextColor(t.TextMuted)
	}
	a.codexRenewalSettings(c, busy)
	a.claudeRenewalSettings(c, busy)
}

func (a *App) settingsDisclosure(c *ui.Context, focus, label, description string, content func()) {
	t := c.Theme()
	section := ui.Column(c).FillWidth().Gap(t.Space(1))
	open := ui.Local(section, "open", func() bool { return false })
	section.Children(func() {
		trigger := ui.ButtonBase(c).Role(ui.RoleDisclosure).Label(label).Description(description).Expanded(*open).
			AlignSelf(ui.Start).AlignItems(ui.Center).Padding(t.Space(1)).Gap(t.Space(1)).Radius(t.Radius).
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
		if *open {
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
	a.settingsDisclosure(c, "settings-claude-statusline", a.text("claudeStatuslineSettings"), "", func() {
		hint := ui.Text(c, a.text("claudeStatuslineHint")).FillWidth().FontSize(t.Rem(.8))
		if a.persistentKaeUnavailable() {
			return
		}
		feedback := ui.Local(hint, "copy", func() string { return "" })
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(1)).Children(func() {
			actionButton(c.Key("copy-claude-statusline"), "copy", a.text("claudeStatuslineCopy"), true).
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
	ui.Divider(c)
	localOnly := a.localQuotaOnly()
	enabled := a.collectionActive()
	action := "collectionStart"
	if enabled {
		action = "collectionStop"
	}
	a.collectionSettingsSources(c, busy, enabled)
	ui.Row(c.Key("settings-collection-row")).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
		ui.Text(c, a.text("collectionSettings")).Bold().Role(ui.RoleHeading).Level(2)
		if !a.managementCollectionPinned() {
			ui.Text(c, a.collectionStatus()).FontSize(t.Rem(.85)).TextColor(t.TextMuted).Role(ui.RoleStatus)
		}
		actionButton(c.Key("settings-collection"), "activity", a.text(action), true).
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
	a.settingsDisclosure(c.Key("settings-collection-details"), "settings-collection-details", a.text("collectionDetails"), a.text(helpText), func() {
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
