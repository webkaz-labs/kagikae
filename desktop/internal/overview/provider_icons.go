package overview

import (
	"embed"

	"github.com/egoist/mygo/ui"
)

//go:embed assets/*.svg
var providerArtwork embed.FS

var providerIcons = func() map[string][2]*ui.SVG {
	parsed := map[string]*ui.SVG{}
	for _, name := range []string{"claude-icon.svg", "openai-black-monoblossom.svg", "openai-white-monoblossom.svg", "cursor-cube-2d-light.svg", "cursor-cube-2d-dark.svg", "copilot-16.svg"} {
		raw, err := providerArtwork.ReadFile("assets/" + name)
		if err != nil {
			panic(err)
		}
		parsed[name] = ui.MustParseSVG(raw)
	}
	return map[string][2]*ui.SVG{
		"claude":  {parsed["claude-icon.svg"], parsed["claude-icon.svg"]},
		"codex":   {parsed["openai-black-monoblossom.svg"], parsed["openai-white-monoblossom.svg"]},
		"cursor":  {parsed["cursor-cube-2d-light.svg"], parsed["cursor-cube-2d-dark.svg"]},
		"copilot": {parsed["copilot-16.svg"], parsed["copilot-16.svg"]},
	}
}()

func providerMark(c *ui.Context, tool string, size float32) bool {
	images, ok := providerIcons[tool]
	if !ok {
		return false
	}
	image := images[0]
	if c.Theme().Dark {
		image = images[1]
	}
	if tool == "codex" {
		// The supplied Blossom has clear space; draw at optical size within the fixed slot.
		drawn := size * 27 / 18
		offset := (size - drawn) / 2
		ui.Box(c).Size(size, size).AccessHidden(true).Children(func() {
			ui.Image(c, image).Size(drawn, drawn).Fit(ui.Contain).Absolute().Left(offset).Top(offset).AccessHidden(true)
		})
	} else if tool == "copilot" {
		ui.Icon(c, image).Size(size, size).TextColor(c.Theme().Text).AccessHidden(true)
	} else {
		ui.Image(c, image).Size(size, size).Fit(ui.Contain).AccessHidden(true)
	}
	return true
}
