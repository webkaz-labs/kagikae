//go:build !darwin && !linux

package runner

import "errors"

func watchProcessExit(int) (func(), error) {
	return nil, errors.ErrUnsupported
}
