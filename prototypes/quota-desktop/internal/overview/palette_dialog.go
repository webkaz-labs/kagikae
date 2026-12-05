// Adapted from MyGo v0.11.1 ui/command to put the Close button inside the modal focus scope.
// MIT License
//
// Copyright (c) 2026 MyGo contributors
//
// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to deal
// in the Software without restriction, including without limitation the rights
// to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
// copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
// SOFTWARE.

package overview

import (
	"cmp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/command"
)

type overviewPalette struct {
	Open           bool
	Query          string
	shown          bool
	query          string
	items          []command.Item
	matches        []paletteMatch
	selected       int
	focus          bool
	pending        string
	scroll         ui.ScrollState
	rowHeight      float32
	closeEnterDown bool
	escapeDown     bool
}

type paletteMatch struct{ index, score int }

var paletteIcons = map[string]*ui.SVG{
	"outlook":  actionIcons["clock"],
	"sessions": actionIcons["sessions"],
	"accounts": actionIcons["manage"],
	"settings": actionIcons["settings"],
	"project":  actionIcons["folder"],
	"activity": actionIcons["activity"],
	"relogin":  actionIcons["key"],
	"switch":   actionIcons["mark"],
}

func (a *App) paletteDialog(c *ui.Context, items []command.Item) (string, bool) {
	s := &a.palette
	if !s.Open {
		if s.shown {
			s.Query = ""
		}
		s.shown = false
		s.closeEnterDown = false
		s.escapeDown = false
		return s.take()
	}
	opening := !s.shown
	if opening {
		s.scroll.X, s.scroll.Y = 0, 0
	}
	s.shown = true
	const height float32 = 192
	label := a.text("commandPalette")
	t := c.Theme()
	rowHeight := max(float32(48), t.FontSize*1.5+28)
	if s.rowHeight != rowHeight {
		s.rowHeight = rowHeight
		s.scroll.Y = float32(max(0, s.selected)) * rowHeight
	}
	ui.DialogBase(c, &s.Open, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, .35)).Padding(16)
		panel.Width(392).MaxWidthPercent(100).MaxHeightPercent(100).Padding(8).Gap(8).
			Background(t.Background).Border(1, t.Border).Radius(12).Label(label).
			ObserveInput(func(event ui.InputEvent) {
				if event.Key != ui.KeyEscape {
					return
				}
				// A tooltip can take Escape on keydown. Finish the gesture on release
				// so the pressed key cannot fall through to the overview underneath.
				switch event.Kind {
				case ui.InputKeyDown:
					if event.Mods == 0 && !event.Repeat {
						s.escapeDown = true
					}
				case ui.InputKeyUp:
					if s.escapeDown && !event.Canceled {
						s.Open = false
					}
					s.escapeDown = false
				}
			})
		var field ui.Element
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(1)).Children(func() {
			ui.Icon(c, actionIcons["search"]).Size(16, 16).Shrink(0).TextColor(t.TextMuted).AccessHidden(true)
			field = ui.TextInput(c, &s.Query).Grow(1).MinWidth(0).Label(label).Placeholder(a.text("commandSearch")).
				Role(ui.RoleComboBox).AutoComplete(ui.AutoCompleteList).HasPopup(ui.PopupListBox).Expanded(true)
			close := managementIconAction(c.Key("palette-close"), "close", a.text("commandClose")).
				KeyShortcuts(0, ui.KeyEscape).OnClick(func() { s.Open = false })
			close.HandleInput(s.closeInput)
			if !close.Focused() {
				s.closeEnterDown = false
			}
		})
		s.refresh(items, opening)
		moved := false
		switch {
		case field.Shortcut(0, ui.KeyDown):
			s.step(1)
			moved = true
		case field.Shortcut(0, ui.KeyUp):
			s.step(-1)
			moved = true
		case field.Shortcut(0, ui.KeyPageDown):
			for range 8 {
				s.step(1)
			}
			moved = true
		case field.Shortcut(0, ui.KeyPageUp):
			for range 8 {
				s.step(-1)
			}
			moved = true
		}
		if (moved || s.focus) && s.selected >= 0 {
			view := height
			if h := s.scroll.Bounds(c).H; h > 0 {
				view = min(view, h)
			}
			top := float32(s.selected) * rowHeight
			s.scroll.Y = max(min(s.scroll.Y, top), top+rowHeight-view)
			s.focus = false
		}
		if field.Submitted() && s.selected >= 0 {
			s.choose(s.items[s.matches[s.selected].index].ID)
		}
		// Rows have a fixed height, so the public ScrollState suffices to
		// virtualize them without List's additional list-item wrappers.
		// This leaves exactly one accessible option per command.
		n := len(s.matches)
		first := min(n, max(0, int(s.scroll.Y/rowHeight)-2))
		last := min(n, first+int(height/rowHeight)+5)
		list := ui.Scroll(c).TrackScroll(&s.scroll).Height(height).MinHeight(0).Shrink(1).
			Role(ui.RoleListBox).Label(label)
		field.Controls(list)
		list.Children(func() {
			ui.Box(c).Height(float32(first) * rowHeight).Shrink(0)
			for i := first; i < last; i++ {
				item := s.items[s.matches[i].index]
				chosen := i == s.selected
				row := ui.Row(c.Key(item.ID)).Height(rowHeight).MinHeight(rowHeight).Shrink(0).Gap(t.Space(2)).Padding(5, 10).AlignItems(ui.Center).
					Role(ui.RoleOption).Label(item.Title).Description(item.Detail).Checked(chosen).AccessSelected(chosen).
					PositionInSet(i+1, len(s.matches)).KeepFocus().Disabled(item.Disabled).Radius(6)
				if chosen {
					row.Background(t.Accent).TextColor(t.AccentText)
				} else if row.Hovered() {
					row.Background(t.SurfaceHover)
				}
				row.Children(func() {
					kind, _, _ := strings.Cut(item.ID, ":")
					if icon := paletteIcons[kind]; icon != nil {
						glyph := ui.Icon(c, icon).Size(16, 16).Shrink(0).AccessHidden(true)
						if !chosen {
							glyph.TextColor(t.TextMuted)
						}
					}
					ui.Column(c).Grow(1).MinWidth(0).Children(func() {
						title := ui.Text(c, item.Title).FillWidth().FontWeight(500).SingleLine().TruncateMiddle()
						if title.Truncated() {
							row.Tooltip(item.Title)
						}
						if item.Detail != "" {
							text := ui.Text(c, item.Detail).FillWidth().FontSize(t.Rem(.8)).SingleLine()
							if !chosen {
								text.TextColor(t.TextMuted)
							}
						}
					})
				})
				if chosen {
					field.ActiveDescendant(row)
				}
				if row.Clicked() {
					s.choose(item.ID)
				}
			}
			ui.Box(c).Height(float32(n-last) * rowHeight).Shrink(0)
			if n == 0 {
				ui.Text(c, a.text("commandEmpty")).Padding(12).TextColor(t.TextMuted).Role(ui.RoleStatus)
			}
		})
	})
	if !s.Open {
		s.shown = false
		s.Query = ""
		s.escapeDown = false
	}
	return s.take()
}

