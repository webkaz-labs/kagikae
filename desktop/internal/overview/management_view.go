package overview

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

func compactManagementChoices(c *ui.Context) bool {
	width, _ := c.Size()
	return width < c.Theme().Rem(24)
}

func (a *App) managementChoice(c *ui.Context, label, icon string, selected, disabled bool) ui.Element {
	button := ui.ButtonBase(c).Label(label).AccessSelected(selected).Disabled(disabled)
	if _, known := providerIcons[icon]; known && !selected && compactManagementChoices(c) {
		button.Tooltip(label).MinWidth(32).MinHeight(32)
		label = ""
	}
	return a.styleManagementChoice(c, button, label, icon, selected, disabled, false)
}

func (a *App) styleManagementChoice(c *ui.Context, button ui.Element, label, icon string, selected, disabled, rail bool) ui.Element {
	t := c.Theme()
	button.Padding(t.Space(1.5)).Radius(t.Radius).TextColor(t.TextMuted)
	if selected || (!disabled && button.Hovered()) {
		button.TextColor(t.Text)
		if label == "" {
			iconActionFeedback(c, button, button, ui.Transparent)
		} else {
			button.Background(t.SurfaceHover)
		}
	}
	if rail {
		button.FillWidth().Justify(ui.Start).MinHeight(t.Space(8)).Padding(t.Space(1.5), t.Space(3))
		if selected {
			button.Background(t.Surface.Mix(t.Accent, .14))
		}
	}
	return button.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(t.Space(1)).Children(func() {
			if !a.managementProviderMark(c, icon, 14) {
				if mark := actionIcons[icon]; mark != nil {
					ui.Icon(c, mark).Size(14, 14).AccessHidden(true)
				}
			}
			if label != "" {
				ui.Text(c, label).FontSize(t.Rem(.9)).SingleLine()
			}
		})
		if selected {
			indicator := t.Accent
			if c.Preferences().HighContrast {
				indicator = t.Text
			}
			mark := ui.Box(c).Absolute().Radius(1).Background(indicator).AccessHidden(true)
			if rail {
				mark.Left(0).Top(t.Space(2)).Bottom(t.Space(2)).Width(2)
			} else {
				mark.Left(t.Space(1.5)).Right(t.Space(1.5)).Bottom(0).Height(2)
			}
		}
	})
}

// Leave room for the detail controls before reserving space for navigation.
func managementRailWidth(c *ui.Context) float32 {
	width, _ := c.Size()
	if width < 720 || c.Preferences().TextScale > 1 {
		return 0
	}
	return 144
}

// managementContentFits reports whether the management content has minWidth
// at standard text size.
func managementContentFits(c *ui.Context, minWidth float32) bool {
	width, _ := c.Size()
	return width-managementRailWidth(c)-2*c.Theme().Space(3) >= minWidth && c.Preferences().TextScale <= 1
}

func managementWideContent(c *ui.Context) bool { return managementContentFits(c, 640) }

var managementSections = [...]struct {
	id          managementSection
	label, icon string
}{
	{managementAccount, "managementAccount", "manage"},
	{managementTool, "managementTool", "sessions"},
	{managementProject, "managementProject", "folder"},
	{managementApp, "managementApp", "settings"},
}

