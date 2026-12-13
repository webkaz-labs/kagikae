//go:build !unix

package main

import "fmt"

// readRegular は symlink を辿らずに開く手段のある unix だけで動く。
func readRegular(string) ([]byte, error) {
	return nil, fmt.Errorf("%w: externcheck runs only on unix", errTree)
}