func (s *overviewPalette) choose(id string)     { s.pending, s.Open = id, false }
func (s *overviewPalette) take() (string, bool) { id := s.pending; s.pending = ""; return id, id != "" }

func (s *overviewPalette) closeInput(event ui.InputEvent) bool {
	if event.Key != ui.KeyEnter {
		return false
	}
	switch event.Kind {
	case ui.InputKeyDown:
		if event.Mods == 0 {
			if !event.Repeat {
				s.closeEnterDown = true
			}
			return true
		}
	case ui.InputKeyUp:
		if s.closeEnterDown {
			s.closeEnterDown, s.Open = false, false
			return true
		}
	}
	return false
}

func (s *overviewPalette) refresh(items []command.Item, force bool) {
	changed := !slices.Equal(s.items, items)
	queryChanged := s.Query != s.query
	if !force && !changed && !queryChanged {
		return
	}
	selected := ""
	if !force && !queryChanged && s.selected >= 0 && s.selected < len(s.matches) {
		selected = s.items[s.matches[s.selected].index].ID
	}
	if changed {
		ids := make(map[string]bool, len(items))
		for _, it := range items {
			if it.ID == "" || ids[it.ID] {
				panic("command: item IDs must be nonempty and unique")
			}
			ids[it.ID] = true
		}
		old := s.items
		s.items = append(s.items[:0], items...)
		if len(items) < len(old) {
			clear(old[len(items):])
		}
	}
	s.query = s.Query
	s.matches = s.matches[:0]
	terms := strings.Fields(s.Query)
	queries := make([][]rune, len(terms))
	for i, term := range terms {
		queries[i] = []rune(term)
	}
	for i, it := range s.items {
		score, ok := itemScore(it, queries)
		if ok {
			s.matches = append(s.matches, paletteMatch{i, score})
		}
	}
	slices.SortStableFunc(s.matches, func(a, b paletteMatch) int { return cmp.Compare(b.score, a.score) })
	s.selected = -1
	for i, m := range s.matches {
		it := s.items[m.index]
		if it.Disabled {
			continue
		}
		if s.selected < 0 || it.ID == selected {
			s.selected = i
		}
		if it.ID == selected {
			break
		}
	}
	// Scroll only when the choice itself moves, not when items arrive while
	// the user is reading another part of the list, nor when an item
	// inserted or removed above it only moves its index.
	if force || queryChanged || selected == "" || s.selected < 0 || s.items[s.matches[s.selected].index].ID != selected {
		s.focus = true
	}
}

