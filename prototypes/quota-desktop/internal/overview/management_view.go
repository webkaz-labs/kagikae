package overview

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

func managementChoice(c *ui.Context, label, icon string, selected, disabled bool) ui.Element {
	button := ui.ButtonBase(c).Label(label).AccessSelected(selected).Disabled(disabled)
	return styleManagementChoice(c, button, label, icon, selected, disabled)
}

func styleManagementChoice(c *ui.Context, button ui.Element, label, icon string, selected, disabled bool) ui.Element {
	t := c.Theme()
	button.Padding(t.Space(1.5)).Radius(t.Radius).TextColor(t.TextMuted)
	if selected || (!disabled && button.Hovered()) {
		button.Background(t.SurfaceHover).TextColor(t.Text)
	}
	return button.Children(func() {
		ui.Row(c).Gap(t.Space(1)).Children(func() {
			if !providerMark(c, icon, 14) {
				ui.Icon(c, actionIcons[icon]).Size(14, 14).AccessHidden(true)
			}
			ui.Text(c, label).FontSize(t.Rem(.9)).SingleLine()
		})
		if selected {
			indicator := t.Accent
			if c.Preferences().HighContrast {
				indicator = t.Text
			}
			ui.Box(c).Absolute().Left(t.Space(1.5)).Right(t.Space(1.5)).Bottom(0).
				Height(2).Radius(1).Background(indicator).AccessHidden(true)
		}
	})
}

func (a *App) managementTabs(c *ui.Context) (current ui.Element, currentLabel string) {
	sections := [...]struct {
		id          managementSection
		label, icon string
	}{
		{managementAccount, "managementAccount", "manage"},
		{managementTool, "managementTool", "sessions"},
		{managementProject, "managementProject", "folder"},
		{managementApp, "managementApp", "settings"},
	}
	selected := 0
	for i, section := range sections {
		if section.id == a.managementSection {
			selected = i
			break
		}
	}
	activate := func(i int) {
		section := sections[i]
		a.setManagementSection(section.id)
		a.managementFocusTarget = section.label
	}
	t := c.Theme()
	tabs := ui.TabsBase(c, &selected, len(sections))
	tabs.List.Label(a.text("managementNavigation")).FillWidth().Wrap().Padding(0, t.Space(3), t.Space(1)).Gap(t.Space(1)).
		OnChange(func() { activate(selected) }).Children(func() {
		for i, section := range sections {
			label := a.text(section.label)
			tab := tabs.Tab(i).Label(label).FocusBind(&a.managementFocusTarget, section.label)
			if i == selected {
				current, currentLabel = tab, label
				if a.managementReloginGuide {
					tab.OnClick(func() { activate(i) })
				}
			}
			styleManagementChoice(c, tab, label, section.icon, i == selected, false)
		}
	})
	return current, currentLabel
}

func (a *App) managementScopeHelp(c *ui.Context) {
	a.sessionDisclosure(c, "tool-scope-help", a.text("scopeHelp"), &a.managementScopeHelpOpen)
	if a.managementScopeHelpOpen {
		t := c.Theme()
		ui.Text(c, a.text("scopeExplanation")).FillWidth().FontSize(t.Rem(.85)).TextColor(t.TextMuted)
	}
}

func (a *App) managementToolPicker(c *ui.Context) {
	t := c.Theme()
	ui.Row(c).FillWidth().Wrap().Gap(t.Space(1)).Children(func() {
		for _, tool := range []string{"claude", "codex"} {
			key := "management-tool:" + tool
			managementChoice(c.Key(key), tool, tool, a.managementTool() == tool, false).
				FocusBind(&a.managementFocusTarget, key).OnClick(func() { a.setManagementTool(tool) })
		}
	})
}

