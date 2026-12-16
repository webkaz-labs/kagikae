package runner

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSweepStaleKeptWork(t *testing.T) {
	t.Parallel()
	const prefix = "kae-kept-fixture-"
	dir := t.TempDir()
	now := time.Now()
	old := now.Add(-staleKeptWorkAge - time.Minute)
	entries := map[string]bool{ // name: removed
		prefix + "old":       true,
		prefix + "recent":    false,
		"kae-kept-other-old": false, // another prefix
		"kae-old":            false,
	}
	for name := range entries {
		if err := os.Mkdir(filepath.Join(dir, name), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name, "file"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(name, "recent") {
			if err := os.Chtimes(filepath.Join(dir, name), old, old); err != nil {
				t.Fatal(err)
			}
		}
	}
	target := t.TempDir()
	link := filepath.Join(dir, prefix+"link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(target, old, old); err != nil {
		t.Fatal(err)
	}
	sweepStaleKeptWork(dir, prefix, now)
	for name, removed := range entries {
		if _, err := os.Stat(filepath.Join(dir, name)); errors.Is(err, os.ErrNotExist) != removed {
			t.Errorf("%s: removed = %v, want %v", name, err != nil, removed)
		}
	}
	if _, err := os.Lstat(link); err != nil {
		t.Error("swept a symlink")
	}
	if _, err := os.Stat(target); err != nil {
		t.Error("followed a symlink")
	}
}
