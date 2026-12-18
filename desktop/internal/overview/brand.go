package overview

import (
	"bytes"
	"fmt"
	"image/png"
	"strings"

	"github.com/egoist/mygo/ui"
)

// The key K: its outline, and the ring's hole cut out of its bow.
const (
	keyKOutline = "M4,20 L4,6 C4,3 6,1.5 8.6,1.5 C11.4,1.5 13.1,3.1 13.1,5.7 C13.1,8.3 11.4,10 8.4,10 L8.4,11 L16.4,5.7 L20.7,5.7 L14,11.4 L21,20 L15.8,20 L10.9,14.2 L8.4,16.1 L8.4,20 Z"
	keyKHole    = "M6.6,5.6 a1.8,1.8 0 1 0 3.6,0 a1.8,1.8 0 1 0 -3.6,0 Z"
	keyKPath    = `<path fill-rule="evenodd" d="` + keyKOutline + " " + keyKHole + `"/>`
)

const (
	menuBarHeight = 18
	menuBarWidth  = 46
	menuBarScale  = 2
	quotaBarWidth = 26
)

// The wordmark of the panel's header: the key K, then "agikae" drawn as
// paths in one shared viewBox, where 70 units are the ascender (the K's
// height) and 46 the x-height. The letters run from x=0 to 344.19, with one
// unit of room on the left.
const (
	wordmarkViewBoxLeft   = -1
	wordmarkViewBoxWidth  = 346.19
	wordmarkViewBoxHeight = 140
	wordmarkViewBoxTop    = -39.75
	wordmarkLettersWidth  = 344.19
	// keyKPath's 24-unit grid placed on the wordmark's: the K's 18.5 units
	// tall become the 70-unit ascender, its left edge x=0.
	wordmarkKTransform = "scale(3.783784) translate(-4 -1.5)"
	wordmarkLetters    = `<path d="M 109.52,29.8 A 23.6,24.2 0 1 0 109.52,64.2 L 102.52,49.53 A 9.8,12.6 0 1 1 102.52,44.47 Z"/>` +
		`<path d="M 102.52,24 L 116.52,24 L 116.52,70 L 102.52,70 Z"/>` +
		`<path d="M 162.96,29.8 A 23.6,24.2 0 1 0 162.96,64.2 L 155.96,49.53 A 9.8,12.6 0 1 1 155.96,44.47 Z"/>` +
		`<path d="M 155.96,24 L 169.96,24 L 169.96,72.5 L 155.96,72.5 Z"/>` +
		`<path d="M 169.96,71 L 169.96,72 A 23.6,23.7 0 0 1 123.91,79.32 L 137.23,75.74 A 9.6,12.1 0 0 0 155.96,72 L 155.96,71 Z"/>` +
		`<path d="M 177.76,24 L 191.76,24 L 191.76,70 L 177.76,70 Z"/>` +
		`<path d="M 177.16,10.9 a 7.6,7.6 0 1 0 15.2,0 a 7.6,7.6 0 1 0 -15.2,0 Z"/>` +
		`<path d="M 199.56,0 L 213.56,0 L 213.56,70 L 199.56,70 Z"/>` +
		`<path d="M 210.56,35.9 L 221.28,24 L 238.77,24 L 210.56,55.33 Z"/>` +
		`<path d="M 212.36,50.02 L 219.47,35.72 L 240.27,70 L 224.48,70 Z"/>` +
		`<path d="M 283.75,29.8 A 23.6,24.2 0 1 0 283.75,64.2 L 276.75,49.53 A 9.8,12.6 0 1 1 276.75,44.47 Z"/>` +
		`<path d="M 276.75,24 L 290.75,24 L 290.75,70 L 276.75,70 Z"/>` +
		`<path d="M 344.19,47 A 23.6,24.2 0 1 0 337.56,63.81 L 327.49,55.75 A 9.6,12.6 0 1 1 330.19,47 Z"/>` +
		`<path d="M 308.99,41.6 L 343.59,41.6 A 23.6,24.2 0 0 1 343.79,51.4 L 308.99,51.4 Z"/>`
	// The letters span 72.5pt, which makes the ascender 14.7pt and the
	// x-height 9.7pt.
	wordmarkUnit   = 72.5 / wordmarkLettersWidth
	wordmarkWidth  = wordmarkViewBoxWidth * wordmarkUnit
	wordmarkHeight = wordmarkViewBoxHeight * wordmarkUnit
	// wordmarkInset is the room left of the K inside the box.
	wordmarkInset = -wordmarkViewBoxLeft * wordmarkUnit
	// wordmarkLeftEdge is where the K starts, from the panel's edge, when
	// nothing comes before the wordmark in the header.
	wordmarkLeftEdge = 11
)

var (
	wordmarkK      = wordmarkSVG(`<g transform="` + wordmarkKTransform + `">` + keyKPath + `</g>`)
	wordmarkKSolid = wordmarkSVG(`<g transform="` + wordmarkKTransform + `"><path d="` + keyKOutline + `"/></g>`)
	wordmarkAgikae = wordmarkSVG(wordmarkLetters)
)

func wordmarkSVG(body string) *ui.SVG {
	return ui.MustParseSVG(fmt.Appendf(nil, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="%g %g %g %g" fill="currentColor">%s</svg>`,
		float64(wordmarkViewBoxLeft), wordmarkViewBoxTop, wordmarkViewBoxWidth, float64(wordmarkViewBoxHeight), body))
}

// Wordmark draws "kagikae": the K in the theme's accent, the letters in
// the text color. Below two device pixels a point the ring's hole is too small
// to show, so the K is drawn solid. Assistive technology reads it as the
// text it replaces.
func Wordmark(c *ui.Context) ui.Element {
	t := c.Theme()
	mark, letters := t.Accent, t.Text
	return ui.Box(c).Size(wordmarkWidth, wordmarkHeight).Shrink(0).
		Draw(func(p *ui.Painter, r ui.Rect) {
			k := wordmarkK
			if p.Scale() < 2 {
				k = wordmarkKSolid
			}
			p.Icon(k, r, mark)
			p.Icon(wordmarkAgikae, r, letters)
		}).Label("kagikae").Role(ui.RoleText)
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
