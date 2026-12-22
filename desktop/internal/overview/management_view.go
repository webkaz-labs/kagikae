package overview

import (
	"fmt"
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
	return managementRailPoints
}

// managementRailPoints is the navigation rail's width, room for its longest
// label (起動済みセッション).
const managementRailPoints = 176

// managementContentFits reports whether the management content has minWidth
// at standard text size.
func managementContentFits(c *ui.Context, minWidth float32) bool {
	return managementContentWidth(c) >= minWidth && c.Preferences().TextScale <= 1
}

// managementContentWidth is the width of the page's content beside the
// navigation rail.
func managementContentWidth(c *ui.Context) float32 {
	width, _ := c.Size()
	return width - managementRailWidth(c) - 2*c.Theme().Space(3)
}

// compactControl keeps a control whose value is short, such as a name or a
// choice among names, from stretching across a wide page: it fills a narrow
// page and stops at 24 rem. A field for long values, such as a path or a
// search, keeps the full width instead.
func compactControl(c *ui.Context, control ui.Element) ui.Element {
	return control.FillWidth().MinWidth(0).MaxWidth(c.Theme().Rem(24))
}

// rowChoice makes a whole table row or card choose what it names: a press
// anywhere on it that no control inside takes chooses, with the hover and
// press look on the whole row. The keyboard and assistive technology use the
// row's naming control, which chooses the same, so the row has one name.
func rowChoice(c *ui.Context, row ui.Element, selected bool, choose func()) {
	t := c.Theme()
	row.HandleInput(ignoreRepeatedActivation).OnClick(choose)
	switch {
	case selected:
	case row.Pressed():
		row.Background(t.SurfacePressed.Mix(t.Text, .10))
	case row.Hovered():
		row.Background(t.SurfaceHover)
	}
}

// managementWideContent reports room for a second column of controls: the
// content width of an 820-point window beside the navigation rail.
func managementWideContent(c *ui.Context) bool {
	return managementContentFits(c, 820-managementRailPoints-2*c.Theme().Space(3))
}

