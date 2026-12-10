package overview

import (
	"bytes"
	"fmt"
	"image/png"
	"strings"

	"github.com/egoist/mygo/ui"
)

const keyKPath = `<path fill-rule="evenodd" d="M4,20 L4,6 C4,3 6,1.5 8.6,1.5 C11.4,1.5 13.1,3.1 13.1,5.7 C13.1,8.3 11.4,10 8.4,10 L8.4,11 L16.4,5.7 L20.7,5.7 L14,11.4 L21,20 L15.8,20 L10.9,14.2 L8.4,16.1 L8.4,20 Z M6.6,5.6 a1.8,1.8 0 1 0 3.6,0 a1.8,1.8 0 1 0 -3.6,0 Z"/>`

const (
	menuBarHeight = 18
	menuBarWidth  = 46
	menuBarScale  = 2
	quotaBarWidth = 26
)

var appMark = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor">` + keyKPath + `</svg>`))

func AppMark(c *ui.Context, size float32) ui.Element {
	return ui.Icon(c, appMark).Size(size, size).TextColor(c.Theme().Accent).AccessHidden(true)
}

// MarkPNG renders the logo-only menu-bar template.
func MarkPNG(waiting bool) ([]byte, error) {
	return menuBarPNG(menuBarHeight, waiting, MenuBarQuotaBars{}, nil)
}

// MenuBarQuotaPNG renders the five-hour bar above the seven-day bar.
func MenuBarQuotaPNG(waiting bool, bars MenuBarQuotaBars, colored, dark bool) ([]byte, error) {
	var palette *ui.Theme
	if colored {
		base := ui.LightTheme()
		if dark {
			base = ui.DarkTheme()
		}
		palette = nativeTheme(base, ui.Preferences{})
	}
	return menuBarPNG(menuBarWidth, waiting, bars, palette)
}

func menuBarPNG(width int, waiting bool, bars MenuBarQuotaBars, palette *ui.Theme) ([]byte, error) {
	var svg strings.Builder
	ink := "currentColor"
	if palette != nil {
		ink = svgColor(palette.Text)
	}
	fmt.Fprintf(&svg, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" fill="%s">`, width, menuBarHeight, ink)
	logoInk := ink
	if palette != nil && !bars.Previous {
		var peak float64
		for i, period := range bars.Periods {
			if period.Known && !bars.PeriodPrevious[i] {
				peak = max(peak, period.Used)
			}
		}
		switch severity := quotaUsageColor(palette, peak); severity {
		case palette.Danger, palette.Warning:
			logoInk = svgColor(severity)
		}
	}
	fmt.Fprintf(&svg, `<g transform="translate(-.5 1) scale(.76)" fill="%s">%s</g>`, logoInk, keyKPath)
	if waiting {
		svg.WriteString(`<circle cx="14.5" cy="2.75" r="2"/>`)
	}
	if width == menuBarWidth {
		for i, period := range bars.Periods {
			if bars.Omitted[i] {
				continue
			}
			y := 3 + 8*i
			if bars.Omitted[1-i] {
				y = 7
			}
			writeQuotaGauge(&svg, y, period, ink, bars.Previous || bars.PeriodPrevious[i], bars.Remaining, palette)
		}
	}
	svg.WriteString(`</svg>`)
	img := ui.MustParseSVG([]byte(svg.String())).Image(width*menuBarScale, menuBarHeight*menuBarScale, nil)
	var out bytes.Buffer
	err := png.Encode(&out, img)
	return out.Bytes(), err
}

func svgColor(c ui.Color) string {
	return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
}

func writeQuotaGauge(svg *strings.Builder, y int, period MenuBarQuotaGauge, ink string, previous, remaining bool, palette *ui.Theme) {
	opacity := "1"
	if previous && period.Known {
		opacity = ".55"
	}
	fmt.Fprintf(svg, `<g transform="translate(18 %d)" opacity="%s">`, y, opacity)
	used := min(max(period.Used, 0), 100)
	fill := used
	if remaining {
		fill = 100 - used
	}
	color := ink
	if period.Known && palette != nil {
		color = svgColor(quotaUsageColor(palette, used))
	}
	trackStart := float64(quotaBarWidth)
	switch {
	case !period.Known:
		fmt.Fprintf(svg, `<rect x=".5" y=".5" width="%d" height="3" rx="1.5" fill="none" stroke="%s" stroke-opacity=".65"/>`, quotaBarWidth-1, ink)
	case used == 100:
		fmt.Fprintf(svg, `<path d="M.5 .5l3 3m0-3-3 3" fill="none" stroke="%s" stroke-width="1.4"/>`, color)
		trackStart = 6
		if !remaining {
			// Usage still reads as full: the bar runs from the cross to the track's end.
			fmt.Fprintf(svg, `<rect x="%.2f" width="%.2f" height="4" rx="1" fill="%s"/>`, trackStart, quotaBarWidth-trackStart, color)
			trackStart = quotaBarWidth
		}
	case fill == 0:
		trackStart = 0
	default:
		width := max(1.5, float64(quotaBarWidth)*fill/100)
		fmt.Fprintf(svg, `<rect width="%.2f" height="4" rx="1" fill="%s"/>`, width, color)
		trackStart = width
	}
	if width := quotaBarWidth - trackStart; width >= 1 {
		fmt.Fprintf(svg, `<rect x="%.2f" y="1.5" width="%.2f" height="1" rx=".5" opacity=".45"/>`, trackStart, width)
	}
	svg.WriteString(`</g>`)
}
