// Package jsoncheck checks Unicode escapes before JSON decoding.
package jsoncheck

import (
	"strconv"
	"unicode"
	"unicode/utf16"
)

// encoding/json repairs unmatched surrogate escapes to U+FFFD. Check pairing
// before decoding while leaving escaped backslashes and literal U+FFFD intact.
func SurrogateEscapesValid(data []byte) bool {
	for i := 0; i < len(data); i++ {
		if data[i] != '\\' {
			continue
		}
		i++
		if i >= len(data) {
			return false
		}
		if data[i] != 'u' {
			continue
		}
		if i+4 >= len(data) {
			return false
		}
		first, err := strconv.ParseUint(string(data[i+1:i+5]), 16, 16)
		if err != nil {
			return false
		}
		i += 4
		if !utf16.IsSurrogate(rune(first)) {
			continue
		}
		if i+6 >= len(data) || data[i+1] != '\\' || data[i+2] != 'u' {
			return false
		}
		second, err := strconv.ParseUint(string(data[i+3:i+7]), 16, 16)
		if err != nil || utf16.DecodeRune(rune(first), rune(second)) == unicode.ReplacementChar {
			return false
		}
		i += 6
	}
	return true
}
