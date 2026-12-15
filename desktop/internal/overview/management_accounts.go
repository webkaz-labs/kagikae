package overview

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// accountsTableMinWidth is the content width the table needs at standard text
// size; narrower windows and enlarged text stack the rows as cards.
const accountsTableMinWidth = 520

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
	inspected                                  bool
	identity, state, deadline, active, actions func()
}

func (a *App) accountsRowViews(c *ui.Context) []accountsRowView {
	t := c.Theme()
	inspected := a.managementSelectedAccount().key()
	var views []accountsRowView
	for _, row := range visible(a.Accounts, "") {
		word, warn := a.accountAuthWord(row)
		by, hasDeadline := a.accountsDeadline(row)
		v := accountsRowView{row: row, inspected: row.key() == inspected}
		v.identity = func() {
			ui.Row(c).AlignItems(ui.Center).Gap(t.Space(1.5)).Children(func() {
				toolIdentity(c, row.Tool)
				ui.Text(c, row.Name).Bold().FontSize(t.Rem(.9))
			})
		}
		v.state = func() {
			color := t.TextMuted
			if warn {
				color = t.Warning
			}
			stateWord(c, word, color, warn)
		}
		v.deadline = func() {
			if !hasDeadline {
				ui.Text(c, a.text("authDeadlineUnavailable")).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
				return
			}
			timedText(c, shortTime(by), exactTime(by)).FontSize(t.Rem(.8))
		}
		v.active = func() {
			if globalMarked(row) {
				ui.Text(c, a.activeLabel(row)).FontSize(t.Rem(.8))
			}
		}
		v.actions = func() {
			ui.Row(c).Wrap().Gap(t.Space(.5)).Children(func() {
				inspectKey := "accounts-inspect:" + row.key()
				actionButton(c.Key(inspectKey), "manage", a.text("accountInspect")+a.separator()+row.Tool+" "+row.Name, false).
					FocusBind(&a.managementFocusTarget, inspectKey).OnClick(func() {
					a.SetManagementAccount(row.key())
					a.managementFocusTarget = "management-account-details:" + row.key()
				})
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

// managementAccountsTable lists every loaded account, starting from its
// Overview row's login word (see accountAuthWord). It keeps the tool and name order and never ranks
// accounts.
func (a *App) managementAccountsTable(c *ui.Context) {
	views := a.accountsRowViews(c)
	if len(views) == 0 {
		return
	}
	title := a.text("accountsTableTitle")
	a.managementAccountPanel(c, "key", title, c.Theme().TextMuted, func() {
		if managementContentFits(c, accountsTableMinWidth) {
			a.accountsTable(c, title, views)
		} else {
			a.accountsCards(c, views)
		}
	})
}

// batchReloginTable lends the batch re-login demo the account states and
// column titles of the table above.
func (a *App) batchReloginTable(c *ui.Context) batchReloginTable {
	table := batchReloginTable{
		columns: [3]string{a.text("accountsColumnAccount"), a.text("accountsColumnState"), a.text("accountsColumnDeadline")},
		views:   make(map[string]accountsRowView),
	}
	for _, view := range a.accountsRowViews(c) {
		table.views[view.row.Tool+" / "+view.row.Name] = view
	}
	return table
}

// accountsTable gives one row per account; its row, cell and table keys match
// the cards', so focus survives a change of layout.
func (a *App) accountsTable(c *ui.Context, title string, views []accountsRowView) {
	t := c.Theme()
	columns := []tableColumn{
		{a.text("accountsColumnAccount"), 1.4},
		{a.text("accountsColumnState"), 1.3},
		{a.text("accountsColumnDeadline"), 1.1},
		{a.text("accountsColumnActive"), 1.1},
		{a.text("accountsColumnActions"), .8},
	}
	readOnlyTable(c.Key("accounts-table"), title, columns, tableRows{
		count: len(views),
		key:   func(i int) string { return views[i].row.key() },
		style: func(i int, row ui.Element) {
			if views[i].inspected {
				row.Border(1, a.periodOutline(c))
			}
		},
		cell: func(i, column int) {
			v := views[i]
			switch column {
			case 0:
				v.identity()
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
	t := c.Theme()
	ui.Column(c.Key("accounts-table")).FillWidth().Gap(t.Space(1.5)).Children(func() {
		for _, v := range views {
			card := ui.Column(c.Key(v.row.key())).FillWidth().MinWidth(0).Gap(t.Space(.75)).Padding(t.Space(1.5)).
				Background(t.Background).Radius(t.Radius)
			if v.inspected {
				card.Border(1, a.periodOutline(c))
			}
			card.Children(func() {
				part := func(column int, draw func()) {
					ui.Column(c.Key(column)).FillWidth().Gap(t.Space(.25)).AlignItems(ui.Start).Children(draw)
				}
				part(0, v.identity)
				part(1, v.state)
				part(2, func() {
					ui.Text(c, a.text("accountsColumnDeadline")).FontSize(t.Rem(.7)).TextColor(t.TextMuted)
					v.deadline()
				})
				if globalMarked(v.row) {
					part(3, v.active)
				}
				part(4, v.actions)
			})
		}
	})
}
