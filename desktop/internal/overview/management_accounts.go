package overview

import (
	"fmt"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
)

// accountsTableMinWidth is the content width the table needs at standard text
// size; narrower windows and enlarged text stack the rows as cards.
const accountsTableMinWidth = 520

// accountsSplitMinWidth is the content width for the table and the details
// side by side: the table without its global column (account, state and
// deadline cells and the fixed actions) beside the details' panels.
const accountsSplitMinWidth = 600

// accountsActionsWidth fits a row's switch and re-login actions.
const accountsActionsWidth = 72

// accountsSelectKey is the key of the control that selects an account in the
// table, in its row cell and in its card.
func accountsSelectKey(key string) string { return "accounts-inspect:" + key }

// managementAccountHeadingKey is the focus key of the heading of an account's
// details.
func managementAccountHeadingKey(key string) string { return "management-account-heading:" + key }

const managementAccountBackKey = "account-detail-back"

// accountsDeadline is the saved-credential deadline a row shows; ok is false
// when no estimate exists.
func (a *App) accountsDeadline(row Account) (by time.Time, ok bool) {
	if a.live {
		by = row.ReloginBy
		ok = row.Credential != ""
	} else {
		by = a.fixture.auth[row.key()].by
		ok = true
	}
	return by, ok && !by.IsZero()
}

// accountsRowView is one account of the table, drawn by the table's cells or
// by a card's parts. The pieces are built once per row.
type accountsRowView struct {
	row                                        Account
	inspected, marked                          bool
	identity, state, deadline, active, actions func()
	// summary is the account cell beside the details: the account with its
	// state, deadline and global selection, which that table has no columns for.
	summary func()
}

func (a *App) accountsRowViews(c *ui.Context) []accountsRowView {
	t := c.Theme()
	inspected := a.managementSelectedAccount().key()
	var views []accountsRowView
	for _, row := range visible(a.Accounts, "") {
		word, warn := a.accountAuthWord(row)
		by, hasDeadline := a.accountsDeadline(row)
		selection, marked := a.rowSelectionLabel(row)
		v := accountsRowView{row: row, inspected: row.key() == inspected, marked: marked}
		v.identity = func() {
			a.accountsSelectControl(c, row, v.inspected)
		}
		v.summary = func() {
			a.accountsSelectControl(c, row, v.inspected)
			v.state()
			tableCardTitled(c, a.text("accountsColumnDeadline"), v.deadline)
			if marked {
				tableCardTitled(c, a.text("accountsColumnActive"), v.active)
			}
		}
		v.state = func() {
			stateWord(c, word, stateWordColor(c, warn), warn)
		}
		v.deadline = func() {
			if !hasDeadline {
				ui.Text(c, a.text("authDeadlineUnavailable")).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
				return
			}
			timedText(c, shortTime(by), exactTime(by)).FontSize(t.Rem(.8))
		}
		v.active = func() {
			if marked {
				ui.Text(c, selection).FontSize(t.Rem(.8))
			}
		}
		v.actions = func() {
			ui.Row(c).Wrap().Gap(t.Space(.5)).Children(func() {
				a.accountsSwitchAction(c, row)
				if a.reloginGuideAvailable(row) {
					reloginKey := "accounts-relogin:" + row.key()
					reloginIconButton(c.Key(reloginKey), a.text("accountReloginOpen")+a.separator()+row.Tool+" "+row.Name, a.reloginRowWarns(row)).
						FocusBind(&a.managementFocusTarget, reloginKey).OnClick(func() {
						a.enterReloginGuide(row.key(), reloginFromManagement)
					})
				}
			})
		}
		views = append(views, v)
	}
	return views
}

