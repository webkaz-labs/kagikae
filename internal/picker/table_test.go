package picker

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func tableFixture() Table {
	here := List{
		Title: Title{Before: "Conversations · ", Path: "here"}, NoMatch: "nothing matches", Empty: "nothing here; Tab for all",
		Columns: []Column{{Title: "Updated", Drop: 3}, {Title: "By", Gap: 3, Drop: 2}, {Title: "Conversation"}},
		Items: []Item{
			{Value: "a", Filter: "Fix the login", Cells: []string{"12m ago", "main", "Fix the login"}},
			{Value: "b", Filter: "ログイン画面", Cells: []string{"yesterday", "side", "ログイン画面"}},
		},
		Keys: []string{"up/down select", "Enter resume", "Ctrl-F copy", "Tab all", "Esc close"},
	}
	all := here
	all.Title, all.Keys = Title{Before: "Conversations · ", Path: "all"}, []string{"Tab here"}
	all.Columns = []Column{here.Columns[0], here.Columns[1], {Title: "Folder", FromLeft: true, Drop: 1}, here.Columns[2]}
	all.Items = []Item{
		{Value: "c", Filter: "other", Cells: []string{"1m ago", "main", "~/other", "other"}},
		{Value: "a", Filter: "Fix the login", Cells: []string{"12m ago", "main", "~/code/a-long-name/side-project", "Fix the login"}},
		{Value: "b", Filter: "ログイン画面", Cells: []string{"yesterday", "side", "~/code/a-long-name/side-project", "ログイン画面"}},
	}
	return Table{Prompt: "Search: ", Lists: []List{here, all}}
}

func newTable(width, height int) Model {
	return press(NewTable(tableFixture(), Options{NoColor: true}), tea.WindowSizeMsg{Width: width, Height: height})
}

func TestTableFitsTheTerminal(t *testing.T) {
	for _, tc := range []struct {
		name          string
		width, height int
		tab           bool
		want          string
	}{
		{"wide", 80, 24, true, `Conversations · all
Search:

  Updated    By     Folder                      Conversation
  1m ago     main   ~/other                     other
> 12m ago    main   …/a-long-name/side-project  Fix the login
  yesterday  side   …/a-long-name/side-project  ログイン画面

Tab here`},
		{"narrow", 40, 24, false, `Conversations · here
Search:

  Updated    By     Conversation
> 12m ago    main   Fix the login
  yesterday  side   ログイン画面

up/down select · Enter resume
Ctrl-F copy · Tab all · Esc close`},
		{"narrow, all", 40, 24, true, `Conversations · all
Search:

  Updated    By     Conversation
  1m ago     main   other
> 12m ago    main   Fix the login
  yesterday  side   ログイン画面

Tab here`},
		{"narrower", 24, 24, false, `Conversations · here
Search:

  Conversation
> Fix the login
  ログイン画面

up/down select
Enter resume
Ctrl-F copy · Tab all
Esc close`},
		{"low", 80, 8, false, `Conversations · here
Search:
  Updated    By     Conversation
> 12m ago    main   Fix the login
  yesterday  side   ログイン画面
up/down select · Enter resume · Ctrl-F copy · Tab all · Esc close`},
		{"lower", 80, 5, false, `Search:
> 12m ago    main   Fix the login
  yesterday  side   ログイン画面`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newTable(tc.width, tc.height)
			if tc.tab {
				m = press(m, code(tea.KeyTab))
			}
			got := m.View().Content
			if got != tc.want {
				t.Errorf("view:\n%s\nwant:\n%s", got, tc.want)
			}
			for line := range strings.Lines(got) {
				if width := cells.StringWidth(strings.TrimSuffix(line, "\n")); width > tc.width {
					t.Errorf("%d columns in %q", width, line)
				}
			}
		})
	}
}

