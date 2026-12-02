//go:build !darwin

package main

import "errors"

func resolveBundledKae(string) (string, func(string) error, error) {
	return "", nil, errors.New("bundled kae requires macOS")
}
