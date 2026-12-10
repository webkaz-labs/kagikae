package overview

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func TestMenuBarQuotaPNGBars(t *testing.T) {
	bars := MenuBarQuotaBars{Periods: [2]MenuBarQuotaGauge{{Known: true, Used: 45}, {Known: true, Used: 88}}, Remaining: true}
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
			img := decodeQuotaIcon(t, false, bars, tc.colored, tc.dark)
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
				faded := bars
				faded.Previous = true
				previous := decodeQuotaIcon(t, false, faded, false, false)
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

func TestMenuBarQuotaPNGCentersOnlyReportedGauge(t *testing.T) {
	bars := MenuBarQuotaBars{
		Periods: [2]MenuBarQuotaGauge{{}, {Known: true, Used: 70}},
		Omitted: [2]bool{true, false},
	}
	img := decodeQuotaIcon(t, false, bars, false, false)
	_, _, _, top := img.At(45, 10).RGBA()
	_, _, _, center := img.At(45, 18).RGBA()
	_, _, _, bottom := img.At(45, 26).RGBA()
	if top != 0 || center == 0 || bottom != 0 {
		t.Fatalf("one reported window should have a single centered gauge: %d/%d/%d", top, center, bottom)
	}
}

func TestMenuBarQuotaPNGUsedFill(t *testing.T) {
	bars := MenuBarQuotaBars{Periods: [2]MenuBarQuotaGauge{{Known: true, Used: 20}, {Known: true, Used: 80}}}
	img := decodeQuotaIcon(t, false, bars, false, false)
	_, _, _, short := img.At(62, 10).RGBA()
	_, _, _, long := img.At(62, 26).RGBA()
	if short == 0 || short == 0xffff || long != 0xffff {
		t.Fatalf("used bars should fill 20%% and 80%%, got midpoint opacities of %d and %d", short, long)
	}
	bars.Remaining = true
	img = decodeQuotaIcon(t, false, bars, false, false)
	_, _, _, short = img.At(62, 10).RGBA()
	_, _, _, long = img.At(62, 26).RGBA()
	if short != 0xffff || long == 0 || long == 0xffff {
		t.Fatalf("remaining bars should fill 80%% and 20%%, got midpoint opacities of %d and %d", short, long)
	}
}

// An exhausted window keeps its cross in both modes; with Used its bar still
// reaches the end of the track, while Remaining leaves the track empty.
func TestMenuBarQuotaPNGExhaustedFill(t *testing.T) {
	for _, tc := range []struct {
		name      string
		remaining bool
		full      bool
	}{
		{name: "used", full: true},
		{name: "remaining", remaining: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bars := MenuBarQuotaBars{Periods: [2]MenuBarQuotaGauge{{Known: true, Used: 100}, {Known: true, Used: 27}}, Remaining: tc.remaining}
			img := decodeQuotaIcon(t, false, bars, true, false)
			red := color.NRGBA{R: 180, G: 63, B: 79, A: 255}
			if got := color.NRGBAModel.Convert(img.At(38, 8)); got != red {
				t.Fatalf("the exhaustion cross is missing or not red: %v", got)
			}
			// Row 7 lies inside the 4-point bar but above the 1-point track.
			for x := 50; x < 86; x++ {
				_, _, _, a := img.At(x, 7).RGBA()
				if tc.full && a != 0xffff {
					t.Fatalf("a used bar at 100%% should fill to the end of the track; gap at %d (alpha %d)", x, a)
				}
				if tc.full && x == 60 {
					if got := color.NRGBAModel.Convert(img.At(x, 7)); got != red {
						t.Fatalf("a used bar at 100%% should share the cross's red, got %v", got)
					}
				}
				if !tc.full && a != 0 {
					t.Fatalf("a remaining bar at 0%% should leave the track empty; filled at %d (alpha %d)", x, a)
				}
			}
		})
	}
}

func TestMenuBarQuotaPNGLogoSeverity(t *testing.T) {
	neutral := color.NRGBA{R: 39, G: 44, B: 56, A: 255}
	orange := color.NRGBA{R: 139, G: 96, B: 21, A: 255}
	red := color.NRGBA{R: 180, G: 63, B: 79, A: 255}
	for _, tc := range []struct {
		name             string
		bars             MenuBarQuotaBars
		monochrome, dark bool
		want             color.NRGBA
	}{
		{name: "normal", bars: MenuBarQuotaBars{Periods: [2]MenuBarQuotaGauge{{true, 79.99}, {true, 12}}}, want: neutral},
		{name: "warning", bars: MenuBarQuotaBars{Periods: [2]MenuBarQuotaGauge{{true, 20}, {true, 80}}}, want: orange},
		{name: "weekly limit", bars: MenuBarQuotaBars{Periods: [2]MenuBarQuotaGauge{{true, 87}, {true, 100}}}, want: red},
		{name: "short limit with remaining fill", bars: MenuBarQuotaBars{Periods: [2]MenuBarQuotaGauge{{true, 100}, {true, 90}}, Remaining: true}, want: red},
		{name: "previous", bars: MenuBarQuotaBars{Periods: [2]MenuBarQuotaGauge{{true, 100}, {}}, Previous: true}, want: neutral},
		{name: "unknown", bars: MenuBarQuotaBars{Periods: [2]MenuBarQuotaGauge{{false, 100}, {true, 20}}}, want: neutral},
		{name: "monochrome", bars: MenuBarQuotaBars{Periods: [2]MenuBarQuotaGauge{{true, 100}, {}}}, monochrome: true, want: color.NRGBA{A: 255}},
		{name: "dark warning", bars: MenuBarQuotaBars{Periods: [2]MenuBarQuotaGauge{{true, 90}, {}}}, dark: true, want: color.NRGBA{R: 227, G: 192, B: 119, A: 255}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			img := decodeQuotaIcon(t, true, tc.bars, !tc.monochrome, tc.dark)
			if got := color.NRGBAModel.Convert(img.At(8, 20)); got != tc.want {
				t.Fatalf("logo color = %v, want %v", got, tc.want)
			}
			if !tc.monochrome && !tc.dark {
				if got := color.NRGBAModel.Convert(img.At(29, 6)); got != neutral {
					t.Fatalf("waiting dot also changed color: %v", got)
				}
			}
		})
	}
}

func decodeQuotaIcon(t *testing.T, waiting bool, bars MenuBarQuotaBars, colored, dark bool) image.Image {
	t.Helper()
	data, err := MenuBarQuotaPNG(waiting, bars, colored, dark)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return img
}
