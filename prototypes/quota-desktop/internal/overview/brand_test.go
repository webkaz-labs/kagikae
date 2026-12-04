package overview

import (
	"bytes"
	"image/color"
	"image/png"
	"testing"
)

func TestMenuBarQuotaPNGBars(t *testing.T) {
	periods := [2]MenuBarQuotaGauge{{Known: true, Used: 45}, {Known: true, Used: 88}}
	for _, tc := range []struct {
		name          string
		colored, dark bool
		top, bottom   color.NRGBA
	}{
		{"monochrome", false, false, color.NRGBA{A: 255}, color.NRGBA{A: 255}},
		{"light", true, false, color.NRGBA{R: 33, G: 123, B: 92, A: 255}, color.NRGBA{R: 139, G: 96, B: 21, A: 255}},
		{"dark", true, true, color.NRGBA{R: 139, G: 214, B: 181, A: 255}, color.NRGBA{R: 227, G: 192, B: 119, A: 255}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data, err := MenuBarQuotaPNG(false, periods, tc.colored, tc.dark, false)
			if err != nil {
				t.Fatal(err)
			}
			img, err := png.Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			for x := 39; x < 61; x++ {
				if got := color.NRGBAModel.Convert(img.At(x, 10)); got != tc.top {
					t.Fatalf("top bar has a break at %d or wrong color: %v", x, got)
				}
			}
			for x := 61; x < 74; x++ {
				if _, _, _, a := img.At(x, 10).RGBA(); a == 0 {
					t.Fatalf("a gap divides the filled bar and track at %d", x)
				}
			}
			if tc.name == "monochrome" {
				faded, err := MenuBarQuotaPNG(false, periods, false, false, true)
				if err != nil {
					t.Fatal(err)
				}
				previous, err := png.Decode(bytes.NewReader(faded))
				if err != nil {
					t.Fatal(err)
				}
				_, _, _, opacity := previous.At(39, 10).RGBA()
				if opacity == 0 || opacity >= 0xffff {
					t.Fatalf("previous gauge should remain visible at reduced opacity, got %d", opacity)
				}
			}
			if got := color.NRGBAModel.Convert(img.At(39, 26)); got != tc.bottom {
				t.Fatal("bottom bar has the wrong color", got)
			}
			if _, _, _, a := img.At(61, 26).RGBA(); a == 0 || a == 0xffff {
				t.Fatal("the remaining track should be visible, with less emphasis than the filled bar")
			}
		})
	}
}
