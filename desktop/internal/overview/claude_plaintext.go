package overview

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
)

// claudePlaintextFile is the name of the plaintext Claude credential that
// claude_plaintext_fallback reports (docs/CLI.md § kae ls Semantics).
const claudePlaintextFile = ".credentials.json"

// claudePlaintextPaths is a reported claude_plaintext_fallback list, or nil
// when the field is missing or not distinct absolute paths of the plaintext
// credential file. Both reports drop a string list that fails these checks
// alone, so such a list never stops the account listing or quota watch; a
// value that does not decode as a string list still fails its report.
func claudePlaintextPaths(field *[]string) []string {
	if field == nil {
		return nil
	}
	seen := make(map[string]bool, len(*field))
	for _, path := range *field {
		if !absolutePath(path) || filepath.Base(path) != claudePlaintextFile || seen[path] {
			return nil
		}
		seen[path] = true
	}
	return *field
}

// setClaudePlaintext replaces the reported paths with the latest listing or
// watch snapshot; the menu bar tooltip follows them.
func (a *App) setClaudePlaintext(paths []string) {
	if slices.Equal(a.claudePlaintext, paths) {
		return
	}
	a.claudePlaintext = slices.Clone(paths)
	a.notifyMenuBarQuotaChanged()
}

// ClaudePlaintextNotice is the short warning the menu bar tooltip adds while a
// connected CLI reports a plaintext Claude login, or "" (desktop/DESIGN.md).
func (a *App) ClaudePlaintextNotice() string {
	if !a.live || len(a.claudePlaintext) == 0 {
		return ""
	}
	return a.text("claudePlaintextFallback")
}

// claudePlaintextWarning shows the warning above the account list. Its help
// names each path and routes to kae doctor's steps.
func (a *App) claudePlaintextWarning(c *ui.Context) {
	label := a.ClaudePlaintextNotice()
	if label == "" {
		return
	}
	t := c.Theme()
	size := t.Rem(1)
	help := fmt.Sprintf(a.text("claudePlaintextFallbackHelp"), strings.Join(a.claudePlaintext, "\n"))
	ui.Row(c.Key("claude-plaintext-fallback")).FillWidth().AlignItems(ui.Center).Gap(t.Space(1)).
		Padding(t.Space(.5), t.Space(2)).TextColor(t.Warning).
		Role(ui.RoleStatus).Label(label).Description(help).Tooltip(help).Children(func() {
		ui.Icon(c, actionIcons["warning"]).Size(size, size).Shrink(0).AccessHidden(true)
		ui.Text(c, label).FillWidth().FontSize(t.Rem(.82))
	})
}
