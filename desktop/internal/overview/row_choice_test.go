package overview

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestRowChoiceLeavesInnerButtonsTheirOwnPress presses a row away from its
// controls, which chooses, and a button inside it, which only presses the
// button.
func TestRowChoiceLeavesInnerButtonsTheirOwnPress(t *testing.T) {
	chosen, pressed := 0, 0
	view := func(c *ui.Context) {
		row := ui.Row(c.Key("row")).FillWidth().Padding(16).Gap(8)
		rowChoice(c, row, false, func() { chosen++ })
		row.Children(func() {
			ui.Text(c, "claude side")
			ui.Box(c).Grow(1)
			ui.Button(c.Key("inner"), "Switch").OnClick(func() { pressed++ })
		})
	}
	tt := ui.NewTester(view, 400, 200)
	tt.Frame()
	button, ok := tt.Access("Switch")
	if !ok {
		t.Fatal("no inner button", tt.Texts())
	}
	tt.ClickAt(button.Bounds.X+button.Bounds.W/2, button.Bounds.Y+button.Bounds.H/2)
	tt.Frame()
	if pressed != 1 || chosen != 0 {
		t.Fatalf("inner button: pressed %d, chosen %d", pressed, chosen)
	}
	tt.ClickAt(button.Bounds.X-60, button.Bounds.Y+button.Bounds.H/2)
	tt.Frame()
	if pressed != 1 || chosen != 1 {
		t.Fatalf("row: pressed %d, chosen %d", pressed, chosen)
	}
	// A press on the row's words chooses as well.
	for i, words := range []string{"claude side"} {
		text, ok := tt.Access(words)
		if !ok {
			t.Fatal("no text", words)
		}
		tt.ClickAt(text.Bounds.X+text.Bounds.W/2, text.Bounds.Y+text.Bounds.H/2)
		tt.Frame()
		if pressed != 1 || chosen != 2+i {
			t.Fatalf("%q: pressed %d, chosen %d", words, pressed, chosen)
		}
	}
}