func (a *App) managementAccountView(c *ui.Context) {
	t := c.Theme()
	if a.managementReloginGuide {
		key := strings.TrimPrefix(a.managementOrigin, reloginGuidePrefix)
		for _, row := range a.Accounts {
			if a.live && row.key() == key {
				a.managementReloginView(c, row)
				return
			}
		}
		ui.Text(c, a.text("accountNotRead")).TextColor(t.TextMuted)
		return
	}
	selected := a.managementSelectedAccount()
	if a.switchApplying || a.switchResult != nil {
		a.switchView(c)
	}
	if !a.managementIsCLI() {
		if a.canDemoBatchRelogin() {
			if demo := a.managementBatchRelogin; demo != nil {
				ui.Row(c).Children(func() {
					actionButton(c.Key("batch-relogin-back"), "back", a.text("managementAccount"), true).
						FocusBind(&a.managementFocusTarget, "batch-relogin-back").OnClick(a.closeBatchReloginDemo)
				})
				demo.Japanese = a.Japanese
				demo.View(c)
				return
			}
			actionButton(c.Key(batchReloginEntryKey), "key", a.text("batchReloginDemo"), true).
				FocusBind(&a.managementFocusTarget, batchReloginEntryKey).OnClick(func() {
				if a.canDemoBatchRelogin() {
					a.managementBatchRelogin = &batchReloginDemo{}
					a.managementFocusTarget = "batch-relogin-back"
				}
			})
		}
		if selected.Tool == "" {
			ui.Text(c, a.text("accountNotRead")).TextColor(t.TextMuted)
			return
		}
		toolIdentity(c, selected.Tool)
		ui.Text(c, selected.Name).Bold().FontSize(t.Rem(1.15))
		if credential := a.authBadge(selected); credential != "" {
			ui.Text(c, credential).TextColor(t.Warning)
		}
		return
	}
	if a.Reader == nil {
		ui.Text(c, a.text("managementUnconnected")).TextColor(t.TextMuted)
		return
	}
	a.managementToolPicker(c)
	if a.live {
		tool := a.managementTool()
		var options []string
		choice := a.text("chooseAccount")
		for _, row := range a.Accounts {
			if row.Tool == tool {
				options = append(options, row.Name)
				if row.key() == a.ManagementAccount {
					choice = row.Name
				}
			}
		}
		if len(options) > 0 {
			ui.Text(c, a.text("inspectAccount")).FontSize(t.Rem(.85)).TextColor(t.TextMuted)
			ui.Select(c.Key("management-account:"+tool), &choice, options).FillWidth().Label(a.text("inspectAccount")).OnChange(func() {
				a.SetManagementAccount(tool + "/" + choice)
			})
		}
	}
	if !a.live || selected.Tool == "" || selected.Tool != a.managementTool() {
		ui.Text(c, a.text("accountNotRead")).FontSize(t.Rem(.85)).TextColor(t.TextMuted)
	} else {
		if selected.Tool == "codex" {
			ui.Text(c, a.loginStatusDescription(selected)).FontSize(t.Rem(.85))
		}
		saved := ui.Text(c, a.text("authSnapshot")+": "+a.credentialSummary(selected)).FontSize(t.Rem(.85)).TextColor(t.TextMuted)
		if selected.Tool != "codex" {
			saved.Description(a.text("authSessionState"))
		}
		if deadline := a.reloginDeadlineLabel(selected); deadline != "" {
			ui.Text(c, deadline).FontSize(t.Rem(.85))
		}
		if checked := a.credentialCheckedLabel(selected); checked != "" {
			ui.Text(c, checked).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
		}
	}
	if browser := a.canBrowserRelogin(selected); browser || a.canCopyClaudeGlobalRelogin(selected) {
		label := "reloginGuide"
		if browser {
			label = "reloginBrowserOpenGuide"
		}
		actionButton(c, "key", a.text(label), true).OnClick(func() {
			a.enterReloginGuide(selected.key(), reloginFromManagement)
		})
	}
	a.chromeMappingView(c, selected)
	if !a.switchApplying && a.switchResult == nil {
		a.switchView(c)
	}
}

