package keychain

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/extern/proc"
	"github.com/webkaz-labs/kagikae/internal/testutil/runnertest"
)

// Exit 36 is the one failure that names the process rather than the item, so
// every security call keeps it distinguishable through errors.Is, and no other
// exit status reads as it.
func TestSecurityExit36IsInteractionNotAllowed(t *testing.T) {
	ctx := context.Background()
	calls := map[string]func(kc Keychain) error{
		"read":               func(kc Keychain) error { _, _, err := kc.ReadItem(ctx, "svc"); return err },
		"read for account":   func(kc Keychain) error { _, _, err := kc.ReadItemForAccount(ctx, "svc", "main"); return err },
		"exists":             func(kc Keychain) error { _, err := kc.ItemExists(ctx, "svc"); return err },
		"exists for account": func(kc Keychain) error { _, err := kc.ItemExistsForAccount(ctx, "svc", "main"); return err },
		"item account":       func(kc Keychain) error { _, _, err := kc.ItemAccount(ctx, "svc"); return err },
		"write":              func(kc Keychain) error { return kc.WriteItem(ctx, "svc", "main", []byte("x")) },
		"delete":             func(kc Keychain) error { return kc.DeleteItem(ctx, "svc") },
		"check interaction":  func(kc Keychain) error { return kc.CheckInteraction(ctx) },
	}
	for name, call := range calls {
		for _, tc := range []struct {
			code int
			want bool
		}{{36, true}, {1, false}, {51, false}} {
			t.Run(fmt.Sprintf("%s exit %d", name, tc.code), func(t *testing.T) {
				err := call(Keychain{Run: &fixedProc{res: proc.Result{Stderr: "User interaction is not allowed.\n", Code: tc.code}}})
				if err == nil {
					t.Fatal("no error")
				}
				if got := errors.Is(err, ErrInteractionNotAllowed); got != tc.want {
					t.Errorf("errors.Is(ErrInteractionNotAllowed) = %v, want %v (%v)", got, tc.want, err)
				}
			})
		}
	}
}

// CheckInteraction reads the default keychain's settings only, and a usable
// Keychain answers nil.
func TestCheckInteractionAsksForKeychainSettingsOnly(t *testing.T) {
	kc := expectKeychain(t, security(runnertest.Reply{}, "show-keychain-info"))
	if err := kc.CheckInteraction(context.Background()); err != nil {
		t.Fatalf("CheckInteraction = %v", err)
	}
}
