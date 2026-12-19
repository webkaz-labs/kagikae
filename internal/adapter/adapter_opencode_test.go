// Opencode adapter tests: switching is stopped, so every surface refuses the tool
// as unsupported on every platform and never touches opencode's files.

package adapter_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/constants"
)

func TestOpencodeUnsupportedOnEveryPlatform(t *testing.T) {
	for _, goos := range []string{"darwin", "linux", "windows"} {
		home := t.TempDir()
		env := testEnv(t, goos, nil)
		env.Home = home
		authPath := filepath.Join(home, ".local", "share", "opencode", "auth.json")
		const raw = `{"openai":{"type":"oauth","refresh":"r","access":"a"}}`
		write(t, authPath, raw)

		specs, err := opencodeAdapter.Artifacts(context.Background(), env)
		if !errors.Is(err, adapter.ErrUnsupported) || !adapter.IsToolUnsupported(err) || len(specs) != 0 {
			t.Fatalf("%s: Artifacts must refuse as a whole-tool unsupported: %+v %v", goos, specs, err)
		}
		if _, err := opencodeAdapter.Detect(context.Background(), env); !errors.Is(err, adapter.ErrUnsupported) {
			t.Fatalf("%s: Detect must refuse: %v", goos, err)
		}
		checks := opencodeAdapter.Doctor(context.Background(), env)
		if len(checks) != 1 || checks[0].Code != constants.CheckUnsupported || checks[0].Status != constants.StatusError {
			t.Fatalf("%s: doctor must report a single unsupported error: %+v", goos, checks)
		}
		got, err := os.ReadFile(authPath)
		if err != nil || string(got) != raw {
			t.Fatalf("%s: the adapter touched opencode's auth.json", goos)
		}
	}
}

// Only a whole-tool refusal is dropped from a profile; a setting the user can
// change (a codex store, a claude driver) stays an error.
func TestToolUnsupportedIsDistinctFromUnsupported(t *testing.T) {
	if adapter.IsToolUnsupported(adapter.ErrUnsupported) {
		t.Fatal("the bare sentinel must not count as a whole-tool refusal")
	}
	if _, err := cursorAdapter.Artifacts(context.Background(), testEnv(t, "linux", nil)); !adapter.IsToolUnsupported(err) {
		t.Fatalf("cursor off macOS is a whole-tool refusal: %v", err)
	}
}
