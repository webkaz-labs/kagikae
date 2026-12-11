package keychain

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/webkaz-labs/kagikae/internal/runner"
	"github.com/webkaz-labs/kagikae/internal/testutil/runnertest"
)

// Exit 36 is the one failure that names the process rather than the item, so
// every security call keeps it distinguishable through errors.Is, and no other
// exit status reads as it.
func TestSecurityExit36IsInteractionNotAllowed(t *testing.T) {
	ctx := context.Background()
	calls := map[string]func() error{
		"read":               func() error { _, _, err := ReadItem(ctx, "svc"); return err },
		"read for account":   func() error { _, _, err := ReadItemForAccount(ctx, "svc", "main"); return err },
		"exists":             func() error { _, err := ItemExists(ctx, "svc"); return err },
		"exists for account": func() error { _, err := ItemExistsForAccount(ctx, "svc", "main"); return err },
		"item account":       func() error { _, _, err := ItemAccount(ctx, "svc"); return err },
		"write":              func() error { return WriteItem(ctx, "svc", "main", []byte("x")) },
		"delete":             func() error { return DeleteItem(ctx, "svc") },
	}
	for name, call := range calls {
		for _, tc := range []struct {
			code int
			want bool
		}{{36, true}, {1, false}, {51, false}} {
			t.Run(fmt.Sprintf("%s exit %d", name, tc.code), func(t *testing.T) {
				var err error
				runner.With(&runnertest.Fake{Stderr: "User interaction is not allowed.\n", Code: tc.code}, func() { err = call() })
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