var managementSections = [...]struct {
	id          managementSection
	label, icon string
}{
	{managementAccount, "managementAccount", "manage"},
	{managementProfiles, "managementProfiles", "profile"},
	{managementProject, "managementProject", "folder"},
	{managementCompanions, "managementCompanions", "key"},
	{managementSessions, "managementSessions", "sessions"},
	{managementSettings, "managementSettings", "settings"},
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
		if section.id == managementAccount {
			// The Account section opens on its table.
			a.managementAccountDetail = false
		}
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

// sessionToolPicker chooses the tool of the session list and of the tool
// places, on its own surface above the page's panels.
func (a *App) sessionToolPicker(c *ui.Context) {
	t := c.Theme()
	group := ui.Row(c).Wrap().MinWidth(0).Gap(t.Space(1)).Role(ui.RoleGroup).Label(a.text("sessionTool"))
	a.managementSurface(c, group)
	group.Children(func() {
		for _, tool := range []string{"claude", "codex"} {
			key := "management-tool:" + tool
			a.managementChoice(c.Key(key), tool, tool, a.sessionTool() == tool, false).
				FocusBind(&a.managementFocusTarget, key).OnClick(func() { a.setSessionTool(tool) })
		}
	})
}

func (a *App) managementAccountView(c *ui.Context) {
	if a.managementReloginGuide {
		key := strings.TrimPrefix(a.managementOrigin, reloginGuidePrefix)
		for _, row := range a.Accounts {
			if a.live && row.key() == key {
				a.managementReloginView(c, row)
				return
			}
		}
		managementEmptyState(c, a.text("accountNotRead"))
		return
	}
	connected := a.managementIsCLI()
	if connected && a.Reader == nil {
		// A switch keeps its progress and result visible without a reader.
		if a.switchApplying || a.switchResult != nil {
			a.switchView(c)
		}
		managementEmptyState(c, a.text("managementUnconnected"))
		return
	}
	if !connected {
		if demo := a.managementBatchRelogin; demo != nil && a.canDemoBatchRelogin() {
			ui.Row(c).Children(func() {
				actionButton(c.Key("batch-relogin-back"), "back", a.text("managementAccount"), true).
					FocusBind(&a.managementFocusTarget, "batch-relogin-back").OnClick(a.closeBatchReloginDemo)
			})
			demo.Japanese = a.Japanese
			demo.table = a.batchReloginTable(c)
			demo.View(c)
			return
		}
	}
	a.reconcileManagementAccount()
	a.managementQuickSwitchNotice(c)
	selected := a.managementSelectedAccount()
	split := managementAccountSplit(c)
	detail := selected.Tool != "" && (split || a.managementAccountDetail)
	hasOperation := a.switchApplying || a.switchResult != nil
	// A switch in progress or its result stays on the page while no details
	// hold the switch panel.
	if hasOperation && (!detail || !connected) {
		a.switchView(c)
	}
	list := func() {
		a.managementAccountsTable(c, split)
		if connected && (!detail || !a.managementSwitchOffered()) {
			a.switchStopLine(c)
		}
		if !connected && a.canDemoBatchRelogin() {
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
	}
	t := c.Theme()
	tracks := []ui.Track{ui.Fr(1)}
	if split {
		tracks = []ui.Track{ui.Fr(1), ui.Fr(1.4)}
	}
	// The page keeps one structure in every layout, so the keys of the table
	// and of the details carry focus when the window changes width.
	ui.Grid(c.Key("account-page")).FillWidth().ColumnTracks(tracks...).AlignItems(ui.Start).Gap(t.Space(2)).Children(func() {
		if split || !detail {
			ui.Column(c.Key("account-list")).MinWidth(0).Gap(t.Space(2)).Children(list)
		}
		if !split && !detail {
			return
		}
		ui.Column(c.Key("account-detail-column")).MinWidth(0).Gap(t.Space(2)).Children(func() {
			if selected.Tool == "" {
				a.managementPanel(c, "manage", a.text("accountDetailTitle"), t.TextMuted, func() {
					empty := "accountChooseRow"
					if !a.live && connected {
						empty = "accountNotRead"
					}
					managementEmptyState(c, a.text(empty))
				})
				return
			}
			a.managementAccountDetailView(c, selected, !split)
		})
	})
}

// managementAccountSplit reports whether the account page has room for the
// account table and the selected account's details side by side; otherwise
// the table leads to the details, which lead back.
func managementAccountSplit(c *ui.Context) bool {
	return managementRailWidth(c) > 0 && managementContentFits(c, accountsSplitMinWidth)
}

// reconcileManagementAccount clears a selected account that the latest
// listing no longer has, and keeps focus on the table: on the first remaining
// row of the same tool, or the first row.
func (a *App) reconcileManagementAccount() {
	// A running operation keeps its account until it ends.
	if !a.live || a.ManagementAccount == "" || a.mutationRunning() {
		return
	}
	rows := visible(a.Accounts, "")
	if slices.ContainsFunc(rows, func(row Account) bool { return row.key() == a.ManagementAccount }) {
		return
	}
	tool, _, _ := strings.Cut(a.ManagementAccount, "/")
	a.SetManagementAccount("")
	a.managementAccountDetail = false
	a.managementFocusTarget = ""
	if len(rows) == 0 {
		return
	}
	fallback := rows[0]
	if i := slices.IndexFunc(rows, func(row Account) bool { return row.Tool == tool }); i >= 0 {
		fallback = rows[i]
	}
	a.managementFocusTarget = accountsSelectKey(fallback.key())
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
// tooltip, when set, is the title's. dense sets the panel's lines closer, for
// a list that has to keep its first rows in a short window.
type managementPanelHead struct {
	key, icon, title, tooltip string
	tint                      ui.Color
	status, actions           func()
	dense                     bool
}

// managementPanel is a group of a management tab on its own surface, named by
// its heading; every tab heads its groups this way.
func (a *App) managementPanel(c *ui.Context, icon, title string, tint ui.Color, body func()) {
	a.managementPanelOf(c, managementPanelHead{key: icon, icon: icon, title: title, tint: tint}, body)
}

func (a *App) managementPanelOf(c *ui.Context, head managementPanelHead, body func()) {
	panel := a.managementSurface(c, ui.Column(c.Key(head.key))).Role(ui.RoleGroup).Label(head.title)
	if head.dense {
		panel.Gap(c.Theme().Space(1))
	}
	panel.Children(func() {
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
			title := ui.Text(c, head.title).MinWidth(0).MaxWidthPercent(100).Bold().FontSize(t.Rem(panelHeadingRem)).Role(ui.RoleHeading).Level(2)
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

func (a *App) managementProviderMark(c *ui.Context, tool string, size float32) bool {
	if _, known := providerIcons[tool]; !known || a.effectiveOverviewBackground(c) == OverviewStandard {
		return providerMark(c, tool, size)
	}
	t := c.Theme()
	ui.Box(c).Size(size+4, size+4).Center().Radius(t.Radius).Background(t.Surface).
		AccessHidden(true).Children(func() { providerMark(c, tool, size) })
	return true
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
	// The heading above shows the name; the group carries it for assistive technology.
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
			if row.Tool != "codex" {
				// Codex's saved-credential state above already is this statement.
				ui.Text(c, saved).FillWidth().FontSize(t.Rem(.85))
			}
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
		stateWordSized(c, word, stateWordColor(c, warn), warn, .9, 14).Bold()
		saved := a.text("authSnapshot") + ": " + a.credentialSummary(row)
		switch {
		case row.Tool == "codex":
			// Codex has two subjects, so both statements stay, each naming its own.
			scheduleManagedLoginExpiry(c, row, a.Now())
			timedTextBy(c, func(form timeForm) string { return a.loginStatusText(row, form) }).FillWidth().FontSize(t.Rem(.85))
			ui.Text(c, saved).FillWidth().FontSize(t.Rem(.85))
		case row.Credential == "":
			ui.Text(c, a.text("reloginVerdictMissing")).FillWidth().FontSize(t.Rem(.85))
		case a.credentialSummary(row) != word:
			ui.Text(c, saved).FillWidth().FontSize(t.Rem(.85))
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
	ui.Text(c, a.text("reloginVerifyStore")).Bold().FontSize(t.Rem(.9)).Role(ui.RoleHeading).Level(2)
	ui.Text(c, a.text("reloginChecks")).FillWidth().FontSize(t.Rem(.85))
	commandFrame := func() ui.Element {
		return ui.Column(c).FillWidth().Gap(t.Space(.5)).Padding(t.Space(1), t.Space(2)).Radius(t.Radius).Background(t.Surface)
	}
	commandFrame().Children(func() {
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
		section := commandFrame()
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

// commandFont is the face of a command to run in a terminal.
const commandFont = "Menlo, Monaco, Consolas, monospace"

// copyReloginCommand writes command to the clipboard and leaves the result
// line the caller shows in feedback.
func copyReloginCommand(c *ui.Context, command string, feedback *string) {
	copyCommand(c, command, feedback, "reloginCommandCopied", "reloginCommandCopyFailed")
}

// copyCommand is copyReloginCommand with the lines that report success and failure.
func copyCommand(c *ui.Context, command string, feedback *string, copied, failed string) {
	c.WriteClipboardThen(command, func(err error) {
		*feedback = copied
		if err != nil {
			*feedback = failed
		}
	})
}

// commandCard offers a command to run in a terminal: an optional heading, a
// hint, the command and its copy button (left out without a command), then any
// further actions beside it.
type commandCard struct {
	heading, hint, command string
	// primary marks the copy as the panel's main action.
	primary bool
	// focus and focusKey bind the copy button when focus is set.
	focus    *string
	focusKey string
	actions  func()
}

// commandCardView draws card; c carries its key, under which the copy result
// is kept.
func (a *App) commandCardView(c *ui.Context, card commandCard) {
	t := c.Theme()
	// The edge separates the card from a panel of the same surface.
	_, edge := overviewRaisedSurface(c, a.effectiveOverviewBackground(c))
	section := ui.Column(c).FillWidth().Gap(t.Space(1)).Padding(t.Space(1.5)).Radius(t.Radius).Background(t.Surface).Border(1, edge)
	feedback := ui.Local(section, "copy", func() string { return "" })
	section.Children(func() {
		if card.heading != "" {
			ui.Text(c, card.heading).FillWidth().Bold().FontSize(t.Rem(.9))
		}
		if card.hint != "" {
			ui.Text(c, card.hint).FillWidth().FontSize(t.Rem(.8))
		}
		if card.command != "" {
			ui.Text(c, card.command).FillWidth().Font(commandFont).FontSize(t.Rem(.85))
		}
		ui.Row(c).FillWidth().Wrap().Gap(t.Space(1)).Children(func() {
			if card.command != "" {
				label := a.text("reloginCommandCopy")
				var button ui.Element
				if card.primary {
					button = ui.PrimaryButton(c.Key("copy-command"), label)
				} else {
					button = actionButton(c.Key("copy-command"), "copy", label, true)
				}
				if card.focus != nil {
					button.FocusBind(card.focus, card.focusKey)
				}
				button.HandleInput(ignoreRepeatedActivation).
					OnClick(func() { copyCommand(c, card.command, feedback, "commandCopied", "commandCopyFailed") })
			}
			if card.actions != nil {
				card.actions()
			}
		})
		if *feedback != "" {
			ui.Text(c, a.text(*feedback)).FillWidth().FontSize(t.Rem(.8)).Role(ui.RoleStatus)
		}
	})
}

// selectedGlobalAccount reports the recorded active account of the shared
// global selection, whose ordinary login the Overview panel reviews. After a
// failed refresh the previous list still decides it for Codex, whose re-login
// the CLI checks against the account it finds selected.
func (a *App) selectedGlobalAccount(row Account) bool {
	if a.closed || !a.live || a.failed && row.Tool != "codex" || a.Reader == nil || row.Tool != "claude" && row.Tool != "codex" ||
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
		button := actionButton(c.Key(key), "copy", a.text("reloginClaudeTerminalCopy"), true).AlignSelf(ui.Start).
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

// managementSessionsView is the page of existing sessions: the tool choice and
// that tool's list. Opening it reads nothing.
func (a *App) managementSessionsView(c *ui.Context) {
	t := c.Theme()
	if a.standaloneClaudeParent() {
		a.sessionToolPicker(c)
		if a.sessionTool() == "claude" {
			a.claudeParentControl(c)
		} else {
			managementEmptyState(c, a.text("managementUnconnected")).Role(ui.RoleStatus)
		}
		return
	}
	if !a.managementIsCLI() {
		a.sessionToolPicker(c)
		switch a.managementFixtureTool() {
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
		return
	}
	if a.Reader == nil {
		managementEmptyState(c, a.text("managementUnconnected"))
		return
	}
	a.sessionToolPicker(c)
	switch a.sessionTool() {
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
	case "codex":
		a.sessionsView(c)
	}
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
	if result.Scope.Project != "" {
		scopeLabel += " / " + result.Scope.Project
	}
	ui.Text(c, a.text("resultScope")+": "+scopeLabel).FillWidth().Bold().FontSize(t.Rem(.85))
	a.managementReadingTime(c, retainedManagementTime(result.retainedPlacesAt, result.ObservedAt))
}

// managementGlobalLines states the recorded global selection of tool, for
// the heading of an account's details: the shared or recorded selection, the
// isolated one, an unknown selection, and how it relates to projects.
func (a *App) managementGlobalLines(c *ui.Context, tool string) {
	mode, global, isolated := a.managementGlobal(tool)
	if !a.managementIsCLI() {
		if recorded := a.fixture.global[tool]; recorded != "" {
			global = recorded
		}
	}
	label := a.text("globalRecorded")
	if mode != "" {
		label = a.text("sharedRecorded")
	}
	t := c.Theme()
	ui.Column(c.Key("global-selection")).FillWidth().Gap(t.Space(.5)).Children(func() {
		ui.Text(c, label+": "+global).FillWidth().FontSize(t.Rem(.85))
		if mode == "isolated" {
			ui.Text(c, a.text("isolatedGlobal")+": "+isolated).FillWidth().FontSize(t.Rem(.85)).Bold()
		}
		if mode == "unknown" {
			ui.Text(c, a.text("selectionUnknown")).FillWidth().FontSize(t.Rem(.85))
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
				a.projectFolderControl(c)
				a.readVisibleManagement(c, false)
				read = a.projectReadControl(c)
			})
			if a.Project != "" && !absolutePath(a.Project) {
				ui.Text(c, a.text("pathInvalid")).TextColor(t.Warning)
			}
			a.projectFolderNotice(c)
		} else {
			actionButton(c.Key("management-start-read"), "refresh", a.text("readManagement"), true).AlignSelf(ui.Start).Disabled(a.mutationRunning() || a.collectionBusy).OnClick(a.readManagement)
		}
	}
	if !a.managementIsCLI() {
		a.fixtureBindings(c)
		return
	}
	if a.Reader == nil {
		managementEmptyState(c, a.text("managementUnconnected"))
		return
	}
	a.projectPinOutcomeView(c, read)
	a.projectPinCreateStatus(c)
	result := a.management
	if result == nil {
		result = a.managementSettingsReading
	}
	if result == nil {
		if a.currentProjectPinOperation() == nil && !a.pinCreate.forProject(a.Project) {
			state := "notRead"
			if a.managementLoading {
				// The read control already reports the read as a status.
				state = "readingManagement"
			}
			managementEmptyState(c, a.text(state)).AccessHidden(a.managementLoading)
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
		if !retained {
			a.projectFolderReading(c, result)
			a.projectPinCreateView(c, result)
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

// bindingModeText is a binding's mode in the UI language, with its profile.
func (a *App) bindingModeText(pin binding) string {
	mode := a.text("bindingMode:" + pin.Mode)
	if pin.Profile != "" {
		mode += " / " + pin.Profile
	}
	return mode
}

// liveBindingRow is one recorded binding as a table row. The selected
// directory's own actions sit in its card above the table, so its row has none.
func (a *App) liveBindingRow(pin binding, selected bool) bindingRow {
	row := bindingRow{directory: pin.Directory, mode: a.bindingModeText(pin), selected: selected}
	for _, tool := range shownTools(pin.Accounts) {
		row.accounts = append(row.accounts, profileAccountLine(tool, pin.Accounts[tool]))
		if path := pin.Stores[tool]; path != "" {
			row.stores = append(row.stores, bindingStore{tool: tool, path: path})
		}
	}
	if len(row.stores) == 0 {
		row.state = storeUnrecorded
	}
	if !selected {
		row.choose = func() { a.chooseProject(pin.Directory) }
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
		for _, tool := range shownTools(pin.Accounts) {
			account := pin.Accounts[tool]
			label := profileAccountLine(tool, account)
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
		mode := a.bindingModeText(pin)
		ui.Text(c, mode).FontSize(t.Rem(.85)).TextColor(t.TextMuted)
	}
	a.managementPanelOf(c, head, func() {
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(1)).Children(summary)
	})
}

// managementSettingsView is the Settings page: the app's own settings, then
// the locations kae and the chosen tool use, then the versions.
func (a *App) managementSettingsView(c *ui.Context) {
	t := c.Theme()
	a.settingsControls(c)
	defer a.versionFooter(c.Key("settings-version"))
	var result *managementResult
	if a.managementIsCLI() {
		a.readVisibleManagement(c, false)
		result = a.settingsManagementReading()
		if result == nil && a.Reader == nil {
			managementEmptyState(c, a.text("managementUnconnected"))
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
					managementEmptyState(c, a.text("noEntries"))
				}
			}
		}
		a.settingsDisclosure(c.Key("settings-location"), "settings-location-details", label, "", actions, content)
	})
	a.managementToolPlaces(c)
}

// managementToolPlaces is the panel of the chosen tool's places: the
// directories it reads for the selected project, or the demo's examples.
func (a *App) managementToolPlaces(c *ui.Context) {
	t := c.Theme()
	// The tool choice leads on its own surface, as on the session page.
	if a.managementIsCLI() {
		if a.Reader != nil {
			a.sessionToolPicker(c)
			a.managementToolReading(c, a.sessionTool())
		}
		return
	}
	tool := a.managementFixtureTool()
	a.sessionToolPicker(c)
	a.managementPanel(c, "folder", a.text("directories"), t.TextMuted, func() {
		if tool == "claude" {
			ui.Text(c, a.text("toolUser")+": ~/.claude").FontSize(t.Rem(.85))
			ui.Text(c, a.text("toolProject")+": ~/code/side-project/.claude").FontSize(t.Rem(.85))
			ui.Text(c, a.text("toolSession")+": ~/.claude/projects/-code-side-project").FontSize(t.Rem(.85))
		} else {
			managementEmptyState(c, a.text("directoryUnconnected"))
		}
		ui.Text(c, a.text("definitionUnconnected")).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
	})
}

func (a *App) managementRefreshControl(c *ui.Context) {
	pinReadback := a.managementSection == managementSettings && a.currentProjectPinOperation() != nil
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

// managementGlobal projects only the given tool, independently of
// the selected account, which can still belong to another tool.
func (a *App) managementGlobal(tool string) (mode, shared, isolated string) {
	if !a.live {
		return "", a.text("globalUnknown"), ""
	}
	mode, shared, isolated = recordedGlobalSelection(a.Accounts, tool)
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
