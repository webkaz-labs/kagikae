//go:build unix

package main

import (
	"errors"
	"path/filepath"
	"syscall"
	"testing"
)

// device を作るには特権が要るので、通常でない file の代表に FIFO を使う。
func TestVerifyTreeRefusesAFIFO(t *testing.T) {
	root := bundle(t, nil, func(t *testing.T, root string) {
		if err := syscall.Mkfifo(filepath.Join(root, "proc", "pipe"), 0o644); err != nil {
			t.Fatal(err)
		}
	})
	if _, err := verifyTree(root); !errors.Is(err, errNotRegular) {
		t.Fatalf("verifyTree = %v, want %v", err, errNotRegular)
	}
}