func (a *App) managementTabs(c *ui.Context, rail bool) (current ui.Element, currentLabel string) {
	selected := 0
	for i, section := range managementSections {
		if section.id == a.managementSection {
			selected = i
			break
		}
	}
	activate := func(i int) {
		section := managementSections[i]
		a.setManagementSection(section.id)
		a.managementFocusTarget = section.label
	}
	t := c.Theme()
	tabs := ui.TabsBase(c, &selected, len(managementSections))
	list := tabs.List.Label(a.text("managementNavigation")).FillWidth().Gap(t.Space(1))
	background := a.effectiveOverviewBackground(c)
	if rail {
		_, edge := overviewRaisedSurface(c, background)
		list.Column().ColumnStart(1).RowStart(2).AlignItems(ui.Stretch).
			Orientation(ui.Vertical).FocusGroup(ui.Vertical).Padding(t.Space(3), t.Space(2)).
			BorderColor(edge).BorderEndWidth(1)
	} else {
		list.Wrap().Padding(0, t.Space(3), t.Space(1))
	}
	list.OnChange(func() { activate(selected) }).Children(func() {
		for i, section := range managementSections {
			label := a.text(section.label)
			tab := tabs.Tab(i).Label(label).FocusBind(&a.managementFocusTarget, section.label)
			if i == selected {
				current, currentLabel = tab, label
				if a.managementReloginGuide {
					tab.OnClick(func() { activate(i) })
				}
			}
			icon := section.icon
			if i != selected && compactManagementChoices(c) {
				icon = ""
			}
			a.styleManagementChoice(c, tab, label, icon, i == selected, false, rail)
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
	group := ui.Row(c).Wrap().MinWidth(0).Gap(t.Space(1)).Role(ui.RoleGroup).Label(a.text("managementTool"))
	if a.managementSection == managementTool {
		a.managementSurface(c, group)
	}
	if a.managementSection == managementAccount {
		group.FocusGroup(ui.Horizontal | ui.Vertical)
	}
	group.Children(func() {
		choices := []string{"claude", "codex"}
		if a.managementSection == managementAccount && a.live {
			rows := visible(a.Accounts, "")
			for _, row := range rows {
				if !slices.Contains(choices, row.Tool) {
					choices = append(choices, row.Tool)
				}
			}
			tool := a.ManagementTool
			if tool == "" {
				tool, _, _ = strings.Cut(a.ManagementAccount, "/")
			}
			accountRemoved := a.ManagementTool == "" && a.ManagementAccount != "" && !slices.ContainsFunc(rows, func(row Account) bool {
				return row.key() == a.ManagementAccount
			})
			if accountRemoved || (tool != "" && !slices.Contains(choices, tool)) {
				fallback := choices[0]
				if slices.ContainsFunc(rows, func(row Account) bool { return row.Tool == tool }) {
					fallback = tool
				} else if len(rows) > 0 {
					fallback = rows[0].Tool
				}
				a.SetManagementAccount("")
				a.ManagementTool = fallback
				a.managementFocusTarget = "management-tool:" + fallback
			}
		}
		for _, tool := range choices {
			key := "management-tool:" + tool
			a.managementChoice(c.Key(key), tool, tool, a.managementTool() == tool, false).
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
		ui.Text(c, a.text("accountNotRead")).FontSize(t.Rem(.85)).TextColor(t.TextMuted)
		return
	}
	hasOperation := a.switchApplying || a.switchResult != nil
	if hasOperation && (!a.managementIsCLI() || a.Reader == nil) {
		a.switchView(c)
	}
	if !a.managementIsCLI() {
		canBatch := a.canDemoBatchRelogin()
		if demo := a.managementBatchRelogin; canBatch && demo != nil {
			ui.Row(c).Children(func() {
				actionButton(c.Key("batch-relogin-back"), "back", a.text("managementAccount"), true).
					FocusBind(&a.managementFocusTarget, "batch-relogin-back").OnClick(a.closeBatchReloginDemo)
			})
			demo.Japanese = a.Japanese
			demo.table = a.batchReloginTable(c)
			demo.View(c)
			return
		}
		selected := a.managementSelectedAccount()
		if selected.Tool == "" {
			ui.Text(c, a.text("accountNotRead")).FontSize(t.Rem(.85)).TextColor(t.TextMuted)
		} else {
			a.managementAccountIdentity(c, selected)
			if credential := a.authBadge(selected); credential != "" {
				ui.Text(c, credential).TextColor(t.Warning)
			}
		}
		if canBatch {
			ui.Row(c).Children(func() {
				actionButton(c.Key(batchReloginEntryKey), "key", a.text("batchReloginDemo"), true).
					FocusBind(&a.managementFocusTarget, batchReloginEntryKey).OnClick(func() {
					if a.canDemoBatchRelogin() {
						a.managementBatchRelogin = &batchReloginDemo{}
						a.managementFocusTarget = "batch-relogin-back"
					}
				})
			})
		}
		a.managementAccountsTable(c)
		return
	}
	if a.Reader == nil {
		ui.Text(c, a.text("managementUnconnected")).FontSize(t.Rem(.85)).TextColor(t.TextMuted)
		return
	}
	columns := 1
	if managementWideContent(c) {
		columns = 2
	}
	operationFirst := hasOperation && columns == 1
	ui.Grid(c).FillWidth().Columns(columns).AlignItems(ui.Start).Gap(t.Space(2)).Children(func() {
		if operationFirst {
			a.switchView(c)
		}
		a.managementPanel(c, "manage", a.text("inspectAccount"), t.TextMuted, func() {
			a.managementToolPicker(c)
			if a.live {
				a.managementAccountPicker(c, a.managementTool())
			}
			selected := a.managementSelectedAccount()
			if !a.live || selected.Tool == "" || selected.Tool != a.managementTool() {
				ui.Text(c, a.text("accountNotRead")).FillWidth().FontSize(t.Rem(.85)).TextColor(t.TextMuted)
				return
			}
			a.managementAccountStatus(c, selected)
		})
		if !operationFirst {
			a.switchView(c)
		}
	})
	a.managementAccountsTable(c)
}

func (a *App) managementSurface(c *ui.Context, section ui.Element) ui.Element {
	t := c.Theme()
	background := a.effectiveOverviewBackground(c)
	fill, edge := overviewRaisedSurface(c, background)
	if background != OverviewStandard {
		fill = t.Surface.Alpha(.78)
	}
	return section.FillWidth().MinWidth(0).Padding(t.Space(2), t.Space(2.5)).Gap(t.Space(1.5)).
		Radius(t.Radius*1.5).Background(fill).Border(1, edge)
}

// managementPanelHead is the heading line of a panel: its icon and title,
// then status, drawn after the title and wrapping under it, and actions, drawn
// at the end of the line. key identifies the panel among its siblings and
// tooltip, when set, is the title's.
type managementPanelHead struct {
	key, icon, title, tooltip string
	tint                      ui.Color
	status, actions           func()
}

// managementPanel is a group of a management tab on its own surface, named by
// its heading; every tab heads its groups this way.
func (a *App) managementPanel(c *ui.Context, icon, title string, tint ui.Color, body func()) {
	a.managementPanelOf(c, managementPanelHead{key: icon, icon: icon, title: title, tint: tint}, body)
}

func (a *App) managementPanelOf(c *ui.Context, head managementPanelHead, body func()) {
	a.managementSurface(c, ui.Column(c.Key(head.key))).Role(ui.RoleGroup).Label(head.title).Children(func() {
		a.managementPanelHeading(c, head)
		if body != nil {
			body()
		}
	})
}

// managementPanelHeading draws the heading line of a panel, for a group that
// frames itself.
func (a *App) managementPanelHeading(c *ui.Context, head managementPanelHead) {
	t := c.Theme()
	tint := head.tint
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(1.5)).Children(func() {
		ui.Box(c).Size(22, 22).Shrink(0).Center().Radius(t.Radius).Background(t.Surface.Mix(tint, .12)).AccessHidden(true).Children(func() {
			ui.Icon(c, actionIcons[head.icon]).Size(15, 15).TextColor(tint).AccessHidden(true)
		})
		ui.Row(c).Grow(1).Basis(0).MinWidth(0).Wrap().AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
			title := ui.Text(c, head.title).MinWidth(0).MaxWidthPercent(100).Bold().FontSize(t.Rem(.95)).Role(ui.RoleHeading).Level(2)
			if head.tooltip != "" {
				title.Tooltip(head.tooltip)
			}
			if head.status != nil {
				head.status()
			}
		})
		if head.actions != nil {
			head.actions()
		}
	})
}

// managementEmptyState says that a group has nothing to show, in the size of
// the status lines around it.
func managementEmptyState(c *ui.Context, text string) ui.Element {
	t := c.Theme()
	return ui.Text(c, text).FillWidth().FontSize(t.Rem(.85)).TextColor(t.TextMuted)
}

func (a *App) managementAccountPicker(c *ui.Context, tool string) {
	if tool == "" {
		return
	}
	var options []string
	choice := a.text("chooseAccount")
	for _, row := range visible(a.Accounts, tool) {
		options = append(options, row.Name)
		if row.key() == a.ManagementAccount {
			choice = row.Name
		}
	}
	if len(options) == 0 {
		return
	}
	t := c.Theme()
	ui.Select(c.Key("management-account:"+tool), &choice, options).AlignSelf(ui.Start).MinWidth(0).MaxWidthPercent(100).
		FontSize(t.Rem(.9)).Padding(t.Space(1.5), t.Space(2)).Label(a.text("inspectAccount")).
		Tooltip(choice).OnChange(func() { a.SetManagementAccount(tool + "/" + choice) })
}

func (a *App) managementProviderMark(c *ui.Context, tool string, size float32) bool {
	if _, known := providerIcons[tool]; !known || a.effectiveOverviewBackground(c) == OverviewStandard {
		return providerMark(c, tool, size)
	}
	t := c.Theme()
	ui.Box(c).Size(size+4, size+4).Center().Radius(t.Radius).Background(t.Surface).
		AccessHidden(true).Children(func() { providerMark(c, tool, size) })
	return true
}

func (a *App) managementAccountIdentity(c *ui.Context, row Account) {
	t := c.Theme()
	ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
		toolIdentityWithMark(c, row.Tool, a.managementProviderMark)
		ui.Text(c, row.Name).Bold().FontSize(t.Rem(1)).Role(ui.RoleHeading).Level(2).TabStop(false).
			FocusBind(&a.managementFocusTarget, "management-account-details:"+row.key())
	})
}

