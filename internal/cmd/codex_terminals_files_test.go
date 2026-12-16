//go:build darwin || linux

package cmd

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/runner"
)

// The real read, lsof on macOS and /proc on Linux, of this process.
func TestReadCodexProcessFilesOfThisProcess(t *testing.T) {
	stub := runner.QueryBounded
	runner.QueryBounded = osQueryBounded
	t.Cleanup(func() { runner.QueryBounded = stub })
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
	if cwd, err = filepath.EvalSymlinks(cwd); err != nil {
		t.Fatal(err)
	}
	files, ok := readCodexProcessFiles(t.Context(), []int{os.Getpid()})
	if got := files[os.Getpid()]; !ok || len(files) != 1 || got.cwd != cwd || !slices.Contains(got.paths, path) {
		t.Fatalf("files = %+v, %t", files, ok)
	}
}
