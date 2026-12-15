package overview

import (
	"fmt"

	"github.com/egoist/mygo/ui"
)

// The account details build on these parts so that other screens can share
// them: an attention band, status tiers, section headings and a read-only
// table.

type noticeLevel int

const (
	noticeWarning noticeLevel = iota
	noticeDanger
)

// notice is one line of an attention band.
type notice struct {
	text  string
	level noticeLevel
}

// noticeBandLines is how many notices the band shows; it counts the rest.
const noticeBandLines = 2

// noticeBand draws the notices, most severe first, as static text with an
// icon on each line; color only reinforces the words.
func (a *App) noticeBand(c *ui.Context, notices []notice) {
	if len(notices) == 0 {
		return
	}
	t := c.Theme()
	shown := notices[:min(len(notices), noticeBandLines)]
	band := ui.Column(c).FillWidth().Gap(t.Space(.5)).Padding(t.Space(1), t.Space(1.5)).Radius(t.Radius)
	tintNoticeBand(c, band, notices[0].level)
	band.Children(func() {
		for i, n := range shown {
			text := n.text
			if i == len(shown)-1 && len(notices) > len(shown) {
				text += " " + fmt.Sprintf(a.text("noticeMore"), len(notices)-len(shown))
			}
			color := noticeColor(c, n.level)
			ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(t.Space(1)).Children(func() {
				ui.Icon(c, actionIcons["warning"]).Size(14, 14).Shrink(0).TextColor(color).AccessHidden(true)
				ui.Text(c, text).Grow(1).Basis(0).MinWidth(0).FontSize(t.Rem(.8)).TextColor(t.Text)
			})
		}
	})
}

// noticeColor is the icon color of a notice line; high contrast uses the text color.
func noticeColor(c *ui.Context, level noticeLevel) ui.Color {
	t := c.Theme()
	switch {
	case c.Preferences().HighContrast:
		return t.Text
	case level == noticeDanger:
		return t.Danger
	default:
		return t.Warning
	}
}

// tintNoticeBand gives a band its tint, or an outline in high contrast, so that
// a band that is a button looks like one that is static text.
func tintNoticeBand(c *ui.Context, band ui.Element, level noticeLevel) {
	t := c.Theme()
	switch {
	case c.Preferences().HighContrast:
		band.Border(1, t.Text)
	case level == noticeDanger:
		band.Background(t.Danger.Alpha(.12))
	default:
		band.Background(t.Warning.Alpha(.12))
	}
}

// statusTier orders the periods of one account, most urgent first. It never
// ranks accounts.
type statusTier int

const (
	tierReached statusTier = iota
	tierBeforeReset
	tierNear
	tierNormal
)

// nearLimitPercent is where the near-limit tier and the warning color begin.
const nearLimitPercent = 80

// statusWord draws the tier's word, with an icon for the urgent tiers.
func (a *App) statusWord(c *ui.Context, tier statusTier) {
	t := c.Theme()
	key, color, icon := "usageStateNormal", t.TextMuted, false
	switch tier {
	case tierReached:
		key, color, icon = "usageStateReached", t.Danger, true
	case tierBeforeReset:
		key, color, icon = "usageStateBeforeReset", t.Warning, true
	case tierNear:
		key, color, icon = "usageStateNear", t.Warning, true
	}
	stateWord(c, a.text(key), color, icon)
}

// stateWord draws a state as words, with an icon when it is urgent.
func stateWord(c *ui.Context, word string, color ui.Color, icon bool) {
	t := c.Theme()
	if c.Preferences().HighContrast {
		color = t.Text
	}
	ui.Row(c).AlignItems(ui.Center).Gap(t.Space(.5)).Children(func() {
		if icon {
			ui.Icon(c, actionIcons["warning"]).Size(12, 12).Shrink(0).TextColor(color).AccessHidden(true)
		}
		text := ui.Text(c, word).FontSize(t.Rem(.75)).TextColor(color)
		if icon {
			text.Bold()
		}
	})
}

// tableFits reports whether a read-only table has room: at standard text size
// and not narrower than 440. Otherwise the same rows stack as cards.
func tableFits(c *ui.Context) bool {
	width, _ := c.Size()
	return width >= 440 && c.Preferences().TextScale <= 1
}

// sectionHeading names a section of a screen.
func sectionHeading(c *ui.Context, text string) ui.Element {
	return ui.Text(c, text).Bold().Role(ui.RoleHeading).Level(3).FontSize(c.Theme().Rem(.85))
}

// tableColumn is a column of a read-only table: its title and its share of
// the width.
type tableColumn struct {
	title string
	grow  float32
}

