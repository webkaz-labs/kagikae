package overview

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// accountAuthState is the saved-credential state a row of the all-accounts
// table writes as a word: "ok", "expiring", "stale" or "" for unknown. An
// expiring credential whose deadline has passed reads as stale.
func (a *App) accountAuthState(row Account) (state string, by time.Time) {
	if a.live {
		state, by = row.Credential, row.ReloginBy
	} else {
		credential := a.fixture.auth[row.key()]
		state, by = credential.state, credential.by
	}
	switch state {
	case "ok", "stale":
	case "expiring":
		if !by.IsZero() && !by.After(a.Now()) {
			state = "stale"
		}
	default:
		state = ""
	}
	return state, by
}

// accountStateWord draws the credential state as words, never as an icon alone.
func (a *App) accountStateWord(c *ui.Context, state string, by time.Time) {
	t := c.Theme()
	word, color, icon := a.text("authUnknown"), t.TextMuted, false
	switch state {
	case "ok":
		word = a.text("authOK")
	case "stale":
		word, color, icon = a.text("authStale"), t.Danger, true
	case "expiring":
		word, color, icon = a.text("accountStateExpiring"), t.Warning, true
		if !by.IsZero() {
			word += " " + by.Local().Format("01/02")
		}
	}
	if c.Preferences().HighContrast {
		color = t.Text
	}
	stateWord(c, word, color, icon)
}

// accountsTableWide reports whether the all-accounts table has room for its
// columns; narrower windows and enlarged text stack the rows as cards.
func accountsTableWide(c *ui.Context) bool {
	width, _ := c.Size()
	return width-managementRailWidth(c)-2*c.Theme().Space(3) >= 520 && c.Preferences().TextScale <= 1
}

// managementAccountsTable lists every loaded account with its credential state
// in words. It keeps the tool and name order and never ranks accounts.
func (a *App) managementAccountsTable(c *ui.Context) {
	rows := visible(a.Accounts, "")
	if len(rows) == 0 {
		return
	}
	t := c.Theme()
	selected := a.managementSelectedAccount().key()
	deadline := func(row Account, by time.Time) {
		if by.IsZero() || row.Credential == "" && a.live {
			ui.Text(c, a.text("savedAuthNoEstimate")).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
			return
		}
		timedText(c, shortTime(by), exactTime(by)).FontSize(t.Rem(.8))
	}
	active := func(row Account) {
		if globalMarked(row) {
			ui.Text(c, a.activeLabel(row)).FontSize(t.Rem(.8))
		}
	}
	actions := func(row Account, state string) {
		ui.Row(c).Wrap().Gap(t.Space(.5)).Children(func() {
			label := a.text("accountInspect") + " · " + row.Tool + " " + row.Name
			key := "accounts-inspect:" + row.key()
			actionButton(c.Key(key), "manage", label, false).FocusBind(&a.managementFocusTarget, key).OnClick(func() {
				if a.live {
					a.SetManagementAccount(row.key())
				} else {
					a.selected = row.key()
				}
			})
			if state != "ok" && a.reloginGuideAvailable(row) {
				reloginKey := "accounts-relogin:" + row.key()
				reloginIconButton(c.Key(reloginKey), a.text("accountReloginOpen")+" · "+row.Tool+" "+row.Name, state != "").
					FocusBind(&a.managementFocusTarget, reloginKey).OnClick(func() {
					a.enterReloginGuide(row.key(), reloginFromManagement)
				})
			}
		})
	}
	title := a.text("accountsTableTitle")
	a.managementAccountPanel(c, "key", title, t.TextMuted, func() {
		if !accountsTableWide(c) {
			ui.Column(c.Key("accounts-cards")).FillWidth().Gap(t.Space(1.5)).Role(ui.RoleTable).Label(title).Children(func() {
				for _, row := range rows {
					state, by := a.accountAuthState(row)
					card := ui.Column(c.Key(row.key())).FillWidth().MinWidth(0).Gap(t.Space(.75)).Padding(t.Space(1.5)).
						Background(t.Background).Radius(t.Radius).Role(ui.RoleRow)
					if row.key() == selected {
						card.Border(1, a.periodOutline(c))
					}
					card.Children(func() {
						ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(t.Space(1.5)).Children(func() {
							toolIdentity(c, row.Tool)
							ui.Text(c, row.Name).Bold().FontSize(t.Rem(.9))
						})
						a.accountStateWord(c, state, by)
						deadline(row, by)
						active(row)
						actions(row, state)
					})
				}
			})
			return
		}
		columns := []tableColumn{
			{a.text("accountsColumnTool"), .8},
			{a.text("accountsColumnAccount"), 1},
			{a.text("accountsColumnState"), 1.3},
			{a.text("accountsColumnDeadline"), 1.1},
			{a.text("accountsColumnActive"), 1.1},
			{a.text("accountsColumnActions"), .8},
		}
		readOnlyTable(c.Key("accounts-table"), title, columns, tableRows{
			count: len(rows),
			key:   func(i int) string { return rows[i].key() },
			style: func(i int, row ui.Element) {
				if rows[i].key() == selected {
					row.Border(1, a.periodOutline(c))
				}
			},
			cell: func(i, column int) {
				row := rows[i]
				state, by := a.accountAuthState(row)
				switch column {
				case 0:
					toolIdentity(c, row.Tool)
				case 1:
					ui.Text(c, row.Name).Bold().FontSize(t.Rem(.85))
				case 2:
					a.accountStateWord(c, state, by)
				case 3:
					deadline(row, by)
				case 4:
					active(row)
				default:
					actions(row, state)
				}
			},
		}).Padding(t.Space(1), 0).Background(t.Background).Radius(t.Radius)
	})
}
