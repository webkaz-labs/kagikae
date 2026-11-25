package currentactivity

import (
	"path/filepath"
	"regexp"
	"strings"
)

const desktopLinkPrefix = "codex://threads/"

var desktopThreadID = regexp.MustCompile(`^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$`)

// DesktopThread is the validated identity supplied by one pasted local link.
type DesktopThread struct{ id string }

func ParseDesktopLink(link string) (DesktopThread, bool) {
	if len(link) > 256 {
		return DesktopThread{}, false
	}
	id, ok := strings.CutPrefix(strings.TrimSpace(link), desktopLinkPrefix)
	if !ok || !desktopThreadID.MatchString(id) {
		return DesktopThread{}, false
	}
	return DesktopThread{id: id}, true
}

// NewDesktopLinkSource selects only from the exact index under the given
// default home. It never falls back to the current-caller directory lookup.
func NewDesktopLinkSource(thread DesktopThread, home string) *Source {
	config := Config{}
	if thread.id != "" && filepath.IsAbs(home) && filepath.Clean(home) == home && home != string(filepath.Separator) {
		config = Config{SessionID: thread.id, Store: filepath.Join(home, ".codex")}
	}
	source := NewBundledIndex(config, home)
	source.retryInitialIndex = true
	return source
}
