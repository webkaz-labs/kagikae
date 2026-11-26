//go:build !darwin && !linux

package patch

import "errors"

func renameFileNew(string, string) error {
	return errors.ErrUnsupported
}