func (a *App) managementAccountMarks(c *ui.Context, row Account, saved string) {
	t := c.Theme()
	// A state is an icon with its word, never an icon alone; label is the full
	// statement, for the tooltip and assistive technology.
	mark := func(icon, word, label string, color ui.Color) {
		ui.Row(c).AlignItems(ui.Center).Gap(t.Space(.5)).Role(ui.RoleImage).Label(label).Tooltip(label).Children(func() {
			ui.Icon(c, actionIcons[icon]).Size(t.Rem(1.1), t.Rem(1.1)).Shrink(0).TextColor(color).AccessHidden(true)
			ui.Text(c, word).FontSize(t.Rem(.8)).AccessHidden(true)
		})
	}
	// Codex shows two states, so each word names its subject.
	savedWord := a.credentialSummary(row)
	if globalMarked(row) {
		ui.Text(c, a.activeLabel(row)).FontSize(t.Rem(.85)).Bold()
	}
	if row.Tool == "codex" {
		icon, color := "info", t.TextMuted
		now := a.Now()
		scheduleManagedLoginExpiry(c, row, now)
		switch row.managedLogin.stateAt(now) {
		case codexLoginSignedIn:
			icon, color = "key", t.Success
		case codexLoginRequired:
			icon, color = "warning", t.Warning
		}
		mark(icon, a.text("accountMarkLogin")+": "+a.codexLoginLabel(row), a.loginStatusDescription(row), color)
		savedWord = saved
	}
	icon, color := "info", t.TextMuted
	switch row.Credential {
	case "ok":
		icon, color = "check", t.Success
	case "stale":
		icon, color = "warning", t.Warning
	case "expiring":
		icon, color = "clock", t.Warning
	}
	mark(icon, savedWord, saved, color)
}

func scheduleManagedLoginExpiry(c *ui.Context, row Account, now time.Time) {
	if row.managedLogin.stateAt(now) != "" && !c.WindowHidden() {
		c.After(row.managedLogin.observedAt.Add(managedLoginFreshness).Sub(now))
	}
}

// accountCheckDetailsLabel names the details disclosure of an account: the
// check evidence and time, and the Chrome profile when the account can map one.
func (a *App) accountCheckDetailsLabel(row Account) string {
	if a.chromeMappingAvailable(row) {
		return a.text("accountCheckDetailsChrome")
	}
	return a.text("accountCheckDetails")
}

func (a *App) managementAccountStatus(c *ui.Context, row Account) {
	t := c.Theme()
	mapping := a.chromeMappingAvailable(row)
	key := "management-account-details:" + row.key()
	// The picker above shows the name; the group carries it for assistive technology.
	section := ui.Column(c.Key(key)).FillWidth().Gap(t.Space(1)).Role(ui.RoleGroup).Label(row.Tool + " " + row.Name)
	open := ui.Local(section, "open", func() bool { return false })
	mappingOpen := a.chromeMapping != nil && a.chromeMapping.key == row.key()
	if mapping && (mappingOpen || a.managementFocusTarget == chromeMappingOpenKey) {
		*open = true
	}
	if *open && !mappingOpen {
		section.OnShortcut(0, ui.KeyEscape, func() {
			if !c.ShortcutRepeated() {
				*open = false
				a.managementFocusTarget = key
			}
		})
	}
	section.Children(func() {
		saved := a.text("authSnapshot") + ": " + a.credentialSummary(row)
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(1)).Children(func() {
			a.managementAccountMarks(c, row, saved)
			if browser := a.canBrowserRelogin(row); browser || a.canCopyClaudeRelogin(row) || a.reloginGuideAvailable(row) {
				label := "reloginGuide"
				if browser {
					label = "reloginBrowserOpenGuide"
				}
				reloginIconButton(c.Key("management-relogin:"+row.key()), a.text(label), a.reloginRowWarns(row)).OnClick(func() {
					a.enterReloginGuide(row.key(), reloginFromManagement)
				})
			}
			ui.Row(c).MaxWidthPercent(100).Children(func() {
				a.sessionDisclosure(c, key, a.accountCheckDetailsLabel(row), open)
			})
		})
		if row.RequestAuthentication == quotaRequestAuthRejected {
			ui.Text(c, a.text("reloginRequestRejected")).FillWidth().FontSize(t.Rem(.85)).TextColor(t.Warning).Role(ui.RoleStatus)
		}
		if a.reloginApprovalPending(row) {
			ui.Text(c, a.text("reloginBrowserPending")).FillWidth().FontSize(t.Rem(.85)).TextColor(t.Warning).Role(ui.RoleStatus)
		}
		if text, ok := timedTextIf(c, func(form timeForm) string { return a.reloginDeadlineText(row, form) }); ok {
			text.FillWidth().FontSize(t.Rem(.85))
		}
		if *open {
			timedTextBy(c, func(form timeForm) string { return a.loginStatusText(row, form) }).FillWidth().FontSize(t.Rem(.85))
			ui.Text(c, saved).FillWidth().FontSize(t.Rem(.85))
			if text, ok := timedTextIf(c, func(form timeForm) string { return a.credentialCheckedText(row, form) }); ok {
				text.FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
			}
		}
		if mapping && *open {
			ui.Column(c.Key(chromeMappingOpenKey)).AlignItems(ui.Start).Children(func() { a.chromeMappingView(c, row) })
		}
	})
}

