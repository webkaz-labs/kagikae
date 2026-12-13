// Package golden compares generated test output with a checked-in file.
package golden

import (
	"bytes"
	"os"
	"testing"
)

// Check fails unless the file at path holds want; with updateEnv=1 in the
// environment it rewrites the file first.
func Check(t testing.TB, path, updateEnv string, want []byte) {
	t.Helper()
	if os.Getenv(updateEnv) == "1" {
		if err := os.WriteFile(path, want, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("%s differs from what the test produces (rerun with %s=1): %v", path, updateEnv, err)
	}
}
