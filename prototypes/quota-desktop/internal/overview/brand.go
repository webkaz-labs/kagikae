package overview

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"strings"

	"github.com/egoist/mygo/ui"
)

const keyKPath = `<path fill-rule="evenodd" d="M4,20 L4,6 C4,3 6,1.5 8.6,1.5 C11.4,1.5 13.1,3.1 13.1,5.7 C13.1,8.3 11.4,10 8.4,10 L8.4,11 L16.4,5.7 L20.7,5.7 L14,11.4 L21,20 L15.8,20 L10.9,14.2 L8.4,16.1 L8.4,20 Z M6.6,5.6 a1.8,1.8 0 1 0 3.6,0 a1.8,1.8 0 1 0 -3.6,0 Z"/>`

const (
	menuBarHeight = 18
	menuBarWidth  = 46
	menuBarScale  = 2
	quotaSegments = 5
)

var appMark = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor">` + keyKPath + `</svg>`))

func AppMark(c *ui.Context, size float32) ui.Element {
	return ui.Icon(c, appMark).Size(size, size).TextColor(c.Theme().Accent).AccessHidden(true)
}

// MarkPNG renders the logo-only menu-bar template.
func MarkPNG(waiting bool) ([]byte, error) {
	return menuBarPNG(menuBarHeight, waiting, [2]bool{}, [2]int{})
}

// MenuBarQuotaPNG renders remaining quota in two rows, 5h above 7d.
func MenuBarQuotaPNG(waiting bool, known [2]bool, filled [2]int) ([]byte, error) {
	return menuBarPNG(menuBarWidth, waiting, known, filled)
}

func menuBarPNG(width int, waiting bool, known [2]bool, filled [2]int) ([]byte, error) {
	var out bytes.Buffer
	err := png.Encode(&out, renderMenuBar(width, waiting, known, filled, menuBarScale))
	return out.Bytes(), err
}

func renderMenuBar(width int, waiting bool, known [2]bool, filled [2]int, scale int) *image.RGBA {
	var svg strings.Builder
	fmt.Fprintf(&svg, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" fill="currentColor">`, width, menuBarHeight)
	svg.WriteString(`<g transform="translate(-.5 1) scale(.76)">` + keyKPath + `</g>`)
	if waiting {
		svg.WriteString(`<circle cx="14.5" cy="2.75" r="2"/>`)
	}
	if width == menuBarWidth {
		for row, hasReading := range known {
			writeQuotaGauge(&svg, 3+8*row, hasReading, min(max(filled[row], 0), quotaSegments))
		}
	}
	svg.WriteString(`</svg>`)
	return ui.MustParseSVG([]byte(svg.String())).Image(width*scale, menuBarHeight*scale, nil)
}

func writeQuotaGauge(svg *strings.Builder, y int, known bool, filled int) {
	for segment := range quotaSegments {
		x := 18 + 6*segment
		fmt.Fprintf(svg, `<g transform="translate(%d %d)">`, x, y)
		switch {
		case !known:
			svg.WriteString(`<path fill-rule="evenodd" d="M0 0h4v4H0zM1 1h2v2H1z"/>`)
		case filled == 0 && segment == 0:
			svg.WriteString(`<path d="M.5 .5l3 3m0-3-3 3" fill="none" stroke="currentColor" stroke-width="1.4"/>`)
		case segment < filled:
			svg.WriteString(`<rect width="4" height="4"/>`)
		default:
			svg.WriteString(`<rect y="2" width="4" height="1"/>`)
		}
		svg.WriteString(`</g>`)
	}
}