// accountsSelectControl names the row's account and selects it: the table is
// how the page chooses the account whose details it shows. Where the details
// replace the table, choosing opens them.
func (a *App) accountsSelectControl(c *ui.Context, row Account, selected bool) {
	t := c.Theme()
	key := accountsSelectKey(row.key())
	label := row.Tool + " " + row.Name
	help, blocked := a.text("accountInspect"), ""
	if a.mutationRunning() {
		// A running operation keeps the account its progress belongs to.
		blocked = a.quickSwitchDisabledReason()
		help = a.joinParts(help, blocked)
	}
	button := ui.ButtonBase(c.Key(key)).Label(label).Tooltip(help).AccessSelected(selected).
		// Still focusable while an operation runs, so an entry can rest on the
		// row; choosing does nothing then (selectManagementAccount).
		AccessDisabled(a.mutationRunning()).Description(blocked).
		Padding(t.Space(.5), t.Space(.75)).Margin(-t.Space(.5), -t.Space(.75)).Radius(t.Radius).
		FocusBind(&a.managementFocusTarget, key).HandleInput(ignoreRepeatedActivation).
		OnClick(func() { a.selectManagementAccount(row.key(), managementAccountSplit(c)) })
	// The row around the control shows the hover and press look (rowChoice).
	button.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(t.Space(1.5)).Children(func() {
			toolIdentity(c, row.Tool)
			ui.Text(c, row.Name).Bold().FontSize(t.Rem(.9))
		})
	})
}

// accountsRowChoice lets a press anywhere on an account's row or card select
// it, as its name does; the switch and re-login buttons keep their own press.
func (a *App) accountsRowChoice(c *ui.Context, row ui.Element, v accountsRowView) {
	key := v.row.key()
	rowChoice(c, row, v.inspected, func() { a.selectManagementAccount(key, managementAccountSplit(c)) })
}

// selectManagementAccount makes key the selected account of Management and
// Overview. Where the details replace the table, focus moves to their heading;
// beside the table it stays on the row.
func (a *App) selectManagementAccount(key string, split bool) {
	// A running operation keeps the account its progress belongs to.
	if a.closed || a.mutationRunning() || !slices.ContainsFunc(a.Accounts, func(row Account) bool { return row.key() == key }) {
		return
	}
	a.SetManagementAccount(key)
	a.revealOverviewAccount(key)
	a.managementFocusTarget = accountsSelectKey(key)
	// Only a page without room for both replaces the table, so a choice
	// beside the details keeps the row when the window narrows, whatever
	// entry opened the details before.
	a.managementAccountDetail = !split
	if !split {
		a.managementScroll = ui.ScrollState{}
		a.managementFocusTarget = managementAccountHeadingKey(key)
	}
}

// managementAccountDetailReplaces reports whether the account page shows the
// selected account's details in place of the table.
func (a *App) managementAccountDetailReplaces(c *ui.Context) bool {
	return a.managementSection == managementAccount && !a.managementReloginGuide && a.managementBatchRelogin == nil &&
		a.managementAccountDetail && !managementAccountSplit(c) && a.managementSelectedAccount().Tool != "" &&
		(!a.managementIsCLI() || a.Reader != nil)
}

// closeManagementAccountDetail returns from the details that replaced the
// table to the table, with focus on the account's row.
func (a *App) closeManagementAccountDetail() {
	a.managementAccountDetail = false
	a.managementScroll = ui.ScrollState{}
	if key := a.managementSelectedAccount().key(); key != "" {
		a.managementFocusTarget = accountsSelectKey(key)
	}
}

// accountsSwitchAction offers the Overview row's switch for an account the
// row could switch to: the same target, check and route (startOverviewSwitch),
// with its progress in the same place.
func (a *App) accountsSwitchAction(c *ui.Context, row Account) {
	target, offered := a.overviewSwitchOffer(row)
	if !offered {
		return
	}
	key := "accounts-switch:" + row.key()
	if a.overviewSwitchPending(row.key()) {
		a.quickSwitchPendingStatus(c, key, &a.managementFocusTarget)
		return
	}
	label := a.quickSwitchActionLabel(target)
	reason := a.quickSwitchDisabledReason()
	// Another switch under review or being previewed must not be replaced
	// unseen; the reason says which.
	switch {
	case reason != "":
	case a.quickSwitchTarget != nil && a.quickSwitchOpen:
		reason = a.text("quickSwitchInOverview")
	case a.quickSwitchTarget != nil || a.switchPreviewing:
		reason = a.text("switchPreviewing")
	}
	note, _ := a.switchCandidateNote(row)
	a.quickSwitchActionButton(actionButton(c.Key(key), "mark", label, false), label, reason, note,
		&a.managementFocusTarget, key, func() { a.startManagementRowSwitch(row.key()) })
}

