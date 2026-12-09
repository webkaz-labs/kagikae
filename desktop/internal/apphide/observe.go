// Package apphide binds retained activity lifetimes to native application hiding.
package apphide

import "errors"

// Observe must be installed and removed on the main UI thread, before source IO.
// Its callback runs synchronously on that thread when the application hides.
func Observe(fn func()) (func(), error) { return observeWith(observeNative, fn) }

func observeWith(register func(func()) (func(), error), fn func()) (func(), error) {
	if fn == nil {
		return nil, errors.New("application hide callback unavailable")
	}
	callback := fn
	off, err := register(func() {
		if callback != nil {
			callback()
		}
	})
	if err != nil {
		callback = nil
		return nil, err
	}
	return func() {
		if callback == nil {
			return
		}
		callback = nil
		off()
	}, nil
}
