// Opencode adapter tests: every surface refuses the tool as unsupported on every
// platform and never touches opencode's files.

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
		t.Run(goos, func(t *testing.T) {
			home := t.TempDir()
			env := testEnv(t, goos, nil)
			env.Home = home
			authPath := filepath.Join(home, ".local", "share", "opencode", "auth.json")
			const raw = `{"openai":{"type":"oauth","refresh":"r","access":"a"}}`
			write(t, authPath, raw)

			if err := adapter.WholeToolRefusal(opencodeAdapter, env); !errors.Is(err, adapter.ErrUnsupported) {
				t.Fatalf("the adapter must refuse its tool as a whole: %v", err)
			}
			specs, err := opencodeAdapter.Artifacts(context.Background(), env)
			if !errors.Is(err, adapter.ErrUnsupported) || len(specs) != 0 {
				t.Fatalf("Artifacts must refuse: %+v %v", specs, err)
			}
			if _, err := opencodeAdapter.Detect(context.Background(), env); !errors.Is(err, adapter.ErrUnsupported) {
				t.Fatalf("Detect must refuse: %v", err)
			}
			// A warning, so `kae doctor` keeps exiting 0 for the default config.
			checks := opencodeAdapter.Doctor(context.Background(), env)
			if len(checks) != 1 || checks[0].Code != constants.CheckUnsupported || checks[0].Status != constants.StatusWarn {
				t.Fatalf("doctor must report a single unsupported warning: %+v", checks)
			}
			got, err := os.ReadFile(authPath)
			if err != nil || string(got) != raw {
				t.Fatal("the adapter touched opencode's auth.json")
			}
		})
	}
}

// Only an adapter that implements WholeToolRefuser is dropped from a profile; a
// setting the user can change (a claude driver override) stays an error.
func TestWholeToolRefusalIsLimitedToTheAdaptersThatDeclareIt(t *testing.T) {
	for _, tc := range []struct {
		name string
		ad   adapter.Adapter
		goos string
		env  map[string]string
		want bool
	}{
		{"agy on macOS", agyAdapter, "darwin", nil, true},
		{"agy on linux", agyAdapter, "linux", nil, true},
		{"opencode", opencodeAdapter, "linux", nil, true},
		{"cursor off macOS", cursorAdapter, "linux", nil, true},
		{"cursor on macOS", cursorAdapter, "darwin", nil, false},
		{"claude with an invalid driver", claudeAdapter, "linux", map[string]string{constants.EnvKaeClaudeDriver: "bogus"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := adapter.WholeToolRefusal(tc.ad, testEnv(t, tc.goos, tc.env)) != nil; got != tc.want {
				t.Fatalf("refused as a whole = %v, want %v", got, tc.want)
			}
		})
	}
}