// startManagementRowSwitch starts the Overview row's switch from the account
// table. A switch that needs its review brings Overview forward, where the
// review opens: at once when the selection is unknown, otherwise when the
// preview asks for it.
func (a *App) startManagementRowSwitch(key string) {
	if a.quickSwitchTarget != nil || a.switchPreviewing {
		return
	}
	a.startOverviewSwitch(key)
	switch {
	case a.quickSwitchTarget == nil || a.quickSwitchSource != key:
	case a.quickSwitchOpen:
		a.showQuickSwitchReviewInOverview()
	default:
		a.quickSwitchFromManagement = true
	}
}

// managementQuickSwitchNotice says, above the account table, that a switch
// review is open in Overview, with the action that shows it.
func (a *App) managementQuickSwitchNotice(c *ui.Context) {
	if a.quickSwitchTarget == nil || !a.quickSwitchOpen || a.switchApplying {
		return
	}
	t := c.Theme()
	ui.Row(c.Key("management-quick-switch-notice")).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(1)).Role(ui.RoleStatus).Children(func() {
		ui.Text(c, a.text("quickSwitchInOverview")).Grow(1).Basis(0).MinWidth(t.Rem(12)).FontSize(t.Rem(.85)).TextColor(t.Warning)
		if a.ReturnOverview != nil {
			actionButton(c.Key(managementQuickSwitchReviewKey), "back", a.text("quickSwitchReviewInOverview"), true).
				FocusBind(&a.managementFocusTarget, managementQuickSwitchReviewKey).HandleInput(ignoreRepeatedActivation).
				OnClick(a.showQuickSwitchReviewInOverview)
		}
	})
}

const managementQuickSwitchReviewKey = "management-quick-switch-review"

// managementAccountsTable lists every loaded account, starting from its
// Overview row's login word (see accountAuthWord). It keeps the tool and name
// order and never ranks accounts. Beside the details (split) the table has
// two columns: the account with its state, deadline and global selection, and
// the actions.
func (a *App) managementAccountsTable(c *ui.Context, split bool) {
	views := a.accountsRowViews(c)
	if len(views) == 0 {
		return
	}
	title := a.text("accountsTableTitle")
	a.managementPanel(c, "manage", title, c.Theme().TextMuted, func() {
		switch {
		case split:
			a.accountsTable(c, title, views, true)
		case managementTableFits(c, accountsTableMinWidth, 0):
			a.accountsTable(c, title, views, false)
		default:
			a.accountsCards(c, views)
		}
	})
}

// batchReloginTable lends the batch re-login demo the account states and
// column titles of the table above.
func (a *App) batchReloginTable(c *ui.Context) batchReloginTable {
	table := batchReloginTable{
		title:   a.text("accountsTableTitle"),
		columns: a.accountsColumns()[:3],
		views:   make(map[string]accountsRowView),
	}
	for _, view := range a.accountsRowViews(c) {
		table.views[view.row.key()] = view
	}
	return table
}

// accountsColumns defines the columns of the account-state table: the Account,
// Credential status and Deadline columns come first, so a screen that shows
// only those (the batch re-login demo) takes the leading three.
func (a *App) accountsColumns() []tableColumn {
	return []tableColumn{
		{a.text("tableColumnAccount"), 1.4},
		{a.text("accountsColumnState"), 1.3},
		{a.text("accountsColumnDeadline"), 1.1},
		{a.text("accountsColumnActive"), 1.1},
		{a.text("tableColumnActions"), .8},
	}
}

// accountsSelectedStyle marks the selected account's row or card.
func (a *App) accountsSelectedStyle(c *ui.Context, element ui.Element) {
	element.Border(1, a.periodOutline(c)).Background(c.Theme().Surface.Mix(c.Theme().Accent, .10)).AccessSelected(true)
}