func (a *App) managementReloginView(c *ui.Context, row Account) {
	t := c.Theme()
	expiring := row.Credential == "expiring"
	needsRecovery := row.Tool == "codex" || expiring || row.Credential == "stale" ||
		row.RequestAuthentication == quotaRequestAuthRejected || a.reloginGuideOrigin == reloginFromOverviewSummary
	ui.Column(c).FillWidth().Gap(t.Space(1)).Padding(t.Space(2)).Radius(t.Radius).Background(t.Surface).Children(func() {
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
			toolIdentity(c, row.Tool)
			ui.Text(c, row.Name).Bold().FontSize(t.Rem(1)).Role(ui.RoleHeading).Level(2)
		})
		verdict := a.credentialSummary(row)
		if row.Tool == "codex" {
			ui.Text(c, a.loginStatusDescription(row)).Bold().FontSize(t.Rem(.9))
		} else if row.Credential == "" {
			verdict = a.text("reloginVerdictMissing")
		}
		ui.Text(c, verdict).FontSize(t.Rem(.9))
		if row.RequestAuthentication == quotaRequestAuthRejected {
			ui.Text(c, a.text("reloginRequestRejected")).FontSize(t.Rem(.85)).TextColor(t.Warning).FillWidth()
		}
		if expiring {
			deadline := a.reloginDeadlineLabel(row)
			if deadline == "" {
				deadline = a.text("reloginNoDeadline")
			}
			ui.Text(c, deadline).FillWidth().FontSize(t.Rem(.9))
		}
		if checked := a.credentialCheckedLabel(row); checked != "" {
			ui.Text(c, checked).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
		}
		ui.Text(c, a.text("reloginScope")).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
	})
	if a.canBrowserRelogin(row) {
		a.browserReloginView(c, row)
		if action := a.browserReloginFor(row.key()); action != nil && action.status == "reloginBrowserApplyUnknown" {
			return
		}
	} else if a.canCopyClaudeGlobalRelogin(row) {
		a.claudeGlobalReloginView(c, row)
	}
	if !needsRecovery {
		return
	}
	a.sessionDisclosure(c, "management-relogin-cli-help", a.text("reloginCLIHelp"), &a.managementReloginHelpOpen)
	if !a.managementReloginHelpOpen {
		return
	}
	const commandFont = "Menlo, Monaco, Consolas, monospace"
	ui.Text(c, a.text("reloginVerifyStore")).Bold().FontSize(t.Rem(.9)).Role(ui.RoleHeading).Level(2)
	ui.Text(c, a.text("reloginChecks")).FillWidth().FontSize(t.Rem(.85))
	ui.Text(c, "kae status\nkae ls --pins").FillWidth().Font(commandFont).FontSize(t.Rem(.85))
	for _, path := range []struct{ label, command string }{
		{"reloginGlobalCurrent", "kae relogin " + row.Tool},
		{"reloginGlobalSaved", "kae add --restore " + row.Tool + " <account>"},
		{"reloginBound", "kae relogin " + row.Tool},
	} {
		ui.Column(c).FillWidth().Gap(t.Space(.5)).Padding(t.Space(1), t.Space(2)).Radius(t.Radius).Background(t.Surface).Children(func() {
			ui.Text(c, a.text(path.label)).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
			ui.Text(c, path.command).FillWidth().Font(commandFont).FontSize(t.Rem(.85))
		})
	}
	ui.Text(c, a.text("reloginOfficial")).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
}

func (a *App) canCopyClaudeGlobalRelogin(row Account) bool {
	if a.closed || !a.live || a.failed || a.Reader == nil || row.Tool != "claude" ||
		!(switchTarget{Tool: row.Tool, Account: row.Name, Mode: switchIsolated}).eligible() {
		return false
	}
	mode, active, _ := recordedGlobalSelection(a.Accounts, row.Tool)
	return mode == "shared" && active == row.Name
}

