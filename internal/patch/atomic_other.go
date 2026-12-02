//go:build !darwin && !linux

package patch

import "errors"

func renameFileNew(string, string) error {
	return errors.ErrUnsupported
}

// RenameNewAt publishes a name in an open directory only if it does not exist.
func RenameNewAt(int, string, string) error {
	return errors.ErrUnsupported
}
