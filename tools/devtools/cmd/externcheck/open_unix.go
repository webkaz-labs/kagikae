//go:build unix

package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
)

// readRegular は path を symlink を辿らずに開き、開いた descriptor が通常の file で
// あることを確かめてから読む。walk と open の間に symlink や FIFO に差し替えられても、
// 辿らず（O_NOFOLLOW）止まらず（O_NONBLOCK）誤りになる。
func readRegular(path string) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	err = withoutPath(err)
	if errors.Is(err, syscall.ELOOP) {
		return nil, fmt.Errorf("%w: a symlink", errNotRegular)
	}
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %v", errTree, err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		err = withoutPath(err)
		return nil, fmt.Errorf("%w: %v", errTree, err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %s", errNotRegular, info.Mode().Type())
	}
	data, err := io.ReadAll(f)
	if err != nil {
		err = withoutPath(err)
		return nil, fmt.Errorf("%w: %v", errTree, err)
	}
	return data, nil
}