func (a *App) claudeGlobalReloginView(c *ui.Context, row Account) {
	t := c.Theme()
	section := ui.Column(c.Key(a.reloginGuideGeneration)).FillWidth().Gap(t.Space(1)).Padding(t.Space(2)).Radius(t.Radius).Background(t.Surface)
	feedback := ui.Local(section, "copy", func() string { return "" })
	section.Children(func() {
		ui.Text(c, a.text("reloginClaudeGlobal")).Bold().FontSize(t.Rem(.9)).Role(ui.RoleHeading).Level(2)
		ui.Text(c, a.text("reloginClaudeGlobalHint")).FillWidth().FontSize(t.Rem(.85))
		actionButton(c.Key("copy-claude-global-relogin"), "copy", a.text("reloginClaudeGlobalCopy"), true).
			Disabled(a.mutationRunning()).OnClick(func() {
			if !a.managementReloginGuide || a.managementOrigin != reloginGuidePrefix+row.key() ||
				a.mutationRunning() || !a.canCopyClaudeGlobalRelogin(row) {
				return
			}
			c.WriteClipboardThen("kae relogin claude "+row.Name+" --scope global", func(err error) {
				*feedback = "reloginClaudeGlobalCopied"
				if err != nil {
					*feedback = "reloginClaudeGlobalCopyFailed"
				}
			})
		})
		if *feedback != "" {
			ui.Text(c, a.text(*feedback)).FillWidth().FontSize(t.Rem(.8)).Role(ui.RoleStatus)
		}
	})
}

func (a *App) managementToolView(c *ui.Context) {
	t := c.Theme()
	if a.standaloneClaudeParent() {
		a.managementToolPicker(c)
		if a.managementTool() == "claude" {
			a.claudeParentControl(c)
		} else {
			ui.Text(c, a.text("managementUnconnected")).TextColor(t.TextMuted).Role(ui.RoleStatus)
		}
		return
	}
	if !a.managementIsCLI() {
		a.managementToolPicker(c)
		tool := a.managementFixtureTool()
		if tool != "" {
			toolIdentity(c, tool)
		}
		global := a.fixture.global[tool]
		if global == "" {
			global = a.text("globalUnknown")
		}
		ui.Text(c, a.text("globalRecorded")+": "+global).Bold()
		a.managementScopeHelp(c)
		switch tool {
		case "claude":
			report := a.claudeFixtureObservation
			if report == nil {
				initial := demoClaudeSessionView()
				report = &initial
			}
			a.claudeSessionsView(c, *report)
		case "codex":
			ui.Text(c, a.text("sessionsTitle")).Bold()
			notice := "sessionsCLIRequired"
			if a.desktopLink.open != nil {
				notice = "sessionsCLIManagedListing"
			}
			ui.Text(c, a.text(notice)).FillWidth().TextColor(t.TextMuted).Role(ui.RoleStatus)
			a.desktopLinkControl(c)
		}
		ui.Divider(c)
		if tool == "claude" {
			a.sessionDisclosure(c, "tool-demo-directories", a.text("directories"), &a.managementFixtureDirectoriesOpen)
			if a.managementFixtureDirectoriesOpen {
				ui.Text(c, a.text("toolUser")+": ~/.claude")
				ui.Text(c, a.text("toolProject")+": ~/code/side-project/.claude")
				ui.Text(c, a.text("toolSession")+": ~/.claude/projects/-code-side-project")
			}
		} else {
			ui.Text(c, a.text("directories")).Bold()
			ui.Text(c, a.text("directoryUnconnected")).TextColor(t.TextMuted)
		}
		ui.Text(c, a.text("definitionUnconnected")).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
		return
	}
	if a.Reader == nil {
		ui.Text(c, a.text("managementUnconnected")).TextColor(t.TextMuted)
		return
	}
	a.managementToolPicker(c)
	tool := a.managementTool()
	if !a.managementSessionsEntry() || (tool != "claude" && tool != "codex") {
		a.managementGlobalView(c)
	}
	switch tool {
	case "claude":
		hasParent := a.connectedClaudeParent()
		if hasParent {
			a.claudeParentControl(c)
		}
		if a.managementSessionsEntry() {
			a.managementGlobalView(c)
		}
		if a.claudeSessionSnapshot.supplied {
			a.claudeSessionsView(c, a.claudeSessionSnapshot)
		} else if !hasParent {
			a.claudeSessionsView(c, claudeSessionObservation{})
		}
	case "codex":
		a.sessionsView(c)
	}
	a.readVisibleManagement(c, false)
	if result := a.management; result != nil {
		stale := result.Scope != a.managementScope()
		if stale {
			ui.Text(c, a.text("oldScope")).FillWidth().FontSize(t.Rem(.85)).TextColor(t.Warning).Role(ui.RoleStatus)
		}
		a.sessionDisclosure(c, "tool-reading-details", a.text("toolReadingDetails"), &a.managementToolDetailsOpen)
		if stale || a.managementToolDetailsOpen {
			scopeLabel := result.Scope.Tool
			if result.Scope.Account != "" {
				scopeLabel = result.Scope.Account
			}
			if result.Scope.Project != "" {
				scopeLabel += " / " + result.Scope.Project
			}
			ui.Text(c, a.text("resultScope")+": "+scopeLabel).FillWidth().Bold().FontSize(t.Rem(.85))
		}
		if a.managementToolDetailsOpen {
			ui.Text(c, a.text("observed")+": "+result.ObservedAt.Format(time.RFC3339)).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
		}
		if result.PlacesState == "notRead" && result.Scope.Project == "" {
			a.groupState(c, "directories", "projectPlacesNeedDirectory")
		} else {
			a.groupState(c, "directories", result.PlacesState)
		}
		a.placeRows(c, result.Places)
		if len(result.Places) == 0 && (result.PlacesState == "available" || result.PlacesState == "partial") {
			ui.Text(c, a.text("noEntries")).TextColor(t.TextMuted)
		}
	} else if !a.managementLoading {
		a.groupState(c, "directories", "projectPlacesNeedDirectory")
	}
	if absolutePath(a.Project) && (a.managementTool() == "claude" || a.managementTool() == "codex") {
		a.managementRefreshControl(c.Key("tool-refresh"))
	}
}

