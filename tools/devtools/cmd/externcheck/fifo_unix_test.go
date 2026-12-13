//go:build unix

package main

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// TestReadRegularRefusesWhatTheWalkDidNotSee は walk の後に差し替えられた entry を
// 開く段で止めることを確かめる。readRegular は walk が通常の file と見た path に
// だけ呼ばれるので、ここでは symlink と FIFO を直接渡す。FIFO を開いて止まらない
// ことも確かめる（O_NONBLOCK）。device を作るには特権が要るので FIFO で代表する。
func TestReadRegularRefusesWhatTheWalkDidNotSee(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "target", "x")
	if err := os.Symlink("target", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"link", "pipe"} {
		if _, err := readRegular(filepath.Join(dir, name)); !errors.Is(err, errNotRegular) {
			t.Errorf("readRegular(%s) = %v, want %v", name, err, errNotRegular)
		}
	}
	if data, err := readRegular(filepath.Join(dir, "target")); err != nil || string(data) != "x" {
		t.Fatalf("readRegular(target) = %q, %v", data, err)
	}
}

func TestInspectRefusesAFIFO(t *testing.T) {
	root := bundle(t, nil, func(t *testing.T, root string) {
		if err := syscall.Mkfifo(filepath.Join(root, "proc", "pipe"), 0o644); err != nil {
			t.Fatal(err)
		}
	})
	in, err := inspect(root)
	if err != nil || !errors.Is(in.verifyErr, errNotRegular) {
		t.Fatalf("inspect = %v, %v; want %v", err, in.verifyErr, errNotRegular)
	}
}
