package picker

import (
	"context"
	"io"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// Table is a chooser whose rows have columns. All of its text is the caller's.
//
// Besides the keys of every picker, Tab goes to the next list, with the filter and,
// where the list has it, the selected row kept, and Ctrl-F chooses the row for the
// alternate action.
type Table struct {
	// Prompt is what stands before the filter.
	Prompt string
	// Lists has at least one. All have the same kind of rows.
	Lists []List
}

// List is one of the lists of a Table.
type List struct {
	Title   Title
	Columns []Column
	// Items are rows with Cells, one per column, a Value and a Filter.
	Items []Item
	// Empty is what a list without items says, and NoMatch one whose rows the filter
	// leaves out.
	Empty, NoMatch string
	// Keys is the footer, part by part. A part is not broken over two lines.
	Keys []string
}

// Title is the first line. Only Path is shortened, at its start, while the rest fits.
type Title struct{ Before, Path, After string }

func (t Title) fit(width int) string {
	room := width - cells.StringWidth(t.Before+t.After)
	return cells.Truncate(t.Before+fitLeft(t.Path, max(room, 1))+t.After, width, "…")
}

// Column is a column of a List. The last one takes the width that the others leave.
type Column struct {
	Title string
	// Gap is how many spaces follow the column, 2 when it is 0.
	Gap int
	// FromLeft shortens a cell at its start, for a path.
	FromLeft bool
	// Drop is the order in which columns go when the line is too narrow: the lowest
	// first, and one with 0 never.
	Drop int
}

// Choice is what a Table ended with.
type Choice struct {
	Value string
	// Alternate is whether the row was chosen with Ctrl-F.
	Alternate bool
}

const (
	// minLastColumn is the width that the last column keeps while others can go.
	minLastColumn = 16
	// minTableRows is how many rows a low terminal keeps before the lines around them.
	minTableRows = 3
	keySeparator = " · "
)

// NewTable builds a picker over table, like New.
func NewTable(table Table, opts Options) Model {
	m := newModel(nil, table.Prompt, opts)
	m.table = &table
	m.setItems(table.Lists[0].Items)
	return m
}

// RunTable is Run for a Table.
func RunTable(ctx context.Context, in io.Reader, out io.Writer, table Table, opts Options) (choice Choice, cancelled bool, err error) {
	model, err := run(ctx, in, out, NewTable(table, opts), opts)
	return Choice{Value: model.value, Alternate: model.alternate}, model.cancelled, err
}

func (m *Model) nextList() {
	if len(m.table.Lists) < 2 {
		return
	}
	selected := ""
	if m.cursor >= 0 {
		selected = m.items[m.cursor].Value
	}
	m.list = (m.list + 1) % len(m.table.Lists)
	m.setItems(m.table.Lists[m.list].Items)
	for _, i := range m.vis {
		if m.items[i].Value == selected {
			m.cursor = i
			m.scroll()
		}
	}
}

// tableLayout is which lines around the rows fit, and how many rows.
type tableLayout struct {
	title, header, blanks bool
	footer                []string
	body                  int
}

func (m Model) tableLayout() tableLayout {
	rows := max(len(m.vis), 1)
	layout := tableLayout{title: true, header: len(m.vis) > 0, blanks: true, footer: m.footer()}
	left := func() int {
		n := m.budget() - 1 - len(layout.footer) // 1 is the filter line
		for _, line := range []bool{layout.title, layout.header, layout.blanks, layout.blanks} {
			if line {
				n--
			}
		}
		return n
	}
	for _, leave := range []func(){
		func() { layout.blanks = false },
		func() { layout.footer = nil },
		func() { layout.title = false },
		func() { layout.header = false },
	} {
		if left() >= min(rows, minTableRows) {
			break
		}
		leave()
	}
	layout.body = max(min(rows, left()), 1)
	return layout
}

// footer is the keys on as many lines as the width takes.
func (m Model) footer() []string {
	var lines []string
	for _, key := range m.table.Lists[m.list].Keys {
		key = cells.Truncate(key, m.width, "")
		if n := len(lines); n > 0 && cells.StringWidth(lines[n-1]+keySeparator+key) <= m.width {
			lines[n-1] += keySeparator + key
		} else {
			lines = append(lines, key)
		}
	}
	return lines
}

func (m Model) tableView() tea.View {
	list, layout := m.table.Lists[m.list], m.tableLayout()
	var lines []string
	if layout.title {
		lines = append(lines, m.style(lipgloss.NewStyle().Bold(true), list.Title.fit(m.width)))
	}
	filterAt := len(lines)
	lines = append(lines, strings.TrimRight(m.input.View(), " "))
	if layout.blanks {
		lines = append(lines, "")
	}
	switch {
	case len(m.items) == 0:
		lines = append(lines, "  "+m.dim(cells.Truncate(list.Empty, max(m.width-2, 0), "…")))
	case len(m.vis) == 0:
		lines = append(lines, "  "+m.dim(cells.Truncate(list.NoMatch, max(m.width-2, 0), "…")))
	default:
		widths := m.columnWidths(list)
		if layout.header {
			titles := make([]string, len(list.Columns))
			for i, column := range list.Columns {
				titles[i] = column.Title
			}
			lines = append(lines, "  "+m.dim(tableLine(list.Columns, widths, titles, true)))
		}
		for _, i := range m.vis[m.offset:min(m.offset+layout.body, len(m.vis))] {
			line := tableLine(list.Columns, widths, m.items[i].Cells, false)
			if i == m.cursor {
				line = "> " + m.style(lipgloss.NewStyle().Bold(true), line)
			} else {
				line = "  " + line
			}
			lines = append(lines, line)
		}
	}
	if len(layout.footer) > 0 {
		if layout.blanks {
			lines = append(lines, "")
		}
		for _, line := range layout.footer {
			lines = append(lines, m.dim(line))
		}
	}
	v := tea.NewView(strings.Join(lines, "\n"))
	if v.Cursor = m.input.Cursor(); v.Cursor != nil {
		v.Cursor.Y += filterAt
	}
	return v
}

func (c Column) gap() int {
	if c.Gap == 0 {
		return 2
	}
	return c.Gap
}

// columnWidths is the width of each column, or 0 for one that does not fit. All items
// count, so typing moves no column.
func (m Model) columnWidths(list List) []int {
	last := len(list.Columns) - 1
	room := m.width - 2
	widths := make([]int, len(list.Columns))
	for i, column := range list.Columns[:last] {
		widths[i] = cells.StringWidth(column.Title)
		for _, it := range m.items {
			widths[i] = max(widths[i], cells.StringWidth(it.Cells[i]))
		}
		if column.FromLeft {
			widths[i] = min(widths[i], max(room/3, cells.StringWidth(column.Title)))
		}
	}
	for {
		left := room
		for i, column := range list.Columns[:last] {
			if widths[i] > 0 {
				left -= widths[i] + column.gap()
			}
		}
		drop := -1
		for i, column := range list.Columns[:last] {
			if widths[i] > 0 && column.Drop > 0 && (drop < 0 || column.Drop < list.Columns[drop].Drop) {
				drop = i
			}
		}
		if left >= minLastColumn || drop < 0 {
			widths[last] = max(left, 1)
			return widths
		}
		widths[drop] = 0
	}
}

// tableLine is one line of columns. title keeps the start of a text that is cut, as
// every column but FromLeft does.
func tableLine(columns []Column, widths []int, texts []string, title bool) string {
	var b strings.Builder
	for i, column := range columns {
		if widths[i] == 0 {
			continue
		}
		text := texts[i]
		if column.FromLeft && !title {
			text = fitLeft(text, widths[i])
		} else {
			text = cells.Truncate(text, widths[i], "…")
		}
		b.WriteString(text)
		if slices.ContainsFunc(widths[i+1:], func(w int) bool { return w > 0 }) {
			b.WriteString(strings.Repeat(" ", max(widths[i]-cells.StringWidth(text), 0)+column.gap()))
		}
	}
	return strings.TrimRight(b.String(), " ")
}
