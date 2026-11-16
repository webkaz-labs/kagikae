package overview

import (
	"fmt"
	"math"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestProviderIdentityKeepsArtworkColors(t *testing.T) {
	for _, test := range []struct{ tool, light, dark string }{{"claude", "#D97757", "#D97757"}, {"codex", "#000000", "#ffffff"}, {"cursor", "#26251e", "#edecec"}} {
		for _, dark := range []bool{false, true} {
			for _, highContrast := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/dark=%v/highContrast=%v", test.tool, dark, highContrast), func(t *testing.T) {
					view := func(c *ui.Context) { c.Root().TextColor(ui.Hex("#00ff00")); toolIdentity(c, test.tool) }
					tt := ui.NewTesterWith(view, 220, 30, ui.TesterOptions{Dark: dark, Preferences: ui.Preferences{HighContrast: highContrast}})
					tt.SetScale(2)
					expected := test.light
					if dark {
						expected = test.dark
					}
					want := ui.Hex(expected)
					count := 0
					for y := 0; y < 36; y++ {
						for x := 0; x < 36; x++ {
							got := tt.Image().RGBAAt(x, y)
							if math.Abs(float64(got.R)-float64(want.R)) <= 1 && math.Abs(float64(got.G)-float64(want.G)) <= 1 && math.Abs(float64(got.B)-float64(want.B)) <= 1 {
								count++
							}
						}
					}
					if count == 0 {
						t.Fatalf("official artwork was recolored or wrong scheme selected: want %s", expected)
					}
					label, ok := tt.Access(test.tool)
					if !ok || label.Bounds.X != 24 || label.Bounds.Y < 0 || label.Bounds.Y+label.Bounds.H > 18 {
						t.Fatalf("provider draw transform changed18DIP layout slot or label position: %+v", label.Bounds)
					}
					if !tt.HasText(test.tool) {
						t.Fatal("provider artwork replaced its visible tool name")
					}
					for _, node := range tt.AccessAll() {
						if node.Role == ui.RoleImage {
							t.Fatal("decorative provider image duplicated the text accessibility label")
						}
					}
				})
			}
		}
	}
	tt := ui.NewTester(func(c *ui.Context) { toolIdentity(c, "agy") }, 220, 30)
	if !tt.HasText("AG") || !tt.HasText("agy") {
		t.Fatal("unprovided tool lost its initial fallback or visible name")
	}
}