// accountsTable gives one row per account; its row, cell and table keys match
// the cards', so focus survives a change of layout. beside is the narrow
// table next to the details.
func (a *App) accountsTable(c *ui.Context, title string, views []accountsRowView, beside bool) {
	t := c.Theme()
	columns := a.accountsColumns()
	// Beside the details, the account cell carries the state, deadline and
	// global selection on lines of their own, and the actions keep one width;
	// the cells keep their keys, so focus follows a change of layout.
	keys := []int{0, 1, 2, 3, 4}
	var actionsWidth float32
	if beside {
		columns = []tableColumn{{a.text("accountsColumnSummary"), 1}, columns[4]}
		keys = []int{0, 4}
		actionsWidth = accountsActionsWidth
	}
	readOnlyTable(c.Key("accounts-table"), title, columns, tableRows{
		count: len(views),
		key:   func(i int) string { return views[i].row.key() },
		style: func(i int, row ui.Element) {
			if views[i].inspected {
				a.accountsSelectedStyle(c, row)
			} else {
				// The same edge in every row keeps the cells on one x.
				row.Border(1, ui.Transparent)
			}
			a.accountsRowChoice(c, row, views[i])
		},
		center:    !beside,
		lastWidth: actionsWidth,
		cellKey:   func(column int) int { return keys[column] },
		cell: func(i, column int) {
			v := views[i]
			switch keys[column] {
			case 0:
				if beside {
					v.summary()
				} else {
					v.identity()
				}
			case 1:
				v.state()
			case 2:
				v.deadline()
			case 3:
				v.active()
			default:
				v.actions()
			}
		},
	}).Padding(t.Space(1), 0).Background(t.Background).Radius(t.Radius)
}

// accountsCards stacks one card per account at narrow widths or larger text.
func (a *App) accountsCards(c *ui.Context, views []accountsRowView) {
	tableCardStack(c, "accounts-table").Children(func() {
		for _, v := range views {
			card := tableCardFrame(c, v.row.key())
			if v.inspected {
				a.accountsSelectedStyle(c, card)
			}
			a.accountsRowChoice(c, card, v)
			card.Children(func() {
				tableCardPart(c, 0, v.identity)
				tableCardPart(c, 1, v.state)
				tableCardPart(c, 2, func() { tableCardTitled(c, a.text("accountsColumnDeadline"), v.deadline) })
				if v.marked {
					tableCardPart(c, 3, func() { tableCardTitled(c, a.text("accountsColumnActive"), v.active) })
				}
				tableCardPart(c, 4, v.actions)
			})
		}
	})
}

// managementAccountDetailView is the selected account's details: its heading,
// quota, global switch, authentication and the projects bound to it. replaced
// is true where the details stand in for the table and lead back to it.
func (a *App) managementAccountDetailView(c *ui.Context, row Account, replaced bool) {
	t := c.Theme()
	// One key for every account: the switch panel's progress and result keep
	// their focus when another account is selected.
	ui.Column(c.Key("account-detail")).FillWidth().MinWidth(0).Gap(t.Space(2)).Children(func() {
		if replaced {
			ui.Row(c).Children(func() {
				actionButton(c.Key(managementAccountBackKey), "back", a.text("backToAccounts"), true).
					FocusBind(&a.managementFocusTarget, managementAccountBackKey).HandleInput(ignoreRepeatedActivation).
					OnClick(a.closeManagementAccountDetail)
			})
		}
		a.managementAccountHeading(c, row)
		a.managementAccountQuota(c, row)
		if a.managementIsCLI() {
			a.switchView(c)
		}
		a.managementPanel(c, "key", a.text("accountAuthTitle"), t.TextMuted, func() {
			if !a.managementIsCLI() {
				if credential := a.authBadge(row); credential != "" {
					ui.Text(c, credential).FontSize(t.Rem(.85)).TextColor(t.Warning)
				} else {
					managementEmptyState(c, a.text("authOK"))
				}
				return
			}
			if !a.live {
				managementEmptyState(c, a.text("accountNotRead"))
				return
			}
			a.managementAccountStatus(c, row)
		})
		a.managementAccountPins(c, row)
	})
}