func (a *App) managementGlobalView(c *ui.Context) {
	mode, global, isolated := a.managementGlobal()
	label := a.text("globalRecorded")
	if mode != "" {
		label = a.text("sharedRecorded")
	}
	ui.Text(c, label+": "+global).Bold()
	if mode == "isolated" {
		ui.Text(c, a.text("isolatedGlobal")+": "+isolated).Bold()
	}
	if mode == "unknown" {
		ui.Text(c, a.text("selectionUnknown"))
	}
	a.managementScopeHelp(c)
}

const projectReadFocus = "read"

func (a *App) managementProjectView(c *ui.Context) {
	t := c.Theme()
	var read ui.Element
	fromSwitch := a.managementOrigin == switchBindingsKey
	if fromSwitch {
		ui.Text(c, a.text("switchBindingContext")).FillWidth().FontSize(t.Rem(.85)).TextColor(t.TextMuted)
	}
	if a.Reader != nil {
		if tool := a.managementTool(); tool != "" {
			ui.Text(c, a.text("managementTool")+": "+tool).FontSize(t.Rem(.85)).TextColor(t.TextMuted)
		}
		if a.managementIsCLI() {
			project := a.Project
			ui.Field(c, a.text("project"), func() {
				field := ui.TextInput(c.Key("project-path"), &project).FocusBind(&a.managementFocusTarget, "project").
					Placeholder("/code/side-project").Tooltip(a.text("projectHint")).FillWidth().OnChange(func() {
					a.setProject(project)
					a.managementProjectEditing = true
				}).OnSubmit(func() { a.managementProjectEditing = false })
				if field.FocusLeft() {
					a.managementProjectEditing = false
				}
			}).FillWidth()
			a.readVisibleManagement(c, false)
			if a.Project != "" && !absolutePath(a.Project) {
				ui.Text(c, a.text("pathInvalid")).TextColor(t.Warning)
			}
			readLabel := "readManagement"
			operation := a.currentProjectPinOperation()
			if operation != nil {
				readLabel = "pinReadBinding"
			}
			read = actionButton(c.Key("management-read"), "refresh", a.text(readLabel), true).
				FocusBind(&a.managementFocusTarget, projectReadFocus).
				HandleInput(func(event ui.InputEvent) bool {
					return event.Repeat && projectPinActivationKey(event)
				})
			if operation != nil {
				if a.pinReadFocusRing && read.FocusLeft() {
					a.pinReadFocusRing = false
				}
				if a.pinReadFocusRing {
					// HandleInput bypasses MyGo's default activation, which sets keyboard focus visibility.
					read.ObserveInput(func(event ui.InputEvent) {
						if event.Kind == ui.InputPointerDown {
							a.pinReadFocusRing = false
						}
					}).DrawOver(func(p *ui.Painter, bounds ui.Rect) {
						if read.Focused() && !read.FocusVisible() {
							p.FocusRing(bounds, [4]float32{t.Radius, t.Radius, t.Radius, t.Radius})
						}
					})
				}
			}
			if a.managementFocusTarget == projectReadFocus && (a.managementLoading || operation != nil && operation.running) {
				label := "readingManagement"
				if operation != nil && operation.running {
					label = "pinApplying"
				}
				read.AccessDisabled(true).TabStop(false).Opacity(.5).Description(a.text(label))
			} else {
				read.Disabled(a.managementLoading || a.mutationRunning() || a.collectionBusy).OnClick(a.readManagement)
			}
			if a.managementLoading {
				ui.Text(c, a.text("readingManagement")).Role(ui.RoleStatus)
			}
		} else {
			actionButton(c.Key("management-start-read"), "refresh", a.text("readManagement"), true).Disabled(a.mutationRunning() || a.collectionBusy).OnClick(a.readManagement)
		}
	}
	if !a.managementIsCLI() {
		a.fixtureBindings(c)
		return
	}
	if a.Reader == nil {
		ui.Text(c, a.text("managementUnconnected")).TextColor(t.TextMuted)
		return
	}
	a.projectPinOutcomeView(c, read)
	result := a.management
	if result == nil {
		result = a.managementAppReading
	}
	if result == nil {
		if a.currentProjectPinOperation() == nil && !a.managementLoading {
			ui.Text(c, a.text("notRead")).TextColor(t.TextMuted)
		}
		return
	}
	a.managementInventoryContext(c, result)
	bindingLabel := fmt.Sprintf(a.text("projectBindingsCount"), len(result.Pins))
	open := &a.managementBindingsOpen
	if fromSwitch {
		open = &a.switchBindingsOpen
	}
	a.managementBindingToggle(c, bindingLabel, open)
	stateColor := t.TextMuted
	if result.PinsState == "partial" || result.PinsState == "unavailable" {
		stateColor = t.Warning
	}
	ui.Text(c, a.text(result.PinsState)).FontSize(t.Rem(.85)).TextColor(stateColor)
	selectedOnly := absolutePath(a.Project) && !*open
	compact := selectedOnly && !fromSwitch
	if *open || selectedOnly {
		found := false
		for _, pin := range result.Pins {
			if selectedOnly && pin.Directory != a.Project {
				continue
			}
			found = true
			ui.Column(c).FillWidth().Padding(t.Space(3)).Gap(t.Space(2)).Background(t.Surface).Radius(t.Radius).Children(func() {
				if compact {
					ui.Text(c, a.text("selectedBinding")+" · "+filepath.Base(pin.Directory)).FillWidth().MinWidth(0).SingleLine().Bold().Role(ui.RoleHeading).Level(3).Tooltip(pin.Directory)
				} else {
					ui.Text(c, pin.Directory).Bold().Role(ui.RoleHeading).Level(3)
				}
				bindingLabel := a.text("bindingMode:" + pin.Mode)
				if pin.Profile != "" {
					bindingLabel += " / " + pin.Profile
				}
				ui.Text(c, bindingLabel).FontSize(t.Rem(.85))
				keys := make([]string, 0, len(pin.Accounts))
				for tool := range pin.Accounts {
					keys = append(keys, tool)
				}
				sort.Strings(keys)
				hasVisibleStore := false
				for _, tool := range keys {
					account := pin.Accounts[tool]
					label := tool + " / " + account
					if a.canInspectProjectAccount(pin.Directory, tool, account) {
						key := projectAccountFocus(tool)
						ui.ButtonBase(c.Key(key)).Label(a.text("inspectAccount")+" · "+label).FillWidth().Justify(ui.Start).
							Padding(t.Space(1.5), 0).Radius(t.Radius).
							FocusBind(&a.managementFocusTarget, key).HandleInput(ignoreRepeatedActivation).OnClick(func() {
							a.inspectProjectAccount(pin.Directory, tool, account)
						}).Children(func() {
							ui.Row(c).AlignItems(ui.Center).Gap(t.Space(1.5)).Children(func() {
								providerMark(c, tool, 14)
								ui.Text(c, label).FontSize(t.Rem(.85))
								ui.Icon(c, actionIcons["back"]).Size(12, 12).Rotate(180).TextColor(t.TextMuted).AccessHidden(true)
							})
						})
					} else {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(1.5)).Children(func() {
							providerMark(c, tool, 14)
							ui.Text(c, label).FontSize(t.Rem(.85))
						})
					}
					if path := pin.Stores[tool]; !compact && path != "" {
						hasVisibleStore = true
						ui.Text(c, path).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
					}
				}
				if hasVisibleStore {
					ui.Text(c, a.text("storeUninspected")).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
				}
				if selectedOnly {
					return
				}
				choose := a.text("chooseProject")
				actionButtonBase(c.Key("project:"+pin.Directory), "folder", choose, true).
					Label(choose + " · " + pin.Directory).Tooltip(pin.Directory).OnClick(func() {
					a.setProject(pin.Directory)
					a.managementProjectEditing = false
					*open = false
					a.managementScroll = ui.ScrollState{}
					a.managementFocusTarget = projectReadFocus
					if a.canReadManagement() || a.managementLoading || a.mutationRunning() || a.collectionBusy {
						a.managementFocusTarget = "project"
					}
				})
			})
		}
		if selectedOnly && !found && (result.PinsState == "available" || result.PinsState == "partial") {
			ui.Text(c, a.text("projectBindingAbsent")).FillWidth().FontSize(t.Rem(.85)).TextColor(t.TextMuted).Role(ui.RoleStatus)
		} else if *open && len(result.Pins) == 0 && result.PinsState != "unavailable" {
			ui.Text(c, a.text("noEntries")).TextColor(t.TextMuted)
		}
	}
	a.projectPinPreviewView(c)
}

