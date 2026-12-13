// Package writer holds what proc.Local and proctest.Fake both decide about the
// writers a request gives, so the two decide it alike.
package writer

import "io"

// Same says a and b are one writer, given for both output streams; a writer
// whose type cannot be compared is never the same.
func Same(a, b io.Writer) (same bool) {
	if a == nil || b == nil {
		return false
	}
	defer func() {
		if recover() != nil {
			same = false
		}
	}()
	return a == b
}