// managementAccountHeading names the account, gives the table's word for its
// login and states the tool's recorded global selection.
func (a *App) managementAccountHeading(c *ui.Context, row Account) {
	t := c.Theme()
	ui.Column(c).FillWidth().MinWidth(0).Gap(t.Space(.75)).Children(func() {
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(1.5)).Children(func() {
			toolIdentityWithMark(c, row.Tool, a.managementProviderMark)
			key := managementAccountHeadingKey(row.key())
			ui.Text(c, row.Name).Bold().FontSize(t.Rem(1.1)).Role(ui.RoleHeading).Level(2).
				Label(row.Tool+" "+row.Name).TabStop(false).FocusBind(&a.managementFocusTarget, key)
			word, warn := a.accountAuthWord(row)
			stateWord(c, word, stateWordColor(c, warn), warn)
		})
		a.managementGlobalLines(c, row.Tool)
	})
}

// managementAccountQuota shows the account's current windows with the
// Overview row's meters and values, and leads to Overview for history and
// forecasts.
func (a *App) managementAccountQuota(c *ui.Context, row Account) {
	t := c.Theme()
	a.managementPanel(c, "clock", a.text("accountQuotaTitle"), t.TextMuted, func() {
		// Beside the table the details are narrow, so each window takes a line.
		columns := 2
		if managementAccountSplit(c) {
			columns = 1
		}
		a.overviewMetersIn(c, row, a.Now(), columns)
		if a.ReturnOverview == nil {
			return
		}
		key := "account-quota-overview:" + row.key()
		// Overview's open switch review stays until the person leaves it.
		reviewing := a.quickSwitchTarget != nil && a.quickSwitchOpen
		history := actionButton(c.Key(key), "activity", a.text("accountQuotaHistory"), true).AlignSelf(ui.Start).Disabled(reviewing)
		if reviewing {
			history.Description(a.text("quickSwitchInOverview")).Tooltip(a.text("quickSwitchInOverview"))
		}
		history.FocusBind(&a.managementFocusTarget, key).HandleInput(ignoreRepeatedActivation).OnClick(func() {
			if a.ReturnOverview == nil || a.quickSwitchOpen {
				return
			}
			a.managementOverviewDetail = row.key()
			a.ReturnOverview()
		})
	})
}

// managementAccountPins lists the projects whose recorded binding names this
// account, from the bindings Management already read; it reads nothing. Tools
// without project bindings have no such panel.
func (a *App) managementAccountPins(c *ui.Context, row Account) {
	if row.Tool != "claude" && row.Tool != "codex" {
		return
	}
	t := c.Theme()
	type pinned struct{ directory, mode string }
	var pins []pinned
	state := "available"
	if a.managementIsCLI() {
		result := a.management
		if result == nil {
			result = a.managementSettingsReading
		}
		if result == nil {
			state = ""
		} else {
			state = result.PinsState
			for _, pin := range result.Pins {
				if pin.Accounts[row.Tool] != row.Name {
					continue
				}
				pins = append(pins, pinned{pin.Directory, a.bindingModeText(pin)})
			}
		}
	} else if row.Tool == "claude" {
		for _, pin := range a.fixture.pins {
			if pin.account == row.Name {
				pins = append(pins, pinned{pin.directory, a.text("bindingMode:" + pin.mode)})
			}
		}
	}
	title := a.text("accountPinsTitle")
	if state == "available" || state == "partial" {
		title = fmt.Sprintf(a.text("accountPinsCount"), len(pins))
	}
	a.managementPanel(c, "folder", title, t.TextMuted, func() {
		switch state {
		case "":
			managementEmptyState(c, a.text("accountPinsNotRead"))
			return
		case "partial", "unavailable":
			ui.Text(c, a.text(state)).FillWidth().FontSize(t.Rem(.85)).TextColor(t.Warning)
		}
		if len(pins) == 0 && state != "unavailable" {
			managementEmptyState(c, a.text("accountPinsNone"))
		}
		for _, pin := range pins {
			ui.Row(c).FillWidth().Wrap().AlignItems(ui.Baseline).Gap(t.Space(1)).Children(func() {
				ui.Text(c, pin.directory).Grow(1).Basis(0).MinWidth(0).FontSize(t.Rem(.85)).Selectable()
				ui.Text(c, pin.mode).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
			})
		}
	})
}
