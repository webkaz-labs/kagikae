package cmd

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestReadCodexProcessFilesFromProc(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "open.lock")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	files, ok := readCodexProcessFiles(t.Context(), []int{os.Getpid(), 1 << 30})
	if got := files[os.Getpid()]; !ok || len(files) != 1 || got.cwd != cwd || !slices.Contains(got.paths, path) {
		t.Fatalf("files = %+v, %t", files, ok)
	}
}
