//go:build !darwin

package apphide

import "errors"

func observeNative(func()) (func(), error) {
	return nil, errors.New("application hide observer unavailable")
}