func (a *App) managementReloginView(c *ui.Context, row Account) {
	t := c.Theme()
	expiring := row.Credential == "expiring"
	ui.Column(c).FillWidth().Gap(t.Space(1)).Padding(t.Space(2)).Radius(t.Radius).Background(t.Surface).Children(func() {
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
			toolIdentity(c, row.Tool)
			ui.Text(c, row.Name).Bold().FontSize(t.Rem(1)).Role(ui.RoleHeading).Level(2)
		})
		// The account table's word leads, in its color and with its icon; the
		// login and saved-credential statements follow as its support.
		word, warn := a.accountAuthWord(row)
		color := t.Text
		if warn {
			color = t.Warning
		}
		stateWordSized(c, word, color, warn, .9, 14).Bold()
		verdict := a.credentialSummary(row)
		if row.Tool == "codex" {
			scheduleManagedLoginExpiry(c, row, a.Now())
			timedTextBy(c, func(form timeForm) string { return a.loginStatusText(row, form) }).FillWidth().FontSize(t.Rem(.85))
		} else if row.Credential == "" {
			verdict = a.text("reloginVerdictMissing")
		}
		if verdict != word {
			ui.Text(c, a.text("authSnapshot")+": "+verdict).FillWidth().FontSize(t.Rem(.85))
		}
		if row.RequestAuthentication == quotaRequestAuthRejected {
			ui.Text(c, a.text("reloginRequestRejected")).FontSize(t.Rem(.85)).TextColor(t.Warning).FillWidth()
		}
		if expiring {
			if text, ok := timedTextIf(c, func(form timeForm) string { return a.reloginDeadlineText(row, form) }); ok {
				text.FillWidth().FontSize(t.Rem(.9))
			} else {
				ui.Text(c, a.text("reloginNoDeadline")).FillWidth().FontSize(t.Rem(.9))
			}
		}
		if text, ok := timedTextIf(c, func(form timeForm) string { return a.credentialCheckedText(row, form) }); ok {
			text.FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
		}
		if text, ok := timedTextIf(c, func(form timeForm) string { return a.sharedLoginText(row, form) }); ok {
			text.FillWidth().FontSize(t.Rem(.85))
		}
		ui.Text(c, a.text("reloginScope")).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
	})
	if a.canBrowserRelogin(row) {
		a.browserReloginView(c, row, false)
		if action := a.browserReloginFor(row.key(), browserSharedScope); action != nil && action.status == "reloginBrowserApplyUnknown" {
			return
		}
	}
	if a.canCopyClaudeRelogin(row) && (a.ordinaryClaudeReloginDue(row) || !a.canBrowserRelogin(row)) {
		a.claudeTerminalReloginView(c, row, false)
	}
	a.sessionDisclosure(c, "management-relogin-cli-help", a.text("reloginCLIHelp"), &a.managementReloginHelpOpen)
	if !a.managementReloginHelpOpen {
		return
	}
	const commandFont = "Menlo, Monaco, Consolas, monospace"
	ui.Text(c, a.text("reloginVerifyStore")).Bold().FontSize(t.Rem(.9)).Role(ui.RoleHeading).Level(2)
	ui.Text(c, a.text("reloginChecks")).FillWidth().FontSize(t.Rem(.85))
	commandCard := func() ui.Element {
		return ui.Column(c).FillWidth().Gap(t.Space(.5)).Padding(t.Space(1), t.Space(2)).Radius(t.Radius).Background(t.Surface)
	}
	commandCard().Children(func() {
		ui.Text(c, "kae status\nkae ls --pins").FillWidth().Font(commandFont).FontSize(t.Rem(.85))
	})
	type recoveryCommand struct {
		label, command string
		copy           bool
	}
	commands := []recoveryCommand{
		{"reloginGlobalCurrent", "kae relogin " + row.Tool, false},
		{"reloginGlobalSaved", "kae add --restore " + row.Tool + " <account>", false},
		{"reloginBound", "kae relogin " + row.Tool, false},
	}
	if row.Tool == "claude" {
		// Claude has one re-login, the CLI's relogin_command; only a directory
		// bound to an older per-account store keeps its own command.
		commands = commands[2:]
		if command := claudeReloginCommand(row); command != "" {
			commands = slices.Insert(commands, 0, recoveryCommand{"reloginClaudeCommand", command, true})
		}
	}
	for _, path := range commands {
		section := commandCard()
		feedback := ui.Local(section, "copy", func() string { return "" })
		section.Children(func() {
			ui.Text(c, a.text(path.label)).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
			ui.Text(c, path.command).FillWidth().Font(commandFont).FontSize(t.Rem(.85))
			if !path.copy {
				return
			}
			actionButton(c.Key("relogin-command-copy"), "copy", a.text("reloginCommandCopy"), true).AlignSelf(ui.Start).
				HandleInput(ignoreRepeatedActivation).Disabled(a.mutationRunning()).OnClick(func() {
				if !a.managementReloginGuide || a.managementOrigin != reloginGuidePrefix+row.key() || a.mutationRunning() ||
					claudeReloginCommand(row) != path.command {
					return
				}
				copyReloginCommand(c, path.command, feedback)
			})
			if *feedback != "" {
				ui.Text(c, a.text(*feedback)).FillWidth().FontSize(t.Rem(.8)).Role(ui.RoleStatus)
			}
		})
	}
	ui.Text(c, a.text("reloginOfficial")).FillWidth().FontSize(t.Rem(.8)).TextColor(t.TextMuted)
}

