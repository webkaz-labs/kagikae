package bundlehelper

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestKaeVerificationKeepsExistingHelperLimit(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "kae")
	data := make([]byte, (16<<20)+1)
	if err := os.WriteFile(path, data, 0o700); err != nil {
		t.Fatal(err)
	}
	pin := fmt.Sprintf("%x", sha256.Sum256(data))
	if _, err := Verify(t.Context(), path, pin); !errors.Is(err, ErrUnsafeExecutable) {
		t.Fatalf("existing helper limit: %v", err)
	}
	verified, err := VerifyKae(t.Context(), path, pin)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, int64(len(data)+1)); err != nil {
		t.Fatal(err)
	}
	if err := verified.Recheck(); !errors.Is(err, ErrUnsafeExecutable) {
		t.Fatalf("changed executable recheck: %v", err)
	}
	if _, err := VerifyKae(t.Context(), path, pin); !errors.Is(err, ErrUnsafeExecutable) {
		t.Fatalf("changed executable digest: %v", err)
	}
}