func (a *App) managementBindingToggle(c *ui.Context, label string, open *bool) {
	t := c.Theme()
	ui.ButtonBase(c.Key("management-bindings")).Role(ui.RoleDisclosure).FillWidth().Justify(ui.Start).Padding(t.Space(1)).Radius(t.Radius).Label(label).FocusBind(&a.managementFocusTarget, "management-bindings").Expanded(*open).OnClick(func() { *open = !*open }).Children(func() {
		ui.Row(c).Gap(t.Space(1)).Children(func() {
			angle := float32(180)
			if *open {
				angle = -90
			}
			ui.Icon(c, actionIcons["back"]).Size(12, 12).Rotate(angle).AccessHidden(true)
			ui.Text(c, label).Bold()
		})
	})
}

func (a *App) managementAppView(c *ui.Context) {
	t := c.Theme()
	a.appSettingsControls(c)
	if !a.managementIsCLI() {
		ui.Divider(c)
		ui.Text(c, a.text("settingsLocation")).Bold()
		ui.Text(c, a.fixture.settings).FontSize(t.Rem(.85)).Selectable()
		ui.Text(c, a.text("settingsReadOnly")).TextColor(t.TextMuted).FontSize(t.Rem(.8))
		return
	}
	a.readVisibleManagement(c, false)
	result := a.appManagementReading()
	if result == nil {
		if a.Reader != nil {
			a.groupState(c, "settingsLocation", "")
			a.managementRefreshControl(c.Key("settings-management-refresh"))
		} else {
			ui.Text(c, a.text("managementUnconnected")).TextColor(t.TextMuted)
		}
		return
	}
	a.managementInventoryContext(c, result)
	a.groupState(c, "settingsLocation", result.KaeState)
	a.placeRows(c, result.Kae)
	if len(result.Kae) == 0 && (result.KaeState == "available" || result.KaeState == "partial") {
		ui.Text(c, a.text("noEntries")).TextColor(t.TextMuted)
	}
	if a.Reader != nil {
		a.managementRefreshControl(c.Key("settings-management-refresh"))
	}
}