// selectedClaudeGlobalAccount reports the recorded active Claude account of
// the shared global selection.
func (a *App) selectedClaudeGlobalAccount(row Account) bool {
	return row.Tool == "claude" && a.selectedGlobalAccount(row)
}

// canCopyClaudeRelogin reports whether the panels of the selected global
// Claude account can offer the CLI's re-login command.
func (a *App) canCopyClaudeRelogin(row Account) bool {
	return a.selectedClaudeGlobalAccount(row) && a.claudeTerminalReloginCommand(row) != ""
}

// claudeReloginCommand is the CLI's relogin_command for a Claude row as one
// command line. It is empty unless the argument vector is exactly the named
// re-login of the row's account: the app never composes the command itself
// (desktop/DESIGN.md).
func claudeReloginCommand(row Account) string {
	if row.Tool != "claude" || !(switchTarget{Tool: row.Tool, Account: row.Name, Mode: switchIsolated}).eligible() {
		return ""
	}
	return claudeReloginCommandLine(row.Name, row.ReloginCommand)
}

// claudeReloginCommandLine is argv as one command line when it is exactly the
// CLI's named Claude re-login of account, and "" otherwise.
func claudeReloginCommandLine(account string, argv []string) string {
	if !slices.Equal(argv, []string{"kae", "relogin", "claude", account}) {
		return ""
	}
	return strings.Join(argv, " ")
}

// ordinaryClaudeReloginCommandLine is the CLI's ordinary_relogin_command as
// one command line when it is exactly a Claude re-login the reminder for
// account can name, and "" otherwise: the global re-login, or the named one
// while the user settings name a managed login (docs/CLI.md § Automatic login
// maintenance). The app never composes it (desktop/DESIGN.md).
func ordinaryClaudeReloginCommandLine(account string, argv []string) string {
	if account == "" {
		return ""
	}
	if !slices.Equal(argv, []string{"kae", "relogin", "claude"}) && claudeReloginCommandLine(account, argv) == "" {
		return ""
	}
	return strings.Join(argv, " ")
}

// claudeTerminalReloginCommand is what the terminal re-login copies for row:
// the relogin_command of a current global review or Apply the CLI refused
// because ordinary terminals read a managed login, the CLI's ordinary re-login
// while the ordinary sign-in reminder is due, otherwise the CLI's
// relogin_command.
func (a *App) claudeTerminalReloginCommand(row Account) string {
	if command := a.ordinaryUsesManagedCommand(row); command != "" {
		return command
	}
	if a.ordinaryClaudeReloginDue(row) {
		return a.claudeRenewal.report.ordinaryReloginCommand
	}
	return claudeReloginCommand(row)
}

// copyReloginCommand writes command to the clipboard and leaves the result
// line the caller shows in feedback.
func copyReloginCommand(c *ui.Context, command string, feedback *string) {
	c.WriteClipboardThen(command, func(err error) {
		*feedback = "reloginCommandCopied"
		if err != nil {
			*feedback = "reloginCommandCopyFailed"
		}
	})
}

// selectedGlobalAccount reports the recorded active account of the shared
// global selection, whose ordinary login the Overview panel reviews.
func (a *App) selectedGlobalAccount(row Account) bool {
	if a.closed || !a.live || a.failed || a.Reader == nil || row.Tool != "claude" && row.Tool != "codex" ||
		!(switchTarget{Tool: row.Tool, Account: row.Name, Mode: switchIsolated}).eligible() {
		return false
	}
	mode, active, _ := recordedGlobalSelection(a.Accounts, row.Tool)
	return mode == "shared" && active == row.Name
}

const claudeReloginCopyFocus = "copy-claude-relogin"