func TestTableKeys(t *testing.T) {
	for _, tc := range []struct {
		name      string
		keys      []tea.Msg
		done      bool
		cancelled bool
		want      Choice
		list      int
		filter    string
	}{
		{name: "enter", keys: []tea.Msg{code(tea.KeyDown), code(tea.KeyEnter)}, done: true, want: Choice{Value: "b"}},
		{name: "ctrl-f", keys: []tea.Msg{code(tea.KeyDown), ctrl('f')}, done: true, want: Choice{Value: "b", Alternate: true}},
		{name: "tab keeps the row and the filter", keys: append(typed("login"), code(tea.KeyTab), code(tea.KeyEnter)), done: true, want: Choice{Value: "a"}, list: 1, filter: "login"},
		{name: "tab goes back", keys: []tea.Msg{code(tea.KeyTab), code(tea.KeyTab)}},
		{name: "tab takes the first row for one that the list lacks", keys: []tea.Msg{code(tea.KeyTab), code(tea.KeyUp), code(tea.KeyTab), code(tea.KeyEnter)}, done: true, want: Choice{Value: "a"}},
		{name: "nothing to choose", keys: append(typed("zzz"), ctrl('f'), code(tea.KeyEnter)), filter: "zzz"},
		{name: "escape clears the filter", keys: append(typed("zzz"), code(tea.KeyEscape))},
		{name: "escape twice", keys: append(typed("zzz"), code(tea.KeyEscape), code(tea.KeyEscape)), done: true, cancelled: true},
		{name: "ctrl-c", keys: append(typed("login"), ctrl('c')), done: true, cancelled: true, filter: "login"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := press(newTable(80, 24), tc.keys...)
			_, cancelled, done := m.Result()
			got := Choice{Value: m.value, Alternate: m.alternate}
			if done != tc.done || cancelled != tc.cancelled || got != tc.want || m.list != tc.list || m.input.Value() != tc.filter {
				t.Errorf("done %t, cancelled %t, choice %+v, list %d, filter %q", done, cancelled, got, m.list, m.input.Value())
			}
		})
	}
}

func TestTableWithoutRows(t *testing.T) {
	if got := press(newTable(80, 24), typed("zzz")...).View().Content; !strings.Contains(got, "nothing matches") || strings.Contains(got, "Updated") {
		t.Errorf("view:\n%s", got)
	}
	table := tableFixture()
	table.Lists[0].Items = nil
	m := press(NewTable(table, Options{NoColor: true}), code(tea.KeyEnter), ctrl('f'))
	if _, _, done := m.Result(); done || !strings.Contains(m.View().Content, "nothing here; Tab for all") {
		t.Errorf("done %t, view:\n%s", done, m.View().Content)
	}
}

// The cursor of the terminal is on the filter line, wherever that is.
func TestTableCursorAndScrolling(t *testing.T) {
	table := tableFixture()
	table.Lists = table.Lists[:1]
	table.Lists[0].Items = nil
	for i := range 100 {
		name := fmt.Sprintf("row %d", i)
		table.Lists[0].Items = append(table.Lists[0].Items, Item{Value: name, Filter: name, Cells: []string{"now", "main", name}})
	}
	m := press(NewTable(table, Options{NoColor: true}), tea.WindowSizeMsg{Width: 80, Height: 20}, code(tea.KeyTab), code(tea.KeyUp))
	view := m.View()
	if view.Cursor == nil || view.Cursor.Y != 1 || view.Cursor.X != len("Search: ") {
		t.Errorf("cursor = %+v", view.Cursor)
	}
	for range 60 {
		m = press(m, code(tea.KeyDown))
	}
	content := m.View().Content
	if lines := strings.Count(content, "\n") + 1; lines > 18 || !strings.Contains(content, "> now") {
		t.Errorf("%d lines:\n%s", lines, content)
	}
	m = press(m, tea.WindowSizeMsg{Width: 80, Height: 5})
	if content := m.View().Content; strings.Count(content, "\n")+1 > 3 || !strings.Contains(content, "> now") {
		t.Errorf("low:\n%s", content)
	}
}

// Without a table the keys of one stay what they were.
func TestTableKeysDoNothingElsewhere(t *testing.T) {
	m := press(New(fixture(), Options{NoColor: true}), code(tea.KeyTab), ctrl('f'))
	if _, _, done := m.Result(); done || m.alternate || m.input.Value() != "" {
		t.Errorf("done %t, alternate %t, filter %q", done, m.alternate, m.input.Value())
	}
}

func TestTitleKeepsWhatStandsAroundThePath(t *testing.T) {
	title := Title{Before: "会話 · ", Path: "~/code/a-long-name/side-project", After: " · account: main"}
	for width, want := range map[int]string{
		80: "会話 · ~/code/a-long-name/side-project · account: main",
		40: "会話 · …ame/side-project · account: main",
		24: "会話 · … · account: main",
		12: "会話 · … · …",
	} {
		if got := title.fit(width); got != want {
			t.Errorf("%d columns: %q, want %q", width, got, want)
		}
	}
}