func (a *App) managementRefreshControl(c *ui.Context) {
	if a.managementLoading {
		ui.Text(c, a.text("readingManagement")).Role(ui.RoleStatus)
	}
	pinReadback := a.managementSection == managementTool && a.currentProjectPinOperation() != nil
	actionButton(c, "refresh", a.text("refreshManagement"), true).Disabled(!a.canReadManagement() || a.managementLoading || pinReadback).
		OnClick(func() { a.readVisibleManagement(c, true) })
}

func (a *App) managementInventoryContext(c *ui.Context, result *managementResult) {
	t := c.Theme()
	ui.Text(c, a.text("observed")+": "+result.ObservedAt.Format(time.RFC3339)).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
	ui.Text(c, a.text("inventoryContext")+": "+result.InventoryDir).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
}

func (a *App) groupState(c *ui.Context, label, state string) {
	ui.Divider(c)
	ui.Text(c, a.text(label)).Bold()
	if state == "" {
		return
	}
	color := c.Theme().TextMuted
	if state == "partial" || state == "unavailable" {
		color = c.Theme().Warning
	}
	ui.Text(c, a.text(state)).FontSize(c.Theme().Rem(.85)).TextColor(color)
}

func (a *App) placeRows(c *ui.Context, rows []place) {
	t := c.Theme()
	for _, row := range rows {
		ui.Column(c).FillWidth().Gap(t.Space(1)).Padding(t.Space(2)).Background(t.Surface).Radius(t.Radius).Children(func() {
			ui.Text(c, row.Group+" / "+row.Kind).Bold().FontSize(t.Rem(.85))
			ui.Text(c, row.Path).FontSize(t.Rem(.85)).Selectable()
			exists := "missing"
			if row.Exists {
				exists = "exists"
			}
			effect := "notInEffect"
			if row.InEffect {
				effect = "inEffect"
			}
			ui.Text(c, a.text(exists)+" / "+a.text(effect)).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
			ui.Text(c, strings.TrimSpace(fmt.Sprintf("%s %s %s %s", row.Source, row.Mode, row.Account, strings.Join(row.Applies, ", ")))).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
		})
	}
}

// managementGlobal projects only the currently chosen tool, independently of
// the selected account, which can still belong to another tool.
func (a *App) managementGlobal() (mode, shared, isolated string) {
	if !a.live {
		return "", a.text("globalUnknown"), ""
	}
	mode, shared, isolated = recordedGlobalSelection(a.Accounts, a.managementTool())
	if shared == "" {
		shared = a.text("globalUnknown")
	}
	return
}
