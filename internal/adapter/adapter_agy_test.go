// Agy adapter tests: identity stays readable while switching is stopped (the
// refusal itself is covered with opencode's in adapter_refusal_test.go).

package adapter_test

import (
	"context"
	"path/filepath"
	"testing"
)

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
