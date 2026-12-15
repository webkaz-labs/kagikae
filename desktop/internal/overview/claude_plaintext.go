package overview

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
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
		if !claudePlaintextPath(path) || seen[path] {
			return nil
		}
		seen[path] = true
	}
	return *field
}

// claudePlaintextPath reports an absolute path of the plaintext credential file,
// the form both claude_plaintext_fallback and claude_plaintext_moves report.
func claudePlaintextPath(path string) bool {
	return absolutePath(path) && filepath.Base(path) == claudePlaintextFile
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

// claudePlaintextWarning is the warning line above the account list. Its help
// names each path and routes to kae doctor's steps.
func (a *App) claudePlaintextWarning() (notice, bool) {
	label := a.ClaudePlaintextNotice()
	if label == "" {
		return notice{}, false
	}
	help := fmt.Sprintf(a.text("claudePlaintextFallbackHelp"), strings.Join(a.claudePlaintext, "\n"))
	return notice{text: label, level: noticeWarning, key: "claude-plaintext-fallback", help: help}, true
}

// claudePlaintextMovedFile is a plaintext Claude credential the watch moved and
// the preservation record that puts it back (docs/CLI.md § Watch plaintext moves).
type claudePlaintextMovedFile struct {
	path, id string
}

// preservationID is the form of a record ID kae prints: 16 random bytes in hex.
var preservationID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// claudePlaintextMoved returns the moved entries of a reported
// claude_plaintext_moves list. A field that does not decode as a list of
// objects is dropped whole, and an entry without a distinct absolute path of
// the credential file or a record ID alone; the snapshot is still used.
func claudePlaintextMoved(field json.RawMessage) []claudePlaintextMovedFile {
	var entries []struct {
		Path    string `json:"path"`
		Outcome string `json:"outcome"`
		ID      string `json:"preservation_id"`
	}
	if len(field) == 0 || json.Unmarshal(field, &entries) != nil {
		return nil
	}
	var moved []claudePlaintextMovedFile
	for _, entry := range entries {
		if entry.Outcome != "moved" || !claudePlaintextPath(entry.Path) || !preservationID.MatchString(entry.ID) ||
			slices.ContainsFunc(moved, func(m claudePlaintextMovedFile) bool { return m.path == entry.Path }) {
			continue
		}
		moved = append(moved, claudePlaintextMovedFile{path: entry.Path, id: entry.ID})
	}
	return moved
}

// addClaudePlaintextMoved keeps each newly moved file for the notice until it
// is dismissed or the app quits.
func (a *App) addClaudePlaintextMoved(moved []claudePlaintextMovedFile) {
	for _, m := range moved {
		if !slices.Contains(a.claudePlaintextMovedFiles, m) {
			a.claudePlaintextMovedFiles = append(a.claudePlaintextMovedFiles, m)
		}
	}
}

// claudePlaintextMovedNotice is the line that says the watch moved plaintext
// Claude logins, each with the command that puts it back, until it is dismissed.
func (a *App) claudePlaintextMovedNotice(c *ui.Context) (notice, bool) {
	if len(a.claudePlaintextMovedFiles) == 0 {
		return notice{}, false
	}
	lines := make([]string, 0, len(a.claudePlaintextMovedFiles))
	for _, m := range a.claudePlaintextMovedFiles {
		lines = append(lines, m.path+"\n  kae preservation restore "+m.id)
	}
	help := fmt.Sprintf(a.text("claudePlaintextMovedHelp"), strings.Join(lines, "\n"))
	return notice{text: a.text("claudePlaintextMoved"), level: noticeInfo, key: "claude-plaintext-moved", help: help, trailing: func() {
		ui.Button(c.Key("claude-plaintext-moved-dismiss"), a.text("claudePlaintextMovedDismiss")).FontSize(c.Theme().Rem(.8)).
			OnClick(func() {
				a.claudePlaintextMovedFiles = nil
				// The active filter is always drawn; an account row may be scrolled out.
				a.focusTarget = overviewFilterKey + a.filter
			})
	}}, true
}
