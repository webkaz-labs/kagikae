// Package privacy holds text rules for material that must not be published.
//
// MacHome is the home-path rule of scripts/check-staged-privacy.sh written in Go;
// home_test.go runs one case list through both, so a change to either that the
// other lacks fails there.
package privacy

import "regexp"

// homeName は awk の [[:alnum:]_\200-\377] と同じ名前の文字。awk は C locale で
// bytes を見るので非 ASCII の bytes をすべて含む。Go の regexp は不正な bytes を
// U+FFFD として読むので、U+0080 以上の rune で同じ範囲になる。
const (
	homeLead = `[0-9A-Za-z_\x{80}-\x{10FFFF}]`
	homeRest = `[0-9A-Za-z_.\x{80}-\x{10FFFF}-]*`
)

// 大文字小文字は ASCII だけで畳む（(?i) は ſ や K も畳み、awk の tolower と食い違う）。
var (
	macHome   = regexp.MustCompile(`/[Uu][Ss][Ee][Rr][Ss]/` + homeLead + homeRest)
	linuxHome = regexp.MustCompile(`/[Hh][Oo][Mm][Ee]/` + homeLead + homeRest)
)

// sharedHome は macOS の共有 directory。名前の文字が続かないときだけ除く。
const sharedHome = "/users/shared"

func asciiLowerEquals(b []byte, lower string) bool {
	if len(b) != len(lower) {
		return false
	}
	for i := range b {
		c := b[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lower[i] {
			return false
		}
	}
	return true
}

// MacHome は line が macOS の利用者の home path（共有 directory を除く）を含むかを返す。
func MacHome(line []byte) bool {
	for _, m := range macHome.FindAll(line, -1) {
		if !asciiLowerEquals(m, sharedHome) {
			return true
		}
	}
	return false
}

// LinuxHome は line が /home/<name> を含むかを返す。名前の規則は MacHome と同じ。
func LinuxHome(line []byte) bool { return linuxHome.Match(line) }
