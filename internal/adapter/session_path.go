package adapter

import (
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ValidSessionPath reports whether a working directory or socket path an
// upstream session source reported may be shown: absolute, clean, at most 4096
// bytes and free of control and format characters (docs/SECURITY.md
// § Existing Codex session observation).
func ValidSessionPath(path string) bool {
	return len(path) <= 4096 && filepath.IsAbs(path) && filepath.Clean(path) == path && utf8.ValidString(path) &&
		!strings.ContainsFunc(path, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) })
}
