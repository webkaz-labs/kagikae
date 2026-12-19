// Whole-tool refusal: the tools whose switching is stopped refuse on every
// surface and platform without touching their stores, and only an adapter that
// declares the refusal is dropped from a profile.

package adapter_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/constants"
	"github.com/webkaz-labs/kagikae/internal/testutil/runnertest"
)

func TestStoppedToolsRefuseOnEverySurfaceAndPlatform(t *testing.T) {
	for _, tc := range []struct {
		name string
		ad   adapter.Adapter
		path []string // the tool's live credential file, under home
		raw  string
	}{
		{"opencode", opencodeAdapter, []string{".local", "share", "opencode", "auth.json"}, `{"openai":{"type":"oauth","refresh":"r","access":"a"}}`},
		{"agy", agyAdapter, []string{".gemini", "antigravity-cli", "credentials.enc"}, "opaque"},
	} {
		for _, goos := range []string{"darwin", "linux", "windows"} {
			t.Run(tc.name+"/"+goos, func(t *testing.T) {
				env := testEnv(t, goos, nil)
				// A keychain probe would reach this fake; none may happen.
				security := &runnertest.SecurityFake{Stdout: "opaque-token\n"}
				env.Proc = security
				path := filepath.Join(append([]string{env.Home}, tc.path...)...)
				write(t, path, tc.raw)

				if err := adapter.WholeToolRefusal(tc.ad, env); !errors.Is(err, adapter.ErrUnsupported) {
					t.Fatalf("the adapter must refuse its tool as a whole: %v", err)
				}
				specs, err := tc.ad.Artifacts(context.Background(), env)
				if !errors.Is(err, adapter.ErrUnsupported) || len(specs) != 0 {
					t.Fatalf("Artifacts must refuse: %+v %v", specs, err)
				}
				if _, err := tc.ad.Detect(context.Background(), env); !errors.Is(err, adapter.ErrUnsupported) {
					t.Fatalf("Detect must refuse: %v", err)
				}
				// A warning, so `kae doctor` keeps exiting 0 for the default config.
				checks := tc.ad.Doctor(context.Background(), env)
				if len(checks) != 1 || checks[0].Code != constants.CheckUnsupported || checks[0].Status != constants.StatusWarn {
					t.Fatalf("doctor must report a single unsupported warning: %+v", checks)
				}
				if got, err := os.ReadFile(path); err != nil || string(got) != tc.raw {
					t.Fatalf("the adapter touched %s's credential file", tc.name)
				}
				if len(security.Calls) != 0 {
					t.Fatalf("a refused tool must start no keychain call: %v", security.Calls)
				}
			})
		}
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
