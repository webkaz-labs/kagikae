package patch

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func plant(t *testing.T, dir, name string, age time.Duration) {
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

func names(t *testing.T, dir string) map[string]bool {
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
	plant(t, dir, ".cred.tmp-old", 2*time.Hour)
	plant(t, dir, ".cred.tmp-fresh", time.Minute)
	plant(t, dir, ".other.tmp-old", 2*time.Hour)
	plant(t, dir, ".kae-secret-OLD", 2*time.Hour)
	if err := os.Mkdir(filepath.Join(dir, ".cred.tmp-dir"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := WriteFileAtomic(filepath.Join(dir, "cred"), []byte("new"), CredentialFileMode); err != nil {
		t.Fatal(err)
	}
	got := names(t, dir)
	for _, gone := range []string{".cred.tmp-old"} {
		if got[gone] {
			t.Errorf("%s survived the sweep", gone)
		}
	}
	for _, kept := range []string{"cred", ".cred.tmp-fresh", ".other.tmp-old", ".kae-secret-OLD", ".cred.tmp-dir"} {
		if !got[kept] {
			t.Errorf("%s was removed", kept)
		}
	}
}

func TestWriteFileAtomicRootSweepsOnlyStaleSecretTemps(t *testing.T) {
	dir := t.TempDir()
	plant(t, dir, ".kae-secret-OLD", 2*time.Hour)
	plant(t, dir, ".kae-secret-FRESH", time.Minute)
	plant(t, dir, ".cred.tmp-old", 2*time.Hour)
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := WriteFileAtomicRoot(root, "cred", []byte("new"), CredentialFileMode); err != nil {
		t.Fatal(err)
	}
	got := names(t, dir)
	if got[".kae-secret-OLD"] {
		t.Error("stale secret temp survived the sweep")
	}
	for _, kept := range []string{"cred", ".kae-secret-FRESH", ".cred.tmp-old"} {
		if !got[kept] {
			t.Errorf("%s was removed", kept)
		}
	}
}

func TestWriteFileAtomicFailureLeavesNoTemp(t *testing.T) {
	dir := t.TempDir()
	// A directory destination makes the rename fail after the temp is written.
	dest := filepath.Join(dir, "cred")
	if err := os.Mkdir(dest, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, "keep"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WriteFileAtomic(dest, []byte("new"), CredentialFileMode); err == nil {
		t.Fatal("rename onto a non-empty directory succeeded")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := WriteFileAtomicRoot(root, "cred", []byte("new"), CredentialFileMode); err == nil {
		t.Fatal("root rename onto a non-empty directory succeeded")
	}
	if got := names(t, dir); len(got) != 1 || !got["cred"] {
		t.Fatalf("directory has leftovers: %v", got)
	}
}
