package overview

import (
	"fmt"
	"slices"

	"github.com/egoist/mygo/ui"
)

// bindingsTableMinWidth is the content width the bindings table needs at
// standard text size; narrower windows and enlarged text stack the rows as
// cards.
const bindingsTableMinWidth = 560

// bindingStore is one recorded store path; tool is empty when the row names
// a single tool already.
type bindingStore struct{ tool, path string }

// storeState says whether a binding has store paths to show, and if not, why.
type storeState int

const (
	// storeListed: the row has store paths.
	storeListed storeState = iota
	// storeUnrecorded: the CLI recorded no store for the binding.
	storeUnrecorded
	// storeMissing: the binding's store does not exist (a demo example).
	storeMissing
)

// The columns of the table, in order. The action column exists only when a
// row has an action.
const (
	bindingColProject = iota
	bindingColAccount
	bindingColMode
	bindingColStore
	bindingColActions
)

// bindingRow is one bound directory of the Project table, drawn by a table
// row or by a card. choose is the row's action, nil when it has none.
type bindingRow struct {
	directory string
	accounts  []string
	mode      string
	stores    []bindingStore
	state     storeState
	selected  bool
	choose    func()
}

// bindingChooseFocus is the focus key of a binding's choose action.
func bindingChooseFocus(directory string) string { return "project:" + directory }

// bindingsTable lists the bound directories in a panel under heading, as a
// table whose rows lead with the project path on a line of its own and put
// account, mode and store below it, with an action column when a row has an
// action, and as cards when the table has no room. A binding with no store
// says so in words. The note under it qualifies the store paths; empty, when
// set, is what the panel says when there is no row.
func (a *App) bindingsTable(c *ui.Context, heading string, rows []bindingRow, note, empty string) {
	t := c.Theme()
	head := managementPanelHead{key: "bindings", icon: "folder", title: heading, tint: t.TextMuted}
	if len(rows) == 0 {
		a.managementPanelOf(c, head, func() {
			if empty != "" {
				managementEmptyState(c, empty)
			}
		})
		return
	}
	// The project path leads its row at the full width, so its column has no
	// share of the line below it.
	columns := []tableColumn{
		bindingColProject: {title: a.text("bindingColumnProject")},
		bindingColAccount: {a.text("tableColumnAccount"), 1},
		bindingColMode:    {a.text("bindingColumnMode"), 1},
		bindingColStore:   {a.text("bindingColumnStore"), 2.6},
	}
	if slices.ContainsFunc(rows, func(r bindingRow) bool { return r.choose != nil }) {
		columns = append(columns, tableColumn{a.text("tableColumnActions"), .8})
	}
	// Two records can name one directory; only the first row's action is a
	// focus target by name.
	first := make([]bool, len(rows))
	seen := map[string]bool{}
	for i, r := range rows {
		first[i], seen[r.directory] = !seen[r.directory], true
	}
	cell := func(i, column int) {
		r := rows[i]
		switch column {
		case bindingColProject:
			ui.Text(c, r.directory).MinWidth(0).MaxWidthPercent(100).FontSize(t.Rem(.85)).Bold().Selectable().Tooltip(r.directory)
		case bindingColAccount:
			for _, account := range r.accounts {
				ui.Text(c, account).MinWidth(0).FontSize(t.Rem(.85))
			}
		case bindingColMode:
			ui.Text(c, r.mode).MinWidth(0).FontSize(t.Rem(.85))
		case bindingColStore:
			switch r.state {
			case storeMissing:
				stateWord(c, a.text("bindingStoreNone"), t.Warning, true)
			case storeUnrecorded:
				stateWord(c, a.text("bindingStoreUnrecorded"), t.TextMuted, false)
			}
			for _, store := range r.stores {
				ui.Row(c).FillWidth().Wrap().Gap(t.Space(1)).Children(func() {
					if store.tool != "" {
						ui.Text(c, store.tool).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
					}
					ui.Text(c, store.path).MinWidth(0).MaxWidthPercent(100).FontSize(t.Rem(.8)).TextColor(t.TextMuted).Selectable()
				})
			}
		case bindingColActions:
			if r.choose != nil {
				// The visible word is short; the name still says what is chosen.
				button := actionButtonBase(c.Key(bindingChooseFocus(r.directory)), "folder", a.text("chooseProjectShort"), true).
					Label(a.text("chooseProject") + a.separator() + r.directory).Tooltip(r.directory).
					HandleInput(ignoreRepeatedActivation).OnClick(r.choose)
				if first[i] {
					button.FocusBind(&a.managementFocusTarget, bindingChooseFocus(r.directory))
				}
			}
		}
	}
	// Two records can name one directory, so a row's key is its position.
	key := func(i int) string { return fmt.Sprint("binding-", i) }
	// The rows or cards sit in a panel under its heading, as in the account table.
	a.managementPanelOf(c, head, func() {
		if managementContentFits(c, bindingsTableMinWidth) {
			readOnlyTable(c.Key("bindings-table"), heading, columns, tableRows{
				count: len(rows), key: key, lead: true,
				style: func(i int, row ui.Element) {
					if rows[i].selected {
						row.Border(1, a.periodOutline(c))
					}
				},
				cell: cell,
			}).Padding(t.Space(1), 0).Background(t.Background).Radius(t.Radius)
		} else {
			tableCardStack(c, "bindings-table").Label(heading).Children(func() {
				for i, r := range rows {
					card := tableCardFrame(c, key(i))
					if r.selected {
						card.Border(1, a.periodOutline(c))
					}
					card.Children(func() {
						for column := range columns {
							tableCardPart(c, column, func() {
								if column == bindingColAccount || column == bindingColMode || column == bindingColStore {
									tableCardTitled(c, columns[column].title, func() { cell(i, column) })
									return
								}
								cell(i, column)
							})
						}
					})
				}
			})
		}
		if note != "" && slices.ContainsFunc(rows, func(r bindingRow) bool { return len(r.stores) > 0 }) {
			ui.Text(c, note).FontSize(t.Rem(.8)).TextColor(t.TextMuted)
		}
	})
}
