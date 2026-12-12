package secret

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/runner"
)

// The credential programs run in runner.SystemDir, so a working directory that
// was deleted under kae does not fail them. The stand-in programs fail exactly
// where an inherited deleted directory would: when their directory cannot be
// resolved. PATH holds only them, so no real credential program can run.
func TestCredentialProgramsRunFromADeletedDirectory(t *testing.T) {
	bin := t.TempDir()
	script := []byte("#!/bin/sh\n/bin/pwd -P >/dev/null || exit 9\n")
	for _, name := range []string{"security", "secret-tool"} {
		if err := os.WriteFile(filepath.Join(bin, name), script, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	gone := filepath.Join(t.TempDir(), "gone")
	if err := os.Mkdir(gone, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(gone)
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	// Control: the stand-in fails when it inherits the deleted directory, as the
	// programs did before they named their own.
	if err := exec.Command(filepath.Join(bin, "security")).Run(); err == nil {
		t.Fatal("control: the stand-in ran in a deleted directory, so this test proves nothing")
	}
	runner.With(runner.Local{}, func() {
		for name, del := range map[string]func() error{
			"security":    func() error { return keychainBackend{}.Delete(context.Background(), "claude") },
			"secret-tool": func() error { return libsecretBackend{}.Delete(context.Background(), "claude") },
		} {
			if err := del(); err != nil {
				t.Errorf("%s from a deleted working directory: %v", name, err)
			}
		}
	})
}
