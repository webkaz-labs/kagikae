package patch

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func plantTemp(t *testing.T, dir, name string, age time.Duration) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-age)
	if err := os.Chtimes(p, at, at); err != nil {
		t.Fatal(err)
	}
}

func dirNames(t *testing.T, dir string) map[string]bool {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, e := range entries {
		got[e.Name()] = true
	}
	return got
}

func TestWriteFileAtomicSweepsOnlyStaleOwnTemps(t *testing.T) {
	dir := t.TempDir()
	plantTemp(t, dir, ".cred.tmp-old", 2*time.Hour)
	plantTemp(t, dir, ".cred.tmp-fresh", time.Minute)
	plantTemp(t, dir, ".other.tmp-old", 2*time.Hour)
	plantTemp(t, dir, ".kae-secret-OLD", 2*time.Hour)
	staleDir := filepath.Join(dir, ".cred.tmp-dir")
	if err := os.Mkdir(staleDir, 0o700); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(staleDir, old, old); err != nil {
		t.Fatal(err)
	}
	if err := WriteFileAtomic(filepath.Join(dir, "cred"), []byte("new"), CredentialFileMode); err != nil {
		t.Fatal(err)
	}
	got := dirNames(t, dir)
	if got[".cred.tmp-old"] {
		t.Error(".cred.tmp-old survived the sweep")
	}
	for _, kept := range []string{"cred", ".cred.tmp-fresh", ".other.tmp-old", ".kae-secret-OLD", ".cred.tmp-dir"} {
		if !got[kept] {
			t.Errorf("%s was removed", kept)
		}
	}
}

func TestWriteFileAtomicRootSweepsStaleSecretAndLeafTemps(t *testing.T) {
	dir := t.TempDir()
	plantTemp(t, dir, ".kae-secret-OLD", 2*time.Hour)
	plantTemp(t, dir, ".kae-secret-FRESH", time.Minute)
	plantTemp(t, dir, ".cred.tmp-old", 2*time.Hour)
	plantTemp(t, dir, ".other.tmp-old", 2*time.Hour)
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := WriteFileAtomicRoot(root, "cred", []byte("new"), CredentialFileMode); err != nil {
		t.Fatal(err)
	}
	got := dirNames(t, dir)
	for _, gone := range []string{".kae-secret-OLD", ".cred.tmp-old"} {
		if got[gone] {
			t.Errorf("stale %s survived the sweep", gone)
		}
	}
	for _, kept := range []string{"cred", ".kae-secret-FRESH", ".other.tmp-old"} {
		if !got[kept] {
			t.Errorf("%s was removed", kept)
		}
	}
}

func TestWriteFileAtomicRootFailureLeavesNoTemp(t *testing.T) {
	dir := t.TempDir()
	// A non-empty directory destination makes the rename fail after the temp is written.
	dest := filepath.Join(dir, "cred")
	if err := os.Mkdir(dest, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, "keep"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := WriteFileAtomicRoot(root, "cred", []byte("new"), CredentialFileMode); err == nil {
		t.Fatal("root rename onto a non-empty directory succeeded")
	}
	if got := dirNames(t, dir); len(got) != 1 || !got["cred"] {
		t.Fatalf("directory has leftovers: %v", got)
	}
}