func (a *App) claudeTerminalReloginView(c *ui.Context, row Account, inline bool) {
	t := c.Theme()
	section := ui.Column(c.Key(a.reloginGuideGeneration)).FillWidth().Gap(t.Space(1)).Padding(t.Space(2)).Radius(t.Radius).Background(t.Surface)
	feedback := ui.Local(section, "copy", func() string { return "" })
	section.Children(func() {
		ui.Text(c, a.text("reloginClaudeTerminal")).Bold().FontSize(t.Rem(.9)).Role(ui.RoleHeading).Level(2)
		hint := a.text("reloginClaudeTerminalHint")
		if !inline || a.ordinaryClaudeReloginDue(row) {
			ui.Text(c, hint).FillWidth().FontSize(t.Rem(.85))
		}
		key := claudeReloginCopyFocus
		button := actionButton(c.Key(key), "copy", a.text("reloginClaudeTerminalCopy"), true).
			Description(hint).Tooltip(hint).HandleInput(ignoreRepeatedActivation)
		if inline {
			button.FocusBind(&a.focusTarget, key)
		}
		button.Disabled(a.mutationRunning()).OnClick(func() {
			current := a.managementReloginGuide && a.managementOrigin == reloginGuidePrefix+row.key()
			if inline {
				current = a.inlineReloginKey == row.key() && a.canCopyInlineClaudeRelogin(row)
			}
			if !current || a.mutationRunning() || !a.canCopyClaudeRelogin(row) {
				return
			}
			copyReloginCommand(c, a.claudeTerminalReloginCommand(row), feedback)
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
			ui.Text(c, a.text("managementUnconnected")).FontSize(t.Rem(.85)).TextColor(t.TextMuted).Role(ui.RoleStatus)
		}
		return
	}
	if !a.managementIsCLI() {
		a.managementToolPicker(c)
		tool := a.managementFixtureTool()
		if tool != "" && tool != "claude" && tool != "codex" {
			toolIdentity(c, tool)
		}
		if !a.managementSessionsEntry() {
			a.managementGlobalView(c)
		}
		switch tool {
		case "claude":
			report := a.claudeFixtureObservation
			if report == nil {
				initial := demoClaudeSessionView()
				report = &initial
			}
			a.claudeSessionsView(c, *report)
		case "codex":
			a.managementPanel(c, "sessions", a.text("sessionsTitle"), t.TextMuted, func() {
				notice := "sessionsCLIRequired"
				if a.desktopLink.open != nil {
					notice = "sessionsCLIManagedListing"
				}
				ui.Text(c, a.text(notice)).FillWidth().FontSize(t.Rem(.85)).TextColor(t.TextMuted).Role(ui.RoleStatus)
				a.desktopLinkControl(c)
			})
		}
		if a.managementSessionsEntry() {
			a.managementGlobalView(c)
		}
		a.managementSurface(c, ui.Column(c.Key("demo-directories"))).Children(func() {
			if tool != "claude" {
				ui.Text(c, a.text("directoryUnconnected")).FontSize(t.Rem(.85)).TextColor(t.TextMuted)
			}
			a.sessionDisclosure(c, "tool-demo-directories", a.text("directories"), &a.managementFixtureDirectoriesOpen)
			if a.managementFixtureDirectoriesOpen {
				if tool == "claude" {
					ui.Text(c, a.text("toolUser")+": ~/.claude").FontSize(t.Rem(.85))
					ui.Text(c, a.text("toolProject")+": ~/code/side-project/.claude").FontSize(t.Rem(.85))
					ui.Text(c, a.text("toolSession")+": ~/.claude/projects/-code-side-project").FontSize(t.Rem(.85))
				}
				ui.Text(c, a.text("definitionUnconnected")).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
			}
		})
		return
	}
	if a.Reader == nil {
		ui.Text(c, a.text("managementUnconnected")).FontSize(t.Rem(.85)).TextColor(t.TextMuted)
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
		if a.claudeSessionSnapshot.supplied {
			a.claudeSessionsView(c, a.claudeSessionSnapshot)
		} else if !hasParent {
			a.claudeLiveSessionsView(c)
		}
		if a.managementSessionsEntry() {
			a.managementGlobalView(c)
		}
	case "codex":
		a.sessionsView(c)
	}
	a.readVisibleManagement(c, false)
	a.managementToolReading(c, tool)
}

func (a *App) managementToolReading(c *ui.Context, tool string) {
	t := c.Theme()
	result := a.management
	state := "projectPlacesNeedDirectory"
	if result != nil && !(result.PlacesState == "notRead" && result.Scope.Project == "") {
		state = result.PlacesState
	} else if result == nil && a.managementLoading {
		state = ""
	}
	head := managementPanelHead{key: "directories", icon: "folder", title: a.text("directories"), tint: t.TextMuted}
	if state != "" {
		head.status = func() {
			color := t.TextMuted
			if state == "partial" || state == "unavailable" {
				color = t.Warning
			}
			ui.Text(c, a.text(state)).MaxWidthPercent(100).FontSize(t.Rem(.85)).TextColor(color)
		}
	}
	if absolutePath(a.Project) && (tool == "claude" || tool == "codex") {
		head.actions = func() { a.managementRefreshControl(c.Key("tool-refresh")) }
	}
	a.managementPanelOf(c, head, func() {
		if result == nil {
			return
		}
		stale := result.Scope != a.managementScope()
		if stale {
			ui.Text(c, a.text("oldScope")).FillWidth().FontSize(t.Rem(.85)).TextColor(t.Warning).Role(ui.RoleStatus)
		}
		showProvenance := stale || !result.retainedPlacesAt.IsZero()
		if showProvenance {
			a.managementToolProvenance(c, result)
		}
		if len(result.Places) == 0 && (state == "available" || state == "partial") {
			managementEmptyState(c, a.text("noEntries"))
		}
		const key = "tool-reading-details"
		section := ui.Column(c.Key(key)).FillWidth().Gap(t.Space(1))
		if a.managementToolDetailsOpen {
			section.OnShortcut(0, ui.KeyEscape, func() {
				if !c.ShortcutRepeated() {
					a.managementToolDetailsOpen = false
					a.managementFocusTarget = key
				}
			})
		}
		section.Children(func() {
			a.sessionDisclosure(c, key, a.text("toolReadingDetails"), &a.managementToolDetailsOpen)
			if a.managementToolDetailsOpen {
				if !showProvenance {
					a.managementToolProvenance(c, result)
				}
				a.placeRows(c, result.Places)
				return
			}
			for _, row := range result.Places {
				exists := "missing"
				if row.Exists {
					exists = "exists"
				}
				ui.Text(c, row.Group+" / "+row.Kind+a.separator()+a.text(exists)).FillWidth().FontSize(t.Rem(.85))
			}
		})
	})
}

func (a *App) managementToolProvenance(c *ui.Context, result *managementResult) {
	t := c.Theme()
	scopeLabel := result.Scope.Tool
	if result.Scope.Account != "" {
		scopeLabel = result.Scope.Account
	}
	if result.Scope.Project != "" {
		scopeLabel += " / " + result.Scope.Project
	}
	ui.Text(c, a.text("resultScope")+": "+scopeLabel).FillWidth().Bold().FontSize(t.Rem(.85))
	a.managementReadingTime(c, retainedManagementTime(result.retainedPlacesAt, result.ObservedAt))
}

func (a *App) managementGlobalView(c *ui.Context) {
	mode, global, isolated := a.managementGlobal()
	if !a.managementIsCLI() {
		if recorded := a.fixture.global[a.managementFixtureTool()]; recorded != "" {
			global = recorded
		}
	}
	label := a.text("globalRecorded")
	if mode != "" {
		label = a.text("sharedRecorded")
	}
	t := c.Theme()
	a.managementPanelOf(c, managementPanelHead{key: "global-selection", icon: "mark", title: label + ": " + global, tint: t.TextMuted}, func() {
		if mode == "isolated" {
			ui.Text(c, a.text("isolatedGlobal")+": "+isolated).FontSize(t.Rem(.9)).Bold()
		}
		if mode == "unknown" {
			ui.Text(c, a.text("selectionUnknown")).FontSize(t.Rem(.85))
		}
		a.managementScopeHelp(c)
	})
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
		if a.managementIsCLI() {
			a.managementSurface(c, ui.Row(c)).AlignItems(ui.End).Children(func() {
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
				}).Grow(1).MinWidth(0)
				a.readVisibleManagement(c, false)
				read = a.projectReadControl(c)
			})
			if a.Project != "" && !absolutePath(a.Project) {
				ui.Text(c, a.text("pathInvalid")).TextColor(t.Warning)
			}
		} else {
			actionButton(c.Key("management-start-read"), "refresh", a.text("readManagement"), true).AlignSelf(ui.Start).Disabled(a.mutationRunning() || a.collectionBusy).OnClick(a.readManagement)
		}
	}
	if !a.managementIsCLI() {
		a.fixtureBindings(c)
		return
	}
	if a.Reader == nil {
		ui.Text(c, a.text("managementUnconnected")).FontSize(t.Rem(.85)).TextColor(t.TextMuted)
		return
	}
	a.projectPinOutcomeView(c, read)
	result := a.management
	if result == nil {
		result = a.managementAppReading
	}
	if result == nil {
		if a.currentProjectPinOperation() == nil {
			state := "notRead"
			if a.managementLoading {
				// The read control already reports the read as a status.
				state = "readingManagement"
			}
			ui.Text(c, a.text(state)).FontSize(t.Rem(.85)).TextColor(t.TextMuted).AccessHidden(a.managementLoading)
		}
		return
	}
	stateColor := t.TextMuted
	if result.PinsState == "partial" || result.PinsState == "unavailable" {
		stateColor = t.Warning
	}
	ui.Text(c, a.text(result.PinsState)).FontSize(t.Rem(.85)).TextColor(stateColor)
	retained := result.Scope.Project != a.managementScope().Project || !result.retainedPinsAt.IsZero()
	inventoryAt := retainedManagementTime(result.retainedPinsAt, result.ObservedAt)
	if retained {
		a.managementInventoryContext(c, result.InventoryDir, inventoryAt)
	}
	selected := absolutePath(a.Project)
	found := false
	if selected {
		for i, pin := range result.Pins {
			if pin.Directory == a.Project {
				a.connectedProjectBinding(c, i, pin, !fromSwitch)
				found = true
			}
		}
		if !found && (result.PinsState == "available" || result.PinsState == "partial") {
			ui.Text(c, a.text("projectBindingAbsent")).FillWidth().FontSize(t.Rem(.85)).TextColor(t.TextMuted).Role(ui.RoleStatus)
		}
		a.projectPinPreviewView(c)
	}
	rows := make([]bindingRow, 0, len(result.Pins))
	for _, pin := range result.Pins {
		rows = append(rows, a.liveBindingRow(pin, selected && pin.Directory == a.Project))
	}
	empty := ""
	if result.PinsState != "unavailable" {
		empty = a.text("noEntries")
	}
	a.bindingsTable(c, fmt.Sprintf(a.text("projectBindingsCount"), len(result.Pins)), rows, a.text("storeUninspected"), empty)
	if !retained {
		a.managementInventoryContext(c, result.InventoryDir, inventoryAt)
	}
}