// tableRows describes the rows of a read-only table. key identifies a row;
// style can mark a row; cell draws the content of one cell. The first cell's
// content names its row.
type tableRows struct {
	count int
	key   func(row int) string
	style func(row int, element ui.Element)
	cell  func(row, column int)
}

// readOnlyTable draws a table to read, with no focus stops of its own: a row
// of column titles, then rows whose first cell names the row.
func readOnlyTable(c *ui.Context, label string, columns []tableColumn, rows tableRows) ui.Element {
	t := c.Theme()
	table := ui.Column(c).FillWidth().Role(ui.RoleTable).Label(label).Gap(t.Space(.5))
	table.Children(func() {
		ui.Row(c).FillWidth().Role(ui.RoleRow).Gap(t.Space(1)).Padding(0, t.Space(1)).Children(func() {
			for _, column := range columns {
				ui.Text(c, column.title).Grow(column.grow).Basis(0).MinWidth(0).
					FontSize(t.Rem(.7)).TextColor(t.TextMuted).Role(ui.RoleColumnHeader)
			}
		})
		for i := range rows.count {
			ui.Box(c).FillWidth().Height(1).Background(t.Border.Alpha(.5)).AccessHidden(true)
			row := ui.Row(c.Key(rows.key(i))).FillWidth().Role(ui.RoleRow).AlignItems(ui.Start).
				Gap(t.Space(1)).Padding(t.Space(.75), t.Space(1)).Radius(t.Radius)
			if rows.style != nil {
				rows.style(i, row)
			}
			row.Children(func() {
				for j, column := range columns {
					// A cell's key is its column index, so a screen that switches
					// between this table and stacked cards can give a card's
					// matching part the same key and keep focus inside it.
					cell := ui.Column(c.Key(j)).Grow(column.grow).Basis(0).MinWidth(0).Gap(t.Space(.25)).AlignItems(ui.Start).Role(ui.RoleCell)
					if j == 0 {
						cell.Role(ui.RoleRowHeader)
					}
					cell.Children(func() { rows.cell(i, j) })
				}
			})
		}
	})
	return table
}

// choiceTrack styles the track that holds the buttons of a choice between a
// few named options.
func choiceTrack(c *ui.Context, track ui.Element) ui.Element {
	t := c.Theme()
	return track.Padding(t.Space(.5)).Gap(t.Space(.5)).Radius(t.Radius).Background(t.Surface).Border(1, t.Border)
}

// choiceOption styles one option of a choice and draws its label: the
// selected option is raised and shows a check mark.
func choiceOption(c *ui.Context, option ui.Element, label string, selected bool) {
	t := c.Theme()
	option.Padding(t.Space(1), t.Space(1.5)).Radius(t.Radius)
	if selected {
		option.Background(t.Background).Border(1, t.Border)
	}
	option.Children(func() {
		ui.Row(c).MinWidth(0).AlignItems(ui.Center).Gap(t.Space(1)).Children(func() {
			if selected {
				ui.Icon(c, actionIcons["check"]).Size(14, 14).AccessHidden(true)
			}
			ui.Text(c, label).SingleLine().FontSize(t.Rem(.85))
		})
	})
}

// managementTableFits reports whether a table of minWidth has its width in
// the management window at standard text size. inset is the width a
// surrounding card takes on both sides.
func managementTableFits(c *ui.Context, minWidth, inset float32) bool {
	return managementContentFits(c, minWidth+inset)
}

// tableCardStack is the column of cards that stands in for a table at narrow
// widths or larger text; the caller labels it and draws the cards.
func tableCardStack(c *ui.Context, key string) ui.Element {
	return ui.Column(c.Key(key)).FillWidth().Gap(c.Theme().Space(1.5))
}

// tableCardFrame is the frame of one row's card, the stacked form of a table
// row.
func tableCardFrame(c *ui.Context, key string) ui.Element {
	t := c.Theme()
	return ui.Column(c.Key(key)).FillWidth().MinWidth(0).Gap(t.Space(.75)).Padding(t.Space(1.5)).
		Background(t.Background).Radius(t.Radius)
}

// tableCardPart is one column's content in a card; its key is the column
// index, as in the table's cells.
func tableCardPart(c *ui.Context, column int, draw func()) {
	ui.Column(c.Key(column)).FillWidth().MinWidth(0).Gap(c.Theme().Space(.25)).AlignItems(ui.Start).Children(draw)
}

// tableCardTitled draws a column's small title above its value in a card.
func tableCardTitled(c *ui.Context, title string, value func()) {
	t := c.Theme()
	ui.Text(c, title).FontSize(t.Rem(.7)).TextColor(t.TextMuted)
	value()
}