func (s *overviewPalette) step(delta int) {
	// Stop at the ends; a held arrow must not wrap unexpectedly.
	for i := s.selected + delta; i >= 0 && i < len(s.matches); i += delta {
		if !s.items[s.matches[i].index].Disabled {
			s.selected = i
			return
		}
	}
}

func itemScore(it command.Item, terms [][]rune) (int, bool) {
	score := 0
	for _, q := range terms {
		a, okA := fuzzy(it.Title, q)
		b, okB := fuzzy(it.Keywords, q)
		if !okA && !okB {
			return 0, false
		}
		if okA {
			a += 500
		}
		if !okA {
			a = b
		} else if okB {
			a = max(a, b)
		}
		score += a
	}
	return score, true
}

// fuzzy favors contiguous matches and starts of words (including camel
// case). SimpleFold handles Unicode case equivalents without allocating
// a normalized copy of each command for every search term. The match is
// tried from every word start, not only the first letter it finds, so
// "side" reads the whole word "Sidebar" rather than the S of "Show".
func fuzzy(text string, query []rune) (int, bool) {
	if len(query) == 0 {
		return 0, true
	}
	best, found := 0, false
	var prev rune
	pos := 0
	for _, r := range text {
		if foldEqual(r, query[0]) && wordStart(prev, r, pos) {
			if score, ok := fuzzyFrom(text, query, pos); ok && (!found || score > best) {
				best, found = score, true
			}
		}
		prev, pos = r, pos+1
	}
	if found {
		return best, true
	}
	// No word starts with the query's first letter: a match inside a word
	// still counts, as it did before.
	return fuzzyFrom(text, query, 0)
}

// wordStart reports whether a match at pos starts a word: the start of the
// text, the run after something that is not a letter or digit, or a camel
// case hump.
func wordStart(prev, r rune, pos int) bool {
	return pos == 0 || !unicode.IsLetter(prev) && !unicode.IsDigit(prev) || unicode.IsLower(prev) && unicode.IsUpper(r)
}

// fuzzyFrom scores the best subsequence match starting at start.
func fuzzyFrom(text string, query []rune, start int) (int, bool) {
	n := utf8.RuneCountInString(text)
	score, at, last, first := -n/4, 0, -2, -1
	var prev rune
	pos := 0
	for _, r := range text {
		if pos < start {
			prev, pos = r, pos+1
			continue
		}
		if foldEqual(r, query[at]) {
			if first < 0 {
				first = pos
			}
			score += 10 - pos
			if wordStart(prev, r, pos) {
				score += 24
			}
			if pos == last+1 {
				score += 14
			}
			last = pos
			at++
			if at == len(query) {
				if first == 0 && last == len(query)-1 {
					score += 2000
					if n == len(query) {
						score += 2000
					}
				}
				return score, true
			}
		}
		prev = r
		pos++
	}
	return 0, false
}

func foldEqual(a, b rune) bool {
	if a == b {
		return true
	}
	if a < utf8.RuneSelf && b < utf8.RuneSelf {
		if a >= 'A' && a <= 'Z' {
			a += 'a' - 'A'
		}
		if b >= 'A' && b <= 'Z' {
			b += 'a' - 'A'
		}
		return a == b
	}
	for r := unicode.SimpleFold(a); r != a; r = unicode.SimpleFold(r) {
		if r == b {
			return true
		}
	}
	return false
}
