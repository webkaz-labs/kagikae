//go:build !darwin

package main

import "github.com/egoist/mygo"

func registerGlobalShortcut(accelerator string, options mygo.GlobalShortcutOptions, fn func()) (func(), error) {
	if err := mygo.GlobalShortcut.RegisterWith(accelerator, options, fn); err != nil {
		return nil, err
	}
	return func() { mygo.GlobalShortcut.Unregister(accelerator) }, nil
}
