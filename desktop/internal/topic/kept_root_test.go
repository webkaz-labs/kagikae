package topic

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestNewRootRemovesOnlyStaleDirectoriesWithItsPrefix(t *testing.T) {
	parent := t.TempDir()
	old := time.Now().Add(-2 * staleRootAge)
	make := func(name string, mtime time.Time) string {
		path := filepath.Join(parent, name)
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, mtime, mtime); err != nil {
			t.Fatal(err)
		}
		return path
	}
	stale := make("kagikae-luna-old", old)
	fresh := make("kagikae-luna-new", time.Now())
	other := make("unrelated-old", old)
	root, err := newRoot(parent, "kagikae-luna-")
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]bool{stale: false, fresh: true, other: true, root: true} {
		if _, err := os.Stat(path); (err == nil) != want {
			t.Fatalf("%s exists=%v, want %v", filepath.Base(path), err == nil, want)
		}
	}
}