// liveBindingRow is one recorded binding as a table row. The selected
// directory's own actions sit in its card above the table, so its row has none.
func (a *App) liveBindingRow(pin binding, selected bool) bindingRow {
	row := bindingRow{directory: pin.Directory, mode: a.text("bindingMode:" + pin.Mode), selected: selected}
	if pin.Profile != "" {
		row.mode += " / " + pin.Profile
	}
	for _, tool := range slices.Sorted(maps.Keys(pin.Accounts)) {
		row.accounts = append(row.accounts, tool+" / "+pin.Accounts[tool])
		if path := pin.Stores[tool]; path != "" {
			row.stores = append(row.stores, bindingStore{tool: tool, path: path})
		}
	}
	if len(row.stores) == 0 {
		row.state = storeUnrecorded
	}
	if !selected {
		row.choose = func() {
			a.setProject(pin.Directory)
			a.managementProjectEditing = false
			a.managementScroll = ui.ScrollState{}
			a.managementFocusTarget = projectReadFocus
			if a.canReadManagement() || a.managementLoading || a.mutationRunning() || a.collectionBusy {
				a.managementFocusTarget = "project"
			}
		}
	}
	return row
}

func (a *App) projectReadControl(c *ui.Context) ui.Element {
	t := c.Theme()
	icon := "refresh"
	if a.managementLoading {
		icon = "clock"
		ui.Box(c.Key("project-read-progress")).Absolute().Size(1, 1).Role(ui.RoleStatus).Label(a.text("readingManagement"))
	}
	operation := a.currentProjectPinOperation()
	var read ui.Element
	if operation == nil {
		read = managementIconAction(c.Key("management-read"), icon, a.text("refreshProject"))
	} else {
		read = actionButton(c.Key("management-read"), icon, a.text("pinReadBinding"), true).Shrink(0)
	}
	read.FocusBind(&a.managementFocusTarget, projectReadFocus).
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
		return read.AccessDisabled(true).TabStop(false).Opacity(.5).Description(a.text(label)).Tooltip(a.text(label))
	}
	if a.managementLoading {
		read.Description(a.text("readingManagement")).Tooltip(a.text("readingManagement"))
	}
	return read.Disabled(a.managementLoading || a.mutationRunning() || a.collectionBusy).OnClick(a.readManagement)
}

