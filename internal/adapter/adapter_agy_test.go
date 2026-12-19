// Agy adapter tests: every surface refuses the tool as unsupported on every
// platform and never touches agy's credential stores; identity stays readable.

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

func TestAgyUnsupportedOnEveryPlatform(t *testing.T) {
	for _, goos := range []string{"darwin", "linux", "windows"} {
		t.Run(goos, func(t *testing.T) {
			env := testEnv(t, goos, nil)
			// A keychain probe would reach this fake; none may happen.
			security := &runnertest.SecurityFake{Stdout: "opaque-antigravity-token\n"}
			env.Proc = security
			credPath := filepath.Join(env.Home, ".gemini", "antigravity-cli", "credentials.enc")
			write(t, credPath, "opaque")

			if err := adapter.WholeToolRefusal(agyAdapter, env); !errors.Is(err, adapter.ErrUnsupported) {
				t.Fatalf("the adapter must refuse its tool as a whole: %v", err)
			}
			specs, err := agyAdapter.Artifacts(context.Background(), env)
			if !errors.Is(err, adapter.ErrUnsupported) || len(specs) != 0 {
				t.Fatalf("Artifacts must refuse: %+v %v", specs, err)
			}
			if _, err := agyAdapter.Detect(context.Background(), env); !errors.Is(err, adapter.ErrUnsupported) {
				t.Fatalf("Detect must refuse: %v", err)
			}
			// A warning, so `kae doctor` keeps exiting 0 for the default config.
			checks := agyAdapter.Doctor(context.Background(), env)
			if len(checks) != 1 || checks[0].Code != constants.CheckUnsupported || checks[0].Status != constants.StatusWarn {
				t.Fatalf("doctor must report a single unsupported warning: %+v", checks)
			}
			if got, err := os.ReadFile(credPath); err != nil || string(got) != "opaque" {
				t.Fatal("the adapter touched agy's credential file")
			}
		})
	}
}

// TestAgyIdentityFromGoogleAccounts: Identity still reads the active Google
// account email from ~/.gemini/google_accounts.json.
func TestAgyIdentityFromGoogleAccounts(t *testing.T) {
	env := testEnv(t, "darwin", nil)
	write(t, filepath.Join(env.Home, ".gemini", "google_accounts.json"),
		`{"active":"you@example.com","old":[]}`)
	got, err := agyAdapter.Identity(context.Background(), env)
	if err != nil || got != "you@example.com" {
		t.Fatalf("Identity = %q, err = %v; want you@example.com", got, err)
	}
}

func TestAgyIdentityMissingOrEmpty(t *testing.T) {
	// no file at all
	if _, err := agyAdapter.Identity(context.Background(), testEnv(t, "darwin", nil)); err == nil {
		t.Fatal("expected an error when google_accounts.json is absent")
	}
	// present but no active account
	env := testEnv(t, "darwin", nil)
	write(t, filepath.Join(env.Home, ".gemini", "google_accounts.json"), `{"active":"","old":[]}`)
	if _, err := agyAdapter.Identity(context.Background(), env); err == nil {
		t.Fatal("expected an error when no active Google account is recorded")
	}
}