// connectedProjectBinding is the panel of the selected directory's binding;
// index tells two records of one directory apart.
func (a *App) connectedProjectBinding(c *ui.Context, index int, pin binding, compact bool) {
	t := c.Theme()
	title := pin.Directory
	if compact {
		title = a.joinParts(a.text("selectedBinding"), filepath.Base(pin.Directory))
	}
	head := managementPanelHead{key: fmt.Sprint("selected-binding-", index), icon: "folder", title: title, tooltip: pin.Directory, tint: t.TextMuted}
	summary := func() {
		for _, tool := range slices.Sorted(maps.Keys(pin.Accounts)) {
			account := pin.Accounts[tool]
			label := tool + " / " + account
			visible, enabled := a.projectAccountInspection(pin.Directory, tool, account)
			if !visible {
				ui.Text(c, label).FontSize(t.Rem(.85))
				continue
			}
			key := projectAccountFocus(tool)
			ui.ButtonBase(c.Key(key)).Label(a.text("inspectAccount")+a.separator()+label).
				Padding(t.Space(1)).Radius(t.Radius).Disabled(!enabled).FocusBind(&a.managementFocusTarget, key).
				HandleInput(ignoreRepeatedActivation).OnClick(func() {
				a.inspectProjectAccount(pin.Directory, tool, account)
			}).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(t.Space(1)).Children(func() {
					a.managementProviderMark(c, tool, 14)
					ui.Text(c, label).FontSize(t.Rem(.85))
					ui.Icon(c, actionIcons["back"]).Size(12, 12).Rotate(180).TextColor(t.TextMuted).AccessHidden(true)
				})
			})
		}
		mode := a.text("bindingMode:" + pin.Mode)
		if pin.Profile != "" {
			mode += " / " + pin.Profile
		}
		ui.Text(c, mode).FontSize(t.Rem(.85)).TextColor(t.TextMuted)
	}
	a.managementPanelOf(c, head, func() {
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(1)).Children(summary)
	})
}

func (a *App) managementAppView(c *ui.Context) {
	t := c.Theme()
	a.appSettingsControls(c)
	var result *managementResult
	if a.managementIsCLI() {
		a.readVisibleManagement(c, false)
		result = a.appManagementReading()
		if result == nil && a.Reader == nil {
			ui.Text(c, a.text("managementUnconnected")).FontSize(t.Rem(.85)).TextColor(t.TextMuted)
			return
		}
	}
	label := a.text("settingsLocation")
	a.managementSurface(c, ui.Column(c.Key("settings-location-group"))).Children(func() {
		if result != nil && !a.cliIntent && !a.live {
			ui.Text(c, a.text("liveCompact")).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
		}
		if result != nil && result.KaeState != "available" && result.KaeState != "" {
			ui.Text(c, a.text(result.KaeState)).FontSize(t.Rem(.85)).TextColor(t.Warning).Role(ui.RoleStatus)
			if !result.retainedKaeAt.IsZero() {
				a.managementReadingTime(c, result.retainedKaeAt)
			}
		}
		var actions, content func()
		if a.managementIsCLI() && a.Reader != nil {
			actions = func() { a.managementRefreshControl(c.Key("settings-management-refresh")) }
		}
		if result != nil || !a.managementIsCLI() {
			content = func() {
				if result == nil {
					ui.Text(c, a.fixture.settings).FontSize(t.Rem(.85)).Selectable()
					ui.Text(c, a.text("settingsReadOnly")).TextColor(t.TextMuted).FontSize(t.Rem(.8))
					return
				}
				at := result.ObservedAt
				if !result.retainedKaeAt.IsZero() {
					at = time.Time{}
				}
				a.managementInventoryContext(c, result.InventoryDir, at)
				a.placeRows(c, result.Kae)
				if len(result.Kae) == 0 && (result.KaeState == "available" || result.KaeState == "partial") {
					ui.Text(c, a.text("noEntries")).FontSize(t.Rem(.85)).TextColor(t.TextMuted)
				}
			}
		}
		a.settingsDisclosure(c.Key("settings-location"), "settings-location-details", label, "", actions, content)
	})
}

func (a *App) managementRefreshControl(c *ui.Context) {
	pinReadback := a.managementSection == managementTool && a.currentProjectPinOperation() != nil
	ui.Box(c).AlignSelf(ui.Start).Children(func() {
		icon := "refresh"
		if a.managementLoading {
			icon = "clock"
			ui.Box(c).Absolute().Size(1, 1).Role(ui.RoleStatus).Label(a.text("readingManagement"))
		}
		button := managementIconAction(c, icon, a.text("refreshManagement")).
			Disabled(!a.canReadManagement() || a.managementLoading || pinReadback).
			OnClick(func() { a.readVisibleManagement(c, true) })
		if a.managementLoading {
			button.Description(a.text("readingManagement")).Tooltip(a.text("readingManagement"))
		}
	})
}

func (a *App) managementInventoryContext(c *ui.Context, dir string, at time.Time) {
	if !at.IsZero() {
		a.managementReadingTime(c, at)
	}
	ui.Text(c, a.text("inventoryContext")+": "+dir).FontSize(c.Theme().Rem(.8)).TextColor(c.Theme().TextMuted)
}

func (a *App) managementReadingTime(c *ui.Context, at time.Time) {
	timedTextBy(c, func(form timeForm) string { return a.text("observed") + ": " + secondsTime(at, form) }).
		FontSize(c.Theme().Rem(.8)).TextColor(c.Theme().TextMuted)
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
			ui.Text(c, a.text(exists)+a.itemSlash()+a.text(effect)).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
			scope := slices.DeleteFunc([]string{row.Source, row.Mode, row.Account, strings.Join(row.Applies, ", ")}, func(part string) bool { return part == "" })
			if len(scope) > 0 {
				ui.Text(c, strings.Join(scope, " ")).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
			}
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

// ordinaryUsesManagedCommand is the relogin_command of row's finished global
// review or Apply that the CLI refused with ordinaryUsesManagedLogin while that
// result still describes the panel, and "" otherwise.
func (a *App) ordinaryUsesManagedCommand(row Account) string {
	action := a.browserReloginFor(row.key(), browserGlobalScope)
	if action == nil || action.cancel != nil || action.status != "reloginGlobalClaudeOrdinaryUsesManaged" ||
		!a.browserReloginReviewCurrent(action, action.inline) {
		return ""
	}
	return action.reloginCommand
}
